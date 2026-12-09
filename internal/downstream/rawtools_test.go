package downstream

import (
	"errors"
	"io"
	"strings"
	"testing"
)

// sseTools — ответ tools/list одним SSE-событием, JSON которого разбит на две
// data-строки. SDK склеивает их через "\n" (mcp/event.go), и захват обязан
// делать так же.
const sseTools = "event: message\n" +
	"data: {\"jsonrpc\":\"2.0\",\"id\":2,\"result\":{\"tools\":[{\"name\":\"run\",\n" +
	"data: \"inputSchema\":{\"type\":\"object\",\"properties\":{\"num\":{\"type\":\"number\",\"default\":12345678901234567890}}}}]}}\n\n"

// chunkReader отдаёт по одному куску за Read, не торопясь с io.EOF: так видно,
// запомнилось событие в Read или только в Close.
type chunkReader struct{ chunks []string }

func (r *chunkReader) Read(p []byte) (int, error) {
	if len(r.chunks) == 0 {
		return 0, io.EOF
	}
	n := copy(p, r.chunks[0])
	r.chunks[0] = r.chunks[0][n:]
	if r.chunks[0] == "" {
		r.chunks = r.chunks[1:]
	}
	return n, nil
}

func (r *chunkReader) Close() error { return nil }

func sseBody(stream string) (*rawToolBody, *rawToolSchemas) {
	raw := &rawToolSchemas{}
	return &rawToolBody{ReadCloser: &chunkReader{chunks: []string{stream}}, server: "s", raw: raw, sse: true}, raw
}

func wantSchema(t *testing.T, raw *rawToolSchemas) {
	t.Helper()
	schema := string(raw.of("s")["run"])
	if !strings.Contains(schema, "12345678901234567890") {
		t.Fatalf("схема не захвачена: %q", schema)
	}
}

// Событие, прочитанное целиком, попадает в raw уже в Read: SDK отдаёт его в
// incoming раньше, чем закрывает тело, и keepExactSchemas не должен увидеть
// пустой raw.
func TestRawToolBodyCapturesSSEBeforeClose(t *testing.T) {
	t.Run("multiline data, one read", func(t *testing.T) {
		body, raw := sseBody(sseTools)
		if _, err := body.Read(make([]byte, 4096)); err != nil && !errors.Is(err, io.EOF) {
			t.Fatalf("Read: %v", err)
		}
		wantSchema(t, raw)
		_ = body.Close()
	})

	t.Run("event split across reads", func(t *testing.T) {
		split := len(sseTools) / 2
		raw := &rawToolSchemas{}
		body := &rawToolBody{ReadCloser: &chunkReader{chunks: []string{sseTools[:split], sseTools[split:]}},
			server: "s", raw: raw, sse: true}
		if _, err := body.Read(make([]byte, 4096)); err != nil && !errors.Is(err, io.EOF) {
			t.Fatalf("первый Read: %v", err)
		}
		if got := raw.of("s")["run"]; got != nil {
			t.Fatalf("неполное событие захвачено раньше времени: %q", got)
		}
		if _, err := body.Read(make([]byte, 4096)); err != nil && !errors.Is(err, io.EOF) {
			t.Fatalf("второй Read: %v", err)
		}
		wantSchema(t, raw)
		_ = body.Close()
	})

	t.Run("event without blank line", func(t *testing.T) {
		body, raw := sseBody(strings.TrimSuffix(sseTools, "\n\n"))
		for {
			if _, err := body.Read(make([]byte, 4096)); err != nil {
				if !errors.Is(err, io.EOF) {
					t.Fatalf("Read: %v", err)
				}
				break
			}
		}
		wantSchema(t, raw)
	})
}
