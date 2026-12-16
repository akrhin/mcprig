package mcpserver

import (
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// FuzzSearchQuery гоняет разбор аргументов search_tools и лексический
// конвейер запроса: queryTokens/stem/nameTokens/санитайзеры. Сеть, серверы и
// порты не нужны.
func FuzzSearchQuery(f *testing.F) {
	f.Add([]byte(`{"query":"find a symbol in code","server":"alpha","limit":5}`))
	f.Add([]byte(`{"query":"   ","limit":0}`))
	f.Add([]byte(`{"query":"x","limit":-1}`))
	f.Add([]byte(`{"query":123}`))
	f.Add([]byte(`{"query":"deploy docker project","extra":true}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 64<<10 {
			return
		}
		s := string(data)
		_ = queryTokens(s)
		_ = stem(strings.ToLower(s))
		_ = nameTokens(s)
		_ = sanitizePromptText(s)
		_ = rerankQuery(s)
		_ = snippet(s, searchSnippet)
		if len(s) <= 1024 {
			_ = hasWord(s, strings.ToLower(s))
		}
		var in searchToolsInput
		req := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: "search_tools", Arguments: data}}
		if err := strictArgs(req, &in, "", "query", "server", "limit"); err == nil {
			_ = queryTokens(strings.TrimSpace(in.Query))
		}
	})
}
