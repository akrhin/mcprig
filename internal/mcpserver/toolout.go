package mcpserver

// Tool-out has two homes: the cut of an oversized answer is this file, while
// retention of those files (TTL, size cap, `.owner` sidecars) is
// `internal/toolout`. The names coincide on purpose — both are about the
// tool-out directory; renaming the package would touch 9 imports, 24 call sites
// and 34 doc mentions for no behaviour change.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/stats"
	"github.com/akrhin/mcprig/internal/toolout"
)

// dumpOwner is the caller's key fingerprint, the same value the counters use.
func dumpOwner(ctx context.Context) string {
	if fp := stats.ClientKey(ctx); fp != "" {
		return fp
	}
	return toolout.AnonymousOwner
}

const (
	// defaultMaxBytes keeps a typical 50–200 KB search answer out of the
	// agent context without asking for a parameter.
	defaultMaxBytes = 32768
	// maxAllowedBytes is the largest cap a caller may ask for.
	maxAllowedBytes = 1048576
)

// toolOutDir is where an oversized answer is written; created on first use.
// A variable so a test can point the dump at a directory of its own.
var toolOutDir = func() string { return toolout.Dir(toolout.Base()) }

// structuredCutNote follows an older raw cut marker when the answer also
// carried structuredContent. Kept for nested restore: an inner set built
// before the structural cut can still hand it over.
const structuredCutNote = "\n[structuredContent больше maxBytes: полный ответ в файле]"

// truncateResult caps a downstream answer at maxBytes and points at the full
// one. An answer that fits is returned untouched: no file, no marker.
//
// A structuredContent answer is cut structurally on a copy: only array lengths
// shrink to a prefix, map keys and values stay byte-for-byte intact, and both
// Content (one compact JSON text) and StructuredContent carry the same object
// with a _mcprig_truncated header. The size metric is the compact JSON of
// structuredContent — the single payload the caller actually receives. A
// text-only answer stays text: the head is cut on a UTF-8 (and, where possible,
// a word) boundary and a marker naming the full dump is appended, marker
// included in maxBytes. Anything else (images, resources) is cut as the raw
// JSON envelope. The dump remembers the caller's key fingerprint and carries a
// token of its own, so neither the key (or its holder) nor a name alone reads
// it. Local clients also get the dump's absolute path; remote clients get only
// the URL.
func (m *Manager) truncateResult(ctx context.Context, res *mcp.CallToolResult, maxBytes int) (*mcp.CallToolResult, error) {
	if res == nil {
		return nil, nil
	}
	res = withoutToolOutMeta(res)
	if res.StructuredContent != nil {
		return m.truncateStructuredResult(ctx, res, maxBytes)
	}
	if isTextOnly(res.Content) {
		return m.truncateTextResult(ctx, res, maxBytes)
	}
	return m.truncateRawResult(ctx, res, maxBytes)
}

func isTextOnly(content []mcp.Content) bool {
	for _, item := range content {
		if _, ok := item.(*mcp.TextContent); !ok {
			return false
		}
	}
	return true
}

func joinText(content []mcp.Content) string {
	texts := make([]string, 0, len(content))
	for _, item := range content {
		if t, ok := item.(*mcp.TextContent); ok {
			texts = append(texts, t.Text)
		}
	}
	return strings.Join(texts, "\n")
}

func copyMeta(meta mcp.Meta) mcp.Meta {
	if meta == nil {
		return nil
	}
	out := make(mcp.Meta, len(meta))
	for k, v := range meta {
		out[k] = v
	}
	return out
}

// withoutToolOutMeta drops an inherited mcprig/tool-out pointer (an inner
// set's local path and spill token) on a copy; the input result and its Meta
// stay untouched.
func withoutToolOutMeta(res *mcp.CallToolResult) *mcp.CallToolResult {
	if res == nil || len(res.Meta) == 0 {
		return res
	}
	if _, ok := res.Meta[toolOutMetaKey]; !ok {
		return res
	}
	cp := *res
	if len(res.Meta) == 1 {
		cp.Meta = nil
		return &cp
	}
	meta := make(mcp.Meta, len(res.Meta)-1)
	for k, v := range res.Meta {
		if k != toolOutMetaKey {
			meta[k] = v
		}
	}
	cp.Meta = meta
	return &cp
}

