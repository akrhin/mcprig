// Package redact masks upstream secrets in MCP content and metadata. One
// implementation serves both the proxy and the panel: two divergent copies let
// a secret through the weaker path.
package redact

import (
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

// String replaces secrets in a free text; changed reports whether it changed.
func String(s string, secrets []string) (string, bool) {
	masked := config.ScrubSecrets(s, secrets)
	return masked, masked != s
}

// Meta masks string values of a metadata map recursively by inventory and by
// secret key name; non-string types stay unchanged unless a numeric literal
// matches a secret (then it becomes the string "***").
func Meta(meta mcp.Meta, secrets []string) (mcp.Meta, bool) {
	if len(meta) == 0 {
		return meta, false
	}
	masked, changed := Structured(map[string]any(meta), secrets)
	if !changed {
		return meta, false
	}
	m, ok := masked.(map[string]any)
	if !ok {
		return meta, false
	}
	return mcp.Meta(m), true
}

// ContentList masks every MCP Content item at any depth.
func ContentList(list []mcp.Content, secrets []string) ([]mcp.Content, bool) {
	if len(list) == 0 {
		return list, false
	}
	var out []mcp.Content
	for i, item := range list {
		masked, changed := Content(item, secrets)
		if !changed {
			continue
		}
		if out == nil {
			out = append([]mcp.Content(nil), list...)
		}
		out[i] = masked
	}
	if out == nil {
		return list, false
	}
	return out, true
}

// Content masks one MCP Content item. Binary data (Image/Audio/EmbeddedResource
// Blob) is left untouched: a secret is text.
func Content(item mcp.Content, secrets []string) (mcp.Content, bool) {
	switch c := item.(type) {
	case *mcp.TextContent:
		text, textChanged := maskText(c.Text, secrets)
		meta, metaChanged := Meta(c.Meta, secrets)
		if !textChanged && !metaChanged {
			return item, false
		}
		clone := *c
		if textChanged {
			clone.Text = text
		}
		if metaChanged {
			clone.Meta = meta
		}
		return &clone, true
	case *mcp.EmbeddedResource:
		outerMeta, outerMetaChanged := Meta(c.Meta, secrets)
		if c.Resource == nil {
			if !outerMetaChanged {
				return item, false
			}
			clone := *c
			clone.Meta = outerMeta
			return &clone, true
		}
		rc, rcChanged := ResourceContents(c.Resource, secrets)
		if !rcChanged && !outerMetaChanged {
			return item, false
		}
		clone := *c
		if rcChanged {
			clone.Resource = rc
		}
		if outerMetaChanged {
			clone.Meta = outerMeta
		}
		return &clone, true
	case *mcp.ResourceLink:
		clone := *c
		changed := false
		if v, ok := maskURI(clone.URI, secrets); ok {
			clone.URI, changed = v, true
		}
		for _, field := range []*string{&clone.Name, &clone.Title, &clone.Description, &clone.MIMEType} {
			if v, ok := maskText(*field, secrets); ok {
				*field, changed = v, true
			}
		}
		if meta, ok := Meta(clone.Meta, secrets); ok {
			clone.Meta, changed = meta, true
		}
		if !changed {
			return item, false
		}
		return &clone, true
	case *mcp.AudioContent:
		masked, changed := String(c.MIMEType, secrets)
		meta, metaChanged := Meta(c.Meta, secrets)
		if !changed && !metaChanged {
			return item, false
		}
		clone := *c
		if changed {
			clone.MIMEType = masked
		}
		if metaChanged {
			clone.Meta = meta
		}
		return &clone, true
	case *mcp.ImageContent:
		masked, changed := String(c.MIMEType, secrets)
		meta, metaChanged := Meta(c.Meta, secrets)
		if !changed && !metaChanged {
			return item, false
		}
		clone := *c
		if changed {
			clone.MIMEType = masked
		}
		if metaChanged {
			clone.Meta = meta
		}
		return &clone, true
	//lint:ignore SA1019 deprecated sampling content is still emitted and must be masked until removed
	case *mcp.ToolUseContent: //nolint:staticcheck // SA1019: deprecated sampling content is still emitted and must be masked until removed
		id, idChanged := String(c.ID, secrets)
		name, nameChanged := String(c.Name, secrets)
		input, inputChanged := Structured(c.Input, secrets)
		meta, metaChanged := Meta(c.Meta, secrets)
		if !idChanged && !nameChanged && !inputChanged && !metaChanged {
			return item, false
		}
		clone := *c
		if idChanged {
			clone.ID = id
		}
		if nameChanged {
			clone.Name = name
		}
		if inputChanged {
			if m, ok := input.(map[string]any); ok {
				clone.Input = m
			}
		}
		if metaChanged {
			clone.Meta = meta
		}
		return &clone, true
	//lint:ignore SA1019 deprecated sampling content is still emitted and must be masked until removed
	case *mcp.ToolResultContent: //nolint:staticcheck // SA1019: deprecated sampling content is still emitted and must be masked until removed
		id, idChanged := String(c.ToolUseID, secrets)
		content, contentChanged := ContentList(c.Content, secrets)
		structured, structChanged := Structured(c.StructuredContent, secrets)
		meta, metaChanged := Meta(c.Meta, secrets)
		if !idChanged && !contentChanged && !structChanged && !metaChanged {
			return item, false
		}
		clone := *c
		if idChanged {
			clone.ToolUseID = id
		}
		if contentChanged {
			clone.Content = content
		}
		if structChanged {
			clone.StructuredContent = structured
		}
		if metaChanged {
			clone.Meta = meta
		}
		return &clone, true
	}
	return item, false
}

// ResourceContents masks URI, MIME type, text and Meta of one resource; Blob
// stays bytes, a substitution would break the MIME contract.
func ResourceContents(rc *mcp.ResourceContents, secrets []string) (*mcp.ResourceContents, bool) {
	if rc == nil {
		return nil, false
	}
	cp := *rc
	changed := false
	if v, ok := maskText(cp.Text, secrets); ok {
		cp.Text, changed = v, true
	}
	if v, ok := maskURI(cp.URI, secrets); ok {
		cp.URI, changed = v, true
	}
	if v, ok := maskText(cp.MIMEType, secrets); ok {
		cp.MIMEType, changed = v, true
	}
	if meta, ok := Meta(cp.Meta, secrets); ok {
		cp.Meta, changed = meta, true
	}
	if !changed {
		return rc, false
	}
	return &cp, true
}

// CallToolResult applies the same mask to every content item, the structured
// content and the top-level metadata; the original result is untouched unless
// something changed.
func CallToolResult(res *mcp.CallToolResult, secrets []string) *mcp.CallToolResult {
	if res == nil {
		return res
	}
	content, changed := ContentList(res.Content, secrets)
	structured, structuredChanged := Structured(res.StructuredContent, secrets)
	meta, metaChanged := Meta(res.Meta, secrets)
	if !changed && !structuredChanged && !metaChanged {
		return res
	}
	out := *res
	if changed {
		out.Content = content
	}
	if structuredChanged {
		out.StructuredContent = structured
	}
	if metaChanged {
		out.Meta = meta
	}
	return &out
}

// maxNumericLiteralLen and maxNumericExponent bound numeric matching: a
// secret and a response literal are normalized by their decimal digits and an
// exponent, never expanded into big powers, so absurd literals fail fast.
const (
	maxNumericLiteralLen = 1024
	maxNumericExponent   = 1_000_000
)

// numCanon is a decimal number normalized without expanding powers:
// sign, significant digits without leading/trailing zeros, decimal exponent.
type numCanon struct {
	neg    bool
	digits string
	exp    int64
}

// numInventory is a prepared numeric secret inventory, reused across every
// number of one scrub call.
type numInventory struct {
	canon []numCanon
}

func prepareNumbers(secrets []string) numInventory {
	var inv numInventory
	for _, s := range secrets {
		if c, ok := parseNumberLiteral(s); ok {
			inv.canon = append(inv.canon, c)
		}
	}
	return inv
}

func (inv numInventory) matches(text string) bool {
	if len(inv.canon) == 0 {
		return false
	}
	c, ok := parseNumberLiteral(text)
	if !ok {
		return false
	}
	for _, want := range inv.canon {
		if c == want {
			return true
		}
	}
	return false
}

// parseNumberLiteral normalizes a decimal literal (no hex/NaN/Inf) to sign,
// significant digits and decimal exponent. Absurd lengths or exponents are
// refused instead of expanded; 1e21 and 1e+21 normalize identically.
func parseNumberLiteral(s string) (numCanon, bool) {
	if s == "" || len(s) > maxNumericLiteralLen {
		return numCanon{}, false
	}
	i := 0
	neg := false
	if s[i] == '+' || s[i] == '-' {
		neg = s[i] == '-'
		i++
	}
	intStart := i
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	intPart := s[intStart:i]
	fracPart := ""
	if i < len(s) && s[i] == '.' {
		i++
		fracStart := i
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		fracPart = s[fracStart:i]
		if fracPart == "" && intPart == "" {
			return numCanon{}, false
		}
	} else if intPart == "" {
		return numCanon{}, false
	}
	var exp int64
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		i++
		expStart := i
		if i < len(s) && (s[i] == '+' || s[i] == '-') {
			i++
		}
		digitsStart := i
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		if i == digitsStart || i-expStart > 10 {
			return numCanon{}, false
		}
		v, err := strconv.ParseInt(s[expStart:i], 10, 64)
		if err != nil || v > maxNumericExponent || v < -maxNumericExponent {
			return numCanon{}, false
		}
		exp = v
	}
	if i != len(s) {
		return numCanon{}, false
	}
	digits := intPart + fracPart
	exp -= int64(len(fracPart))
	start := 0
	for start < len(digits) && digits[start] == '0' {
		start++
	}
	digits = digits[start:]
	if digits == "" {
		return numCanon{digits: "0"}, true
	}
	end := len(digits)
	for end > 0 && digits[end-1] == '0' {
		end--
	}
	exp += int64(len(digits) - end)
	digits = digits[:end]
	if exp > maxNumericExponent || exp < -maxNumericExponent {
		return numCanon{}, false
	}
	return numCanon{neg: neg, digits: digits, exp: exp}, true
}

