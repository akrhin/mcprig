package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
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
	const base = `C:\Users\runneradmin\AppData\Local\Temp\mcprig-windows-long-path`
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

// Структурный JSON-срез с длинным Windows-маркером остаётся валидным JSON в
// пределах maxBytes, если запас под маркер есть.
func TestTruncateJSONStaysValidWithWindowsMark(t *testing.T) {
	mark := `ответ усечён: 5000 байт, полный ответ — C:\Users\runneradmin\AppData\Local\Temp\` +
		strings.Repeat("p", 80) + `\tool-out\abc.txt?t=` + strings.Repeat("a", 32)
	raw := `{"note":"` + strings.Repeat("z", 5000) + `"}`
	const maxBytes = 400
	out, ok := truncateJSON([]byte(raw), maxBytes, mark)
	if !ok {
		t.Fatal("структурный срез с Windows-маркером не удался при запасе под маркер")
	}
	if len(out) > maxBytes || !json.Valid([]byte(out)) {
		t.Fatalf("структурный срез %d байт при maxBytes %d: %q", len(out), maxBytes, out)
	}
}