func cutResult(res *mcp.CallToolResult, text string, structured any) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		Content:           []mcp.Content{&mcp.TextContent{Text: text}},
		StructuredContent: structured,
		IsError:           res.IsError,
		Meta:              copyMeta(res.Meta),
	}
}

// toolOutMetaKey is the _meta key carrying the spill pointer of a text cut in
// machine-readable form; the Russian marker stays in the text for people.
const toolOutMetaKey = "mcprig/tool-out"

// addToolOutMeta attaches the dump pointer to the freshly built cut result
// without touching the original result's _meta.
func addToolOutMeta(res *mcp.CallToolResult, target toolOutTarget, originalBytes, keptBytes int64) {
	info := map[string]any{
		"original_bytes": originalBytes,
		"kept_bytes":     keptBytes,
	}
	if target.localPath != "" {
		info["local_path"] = target.localPath
	}
	if target.ref != "" {
		info["ref"] = target.ref
	}
	if res.Meta == nil {
		res.Meta = mcp.Meta{}
	}
	res.Meta[toolOutMetaKey] = info
}

// truncateStructuredResult handles an answer with StructuredContent. The
// structured shape is preserved only when the compact structuredContent itself
// exceeds maxBytes and its skeleton with _mcprig_truncated fits: keys and
// values stay intact and arrays shrink to the largest fitting prefix. If the
// compact structuredContent fits but the original Content is too large, only
// the text is cut (for text-only Content) or the raw envelope fallback runs
// (non-text Content); StructuredContent is left untouched. When the structured
// skeleton does not fit, or the root is not a JSON object, the caller gets an
// honest text-only cut of the compact JSON with StructuredContent nil; the
// already-written dump still holds the full compact JSON.
func (m *Manager) truncateStructuredResult(ctx context.Context, res *mcp.CallToolResult, maxBytes int) (*mcp.CallToolResult, error) {
	compact, err := json.Marshal(res.StructuredContent)
	if err != nil {
		// Значение не сериализуется (chan/func в нештатном ответе): честный
		// сырой срез конверта — тот же путь, что для не-текстового Content.
		return m.truncateRawResult(ctx, res, maxBytes)
	}
	if len(compact) <= maxBytes {
		if isTextOnly(res.Content) {
			full := joinText(res.Content)
			if len(full) <= maxBytes {
				return res, nil
			}
			return m.truncateTextAnswer(ctx, res, full, maxBytes, res.StructuredContent)
		}
		if contentBytes(res, maxBytes) <= maxBytes {
			return res, nil
		}
		return m.truncateRawResult(ctx, res, maxBytes)
	}
	// Mixed results (small non-text blocks beside a structured payload) spill
	// the full raw response, not just the structure, so an attachment survives
	// in the dump; non-text blocks share maxBytes with content[0] and stay on
	// the wire only when the whole cut fits the shared budget.
	nonText := nonTextContent(res.Content)
	mixed := len(nonText) > 0
	nonTextSize := 0
	if mixed {
		nonTextSize = nonTextBytes(nonText)
	}
	textBudget := maxBytes
	reserveBlocks := mixed && nonTextSize > 0 && nonTextSize < maxBytes
	if reserveBlocks {
		textBudget = maxBytes - nonTextSize
	}
	var path, token string
	var head []byte
	var total int64
	if mixed {
		path, token, head, total, err = spillFullResult(ctx, res, maxBytes)
	} else {
		path, token, err = spillOverLimit(ctx, compact, maxBytes)
	}
	if err != nil {
		return nil, err
	}
	target := m.locateToolOut(ctx, path, token)
	cleanup := func() {
		_ = os.Remove(path)
		_ = os.Remove(toolout.OwnerPath(path))
	}
	// cutStructural cuts the compact payload preserving its structured shape
	// within budget; ok=false means the structural skeleton does not fit this
	// budget or the root does not support a structural cut. Blocks append only
	// when content[0] + blocks fit maxBytes.
	cutStructural := func(budget int, withBlocks bool) (out *mcp.CallToolResult, ok bool, err error) {
		if tree, raw, ok, err := truncateFastMCPTree(ctx, compact, budget, target.ref, target.localPath); err != nil {
			return nil, false, err
		} else if ok {
			cut := cutResult(res, string(raw), tree)
			if withBlocks && len(raw)+nonTextSize <= maxBytes {
				cut.Content = append(cut.Content, nonText...)
			}
			return cut, len(raw) <= budget, nil
		}
		tree, raw, ok, err := truncateStructuredTree(compact, budget, target.ref, target.localPath)
		if err != nil {
			return nil, false, err
		}
		if !ok {
			return nil, false, nil
		}
		cut := cutResult(res, string(raw), tree)
		if withBlocks && len(raw)+nonTextSize <= maxBytes {
			cut.Content = append(cut.Content, nonText...)
		}
		return cut, len(raw) <= budget, nil
	}
	textFallbackCut := func(budget int, withBlocks bool) (out *mcp.CallToolResult, fits bool) {
		text, _ := fitCut(string(head), budget, target.marker(path, total), false)
		cut := cutResult(res, text, nil)
		if withBlocks && len(text)+nonTextSize <= maxBytes {
			cut.Content = append(cut.Content, nonText...)
		}
		return cut, len(text) <= budget
	}
	rootIsObject := len(compact) > 0 && compact[0] == '{'
	if reserveBlocks {
		cut, structural, fits, err := func() (*mcp.CallToolResult, bool, bool, error) {
			cut, ok, err := cutStructural(textBudget, true)
			if err != nil {
				return nil, false, false, err
			}
			if ok {
				return cut, true, true, nil
			}
			if mixed {
				cut, fits := textFallbackCut(textBudget, true)
				return cut, false, fits, nil
			}
			return m.cutTextWithSpill(ctx, res, string(compact), maxBytes, path, token, nil), false, true, nil
		}()
		if err != nil {
			cleanup()
			return nil, err
		}
		if structural {
			return cut, nil
		}
		if rootIsObject {
			// A whole object root may fit only at the full cap: do not turn a
			// fitting structural answer into a text fragment just because the
			// reserved attachment budget was too small. Retry structurally
			// without attachments; the blocks stay in the dump.
			scut, sok, err := cutStructural(maxBytes, false)
			if err != nil {
				cleanup()
				return nil, err
			}
			if sok {
				return scut, nil
			}
		}
		if fits {
			return cut, nil
		}
	}
	cut, _, err := func() (*mcp.CallToolResult, bool, error) {
		if cut, ok, err := cutStructural(maxBytes, false); err != nil {
			return nil, false, err
		} else if ok {
			return cut, true, nil
		}
		if mixed {
			cut, _ := textFallbackCut(maxBytes, false)
			return cut, false, nil
		}
		return m.cutTextWithSpill(ctx, res, string(compact), maxBytes, path, token, nil), true, nil
	}()
	if err != nil {
		cleanup()
		return nil, err
	}
	return cut, nil
}