// masker carries one secret inventory and its prepared numeric forms through a
// whole scrub call.
type masker struct {
	secrets []string
	nums    numInventory
}

func newMasker(secrets []string) masker {
	return masker{secrets: secrets, nums: prepareNumbers(secrets)}
}

// Structured masks a structured value at any depth: strings by secret inventory
// and by secret key name, numeric literals (json.Number, ints, uints and
// floats) matching a secret become the string "***" so every JSON branch stays
// valid; ordinary numbers stay byte-for-byte exact and are never rounded.
func Structured(v any, secrets []string) (any, bool) {
	return newMasker(secrets).structured(v)
}

func (k masker) structured(v any) (any, bool) {
	switch value := v.(type) {
	case map[string]any:
		var out map[string]any
		for key, item := range value {
			masked, changed := k.structured(item)
			// Имя ключа — самостоятельный признак: значение под ним уходит в
			// маску, даже когда в инвентаре его нет. Пустую строку не трогаем.
			if text, ok := masked.(string); ok && text != "" && config.IsSecretName(key) {
				masked, changed = "***", true
			}
			if !changed {
				continue
			}
			if out == nil {
				out = make(map[string]any, len(value))
				for k0, orig := range value {
					out[k0] = orig
				}
			}
			out[key] = masked
		}
		if out == nil {
			return v, false
		}
		return out, true
	case []any:
		var out []any
		for i, item := range value {
			masked, changed := k.structured(item)
			if !changed {
				continue
			}
			if out == nil {
				out = append([]any(nil), value...)
			}
			out[i] = masked
		}
		if out == nil {
			return v, false
		}
		return out, true
	case string:
		return k.stringValue(value)
	case json.Number, float64, float32, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return k.numeric(value)
	}
	return v, false
}

