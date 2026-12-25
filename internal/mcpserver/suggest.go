package mcpserver

import (
	"sort"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// suggestLimit — сколько имён возвращает одна подсказка.
const suggestLimit = 3

// levenshtein — расстояние редактирования без учёта регистра, по рунам:
// кириллица и имена с дефисами считаются буквами, а не байтами.
func levenshtein(a, b string) int {
	ra, rb := []rune(strings.ToLower(a)), []rune(strings.ToLower(b))
	if len(ra) == 0 {
		return len(rb)
	}
	if len(rb) == 0 {
		return len(ra)
	}
	prev := make([]int, len(rb)+1)
	cur := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev, cur = cur, prev
	}
	return prev[len(rb)]
}

// suggestNames picks up to suggestLimit names closest to target within the
// typo threshold distance <= max(2, len(target)/3). Targets shorter than two
// runes get nothing, an exact match is never suggested, and duplicates are
// collapsed case-insensitively. Order is distance, then name.
func suggestNames(target string, names []string) []string {
	t := strings.TrimSpace(target)
	r := []rune(t)
	if len(r) < 2 {
		return nil
	}
	threshold := max(2, len(r)/3)
	type cand struct {
		name string
		dist int
	}
	seen := make(map[string]bool, len(names))
	var cands []cand
	for _, name := range names {
		key := strings.ToLower(name)
		if name == "" || seen[key] {
			continue
		}
		seen[key] = true
		d := levenshtein(t, name)
		if d == 0 || d > threshold {
			continue
		}
		cands = append(cands, cand{name, d})
	}
	sort.Slice(cands, func(i, j int) bool {
		if cands[i].dist != cands[j].dist {
			return cands[i].dist < cands[j].dist
		}
		return cands[i].name < cands[j].name
	})
	if len(cands) > suggestLimit {
		cands = cands[:suggestLimit]
	}
	out := make([]string, len(cands))
	for i, c := range cands {
		out[i] = c.name
	}
	return out
}

// suggestLine renders the "did you mean" tail for an error message, or "" when
// no name is close enough.
func suggestLine(target string, names []string) string {
	s := suggestNames(target, names)
	if len(s) == 0 {
		return ""
	}
	return "; возможно, вы имели в виду: " + strings.Join(s, ", ")
}

// suggestToolNames picks close cached tool names for a miss. The cache is read
// as is: a cold cache yields nothing and never dials the server.
func suggestToolNames(name string, cached []*mcp.Tool) []string {
	if len(cached) == 0 {
		return nil
	}
	names := make([]string, 0, len(cached))
	for _, t := range cached {
		if t != nil {
			names = append(names, t.Name)
		}
	}
	return suggestNames(name, names)
}
