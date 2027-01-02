package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// structuredMaxDepth bounds the JSON nesting the structural cut may walk.
// collectArrays/clearArrays/replaceAt recurse and copy the path at every node
// (O(nodes × depth) memory), so deeper answers go to the existing text/raw
// fallback instead; 128 keeps recursion and path copies small while covering
// real tool payloads (typical depth is under 20).
const structuredMaxDepth = 128

// structuredPathSlotBudget bounds the total path-slot cost of walking a
// decoded tree: collectArrays creates a copied path slice (depth slots) for
// every child node, so a wide tree below the depth cap can still allocate
// quadratically in total size. 262144 slots (about 3-4 MiB of copied path
// headers at the depth cap) covers ordinary wide payloads such as 1000 arrays
// of five small objects (~100k slots), while pathological wide/deep trees
// still take the existing honest text fallback with the dump preserved.
const structuredPathSlotBudget = 262144

// structuredCut carries the decoded copy of a structuredContent answer through
// the deterministic array-prefix search. Values (map keys, strings, numbers,
// UUIDs) are never touched; only array lengths shrink.
type structuredCut struct {
	root          map[string]any
	descs         []arrayDesc
	choices       []int
	originalBytes int
	totalItems    int
	ref           string
	localPath     string
}

// arrayDesc is one array of the original tree in deterministic DFS order: map
// keys lexicographic, array elements by index. orig keeps the full slice so a
// shorter prefix can always grow back during the binary search.
type arrayDesc struct {
	path []any
	orig []any
}

// truncateStructuredTree cuts a compact JSON object without changing any
// value: it replaces every array with the longest prefix that still fits
// maxBytes, adds the _mcprig_truncated header at the root, and returns the
// truncated map plus its compact JSON (ok=true). A non-object root or a root
// whose empty-array skeleton with metadata does not fit returns ok=false with
// no error: the caller keeps the already-written dump and answers with an
// honest text-only cut of the compact JSON. The root key _mcprig_truncated is
// reserved for this header: an original value under that key is overwritten,
// though nested objects may still use it.
func truncateStructuredTree(compact []byte, maxBytes int, ref, localPath string) (map[string]any, []byte, bool, error) {
	sc, isMap, err := newStructuredCut(compact, ref, localPath)
	if err != nil || !isMap {
		return nil, nil, false, err
	}
	// Skeleton: every array empty, metadata with returned_items=0.
	skeleton, err := json.Marshal(sc.root)
	if err != nil {
		return nil, nil, false, err
	}
	if len(skeleton) > maxBytes {
		return nil, nil, false, nil
	}
	out, err := sc.fitIncremental(maxBytes, len(skeleton))
	if err != nil {
		return nil, nil, false, err
	}
	if len(out) <= maxBytes {
		return sc.root, out, true, nil
	}
	// Safety net: if incremental size arithmetic ever diverges from the real
	// marshal, redo the cut with exact per-candidate marshalling.
	return truncateStructuredTreeExact(compact, maxBytes, ref, localPath)
}

// truncateStructuredTreeExact is the slow exact fallback: every binary-search
// candidate is marshalled in full. Production uses it only when the
// incremental arithmetic invariant breaks.
func truncateStructuredTreeExact(compact []byte, maxBytes int, ref, localPath string) (map[string]any, []byte, bool, error) {
	sc, isMap, err := newStructuredCut(compact, ref, localPath)
	if err != nil || !isMap {
		return nil, nil, false, err
	}
	out, err := sc.render()
	if err != nil {
		return nil, nil, false, err
	}
	if len(out) > maxBytes {
		return nil, nil, false, nil
	}
	for i, d := range sc.descs {
		if _, ok := nodeAt(sc.root, d.path); !ok {
			sc.choices[i] = 0
			continue
		}
		lo, hi := 0, len(d.orig)
		for lo < hi {
			mid := lo + (hi-lo+1)/2
			sc.choices[i] = mid
			cand, err := sc.render()
			if err != nil {
				return nil, nil, false, err
			}
			if len(cand) <= maxBytes {
				lo = mid
			} else {
				hi = mid - 1
			}
		}
		sc.choices[i] = lo
	}
	out, err = sc.render()
	if err != nil {
		return nil, nil, false, err
	}
	if len(out) > maxBytes {
		return nil, nil, false, nil
	}
	return sc.root, out, true, nil
}

