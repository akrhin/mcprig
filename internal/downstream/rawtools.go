package downstream

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"strings"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// rawToolSchemas держит inputSchema инструментов байт в байт, как их прислал
// сервер. SDK декодирует Tool.InputSchema в map[string]any, и число больше
// 2^53 теряет цифры ещё до маскировки: секрет уехал бы на панель округлённым
// (12345678901234567000) и не совпал бы с литералом. Ключ — имя сервера: у
// менеджера на сервер одна живая сессия, поэтому последний tools/list текущий.
type rawToolSchemas struct {
	mu     sync.Mutex
	byName map[string]map[string]json.RawMessage
}

func (r *rawToolSchemas) remember(server string, result json.RawMessage) {
	var page struct {
		Tools []struct {
			Name        string          `json:"name"`
			InputSchema json.RawMessage `json:"inputSchema"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(result, &page); err != nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, tool := range page.Tools {
		if tool.Name == "" || len(tool.InputSchema) == 0 || string(tool.InputSchema) == "null" {
			continue
		}
		if r.byName == nil {
			r.byName = make(map[string]map[string]json.RawMessage)
		}
		schemas := r.byName[server]
		if schemas == nil {
			schemas = make(map[string]json.RawMessage)
			r.byName[server] = schemas
		}
		schemas[tool.Name] = tool.InputSchema
	}
}

// rememberResponse finds tools/list results in one JSON-RPC payload, single or
// batched.
func (r *rawToolSchemas) rememberResponse(server string, data []byte) {
	var one struct {
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(data, &one); err == nil && len(one.Result) > 0 {
		r.remember(server, one.Result)
		return
	}
	var batch []struct {
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(data, &batch); err == nil {
		for _, msg := range batch {
			if len(msg.Result) > 0 {
				r.remember(server, msg.Result)
			}
		}
	}
}

func (r *rawToolSchemas) of(server string) map[string]json.RawMessage {
	r.mu.Lock()
	defer r.mu.Unlock()
	src := r.byName[server]
	if len(src) == 0 {
		return nil
	}
	out := make(map[string]json.RawMessage, len(src))
	maps.Copy(out, src)
	return out
}

// InputSchemas returns each tool's inputSchema exactly as the server sent it,
// keyed by tool name. The SDK's decoded Tool.InputSchema has already lost the
// digits of a number above 2^53, so a schema that goes on to be masked against
// secret literals must be served from these bytes.
func (c *Connector) InputSchemas(server string) map[string]json.RawMessage {
	return c.raw.of(server)
}

// rawToolRoundTripper remembers tools/list answers of an HTTP upstream: the
// wire bytes are the only copy that still has the schema's numbers exact.
type rawToolRoundTripper struct {
	base   http.RoundTripper
	server string
	raw    *rawToolSchemas
}

func (t *rawToolRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	body, toolsList := peekToolsList(req.Body)
	req.Body = body
	resp, err := t.base.RoundTrip(req)
	if err != nil || !toolsList {
		return resp, err
	}
	resp.Body = &rawToolBody{
		ReadCloser: resp.Body,
		server:     t.server,
		raw:        t.raw,
		sse:        strings.Contains(resp.Header.Get("Content-Type"), "text/event-stream"),
	}
	return resp, nil
}

// peekToolsList reports whether the request is tools/list and returns a body
// that replays the peeked bytes. The method sits at the start of the message;
// the whole body is not read, so a large tool call pays nothing.
func peekToolsList(body io.ReadCloser) (io.ReadCloser, bool) {
	if body == nil {
		return nil, false
	}
	head := make([]byte, 512)
	n, _ := io.ReadFull(body, head)
	head = head[:n]
	found := bytes.Contains(head, []byte(`"tools/list"`))
	return struct {
		io.Reader
		io.Closer
	}{io.MultiReader(bytes.NewReader(head), body), body}, found
}

// rawToolBody keeps the response bytes for parsing after the SDK has read them.
// An SSE event is parsed as soon as its blank line arrives, inside Read: the SDK
// delivers the event before it closes the body, and keepExactSchemas must not
// see an empty buffer.
type rawToolBody struct {
	io.ReadCloser

	server string
	raw    *rawToolSchemas
	sse    bool
	buf    bytes.Buffer
	scan   int // buf prefix already searched for an event boundary
	done   bool
}

const rawToolCaptureLimit = MaxHTTPBodyBytes

func (b *rawToolBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if n > 0 && b.buf.Len() < rawToolCaptureLimit {
		b.buf.Write(p[:n])
	}
	if b.sse {
		b.flushEvents(false)
	}
	if err != nil {
		b.finish()
	}
	return n, err
}

func (b *rawToolBody) Close() error {
	b.finish()
	return b.ReadCloser.Close()
}

func (b *rawToolBody) finish() {
	if b.done {
		return
	}
	b.done = true
	if b.sse {
		b.flushEvents(true)
		return
	}
	if b.buf.Len() > 0 {
		b.raw.rememberResponse(b.server, b.buf.Bytes())
	}
}

// flushEvents parses every complete SSE event in buf and drops its bytes. A
// final flush also takes an event that never got its blank line.
func (b *rawToolBody) flushEvents(final bool) {
	for {
		data := b.buf.Bytes()
		if len(data) == 0 {
			b.scan = 0
			return
		}
		if b.scan > len(data) {
			b.scan = len(data)
		}
		lf := bytes.Index(data[b.scan:], []byte("\n\n"))
		if lf >= 0 {
			lf += b.scan
		}
		crlf := bytes.Index(data[b.scan:], []byte("\r\n\r\n"))
		if crlf >= 0 {
			crlf += b.scan
		}
		cut, sep := -1, 0
		switch {
		case crlf >= 0 && (lf < 0 || crlf < lf):
			cut, sep = crlf, 4
		case lf >= 0:
			cut, sep = lf, 2
		}
		if cut < 0 {
			// Делитель может разрезать границу кусков: доискиваемся с трёх
			// байт до конца. Хвост без делителя разбирается только в final.
			b.scan = max(len(data)-3, 0)
			if !final {
				return
			}
			if payload := sseData(data); len(payload) > 0 {
				b.raw.rememberResponse(b.server, payload)
			}
			b.buf.Reset()
			b.scan = 0
			return
		}
		if payload := sseData(data[:cut]); len(payload) > 0 {
			b.raw.rememberResponse(b.server, payload)
		}
		b.buf.Next(cut + sep)
		b.scan = 0
	}
}

// sseData joins an event's data lines with "\n", as the SDK's event reader does.
func sseData(block []byte) []byte {
	var lines []string
	for _, line := range bytes.Split(block, []byte("\n")) {
		line = bytes.TrimSuffix(line, []byte("\r"))
		name, value, ok := bytes.Cut(line, []byte(":"))
		if !ok || string(name) != "data" {
			continue
		}
		lines = append(lines, string(bytes.TrimPrefix(value, []byte(" "))))
	}
	if len(lines) == 0 {
		return nil
	}
	return []byte(strings.Join(lines, "\n"))
}

// rawToolTransport wraps a stdio connection and records tools/list results: the
// stream bytes are the only copy that still has the schema's numbers exact.
// HTTP takes the round-tripper path instead: wrapping its connection would hide
// the SDK's own connection interface and stop the legacy SSE stream.
type rawToolTransport struct {
	mcp.Transport
	server string
	raw    *rawToolSchemas
}

func (t *rawToolTransport) Connect(ctx context.Context) (mcp.Connection, error) {
	conn, err := t.Transport.Connect(ctx)
	if err != nil {
		return nil, err
	}
	return &rawToolConn{Connection: conn, server: t.server, raw: t.raw}, nil
}

type rawToolConn struct {
	mcp.Connection

	server string
	raw    *rawToolSchemas

	mu    sync.Mutex
	calls map[jsonrpc.ID]string
}

func (c *rawToolConn) Write(ctx context.Context, msg jsonrpc.Message) error {
	if req, ok := msg.(*jsonrpc.Request); ok {
		c.mu.Lock()
		if c.calls == nil {
			c.calls = make(map[jsonrpc.ID]string)
		}
		c.calls[req.ID] = req.Method
		c.mu.Unlock()
	}
	return c.Connection.Write(ctx, msg)
}

func (c *rawToolConn) Read(ctx context.Context) (jsonrpc.Message, error) {
	msg, err := c.Connection.Read(ctx)
	if err != nil {
		return msg, err
	}
	resp, ok := msg.(*jsonrpc.Response)
	if !ok {
		return msg, nil
	}
	c.mu.Lock()
	method := c.calls[resp.ID]
	delete(c.calls, resp.ID)
	c.mu.Unlock()
	if method == "tools/list" && resp.Error == nil {
		c.raw.remember(c.server, resp.Result)
	}
	return msg, nil
}

// DropResponse forwards the SDK's response-dropping hook, as its own logging
// wrapper does: the wrapped stdio connection implements it, and hiding it would
// lose the peer-cancellation contract.
func (c *rawToolConn) DropResponse(id jsonrpc.ID) {
	if dropper, ok := c.Connection.(interface{ DropResponse(jsonrpc.ID) }); ok {
		dropper.DropResponse(id)
	}
}