// Text masks one text value (content text, envelope text/error) with the same
// JSON-aware rules as structured strings: valid JSON documents are masked
// structurally, plain text gets literal and equivalent-numeric masking.
func Text(s string, secrets []string) (string, bool) {
	return newMasker(secrets).text(s)
}

// maskText masks a text block (or resource text): JSON text stays valid JSON
// with the numeric secret quoted as "***", ordinary text keeps the plain mask.
func maskText(s string, secrets []string) (string, bool) {
	return Text(s, secrets)
}

// maskURI masks a URI/link target by literal and numeric-token boundaries,
// including decoded path/query/fragment components (standard URL encoders turn
// a numeric secret's "+" into "%2B"). Only matched raw spans change; a
// non-secret URI stays byte-for-byte untouched.
func maskURI(s string, secrets []string) (string, bool) {
	k := newMasker(secrets)
	if _, err := url.Parse(s); err != nil {
		masked := k.scrubPlain(s)
		return masked, masked != s
	}
	out := maskURIComponents(s, k)
	out = k.scrubPlain(out)
	return out, out != s
}

func maskURIComponents(s string, k masker) string {
	beforeFrag, frag, hasFrag := s, "", false
	if i := strings.IndexByte(s, '#'); i >= 0 {
		beforeFrag, frag, hasFrag = s[:i], s[i+1:], true
	}
	base, query, hasQuery := beforeFrag, "", false
	if i := strings.IndexByte(beforeFrag, '?'); i >= 0 {
		base, query, hasQuery = beforeFrag[:i], beforeFrag[i+1:], true
	}
	baseOut := maskURIPath(base, k)
	queryOut := query
	if hasQuery {
		queryOut = maskURIQuery(query, k)
	}
	fragOut := frag
	if hasFrag {
		fragOut = maskDecodedURIComponent(frag, k, false)
	}
	if baseOut == base && queryOut == query && fragOut == frag {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	b.WriteString(baseOut)
	if hasQuery {
		b.WriteByte('?')
		b.WriteString(queryOut)
	}
	if hasFrag {
		b.WriteByte('#')
		b.WriteString(fragOut)
	}
	return b.String()
}

func maskURIPath(base string, k masker) string {
	start := 0
	if i := strings.Index(base, "://"); i >= 0 {
		rest := base[i+3:]
		j := strings.IndexByte(rest, '/')
		if j < 0 {
			return base
		}
		start = i + 3 + j
	}
	path := base[start:]
	masked := maskURIPathSegments(path, k)
	if masked == path {
		return base
	}
	return base[:start] + masked
}

func maskURIPathSegments(raw string, k masker) string {
	var b strings.Builder
	changed := false
	last, start := 0, 0
	for i := 0; i <= len(raw); i++ {
		if i < len(raw) && raw[i] != '/' {
			continue
		}
		if i > start {
			seg := raw[start:i]
			if repl := maskDecodedURIComponent(seg, k, false); repl != seg {
				if !changed {
					b.Grow(len(raw))
					changed = true
				}
				b.WriteString(raw[last:start])
				b.WriteString(repl)
				last = i
			}
		}
		start = i + 1
	}
	if !changed {
		return raw
	}
	b.WriteString(raw[last:])
	return b.String()
}

func maskURIQuery(raw string, k masker) string {
	if raw == "" {
		return raw
	}
	var b strings.Builder
	changed := false
	last, start := 0, 0
	for i := 0; i <= len(raw); i++ {
		if i < len(raw) && raw[i] != '&' {
			continue
		}
		pair := raw[start:i]
		if repl := maskURIQueryPair(pair, k); repl != pair {
			if !changed {
				b.Grow(len(raw))
				changed = true
			}
			b.WriteString(raw[last:start])
			b.WriteString(repl)
			last = i
		}
		start = i + 1
	}
	if !changed {
		return raw
	}
	b.WriteString(raw[last:])
	return b.String()
}

func maskURIQueryPair(pair string, k masker) string {
	eq := strings.IndexByte(pair, '=')
	if eq < 0 {
		return maskDecodedURIComponent(pair, k, true)
	}
	nameRaw, valueRaw := pair[:eq], pair[eq+1:]
	name := maskDecodedURIComponent(nameRaw, k, true)
	value := maskDecodedURIComponent(valueRaw, k, true)
	if name == nameRaw && value == valueRaw {
		return pair
	}
	return name + "=" + value
}

type decodedURIComponent struct {
	text     string
	rawStart []int
	rawEnd   []int
}

func maskDecodedURIComponent(raw string, k masker, queryPlus bool) string {
	comp, ok := decodeURIComponent(raw, queryPlus)
	if !ok {
		return raw
	}
	spans := append(literalMaskSpans(comp.text, k.secrets), numericMaskSpans(comp.text, k.nums)...)
	if len(spans) == 0 {
		return raw
	}
	slices.SortStableFunc(spans, func(a, b numericSpan) int {
		if a.start != b.start {
			return a.start - b.start
		}
		return b.end - a.end
	})
	merged := spans[:0]
	for _, sp := range spans {
		if len(merged) > 0 && sp.start < merged[len(merged)-1].end {
			if sp.end > merged[len(merged)-1].end {
				merged[len(merged)-1].end = sp.end
			}
			continue
		}
		merged = append(merged, sp)
	}
	spans = merged
	var b strings.Builder
	last := 0
	for _, sp := range spans {
		start, end := comp.rawStart[sp.start], comp.rawEnd[sp.end-1]
		if start < last {
			continue
		}
		if b.Len() == 0 {
			b.Grow(len(raw))
		}
		b.WriteString(raw[last:start])
		b.WriteString("***")
		last = end
	}
	if b.Len() == 0 {
		return raw
	}
	b.WriteString(raw[last:])
	return b.String()
}

func decodeURIComponent(raw string, queryPlus bool) (decodedURIComponent, bool) {
	var text strings.Builder
	text.Grow(len(raw))
	starts := make([]int, 0, len(raw))
	ends := make([]int, 0, len(raw))
	for i := 0; i < len(raw); {
		c := raw[i]
		if queryPlus && c == '+' {
			text.WriteByte(' ')
			starts = append(starts, i)
			ends = append(ends, i+1)
			i++
			continue
		}
		if c == '%' {
			if i+2 >= len(raw) {
				return decodedURIComponent{}, false
			}
			hi, okHi := unhexURI(raw[i+1])
			lo, okLo := unhexURI(raw[i+2])
			if !okHi || !okLo {
				return decodedURIComponent{}, false
			}
			text.WriteByte(hi<<4 | lo)
			starts = append(starts, i)
			ends = append(ends, i+3)
			i += 3
			continue
		}
		text.WriteByte(c)
		starts = append(starts, i)
		ends = append(ends, i+1)
		i++
	}
	return decodedURIComponent{text: text.String(), rawStart: starts, rawEnd: ends}, true
}

func unhexURI(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	}
	return 0, false
}

