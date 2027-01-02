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
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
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
	var out *mcp.CallToolResult
	var err error
	if res.StructuredContent != nil {
		out, err = m.truncateStructuredResult(ctx, res, maxBytes)
	} else if isTextOnly(res.Content) {
		out, err = m.truncateTextResult(ctx, res, maxBytes)
	} else {
		out, err = m.truncateRawResult(ctx, res, maxBytes)
	}
	if err != nil {
		var spill spillError
		if errors.As(err, &spill) {
			// The upstream call already ran. Losing the dump must not turn its
			// result into a protocol/call error or advise repeating a side effect.
			return spillFailedPreview(res, maxBytes), nil
		}
		return nil, err
	}
	return out, nil
}

// spillFailureNotice is the explicit, self-contained note when a dump could not
// be written after a completed upstream call. It never recommends a retry.
const spillFailureNotice = "\n[обрезано: полный ответ не сохранён — ошибка выгрузки; вызов выполнен, не повторяйте]"

// spillFailedPreview keeps the upstream outcome (IsError included), returns a
// bounded text preview with the spill-failure marker, keeps non-text blocks
// that still fit, and never carries a tool-out pointer because no dump exists.
func spillFailedPreview(res *mcp.CallToolResult, maxBytes int) *mcp.CallToolResult {
	full := joinText(res.Content)
	if res.StructuredContent != nil {
		if compact, err := json.Marshal(res.StructuredContent); err == nil {
			full = string(compact)
		}
	}
	marker := func(int) string { return spillFailureNotice }
	text, _ := fitCut(full, maxBytes, marker, true)
	out := cutResult(res, text, nil)
	if blocks := nonTextContent(res.Content); len(blocks) > 0 {
		if kept, _ := fitNonTextBlocks(blocks, maxBytes-len(text)); len(kept) > 0 {
			out.Content = append(out.Content, kept...)
		}
	}
	return out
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

// toolOutAuthMarker says in the text marker what a /tool-out URL needs: the
// set key as a Bearer header and the per-dump ?t= token that is already part
// of the URL. The actual key is never embedded.
const toolOutAuthMarker = "URL: Authorization: Bearer <ключ набора> + ?t=<токен t>"

// toolOutAuthHint is the machine-readable auth hint in the spill pointer.
const toolOutAuthHint = "Authorization: Bearer <ключ набора> + ?t=<токен выгрузки>"

// toolOutPointer builds the one machine-readable spill pointer shared by
// _meta and the Code Mode envelope. url and auth exist only for an HTTP URL;
// local_path exists only for local clients.
func toolOutPointer(target toolOutTarget, originalBytes, keptBytes int64) map[string]any {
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
	if target.httpURL && target.ref != "" {
		info["url"] = target.ref
		info["auth"] = toolOutAuthHint
	}
	return info
}

// addToolOutMeta attaches the dump pointer to the freshly built cut result
// without touching the original result's _meta.
func addToolOutMeta(res *mcp.CallToolResult, target toolOutTarget, originalBytes, keptBytes int64) {
	info := toolOutPointer(target, originalBytes, keptBytes)
	if res.Meta == nil {
		res.Meta = mcp.Meta{}
	}
	res.Meta[toolOutMetaKey] = info
}

// removeToolOutDump deletes a dump created for a cut that failed before a
// usable result (or pointer) could be returned.
func removeToolOutDump(path string) {
	if path == "" {
		return
	}
	_ = os.Remove(path)
	_ = os.Remove(toolout.OwnerPath(path))
	_ = os.Remove(toolout.RawPath(path))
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
	var nonTextSizes []int
	if mixed {
		nonTextSizes = nonTextBlockSizes(nonText)
	}
	var path, token string
	var total int64
	if mixed {
		path, token, _, total, err = spillFullResult(ctx, res, maxBytes)
	} else {
		path, token, err = spillOverLimit(ctx, compact, maxBytes)
	}
	if err != nil {
		return nil, err
	}
	target := m.locateToolOut(ctx, path, token)
	cleanup := func() { removeToolOutDump(path) }
	marker := target.markerFor(maxBytes, path, total)
	textBudget := maxBytes
	reserveBlocks := false
	if mixed {
		// Reserve the mandatory floor FIRST: the text marker and, when the
		// payload supports a structural cut, the minimum structural skeleton.
		// Only bytes above that floor go to attachments, so one block nearly
		// filling maxBytes cannot evict smaller blocks or make the cut fail.
		floor := len(marker(0))
		if total > 0 && int64(int(total)) == total {
			if l := len(marker(int(total))); l > floor {
				floor = l
			}
		}
		if skeleton, ok := structuredSkeletonSize(compact, target.ref, target.localPath); ok && skeleton <= maxBytes && skeleton > floor {
			floor = skeleton
		}
		_, reservedBytes := fitNonTextBlocksSized(nonText, nonTextSizes, maxBytes-floor)
		reserveBlocks = reservedBytes > 0 && maxBytes-reservedBytes >= floor
		if reserveBlocks {
			textBudget = maxBytes - reservedBytes
		}
	}
	// cutStructural cuts the compact payload preserving its structured shape
	// within budget; ok=false means the structural skeleton does not fit this
	// budget or the root does not support a structural cut. Blocks append only
	// when content[0] + blocks fit maxBytes.
	withBlocks := func(cut *mcp.CallToolResult, textLen int, keep bool) *mcp.CallToolResult {
		if !keep {
			return cut
		}
		kept, _ := fitNonTextBlocksSized(nonText, nonTextSizes, maxBytes-textLen)
		cut.Content = append(cut.Content, kept...)
		return cut
	}
	cutStructural := func(budget int, keepBlocks bool) (out *mcp.CallToolResult, ok bool, err error) {
		if tree, raw, ok, err := truncateFastMCPTree(ctx, compact, budget, target.ref, target.localPath); err != nil {
			return nil, false, err
		} else if ok {
			cut := withBlocks(cutResult(res, string(raw), tree), len(raw), keepBlocks)
			return cut, len(raw) <= budget, nil
		}
		tree, raw, ok, err := truncateStructuredTree(compact, budget, target.ref, target.localPath)
		if err != nil {
			return nil, false, err
		}
		if !ok {
			return nil, false, nil
		}
		cut := withBlocks(cutResult(res, string(raw), tree), len(raw), keepBlocks)
		return cut, len(raw) <= budget, nil
	}
	textFallbackCut := func(budget int, keepBlocks bool) (out *mcp.CallToolResult, fits bool) {
		text, textKept := fitCut(joinText(res.Content), budget, marker, false)
		cut := cutResult(res, text, nil)
		keptBytes := 0
		if keepBlocks {
			var kept []mcp.Content
			kept, keptBytes = fitNonTextBlocksSized(nonText, nonTextSizes, maxBytes-len(text))
			cut.Content = append(cut.Content, kept...)
		}
		// A mixed fallback ends as a text cut of a full raw dump: expose the
		// same spill pointer as the raw/plain-text paths.
		addToolOutMeta(cut, target, total, int64(textKept+keptBytes))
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
			// reserved attachment budget was too small. Retry structurally and
			// keep any attachment that still fits the remaining cap; oversized
			// blocks stay in the dump.
			scut, sok, err := cutStructural(maxBytes, true)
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
		if cut, ok, err := cutStructural(maxBytes, mixed); err != nil {
			return nil, false, err
		} else if ok {
			return cut, true, nil
		}
		if mixed {
			cut, _ := textFallbackCut(maxBytes, true)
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

// nonTextBlockSizes marshals each block once and keeps only its JSON size;
// -1 marks a block that cannot be serialized. Callers reuse the slice across
// budget retries instead of holding full serialized copies of every block.
func nonTextBlockSizes(items []mcp.Content) []int {
	sizes := make([]int, len(items))
	for i, item := range items {
		raw, err := json.Marshal(item)
		if err != nil {
			sizes[i] = -1
			continue
		}
		sizes[i] = len(raw)
	}
	return sizes
}

// fitNonTextBlocksSized keeps non-text blocks whose precomputed JSON sizes fit
// budget, preserving their original order in the result. Selection prefers
// smaller blocks first so a large block that nearly fills the budget is
// spilled instead of evicting a small attachment; a block that does not fit
// is skipped without dropping the others.
func fitNonTextBlocksSized(items []mcp.Content, sizes []int, budget int) ([]mcp.Content, int) {
	if budget <= 0 || len(items) == 0 {
		return nil, 0
	}
	type candidate struct {
		idx  int
		size int
	}
	cands := make([]candidate, 0, len(items))
	for i := range items {
		if i >= len(sizes) || sizes[i] < 0 || sizes[i] > budget {
			continue
		}
		cands = append(cands, candidate{idx: i, size: sizes[i]})
	}
	sort.SliceStable(cands, func(a, b int) bool {
		return cands[a].size < cands[b].size
	})
	selected := make([]bool, len(items))
	used := 0
	for _, c := range cands {
		if c.size > budget-used {
			continue
		}
		selected[c.idx] = true
		used += c.size
	}
	kept := make([]mcp.Content, 0, len(items))
	for i, item := range items {
		if selected[i] {
			kept = append(kept, item)
		}
	}
	return kept, used
}

func fitNonTextBlocks(items []mcp.Content, budget int) ([]mcp.Content, int) {
	if budget <= 0 || len(items) == 0 {
		return nil, 0
	}
	return fitNonTextBlocksSized(items, nonTextBlockSizes(items), budget)
}

// structuredSkeletonSize is the smallest payload a structural cut can produce
// for compact, metadata included; ok=false means the payload has no structural
// cut (not a JSON object and not a FastMCP wrapper). It lets the mixed cut
// reserve the mandatory structural minimum before choosing attachments.
func structuredSkeletonSize(compact []byte, ref, localPath string) (int, bool) {
	if structuredTooDeep(compact) {
		return 0, false
	}
	if inner, ok := parseFastMCPWrap(compact); ok {
		if structuredPathBudgetExceeded(inner) {
			return 0, false
		}
		// Same order as fitFastMCPWrap: total_items comes from the original
		// tree, before clearArrays empties the arrays for the skeleton.
		totalItems := countItems(inner)
		rawInner := []byte("[]")
		if m, ok := inner.(map[string]any); ok {
			clearArrays(m)
			var err error
			rawInner, err = json.Marshal(m)
			if err != nil {
				return 0, false
			}
		}
		meta := map[string]any{
			"original_bytes": len(compact),
			"returned_items": 0,
			"total_items":    totalItems,
			"ref":            ref,
		}
		if localPath != "" {
			meta["local_path"] = localPath
		}
		root := map[string]any{"result": string(rawInner), "_mcprig_truncated": meta}
		out, err := json.Marshal(root)
		if err != nil {
			return 0, false
		}
		return len(out), true
	}
	sc, isMap, err := newStructuredCut(compact, ref, localPath)
	if err != nil || !isMap {
		return 0, false
	}
	out, err := json.Marshal(sc.root)
	if err != nil {
		return 0, false
	}
	return len(out), true
}

// spillFullResult streams the full raw response (content and structuredContent)
// into a dump, returning the head kept for a text cut when structural cutting
// cannot proceed. Used for mixed results so the attachment is not lost.
func spillFullResult(ctx context.Context, res *mcp.CallToolResult, maxBytes int) (path, token string, head []byte, total int64, err error) {
	w := &spillWriter{headLimit: maxBytes + utf8.UTFMax, owner: dumpOwner(ctx), kind: toolout.RawDumpKind}
	if err := writePayload(w, res); err != nil {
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
	marker := target.markerFor(maxBytes, path, int64(len(full)))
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

// truncateRawResult cuts a result that carries non-text blocks (images,
// resources, blobs) or an unmarshallable structuredContent. The full raw
// envelope still streams to a dump, but the cut result is not a serialized
// JSON prefix: the text preview comes from the original text content, and
// non-text blocks that fit the byte budget are kept beside it. Blocks that do
// not fit stay in the dump covered by the marker.
func (m *Manager) truncateRawResult(ctx context.Context, res *mcp.CallToolResult, maxBytes int) (*mcp.CallToolResult, error) {
	w := &spillWriter{headLimit: maxBytes + utf8.UTFMax, owner: dumpOwner(ctx), kind: toolout.RawDumpKind}
	// Тип raw-дампа живёт в sidecar .raw рядом с файлом, а не в теле JSON:
	// внешний набор читает его отдельно и не доверяет пользовательскому JSON.
	if err := writePayload(w, res); err != nil {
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
	marker := target.markerFor(maxBytes, path, w.total)
	// Reserve the marker bytes FIRST (its longest cut form), then fit blocks
	// into the rest and give the text preview the remaining share.
	markerLen := len(marker(0))
	if w.total > 0 && int64(int(w.total)) == w.total {
		if l := len(marker(int(w.total))); l > markerLen {
			markerLen = l
		}
	}
	kept, keptBytes := fitNonTextBlocks(nonTextContent(res.Content), maxBytes-markerLen)
	text, textKept := fitCut(joinText(res.Content), maxBytes-keptBytes, marker, false)
	out := cutResult(res, text, nil)
	out.Content = append(out.Content, kept...)
	addToolOutMeta(out, target, w.total, int64(textKept+keptBytes))
	return out, nil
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
			return prefix(cut) + toolOutAuthMarker + ", локальный файл — " + path + ", полный ответ — " + t.ref + "]"
		}
	case t.httpURL && t.ref != "":
		return func(cut int) string {
			return prefix(cut) + toolOutAuthMarker + ", полный ответ — " + t.ref + "]"
		}
	case t.local:
		return func(cut int) string { return prefix(cut) + "полный ответ — " + t.ref + "]" }
	default:
		return func(cut int) string {
			return prefix(cut) + "полный ответ недоступен удалённому клиенту]"
		}
	}
}

// markerFor picks the longest marker form that leaves a positive head within
// maxBytes. HTTP markers first drop the local path (it stays in _meta), then
// keep the URL with a compact marker. A URL/path that still does not fit keeps
// the already-written dump and degrades to an honest self-contained notice:
// after an upstream call the answer must never turn into a retry-looking error
// or point to _meta that invoke_many/Code Mode drop.
func (t toolOutTarget) markerFor(maxBytes int, path string, total int64) func(int) string {
	full := t.marker(path, total)
	if maxBytes < minMaxBytes || markerFits(full, maxBytes) {
		return full
	}
	if t.httpURL && t.ref != "" {
		compact := func(cut int) string {
			prefix := fmt.Sprintf("\n[обрезано: %d из %d байт, ", cut, total)
			return prefix + toolOutAuthMarker + ", полный ответ — " + t.ref + "]"
		}
		if markerFits(compact, maxBytes) {
			return compact
		}
	}
	return func(cut int) string {
		prefix := fmt.Sprintf("\n[обрезано: %d из %d байт, ", cut, total)
		return fmt.Sprintf("%sполный ответ выгружен; указатель не помещается в лимит %d — увеличьте maxBytes в следующем вызове; вызов выполнен]", prefix, maxBytes)
	}
}

// markerFits reports whether the marker leaves at least one byte of head for
// any cut value, including the largest value a bounded maxBytes can produce.
func markerFits(marker func(int) string, maxBytes int) bool {
	return len(marker(0)) < maxBytes && len(marker(9999999)) < maxBytes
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

// canonicalToolOutPath builds the /tool-out path from the set id, dump name and
// token; toolOutURL and bounded short pointers share it instead of guessing
// from URL substrings (a set id may itself be "tool-out").
func canonicalToolOutPath(setID, path, token string) string {
	name := strings.TrimSuffix(filepath.Base(path), ".txt")
	// Панель кладёт id набора в каждую выгрузку: прокси на общем origin
	// (MCPRIG_PUBLIC_URL без порта) различает наборы по пути. Ручной serve
	// без набора id не имеет — путь остаётся прежним.
	ref := "/tool-out/" + name + "?t=" + token
	if toolout.ValidSetID(setID) {
		ref = "/tool-out/" + setID + "/" + name + "?t=" + token
	}
	return ref
}

// validToolOutBase accepts only a base marker URL: http/https with a host and
// no userinfo, query or fragment. Invalid config is rejected at load; this is
// the last line so a hand-built Manager cannot leak credentials into a marker.
func validToolOutBase(raw string) bool {
	if raw == "" || strings.ContainsAny(raw, "?#") {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil ||
		u.RawQuery != "" || u.Fragment != "" || u.ForceQuery {
		return false
	}
	return true
}

func (m *Manager) toolOutBase(ctx context.Context) string {
	base := strings.TrimRight(m.ToolOutBase, "/")
	// An explicit non-URL base (for example a Windows path in tests or a
	// local spill prefix) is a path prefix, not an HTTP marker URL: keep it
	// verbatim. Only values that look like URLs must pass the strict HTTP
	// validation, so a hand-built Manager cannot leak userinfo/query/fragment.
	if base != "" && strings.Contains(base, "://") && !validToolOutBase(base) {
		base = ""
	}
	if base == "" {
		if host := stats.RequestHost(ctx); host != "" {
			base = "http://" + host
		}
	}
	return base
}

func (m *Manager) toolOutURL(ctx context.Context, path, token string) string {
	ref := canonicalToolOutPath(m.SetID, path, token)
	if base := m.toolOutBase(ctx); base != "" {
		return base + ref
	}
	return ref
}

// toolOutMarkerNeed is the smallest maxBytes that leaves one byte of head
// beside the worst-case marker for this transport: HTTP carries a compact
// marker with seven-digit kept size (maxBytes capped at 1048576), a ten-digit
// original size, the Bearer hint and URL (16-hex dump name, 32-hex token, set
// id); stdio/local carries its absolute deterministic path + ?t=<token>.
// Remote non-HTTP clients get only the short unavailable notice.
func (m *Manager) toolOutMarkerNeed(ctx context.Context) int {
	path := strings.Repeat("0", 16) + ".txt"
	token := strings.Repeat("0", 32)
	prefix := fmt.Sprintf("\n[обрезано: %d из %d байт, ", 9999999, 9999999999)
	if m.ToolOutURL.Load() {
		ref := m.toolOutURL(ctx, path, token)
		worst := prefix + toolOutAuthMarker + ", полный ответ — " + ref + "]"
		return len(worst) + 1
	}
	if !isLocalClient(ctx) {
		return minMaxBytes
	}
	dir := toolOutDir()
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	ref := filepath.Join(dir, path) + "?t=" + token
	worst := prefix + "полный ответ — " + ref + "]"
	return len(worst) + 1
}

// checkToolOutMarkerBudget refuses a call locally when maxBytes cannot carry
// even the worst-case marker of its transport (HTTP URL or local stdio path).
// The limit is known before the upstream runs, so a side effect is never
// executed only to lose its answer.
func (m *Manager) checkToolOutMarkerBudget(ctx context.Context, maxBytes int) error {
	if maxBytes <= 0 {
		return nil
	}
	if !m.ToolOutURL.Load() && !isLocalClient(ctx) {
		return nil
	}
	need := m.toolOutMarkerNeed(ctx)
	if maxBytes >= need {
		return nil
	}
	kind := "путь"
	if m.ToolOutURL.Load() {
		kind = "URL"
	}
	return fmt.Errorf("maxBytes: %s выгрузки не помещается в лимит %d байт (нужно минимум %d); увеличьте maxBytes; вызов не отправлен", kind, maxBytes, need)
}

// truncatedValue unpacks a capped result for invoke_many (candidate for a
// shared F4 unpack): a surviving structured object is the value itself, a
// single text item is its string, anything else is the CallToolResult, which
// serializes as a JSON object with content/meta/isError on the wire.
func truncatedValue(cut *mcp.CallToolResult) any {
	if cut.StructuredContent != nil {
		// structuredContent и вложение живут в одном ответе: отдать голый
		// structuredContent значит молча потерять не-текстовый блок.
		if len(nonTextContent(cut.Content)) > 0 {
			return cut
		}
		return cut.StructuredContent
	}
	if len(cut.Content) == 1 {
		if t, ok := cut.Content[0].(*mcp.TextContent); ok {
			return embeddedToolOutPointer(cut, t.Text)
		}
	}
	return cut
}

// embeddedToolOutPointer makes an invoke_many element self-contained when the
// defensive marker had to drop the pointer: _meta is lost in a batch, so the
// real pointer from cut.Meta is written into the string element instead.
func embeddedToolOutPointer(cut *mcp.CallToolResult, text string) string {
	const fallback = "полный ответ выгружен; указатель не помещается"
	i := strings.Index(text, fallback)
	if i < 0 || cut.Meta == nil {
		return text
	}
	ptr, ok := cut.Meta[toolOutMetaKey].(map[string]any)
	if !ok {
		return text
	}
	var clause string
	if u, _ := ptr["url"].(string); u != "" {
		clause = toolOutAuthMarker + ", полный ответ — " + u
	} else if ref, _ := ptr["ref"].(string); ref != "" {
		clause = "полный ответ — " + ref
	} else if local, _ := ptr["local_path"].(string); local != "" {
		clause = "полный ответ — " + local
	} else {
		return text
	}
	return text[:i] + clause + "]"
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

// spillWriter keeps the first headLimit bytes in memory and streams the rest to
// a file created on first overflow, so an answer under the cap never touches
// the disk. The file keeps the whole answer: it streams, so its size costs no
// memory.
type spillWriter struct {
	head      []byte
	headLimit int
	owner     string // fingerprint of the calling key, written beside the dump
	kind      string // raw dump kind sidecar; empty for text dumps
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

// spillError keeps filesystem causes (which carry absolute paths) out of the
// client text: every dump failure reads as one neutral message, while errors.Is
// and errors.As still see the wrapped cause for logs.
type spillError struct{ cause error }

func (e spillError) Error() string {
	return "усечение: не удалось сохранить полный ответ"
}
func (e spillError) Unwrap() error { return e.cause }

func neutralSpillError(err error) error { return spillError{cause: err} }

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
		return 0, neutralSpillError(err)
	}
	return n, nil
}

// ensureFile creates the dump file on first overflow and writes the head into
// it, so the file starts with the same bytes the caller keeps.
func (w *spillWriter) ensureFile() error {
	if w.file != nil {
		return nil
	}
	f, token, err := createToolOut(w.owner, w.kind)
	if err != nil {
		return err
	}
	w.file = f
	w.token = token
	if _, err := spillWrite(f, w.head); err != nil {
		return neutralSpillError(err)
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
		return neutralSpillError(err)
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
		_ = os.Remove(toolout.RawPath(w.file.Name()))
	}
}

func createToolOut(owner, kind string) (*os.File, string, error) {
	// Токен свой у каждой выгрузки: знание имени не даёт доступа даже тому,
	// кто держит тот же ключ, что и создатель.
	token, err := newDumpToken()
	if err != nil {
		return nil, "", neutralSpillError(err)
	}
	dir := toolOutDir()
	// local_path и маркер всегда несут абсолютный путь, даже если
	// MCPRIG_DATA_DIR задан относительным.
	absDir, err := filepath.Abs(dir)
	if err != nil {
		return nil, "", neutralSpillError(err)
	}
	dir = absDir
	// EnsureDir не следует симлинку и чинит права только у своего каталога.
	if err := toolout.EnsureDir(dir); err != nil {
		return nil, "", neutralSpillError(err)
	}
	var name [8]byte
	if _, err := rand.Read(name[:]); err != nil {
		return nil, "", neutralSpillError(err)
	}
	path := filepath.Join(dir, hex.EncodeToString(name[:])+".txt")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, "", neutralSpillError(err)
	}
	if kind != "" {
		// O_EXCL и до .owner: тип дампа не должен пережить недописанную пару,
		// а .owner — точка публикации, поэтому пишется последним.
		kf, err := os.OpenFile(toolout.RawPath(path), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if err != nil {
			_ = f.Close()
			_ = os.Remove(path)
			return nil, "", neutralSpillError(err)
		}
		_, kerr := kf.WriteString(kind + "\n")
		if cerr := kf.Close(); kerr == nil {
			kerr = cerr
		}
		if kerr != nil {
			_ = f.Close()
			_ = os.Remove(path)
			_ = os.Remove(toolout.RawPath(path))
			return nil, "", neutralSpillError(kerr)
		}
	}
	// Владелец пишется до тела и последним из sidecar'ов: без него выгрузка не
	// отдаётся никому, и недописанная пара не должна остаться на диске.
	// O_EXCL: os.WriteFile пошёл бы по символической ссылке, подложенной в
	// каталог выгрузок, и обнулил бы чужой файл.
	of, err := os.OpenFile(toolout.OwnerPath(path), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		_ = f.Close()
		_ = os.Remove(path)
		_ = os.Remove(toolout.RawPath(path))
		return nil, "", neutralSpillError(err)
	}
	_, werr := of.WriteString(owner + " " + token + "\n")
	if cerr := of.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		_ = f.Close()
		_ = os.Remove(path)
		_ = os.Remove(toolout.OwnerPath(path))
		_ = os.Remove(toolout.RawPath(path))
		return nil, "", neutralSpillError(werr)
	}
	return f, token, nil
}

// newDumpToken is the secret a reader of one dump must present besides being
// the key that wrote it. 16 random bytes, hex — not derived from the key, so
// two dumps of one caller never share it.
func newDumpToken() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", neutralSpillError(err)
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