// nonTextBytes is the encoded size of non-text Content blocks, or maxBytes+1
// when one cannot be marshalled.
func nonTextBytes(items []mcp.Content) int {
	total := 0
	for _, item := range items {
		raw, err := json.Marshal(item)
		if err != nil {
			return defaultMaxBytes + 1
		}
		total += len(raw)
	}
	return total
}

// spillFullResult streams the full raw response (content and structuredContent)
// into a dump, returning the head kept for a text cut when structural cutting
// cannot proceed. Used for mixed results so the attachment is not lost.
func spillFullResult(ctx context.Context, res *mcp.CallToolResult, maxBytes int) (path, token string, head []byte, total int64, err error) {
	w := &spillWriter{headLimit: maxBytes + utf8.UTFMax, owner: dumpOwner(ctx)}
	if err := writeRawResultPayload(w, res); err != nil {
		w.abort()
		return "", "", nil, 0, err
	}
	if err := w.ensureFile(); err != nil {
		w.abort()
		return "", "", nil, 0, err
	}
	path = w.file.Name()
	if err := w.finish(); err != nil {
		return "", "", nil, 0, err
	}
	return path, w.token, w.head, w.total, nil
}

// contentBytes estimates what the original Content items cost in bytes: text
// items by their length plus the newline separators joinText inserts, anything
// else by its JSON encoding. A value that cannot be marshalled is reported
// above maxBytes so the result goes to the truncation/fallback path instead of
// being passed through unchecked.
func contentBytes(res *mcp.CallToolResult, maxBytes int) int {
	total, texts := 0, 0
	for _, item := range res.Content {
		if t, ok := item.(*mcp.TextContent); ok {
			total += len(t.Text)
			texts++
			continue
		}
		raw, err := json.Marshal(item)
		if err != nil {
			return maxBytes + 1
		}
		total += len(raw)
	}
	if texts > 1 {
		total += texts - 1
	}
	return total
}