// structuredTooDeep reports whether compact or the JSON inside a FastMCP
// {"result":"<json>"} wrapper nests deeper than structuredMaxDepth. The wrapper
// hides its depth inside a string, so jsonMaxDepth(compact) alone cannot see it.
func structuredTooDeep(compact []byte) bool {
	if jsonMaxDepth(compact) > structuredMaxDepth {
		return true
	}
	var root map[string]json.RawMessage
	if err := json.Unmarshal(compact, &root); err != nil || len(root) != 1 {
		return false
	}
	raw, ok := root["result"]
	if !ok {
		return false
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return false
	}
	return jsonMaxDepth([]byte(s)) > structuredMaxDepth
}

// structuredPathBudgetExceeded measures the path-copy cost of the structural
// walk without recursion or path slices: every tree node contributes one slot
// per path element (its depth), matching the childPath copies made by
// collectArrays and clearArrays. It runs after decode and before any path
// collection, so a wide tree falls back before allocating those paths.
func structuredPathBudgetExceeded(root any) bool {
	type frame struct {
		node   any
		depth  int
		keys   []string
		keyIdx int
		arr    []any
		arrIdx int
	}
	slots := 0
	stack := make([]frame, 0, structuredMaxDepth)
	push := func(v any, depth int) bool {
		slots += depth
		if slots > structuredPathSlotBudget {
			return false
		}
		f := frame{node: v, depth: depth}
		switch t := v.(type) {
		case map[string]any:
			f.keys = make([]string, 0, len(t))
			for k := range t {
				f.keys = append(f.keys, k)
			}
		case []any:
			f.arr = t
		}
		stack = append(stack, f)
		return true
	}
	if !push(root, 1) {
		return true
	}
	for len(stack) > 0 {
		top := &stack[len(stack)-1]
		switch t := top.node.(type) {
		case map[string]any:
			if top.keyIdx < len(top.keys) {
				k := top.keys[top.keyIdx]
				top.keyIdx++
				if !push(t[k], top.depth+1) {
					return true
				}
				continue
			}
		case []any:
			if top.arrIdx < len(top.arr) {
				v := top.arr[top.arrIdx]
				top.arrIdx++
				if !push(v, top.depth+1) {
					return true
				}
				continue
			}
		}
		stack = stack[:len(stack)-1]
	}
	return false
}