func (k masker) text(s string) (string, bool) {
	out, changed := k.stringValue(s)
	if !changed {
		return s, false
	}
	text, ok := out.(string)
	if !ok || text == "" {
		return k.scrubPlain(s), true
	}
	return text, true
}

// stringValue masks a string value; a JSON object/array document found here
// (FastMCP's {"result":"<json>"} wrapper, a text block carrying JSON, envelope
// text) is parsed with UseNumber and masked structurally BEFORE any no-change
// decision, so numeric notation 1e+21 still matches a secret 1e21 and ordinary
// numbers stay exact.
func (k masker) stringValue(s string) (any, bool) {
	trimmed := strings.TrimSpace(s)
	if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
		if parsed, err := decodeStrictJSON(trimmed); err == nil {
			if out, changed := k.structured(parsed); changed {
				if raw, err := json.Marshal(out); err == nil {
					return config.ScrubSecrets(string(raw), k.secrets), true
				}
			}
		}
	}
	masked := k.scrubPlain(s)
	if masked == s {
		return s, false
	}
	return masked, true
}

func (k masker) scrubPlain(s string) string {
	masked := config.ScrubSecrets(s, k.secrets)
	if len(k.nums.canon) > 0 {
		masked = maskNumericTextTokens(masked, k.nums)
	}
	return masked
}