// cutTextWithSpill builds the text-only cut result for an already-spilled full
// payload; structured is nil for text-only answers or the untouched original
// StructuredContent when only a large text Content had to be cut.
func (m *Manager) cutTextWithSpill(ctx context.Context, res *mcp.CallToolResult, full string, maxBytes int, path, token string, structured any) *mcp.CallToolResult {
	target := m.locateToolOut(ctx, path, token)
	marker := target.marker(path, int64(len(full)))
	text, kept := fitCut(full, maxBytes, marker, true)
	out := cutResult(res, text, structured)
	addToolOutMeta(out, target, int64(len(full)), int64(kept))
	return out
}

// truncateTextResult cuts a text-only answer: the head stays text (never a
// fabricated structuredContent), and the marker with the full dump follows.
func (m *Manager) truncateTextResult(ctx context.Context, res *mcp.CallToolResult, maxBytes int) (*mcp.CallToolResult, error) {
	full := joinText(res.Content)
	if len(full) <= maxBytes {
		return res, nil
	}
	return m.truncateTextAnswer(ctx, res, full, maxBytes, nil)
}

func (m *Manager) truncateTextAnswer(ctx context.Context, res *mcp.CallToolResult, full string, maxBytes int, structured any) (*mcp.CallToolResult, error) {
	path, token, err := spillOverLimit(ctx, []byte(full), maxBytes)
	if err != nil {
		return nil, err
	}
	return m.cutTextWithSpill(ctx, res, full, maxBytes, path, token, structured), nil
}

// truncateRawResult keeps the old envelope fallback for non-text content
// (images, resources, blobs) and for a structuredContent that cannot be
// marshalled. The envelope streams to the dump, the caller keeps the head.
func (m *Manager) truncateRawResult(ctx context.Context, res *mcp.CallToolResult, maxBytes int) (*mcp.CallToolResult, error) {
	w := &spillWriter{headLimit: maxBytes + utf8.UTFMax, owner: dumpOwner(ctx)}
	// Полный raw-дамп несёт тот же маркер, что и смешанный путь: иначе
	// внешний набор не отличит его от обычного JSON-текста и потеряет
	// типизированные StructuredContent и вложение.
	if err := writeRawResultPayload(w, res); err != nil {
		w.abort()
		return nil, err
	}
	if w.total <= int64(maxBytes) {
		return res, nil
	}
	if err := w.ensureFile(); err != nil {
		w.abort()
		return nil, err
	}
	path := w.file.Name()
	if err := w.finish(); err != nil {
		return nil, err
	}
	target := m.locateToolOut(ctx, path, w.token)
	marker := target.marker(path, w.total)
	text, _ := fitCut(string(w.head), maxBytes, marker, false)
	return cutResult(res, text, nil), nil
}

// spillOverLimit writes payload to a dump file. Called only for payloads known
// to exceed maxBytes; the head is held in memory so the failure seams see the
// same head-then-body write pattern as the streaming raw path.
func spillOverLimit(ctx context.Context, payload []byte, maxBytes int) (string, string, error) {
	w := &spillWriter{headLimit: maxBytes + utf8.UTFMax, owner: dumpOwner(ctx)}
	if _, err := w.Write(payload); err != nil {
		w.abort()
		return "", "", err
	}
	if err := w.ensureFile(); err != nil {
		w.abort()
		return "", "", err
	}
	path := w.file.Name()
	if err := w.finish(); err != nil {
		return "", "", err
	}
	return path, w.token, nil
}

