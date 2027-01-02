package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Длинный путь выгрузки раздувает маркер (как Windows-путь с обратными
// слэшами): сырой срез обязан уложиться в maxBytes и сохранить маркер.
func TestTruncateRawFallbackHonoursMaxBytesWithLongPath(t *testing.T) {
	dir := filepath.Join(t.TempDir(), strings.Repeat("p", 120))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	dumpDir(t, dir)

	const maxBytes = 400
	const total = 5000
	res, err := (&Manager{}).truncateResult(context.Background(), textResult(total), maxBytes)
	if err != nil {
		t.Fatalf("truncateResult: %v", err)
	}
	text := res.Content[0].(*mcp.TextContent).Text
	if len(text) > maxBytes {
		t.Fatalf("сырой срез %d байт при maxBytes %d", len(text), maxBytes)
	}
	i := strings.Index(text, "\n[обрезано: ")
	if i <= 0 {
		t.Fatalf("нет головы и маркера: %q", text)
	}
	head := text[:i]
	prefix := fmt.Sprintf("[обрезано: %d из %d байт, полный ответ — ", len(head), total)
	if !strings.HasPrefix(text[i+1:], prefix) || !strings.HasSuffix(text, "]") {
		t.Fatalf("маркер потерял формат или размер среза: %q", text[i:])
	}
	path := dumpPath(t, text)
	if !strings.HasPrefix(path, dir) {
		t.Fatalf("путь в маркере %q, ожидался под %q", path, dir)
	}
	data, err := os.ReadFile(path)
	if err != nil || len(data) != total {
		t.Fatalf("полный ответ не сохранён: len=%d err=%v", len(data), err)
	}
}

// Маркер с Windows-путём (обратные слэши в JSON удваиваются) и длинной базой
// не должен выводить сырой срез за maxBytes.
func TestTruncateRawFallbackHonoursMaxBytesWithWindowsMark(t *testing.T) {
	dir := t.TempDir()
	dumpDir(t, dir)
	const base = `https://windows.invalid/C:\Users\runneradmin\AppData\Local\Temp\mcprig-windows-long-path`
	m := toolOutManager(base, "")

	const maxBytes = 400
	res, err := m.truncateResult(context.Background(), textResult(5000), maxBytes)
	if err != nil {
		t.Fatalf("truncateResult: %v", err)
	}
	text := res.Content[0].(*mcp.TextContent).Text
	if len(text) > maxBytes {
		t.Fatalf("сырой срез %d байт при maxBytes %d", len(text), maxBytes)
	}
	if !strings.Contains(text, "полный ответ — "+base+`/tool-out/`) {
		t.Fatalf("маркер потерял Windows-путь: %q", text)
	}
	if i := strings.Index(text, "\n[обрезано: "); i <= 0 {
		t.Fatalf("нет головы и маркера: %q", text)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) == 0 {
		t.Fatalf("выгрузка не создана: %v (%d файлов)", err, len(entries))
	}
}

// Структурный срез с длинным Windows-путём в метаданных остаётся валидным
// JSON в пределах maxBytes, если скелет с метаданными влезает.
func TestTruncateStructuredStaysValidWithWindowsPath(t *testing.T) {
	dir := t.TempDir()
	dumpDir(t, dir)
	base := `https://windows.invalid/C:\Users\runneradmin\AppData\Local\Temp\` + strings.Repeat("p", 80)
	m := toolOutManager(base, "")
	items := make([]any, 20)
	for i := range items {
		items[i] = strings.Repeat("y", 100)
	}
	res := &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: strings.Repeat("z", 5000)}},
		StructuredContent: map[string]any{
			"note":  strings.Repeat("z", 50),
			"items": items,
		},
	}
	const maxBytes = 800
	out, err := m.truncateResult(context.Background(), res, maxBytes)
	if err != nil {
		t.Fatalf("truncateResult: %v", err)
	}
	text := out.Content[0].(*mcp.TextContent).Text
	if len(text) > maxBytes || !json.Valid([]byte(text)) {
		t.Fatalf("структурный срез %d байт при maxBytes %d: %q", len(text), maxBytes, text)
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(text), &parsed); err != nil {
		t.Fatalf("срез не JSON: %v (%q)", err, text)
	}
	meta, ok := parsed["_mcprig_truncated"].(map[string]any)
	if !ok {
		t.Fatalf("в срезе нет _mcprig_truncated: %q", text)
	}
	ref, _ := meta["ref"].(string)
	wantBase := base + "/tool-out/"
	if !strings.HasPrefix(ref, wantBase) {
		t.Fatalf("ref из Content не содержит Windows base %q: %q", wantBase, ref)
	}
	if rest := strings.TrimPrefix(ref, wantBase); !regexp.MustCompile(`^[0-9a-f]{16}\?t=[0-9a-f]{32}$`).MatchString(rest) {
		t.Fatalf("ref не 16hex?t=32hex: %q", rest)
	}
	scRef, _ := metaOf(t, out)["ref"].(string)
	if scRef != ref || !strings.HasPrefix(scRef, wantBase) {
		t.Fatalf("StructuredContent ref = %q, Content ref = %q (ждали базу %q)", scRef, ref, wantBase)
	}
}