type numericSpan struct{ start, end int }

// literalMaskSpans finds literal-secret occurrences in decoded URI text with
// the same rules as config.ScrubSecrets: longest first, and secrets shorter
// than 8 bytes only as whole tokens (neighbors outside ASCII alnum).
func literalMaskSpans(s string, secrets []string) []numericSpan {
	if len(secrets) == 0 || s == "" {
		return nil
	}
	ordered := append([]string(nil), secrets...)
	slices.SortStableFunc(ordered, func(a, b string) int { return len(b) - len(a) })
	var spans []numericSpan
	for _, secret := range ordered {
		if secret == "" {
			continue
		}
		for i := 0; i+len(secret) <= len(s); {
			j := strings.Index(s[i:], secret)
			if j < 0 {
				break
			}
			start := i + j
			end := start + len(secret)
			if spansOverlap(spans, start, end) {
				i = start + 1
				continue
			}
			if len(secret) < 8 && !literalTokenBoundary(s, start, len(secret), spans) {
				i = start + 1
				continue
			}
			spans = append(spans, numericSpan{start: start, end: end})
			i = end
		}
	}
	return spans
}

func literalTokenBoundary(s string, start, n int, spans []numericSpan) bool {
	if start > 0 && isASCIIAlphaNum(s[start-1]) && !spanEndsAt(spans, start) {
		return false
	}
	end := start + n
	return end >= len(s) || !isASCIIAlphaNum(s[end]) || spanStartsAt(spans, end)
}