// isLocalClient reports whether the caller is on this host: stdio (no client
// address), a loopback peer, localhost, or a peer whose IP equals the local
// address of the accepted socket from http.LocalAddrContextKey (same-host LAN
// IP). Only connection addresses are used — never Host or X-Forwarded-For.
// Behind a local reverse proxy the divider is coarse, not a security boundary.
func isLocalClient(ctx context.Context) bool {
	addr := stats.ClientAddr(ctx)
	if addr == "" {
		return true
	}
	if strings.EqualFold(addr, "localhost") {
		return true
	}
	ip := net.ParseIP(addr)
	if ip == nil {
		return false
	}
	if ip.IsLoopback() {
		return true
	}
	if la, ok := ctx.Value(http.LocalAddrContextKey).(net.Addr); ok && la != nil {
		if localIP := addrIP(la); localIP != nil && localIP.Equal(ip) {
			return true
		}
	}
	return false
}

func addrIP(addr net.Addr) net.IP {
	if tcp, ok := addr.(*net.TCPAddr); ok {
		return tcp.IP
	}
	if host, _, err := net.SplitHostPort(addr.String()); err == nil {
		return net.ParseIP(host)
	}
	return net.ParseIP(addr.String())
}

// toolOutTarget is what the marker and the structured header may reveal about
// one dump: ref is the reachable address, localPath exists only for local
// clients.
type toolOutTarget struct {
	ref       string
	localPath string
	httpURL   bool
	local     bool
}

func (m *Manager) locateToolOut(ctx context.Context, path, token string) toolOutTarget {
	local := isLocalClient(ctx)
	if m.ToolOutURL.Load() {
		t := toolOutTarget{ref: m.toolOutURL(ctx, path, token), httpURL: true, local: local}
		if local {
			t.localPath = path
		}
		return t
	}
	if local {
		return toolOutTarget{ref: path + "?t=" + token, localPath: path, local: true}
	}
	return toolOutTarget{}
}

// marker builds the cut marker for a given kept head length. For a local
// HTTP client the URL stays last before the closing bracket, so the
// deploy-matrix grep 'полный ответ — [^]"]*' still yields exactly the URL.
func (t toolOutTarget) marker(path string, total int64) func(int) string {
	prefix := func(cut int) string {
		return fmt.Sprintf("\n[обрезано: %d из %d байт, ", cut, total)
	}
	switch {
	case t.httpURL && t.local:
		return func(cut int) string {
			return prefix(cut) + "локальный файл — " + path + ", полный ответ — " + t.ref + "]"
		}
	case t.httpURL && t.ref != "":
		return func(cut int) string { return prefix(cut) + "полный ответ — " + t.ref + "]" }
	case t.local:
		return func(cut int) string { return prefix(cut) + "полный ответ — " + t.ref + "]" }
	default:
		return func(cut int) string {
			return prefix(cut) + "полный ответ недоступен удалённому клиенту]"
		}
	}
}

// toolOutRef is kept for compatibility with tests; production truncation
// builds markers and metadata through locateToolOut/marker/toolOutURL. It
// still names the dump the way the caller can actually reach it: the on-disk
// path is useless to an HTTP client, while /tool-out answers under the same
// guard as /mcp. The token is the per-dump secret the reader proves; the key
// alone is not enough. Over HTTP the URL must be absolute: the endpoint is
// served by this process on its own port, and a relative address resolved
// against the panel origin lands on another listener. The external base comes
// from the config when it is set; on a wildcard bind it is empty, and then the
// Host of the request that carried the call is the one address the client has
// already proven reachable. stdio keeps the path and appends ?t=<token>:
// a nested set checks the token against .owner before restoring the dump.
func (m *Manager) toolOutRef(ctx context.Context, path, token string) string {
	if !m.ToolOutURL.Load() {
		// Локальный путь тоже несёт токен: вложенный набор сверяет его с .owner,
		// прежде чем прочитать выгрузку.
		return path + "?t=" + token
	}
	return m.toolOutURL(ctx, path, token)
}