// parseFastMCPWrap recognizes the FastMCP {"result":"<json>"} wrapper: a JSON
// object with exactly one key result holding a string that is itself a JSON
// array or object. Anything else stays on the regular structural/text path.
func parseFastMCPWrap(compact []byte) (any, bool) {
	var root map[string]any
	if err := json.Unmarshal(compact, &root); err != nil || len(root) != 1 {
		return nil, false
	}
	raw, ok := root["result"].(string)
	if !ok {
		return nil, false
	}
	s := strings.TrimSpace(raw)
	if !strings.HasPrefix(s, "[") && !strings.HasPrefix(s, "{") {
		return nil, false
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.UseNumber()
	var inner any
	if err := dec.Decode(&inner); err != nil {
		return nil, false
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return nil, false
	}
	switch inner.(type) {
	case []any, map[string]any:
		return inner, true
	}
	return nil, false
}

// truncateFastMCPTree cuts a FastMCP {"result":"<json>"} wrapper: the outer
// shape stays {"result":"<shrunk json>", "_mcprig_truncated":{...}} where
// original_bytes is the full wrapper compact size and one marker sits on the
// outer root (never inside the result string). For an inner array the kept
// prefix elements stay untouched; for an inner object its arrays shrink to
// prefixes. ok=false means not a wrapper, a canceled context, or the empty
// skeleton with the header does not fit maxBytes.
func truncateFastMCPTree(ctx context.Context, compact []byte, maxBytes int, ref, localPath string) (map[string]any, []byte, bool, error) {
	return fitFastMCPWrap(ctx, compact, maxBytes, ref, localPath, nil)
}

// ctxCanceled reports whether ctx is already done; cancellation falls back to
// the text cut with a nil error, so the spill is not treated as failed.
func ctxCanceled(ctx context.Context) bool {
	return ctx.Err() != nil
}

// fitFastMCPWrap is truncateFastMCPTree with an optional measure hook called
// only when a full serialization build runs; tests count builds to pin the map
// path as O(1) builds instead of per-array-search quadratic marshalling. The
// map branch precomputes JSON-escaped element lengths once (the outer wrapper
// keeps inner JSON inside a string) and binary-searches sizes arithmetically.
func fitFastMCPWrap(ctx context.Context, compact []byte, maxBytes int, ref, localPath string, measure func()) (map[string]any, []byte, bool, error) {
	if ctxCanceled(ctx) {
		return nil, nil, false, nil
	}
	if structuredTooDeep(compact) {
		return nil, nil, false, nil
	}
	inner, ok := parseFastMCPWrap(compact)
	if !ok {
		return nil, nil, false, nil
	}
	if structuredPathBudgetExceeded(inner) {
		return nil, nil, false, nil
	}
	totalItems := countItems(inner)
	metaFor := func(returned int) map[string]any {
		meta := map[string]any{
			"original_bytes": len(compact),
			"returned_items": returned,
			"total_items":    totalItems,
			"ref":            ref,
		}
		if localPath != "" {
			meta["local_path"] = localPath
		}
		return meta
	}
	metaLen := func(returned int) int {
		raw, err := json.Marshal(metaFor(returned))
		if err != nil {
			return 0 // only ints and strings; marshal cannot fail
		}
		return len(raw)
	}
	build := func(value any) (map[string]any, []byte, error) {
		if measure != nil {
			measure()
		}
		raw, err := json.Marshal(value)
		if err != nil {
			return nil, nil, err
		}
		root := map[string]any{
			"result":        string(raw),
			truncatedMarker: metaFor(countItems(value)),
		}
		out, err := json.Marshal(root)
		if err != nil {
			return nil, nil, err
		}
		return root, out, nil
	}
	switch v := inner.(type) {
	case []any:
		if ctxCanceled(ctx) {
			return nil, nil, false, nil
		}
		_, out, err := build([]any{})
		if err != nil {
			return nil, nil, false, err
		}
		if len(out) > maxBytes {
			return nil, nil, false, nil
		}
		lo, hi := 0, len(v)
		for lo < hi {
			if ctxCanceled(ctx) {
				return nil, nil, false, nil
			}
			mid := lo + (hi-lo+1)/2
			_, cand, err := build(v[:mid])
			if err != nil {
				return nil, nil, false, err
			}
			if len(cand) <= maxBytes {
				lo = mid
			} else {
				hi = mid - 1
			}
		}
		var best any = []any{}
		if lo > 0 {
			best = v[:lo]
		}
		root, out, err := build(best)
		if err != nil {
			return nil, nil, false, err
		}
		if len(out) > maxBytes {
			return nil, nil, false, nil
		}
		return root, out, true, nil
	case map[string]any:
		var descs []arrayDesc
		collectArrays(v, nil, &descs)
		clearArrays(v)
		_, skeleton, err := build(v)
		if err != nil {
			return nil, nil, false, err
		}
		if len(skeleton) > maxBytes {
			return nil, nil, false, nil
		}
		returned := 0
		currentSize := len(skeleton)
		for _, d := range descs {
			if ctxCanceled(ctx) {
				return nil, nil, false, nil
			}
			node, exists := nodeAt(v, d.path)
			arr, isArr := node.([]any)
			if !exists || !isArr || len(arr) != 0 || len(d.orig) == 0 {
				continue
			}
			L := len(d.orig)
			// Element lengths in the escaped outer "result" string. JSON
			// string escaping is per-rune, so the escaped length of the
			// concatenation is the sum of the segment lengths.
			prefix := make([]int, L+1)
			for j, elem := range d.orig {
				raw, err := json.Marshal(elem)
				if err != nil {
					return nil, nil, false, err
				}
				esc, err := json.Marshal(string(raw))
				if err != nil {
					return nil, nil, false, err
				}
				prefix[j+1] = prefix[j] + len(esc) - 2
			}
			baseSize := currentSize
			baseMetaLen := metaLen(returned)
			sizeAt := func(k int) int {
				if k == 0 {
					return baseSize
				}
				// Brackets stay 2 bytes; k elements add k-1 commas.
				return baseSize + prefix[k] + k - 1 + metaLen(returned+k) - baseMetaLen
			}
			lo, hi := 0, L
			for lo < hi {
				mid := lo + (hi-lo+1)/2
				if sizeAt(mid) <= maxBytes {
					lo = mid
				} else {
					hi = mid - 1
				}
			}
			var repl any = []any{}
			if lo > 0 {
				repl = d.orig[:lo]
			}
			if _, ok := replaceAt(v, d.path, repl); !ok {
				continue
			}
			// sizeAt uses metaLen(returned+k): compute it before adding lo so
			// the metadata length is not inflated by lo twice (map branch).
			newSize := sizeAt(lo)
			returned += lo
			currentSize = newSize
		}
		root, out, err := build(v)
		if err != nil {
			return nil, nil, false, err
		}
		// Hard cap guard if incremental arithmetic ever diverges from
		// encoding/json escaping: trim one element at a time (at most two
		// extra builds on the boundary).
		for attempt := 0; attempt < 2 && len(out) > maxBytes; attempt++ {
			if ctxCanceled(ctx) {
				return nil, nil, false, nil
			}
			trimmed := false
			for i := len(descs) - 1; i >= 0; i-- {
				node, exists := nodeAt(v, descs[i].path)
				arr, isArr := node.([]any)
				if !exists || !isArr || len(arr) == 0 {
					continue
				}
				n := len(arr) - 1
				var repl any = []any{}
				if n > 0 {
					repl = arr[:n]
				}
				if _, ok := replaceAt(v, descs[i].path, repl); ok {
					trimmed = true
					break
				}
			}
			if !trimmed {
				break
			}
			root, out, err = build(v)
			if err != nil {
				return nil, nil, false, err
			}
		}
		if len(out) > maxBytes {
			return nil, nil, false, nil
		}
		return root, out, true, nil
	}
	return nil, nil, false, nil
}

// newStructuredCut decodes a fresh copy and reports whether the root is a JSON
// object; a non-map root is left for the caller's text-only fallback instead of
// being wrapped into a different type. It counts every array of the original
// tree for total_items (before any metadata is added), then empties every array
// so the skeleton starts all-zero. The root _mcprig_truncated key is reserved
// and replaced with our header; descriptors under it become unreachable.
func newStructuredCut(compact []byte, ref, localPath string) (*structuredCut, bool, error) {
	if structuredTooDeep(compact) {
		return nil, false, nil
	}
	dec := json.NewDecoder(bytes.NewReader(compact))
	dec.UseNumber()
	var decoded any
	if err := dec.Decode(&decoded); err != nil {
		return nil, false, err
	}
	root, ok := decoded.(map[string]any)
	if !ok {
		return nil, false, nil
	}
	if structuredPathBudgetExceeded(root) {
		return nil, false, nil
	}
	sc := &structuredCut{
		originalBytes: len(compact),
		totalItems:    countItems(root),
		ref:           ref,
		localPath:     localPath,
	}
	collectArrays(root, nil, &sc.descs)
	sc.choices = make([]int, len(sc.descs))
	clearArrays(root)
	sc.root = root
	sc.root["_mcprig_truncated"] = sc.metaFor(0)
	return sc, true, nil
}

func (s *structuredCut) metaFor(returned int) map[string]any {
	meta := map[string]any{
		"original_bytes": s.originalBytes,
		"returned_items": returned,
		"total_items":    s.totalItems,
		"ref":            s.ref,
	}
	if s.localPath != "" {
		meta["local_path"] = s.localPath
	}
	return meta
}

func (s *structuredCut) metaLen(returned int) int {
	raw, err := json.Marshal(s.metaFor(returned))
	if err != nil {
		return 0 // only ints and strings; marshal cannot fail
	}
	return len(raw)
}

// fitIncremental walks arrays in preorder. The tree starts with every array
// empty; for the current array, element lengths are marshalled once and the
// candidate size is computed from the fixed base plus the array-prefix delta
// and the returned_items metadata delta. No full-tree marshal happens per
// binary-search step.
func (s *structuredCut) fitIncremental(maxBytes, skeletonSize int) ([]byte, error) {
	returned := 0
	currentSize := skeletonSize
	for i, d := range s.descs {
		node, ok := nodeAt(s.root, d.path)
		arr, isArr := node.([]any)
		if !ok || !isArr || len(arr) != 0 {
			s.choices[i] = 0
			continue
		}
		L := len(d.orig)
		if L == 0 {
			s.choices[i] = 0
			continue
		}
		// Nested arrays inside the elements are still empty placeholders.
		prefix := make([]int, L+1)
		for j, elem := range d.orig {
			raw, err := json.Marshal(elem)
			if err != nil {
				return nil, err
			}
			prefix[j+1] = prefix[j] + len(raw)
		}
		baseSize := currentSize
		baseMetaLen := s.metaLen(returned)
		sizeAt := func(k int) int {
			if k == 0 {
				return baseSize
			}
			// [] is 2 bytes; [e0,...,e{k-1}] adds sum elemLen + (k-1) commas.
			return baseSize + prefix[k] + k - 1 + s.metaLen(returned+k) - baseMetaLen
		}
		lo, hi := 0, L
		for lo < hi {
			mid := lo + (hi-lo+1)/2
			if sizeAt(mid) <= maxBytes {
				lo = mid
			} else {
				hi = mid - 1
			}
		}
		var repl any = []any{}
		if lo > 0 {
			repl = d.orig[:lo]
		}
		if _, ok := replaceAt(s.root, d.path, repl); !ok {
			s.choices[i] = 0
			continue
		}
		s.choices[i] = lo
		newSize := sizeAt(lo)
		returned += lo
		currentSize = newSize
		s.root["_mcprig_truncated"] = s.metaFor(returned)
	}
	out, err := json.Marshal(s.root)
	if err != nil {
		return nil, err
	}
	return out, nil
}

// render applies all choices and rebuilds metadata exactly; used by the slow
// fallback and by tests comparing the two paths.
func (s *structuredCut) render() ([]byte, error) {
	for i, d := range s.descs {
		var repl any = []any{}
		if k := s.choices[i]; k > 0 {
			repl = d.orig[:k]
		}
		_, _ = replaceAt(s.root, d.path, repl)
	}
	returned := countReturnedItems(s.root)
	s.root["_mcprig_truncated"] = s.metaFor(returned)
	return json.Marshal(s.root)
}

func childPath(path []any, step any) []any {
	p := make([]any, len(path)+1)
	copy(p, path)
	p[len(path)] = step
	return p
}

// collectArrays records every array in deterministic DFS order: map keys
// sorted lexicographically, array elements by index.
func collectArrays(node any, path []any, out *[]arrayDesc) {
	switch t := node.(type) {
	case map[string]any:
		keys := make([]string, 0, len(t))
		for k := range t {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			collectArrays(t[k], childPath(path, k), out)
		}
	case []any:
		*out = append(*out, arrayDesc{path: path, orig: t})
		for i := range t {
			collectArrays(t[i], childPath(path, i), out)
		}
	}
}

// clearArrays empties every array in place, recursively, so elements that are
// later brought back by a prefix carry empty placeholders for their nested
// arrays. Descriptor orig slices still hold the original elements.
func clearArrays(node any) any {
	switch t := node.(type) {
	case map[string]any:
		for k, item := range t {
			t[k] = clearArrays(item)
		}
		return t
	case []any:
		for i := range t {
			t[i] = clearArrays(t[i])
		}
		return []any{}
	}
	return node
}

// countItems sums the element count of every array in the tree, nested arrays
// included; map keys named _mcprig_truncated are not excluded (the root header
// is skipped only by countReturnedItems).
func countItems(v any) int {
	switch t := v.(type) {
	case map[string]any:
		n := 0
		for _, item := range t {
			n += countItems(item)
		}
		return n
	case []any:
		n := len(t)
		for _, item := range t {
			n += countItems(item)
		}
		return n
	}
	return 0
}

// countReturnedItems counts every array of the returned tree except the root
// metadata object we added (the root key is reserved).
func countReturnedItems(root map[string]any) int {
	n := 0
	for k, v := range root {
		if k == "_mcprig_truncated" {
			continue
		}
		n += countItems(v)
	}
	return n
}

// nodeAt returns the node at path, if every parent exists.
func nodeAt(root any, path []any) (any, bool) {
	node := root
	for _, step := range path {
		switch s := step.(type) {
		case string:
			m, ok := node.(map[string]any)
			if !ok {
				return nil, false
			}
			node, ok = m[s]
			if !ok {
				return nil, false
			}
		case int:
			arr, ok := node.([]any)
			if !ok || s < 0 || s >= len(arr) {
				return nil, false
			}
			node = arr[s]
		default:
			return nil, false
		}
	}
	return node, true
}

// replaceAt swaps the node at path for repl. A path whose parent array was
// already shortened away returns false and is ignored.
func replaceAt(node any, path []any, repl any) (any, bool) {
	if len(path) == 0 {
		return repl, true
	}
	switch step := path[0].(type) {
	case string:
		m, ok := node.(map[string]any)
		if !ok {
			return node, false
		}
		old, exists := m[step]
		if !exists {
			return node, false
		}
		nv, ok := replaceAt(old, path[1:], repl)
		if !ok {
			return node, false
		}
		m[step] = nv
		return m, true
	case int:
		arr, ok := node.([]any)
		if !ok || step < 0 || step >= len(arr) {
			return node, false
		}
		nv, ok := replaceAt(arr[step], path[1:], repl)
		if !ok {
			return node, false
		}
		arr[step] = nv
		return arr, true
	}
	return node, false
}

// cutRunes keeps the first n bytes of s without splitting a rune.
func cutRunes(s string, n int) string {
	if n >= len(s) {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// fitCut returns head[:cut] plus marker(cut) within maxBytes, cutting on a
// UTF-8 boundary, and reports the kept head length in bytes. With
// wordBoundary it also backs off to the last whitespace within 32 runes when
// the cut lands inside a word, then reports the new X. If the marker alone
// exceeds maxBytes, only marker(0) is returned (possibly over a tiny cap: an
// honest marker beats a silent fragment).
func fitCut(head string, maxBytes int, marker func(int) string, wordBoundary bool) (string, int) {
	alone := marker(0)
	if len(alone) > maxBytes {
		return alone, 0
	}
	cut := maxBytes
	if cut > len(head) {
		cut = len(head)
	}
	for cut > 0 && cut < len(head) && !utf8.RuneStart(head[cut]) {
		cut--
	}
	for cut > 0 {
		over := cut + len(marker(cut)) - maxBytes
		if over <= 0 {
			break
		}
		next := cut - over
		if next < 0 {
			next = 0
		}
		for next > 0 && next < len(head) && !utf8.RuneStart(head[next]) {
			next--
		}
		if next >= cut {
			// Marker length did not shrink (should not happen); step one rune.
			next = cut - 1
			for next > 0 && !utf8.RuneStart(head[next]) {
				next--
			}
		}
		cut = next
	}
	if wordBoundary && cut > 0 && cut < len(head) {
		// Отступаем к пробелу, даже если срез стоит ровно перед пробелом:
		// иначе голова кончается на слове, а не на границе слова.
		prev, _ := utf8.DecodeLastRuneInString(head[:cut])
		if !unicode.IsSpace(prev) {
			pos := cut
			for n := 0; n < 32 && pos > 0; n++ {
				rr, size := utf8.DecodeLastRuneInString(head[:pos])
				pos -= size
				if unicode.IsSpace(rr) {
					cut = pos + size
					break
				}
			}
		}
	}
	return head[:cut] + marker(cut), cut
}