func spanEndsAt(spans []numericSpan, pos int) bool {
	for _, sp := range spans {
		if sp.end == pos {
			return true
		}
	}
	return false
}

func spanStartsAt(spans []numericSpan, pos int) bool {
	for _, sp := range spans {
		if sp.start == pos {
			return true
		}
	}
	return false
}

func isASCIIAlphaNum(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z'
}

func spansOverlap(spans []numericSpan, start, end int) bool {
	for _, sp := range spans {
		if start < sp.end && sp.start < end {
			return true
		}
	}
	return false
}

func numericMaskSpans(s string, nums numInventory) []numericSpan {
	var spans []numericSpan
	for i := 0; i < len(s); {
		c := s[i]
		if c == '-' || (c >= '0' && c <= '9') {
			if i == 0 || !numericLeftConnector(s[i-1]) {
				if j := scanNumberToken(s, i); j > i {
					if nums.matches(s[i:j]) {
						spans = append(spans, numericSpan{start: i, end: j})
					}
					i = j
					continue
				}
			}
		}
		i++
	}
	return spans
}

// maskNumericTextTokens masks decimal tokens in free text whose normalized
// value matches a numeric secret (1e+21 beside secret 1e21).
func maskNumericTextTokens(s string, nums numInventory) string {
	spans := numericMaskSpans(s, nums)
	if len(spans) == 0 {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	last := 0
	for _, sp := range spans {
		b.WriteString(s[last:sp.start])
		b.WriteString("***")
		last = sp.end
	}
	b.WriteString(s[last:])
	return b.String()
}

func numericLeftConnector(c byte) bool {
	return c == '_' || c == '.' || (c >= '0' && c <= '9') || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}

func isDecimalDigit(c byte) bool { return c >= '0' && c <= '9' }

// scanNumberToken returns the end of a decimal literal starting at i, or i
// when no valid token starts there; trailing punctuation is left outside.
func scanNumberToken(s string, i int) int {
	start := i
	if i < len(s) && s[i] == '-' {
		i++
	}
	d := i
	for i < len(s) && isDecimalDigit(s[i]) {
		i++
	}
	if i == d {
		return start
	}
	if i < len(s) && s[i] == '.' {
		j := i + 1
		for j < len(s) && isDecimalDigit(s[j]) {
			j++
		}
		if j > i+1 {
			i = j
		}
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		j := i + 1
		if j < len(s) && (s[j] == '+' || s[j] == '-') {
			j++
		}
		k := j
		for k < len(s) && isDecimalDigit(s[k]) {
			k++
		}
		if k > j {
			i = k
		}
	}
	if i < len(s) {
		c := s[i]
		if c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') ||
			(c == '.' && i+1 < len(s) && isDecimalDigit(s[i+1])) {
			return start
		}
	}
	return i
}

func decodeStrictJSON(s string) (any, error) {
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	var out any
	if err := dec.Decode(&out); err != nil {
		return nil, err
	}
	var tail any
	if err := dec.Decode(&tail); err != io.EOF {
		if err == nil {
			return nil, fmt.Errorf("trailing JSON value")
		}
		return nil, err
	}
	return out, nil
}

// numeric masks numeric values matching a secret literal. The replacement is a
// JSON string "***" (valid at any position); non-matching numbers are
// untouched and never converted through float64.
func (k masker) numeric(v any) (any, bool) {
	if len(k.secrets) == 0 {
		return v, false
	}
	var texts []string
	switch n := v.(type) {
	case json.Number:
		texts = []string{n.String()}
	case int:
		texts = []string{strconv.FormatInt(int64(n), 10)}
	case int8:
		texts = []string{strconv.FormatInt(int64(n), 10)}
	case int16:
		texts = []string{strconv.FormatInt(int64(n), 10)}
	case int32:
		texts = []string{strconv.FormatInt(int64(n), 10)}
	case int64:
		texts = []string{strconv.FormatInt(n, 10)}
	case uint:
		texts = []string{strconv.FormatUint(uint64(n), 10)}
	case uint8:
		texts = []string{strconv.FormatUint(uint64(n), 10)}
	case uint16:
		texts = []string{strconv.FormatUint(uint64(n), 10)}
	case uint32:
		texts = []string{strconv.FormatUint(uint64(n), 10)}
	case uint64:
		texts = []string{strconv.FormatUint(n, 10)}
	case float32:
		f := float64(n)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return v, false
		}
		texts = []string{strconv.FormatFloat(f, 'g', -1, 32), strconv.FormatFloat(f, 'f', -1, 32)}
	case float64:
		if math.IsNaN(n) || math.IsInf(n, 0) {
			return v, false
		}
		texts = []string{strconv.FormatFloat(n, 'g', -1, 64), strconv.FormatFloat(n, 'f', -1, 64)}
	default:
		return v, false
	}
	for _, text := range texts {
		if k.numberMatches(text) {
			return "***", true
		}
	}
	return v, false
}