func (m *Manager) toolOutURL(ctx context.Context, path, token string) string {
	name := strings.TrimSuffix(filepath.Base(path), ".txt")
	// Панель кладёт id набора в каждую выгрузку: прокси на общем origin
	// (MCPRIG_PUBLIC_URL без порта) различает наборы по пути. Ручной serve
	// без набора id не имеет — путь остаётся прежним.
	ref := "/tool-out/" + name + "?t=" + token
	if toolout.ValidSetID(m.SetID) {
		ref = "/tool-out/" + m.SetID + "/" + name + "?t=" + token
	}
	base := strings.TrimRight(m.ToolOutBase, "/")
	if base == "" {
		if host := stats.RequestHost(ctx); host != "" {
			base = "http://" + host
		}
	}
	if base != "" {
		return base + ref
	}
	return ref
}

// truncatedValue unpacks a capped result for invoke_many (candidate for a
// shared F4 unpack): a surviving structured object is the value itself, a
// single text item is its string, anything else is the CallToolResult, which
// serializes as a JSON object with content/meta/isError on the wire.
func truncatedValue(cut *mcp.CallToolResult) any {
	if cut.StructuredContent != nil {
		return cut.StructuredContent
	}
	if len(cut.Content) == 1 {
		if t, ok := cut.Content[0].(*mcp.TextContent); ok {
			return t.Text
		}
	}
	return cut
}

// truncateValue applies the invoke_command cap and hands back what a caller
// would see: the truncated structure for a structured answer, the text of a
// single text item, anything else as the result itself.
func (m *Manager) truncateValue(ctx context.Context, res *mcp.CallToolResult, maxBytes int) (any, error) {
	cut, err := m.truncateResult(ctx, res, maxBytes)
	if err != nil {
		return nil, err
	}
	return truncatedValue(cut), nil
}

// writePayload streams what a caller would see: text items joined by a newline,
// or the serialized result when anything else (images, structured content) is
// at hand. Nothing is joined into one big string, so a huge answer costs no
// extra copy in memory.
func writePayload(w io.Writer, res *mcp.CallToolResult) error {
	// Склеиваем текстовые части: ответ из 123 кусков иначе сериализовался
	// конвертом {"content":[…]}, и срез 32 КБ начинался с JSON внутри JSON.
	if res.StructuredContent == nil && len(res.Content) > 0 {
		texts := make([]*mcp.TextContent, 0, len(res.Content))
		for _, item := range res.Content {
			t, ok := item.(*mcp.TextContent)
			if !ok {
				texts = nil
				break
			}
			texts = append(texts, t)
		}
		if len(texts) > 0 {
			for i, t := range texts {
				if i > 0 {
					if _, err := io.WriteString(w, "\n"); err != nil {
						return err
					}
				}
				if _, err := io.WriteString(w, t.Text); err != nil {
					return err
				}
			}
			return nil
		}
	}
	return json.NewEncoder(w).Encode(res)
}

// Marker of the full raw CallToolResult dump written by spillFullResult. The
// marker is independent of which non-text blocks survived on the intermediate
// truncated wire: outer sets use it to restore the typed result and attachment
// even when the inner cut had to drop the block from its wire. Ordinary JSON
// text answers never carry it and must not be read as MCP results.
const (
	rawResultDumpMarkerKey   = "_mcprig_raw_result"
	rawResultDumpMarkerValue = "call_tool_result_v1"
)

// writeRawResultPayload writes res as a JSON object with the raw-dump marker as
// its first member, streaming through the underlying writer.
func writeRawResultPayload(w io.Writer, res *mcp.CallToolResult) error {
	if res.StructuredContent == nil {
		return writePayload(w, res)
	}
	rw := &rawResultMarkerWriter{w: w}
	if err := writePayload(rw, res); err != nil {
		return err
	}
	if !rw.injected {
		return fmt.Errorf("raw dump: ожидался JSON-объект результата")
	}
	return nil
}

type rawResultMarkerWriter struct {
	w        io.Writer
	injected bool
}

func (r *rawResultMarkerWriter) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	if r.injected {
		return r.w.Write(p)
	}
	if p[0] != '{' {
		return 0, fmt.Errorf("raw dump: ожидался JSON-объект результата")
	}
	if _, err := io.WriteString(r.w, `{"`+rawResultDumpMarkerKey+`":"`+rawResultDumpMarkerValue+`"`); err != nil {
		return 0, err
	}
	r.injected = true
	rest := p[1:]
	if len(rest) > 0 && rest[0] != '}' {
		if _, err := io.WriteString(r.w, ","); err != nil {
			return 0, err
		}
	}
	if _, err := r.w.Write(rest); err != nil {
		return 0, err
	}
	return len(p), nil
}

// spillWriter keeps the first headLimit bytes in memory and streams the rest to
// a file created on first overflow, so an answer under the cap never touches
// the disk. The file keeps the whole answer: it streams, so its size costs no
// memory.
type spillWriter struct {
	head      []byte
	headLimit int
	owner     string // fingerprint of the calling key, written beside the dump
	token     string // per-dump secret, written beside the dump and named in the marker
	file      *os.File
	total     int64 // bytes offered by the source
}

// Seams for the failure-path test: production writes and closes the dump file
// directly; a test injects an error to check that no half-written pair stays.
var (
	spillWrite = func(f *os.File, p []byte) (int, error) { return f.Write(p) }
	spillClose = func(f *os.File) error { return f.Close() }
)

func (w *spillWriter) Write(p []byte) (int, error) {
	n := len(p)
	w.total += int64(n)
	if room := w.headLimit - len(w.head); room > 0 {
		take := min(room, len(p))
		w.head = append(w.head, p[:take]...)
		p = p[take:]
	}
	if len(p) == 0 {
		return n, nil
	}
	if err := w.ensureFile(); err != nil {
		return 0, err
	}
	if _, err := spillWrite(w.file, p); err != nil {
		return 0, err
	}
	return n, nil
}

// ensureFile creates the dump file on first overflow and writes the head into
// it, so the file starts with the same bytes the caller keeps.
func (w *spillWriter) ensureFile() error {
	if w.file != nil {
		return nil
	}
	f, token, err := createToolOut(w.owner)
	if err != nil {
		return err
	}
	w.file = f
	w.token = token
	if _, err := spillWrite(f, w.head); err != nil {
		return err
	}
	return nil
}

// finish closes the file. A failure leaves no half-written dump behind: the
// caller gets the error and the file is removed.
func (w *spillWriter) finish() error {
	if w.file == nil {
		return nil
	}
	if err := spillClose(w.file); err != nil {
		w.abort()
		return fmt.Errorf("усечение: запись полного ответа: %w", err)
	}
	return nil
}

func (w *spillWriter) abort() {
	if w.file != nil {
		// Настоящий хэндл закрываем напрямую: подменённый spillClose (или
		// сбой Close) не должен оставить файл открытым — на Windows открытый
		// хэндл не даёт удалить выгрузку.
		_ = w.file.Close()
		_ = os.Remove(w.file.Name())
		_ = os.Remove(toolout.OwnerPath(w.file.Name()))
	}
}

func createToolOut(owner string) (*os.File, string, error) {
	// Токен свой у каждой выгрузки: знание имени не даёт доступа даже тому,
	// кто держит тот же ключ, что и создатель.
	token, err := newDumpToken()
	if err != nil {
		return nil, "", err
	}
	dir := toolOutDir()
	// local_path и маркер всегда несут абсолютный путь, даже если
	// MCPRIG_DATA_DIR задан относительным.
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return nil, "", fmt.Errorf("усечение: каталог выгрузки: %w", err)
	}
	dir = absDir
	// EnsureDir не следует симлинку и чинит права только у своего каталога.
	if err := toolout.EnsureDir(dir); err != nil {
		return nil, "", fmt.Errorf("усечение: каталог выгрузки: %w", err)
	}
	var name [8]byte
	if _, err := rand.Read(name[:]); err != nil {
		return nil, "", fmt.Errorf("усечение: имя файла: %w", err)
	}
	path := filepath.Join(dir, hex.EncodeToString(name[:])+".txt")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, "", fmt.Errorf("усечение: запись полного ответа: %w", err)
	}
	// Владелец пишется до тела: без него выгрузка не отдаётся никому, и
	// недописанная пара не должна остаться на диске.
	// O_EXCL: os.WriteFile пошёл бы по символической ссылке, подложенной в
	// каталог выгрузок, и обнулил бы чужой файл.
	of, err := os.OpenFile(toolout.OwnerPath(path), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		return nil, "", fmt.Errorf("усечение: владелец выгрузки: %w", err)
	}
	_, werr := of.WriteString(owner + " " + token + "\n")
	if cerr := of.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		_ = f.Close()
		_ = os.Remove(path)
		_ = os.Remove(toolout.OwnerPath(path))
		return nil, "", fmt.Errorf("усечение: владелец выгрузки: %w", werr)
	}
	return f, token, nil
}