// numberMatches matches a numeric token against the inventory literally
// (ScrubSecrets boundaries) and by normalized value (1e21 == 1e+21) without
// expanding powers.
func (k masker) numberMatches(text string) bool {
	if text == "" || len(k.secrets) == 0 {
		return false
	}
	if config.ScrubSecrets(text, k.secrets) != text {
		return true
	}
	return k.nums.matches(text)
}

// SchemaValues walks a decoded JSON schema or map: masks strings, object keys
// and numeric literals matching a secret (as "***"), other values pass
// through; non-matching numbers stay json.Number literals byte for byte.
// changed reports whether any secret matched.
func SchemaValues(v any, secrets []string) (any, bool) {
	return newMasker(secrets).schemaValues(v)
}

func (k masker) schemaValues(v any) (any, bool) {
	switch x := v.(type) {
	case map[string]any:
		var out map[string]any
		for key, val := range x {
			keyMasked, keyChanged := String(key, k.secrets)
			masked, valChanged := k.schemaValues(val)
			if !keyChanged && !valChanged {
				continue
			}
			if out == nil {
				out = make(map[string]any, len(x))
				for ok, ov := range x {
					out[ok] = ov
				}
			}
			if keyChanged {
				delete(out, key)
			}
			out[keyMasked] = masked
		}
		if out == nil {
			return v, false
		}
		return out, true
	case []any:
		var out []any
		for i, item := range x {
			masked, changed := k.schemaValues(item)
			if !changed {
				continue
			}
			if out == nil {
				out = append([]any(nil), x...)
			}
			out[i] = masked
		}
		if out == nil {
			return v, false
		}
		return out, true
	case string:
		scrubbed := config.ScrubSecrets(x, k.secrets)
		return scrubbed, scrubbed != x
	case json.Number, float64, float32, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		// Числовой секрет приходит из окружения/заголовков строкой, но в схеме
		// он уже литерал: маскируется только при совпадении, иначе число
		// остаётся байт в байт прежним, без перевода в float64.
		return k.numeric(x)
	default:
		return v, false
	}
}