// newDumpToken is the secret a reader of one dump must present besides being
// the key that wrote it. 16 random bytes, hex — not derived from the key, so
// two dumps of one caller never share it.
func newDumpToken() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("усечение: токен выгрузки: %w", err)
	}
	return hex.EncodeToString(b[:]), nil
}

// profileCommands keeps only what the caller's profile allows. The profile is
// read once per list_commands: one key has one profile.
func profileCommands(name string, profile *config.Profile, cmds []commandInfo) []commandInfo {
	if name == "" {
		return cmds
	}
	out := make([]commandInfo, 0, len(cmds))
	for _, cmd := range cmds {
		// nil-профиль значит, что блока с таким именем нет в наборе: ключ
		// остаётся запрещённым, а не получает всё.
		if profile != nil && profile.Allows(cmd.Server, cmd.Name) {
			out = append(out, cmd)
		}
	}
	return out
}

// profileTools keeps only the tools the caller's profile allows, under the same
// rule as profileCommands: describe_commands must not hand out a schema for a
// tool the catalog already hides from this key.
func profileTools(name string, profile *config.Profile, server string, tools []*mcp.Tool) []*mcp.Tool {
	if name == "" {
		return tools
	}
	cmds := make([]commandInfo, 0, len(tools))
	for _, t := range tools {
		cmds = append(cmds, commandInfo{Server: server, Name: t.Name, Params: requiredNames(t.InputSchema)})
	}
	kept := make(map[string]bool, len(cmds))
	for _, c := range profileCommands(name, profile, cmds) {
		kept[c.Name] = true
	}
	out := make([]*mcp.Tool, 0, len(kept))
	for _, t := range tools {
		if kept[t.Name] {
			out = append(out, t)
		}
	}
	return out
}

// filterCommands keeps names carrying prefix; filtering happens on the way out
// so the tool cache and the traversal stay untouched. Empty prefix keeps all.
// detail picks the weight: names, brief, signatures or full.
func filterCommands(cmds []commandInfo, prefix, detail string) any {
	out := make([]commandInfo, 0, len(cmds))
	names := make([]string, 0, len(cmds))
	sigs := make([]string, 0, len(cmds))
	prefix = strings.ToLower(prefix)
	for _, cmd := range cmds {
		if prefix != "" && !strings.HasPrefix(strings.ToLower(cmd.Name), prefix) {
			continue
		}
		switch detail {
		case "brief":
			cmd.Description = truncBrief(cmd.Description)
		case "signatures":
			// Строка, а не запись с описанием: контракт — имя с обязательными
			// параметрами в скобках, как его показывает документация.
			sigs = append(sigs, cmd.Name+"("+strings.Join(cmd.Params, ", ")+")")
		}
		out = append(out, cmd)
		names = append(names, cmd.Name)
	}
	// names — каталог из 702 тулов занимает 221 КБ; список имён вдесятеро
	// короче (19 КБ), а описание всё равно берётся через describe_commands.
	if detail == "names" {
		return names
	}
	if detail == "signatures" {
		return sigs
	}
	return out
}

// truncBrief is the first line of a description within 80 runes: a word
// boundary in the last 20 wins, so a cut does not end mid-word.
func truncBrief(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= 80 {
		return s
	}
	cut := 80
	for i := 79; i >= 60; i-- {
		if r[i] == ' ' {
			cut = i
			break
		}
	}
	return strings.TrimSpace(string(r[:cut]))
}
