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

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/stats"
	"github.com/akrhin/mcprig/internal/toolout"
)

// dumpDir points the dump at a test directory and restores it afterwards.
func dumpDir(t *testing.T, dir string) {
	t.Helper()
	orig := toolOutDir
	toolOutDir = func() string { return dir }
	t.Cleanup(func() { toolOutDir = orig })
}

func textResult(n int) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: strings.Repeat("x", n)}},
	}
}

// dumpPath pulls the file path out of the truncation marker.
func dumpPath(t *testing.T, text string) string {
	t.Helper()
	const lead = "полный ответ — "
	i := strings.Index(text, lead)
	if i < 0 {
		t.Fatalf("нет маркера с путём: %q", text)
	}
	rest := text[i+len(lead):]
	// Маркер живёт и в сыром тексте («… — путь]»), и внутри JSON-документа.
	if j := strings.IndexAny(rest, "]\"\n"); j >= 0 {
		rest = rest[:j]
	}
	return rest
}

// The file carries the whole answer even far past the old 4 MiB ceiling: a
// truncated dump would make the marker's "полный ответ" a lie.
func TestTruncateResultWritesWholeAnswer(t *testing.T) {
	dir := t.TempDir()
	dumpDir(t, dir)

	const payload = 6*1024*1024 + 12345
	const tail = "zeta"
	body := strings.Repeat("x", payload-len(tail)) + tail
	res, err := (&Manager{}).truncateResult(context.Background(), &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: body}},
	}, defaultMaxBytes)
	if err != nil {
		t.Fatalf("truncateResult: %v", err)
	}
	text := res.Content[0].(*mcp.TextContent).Text
	data, err := os.ReadFile(dumpPath(t, text))
	if err != nil {
		t.Fatalf("dump: %v", err)
	}
	if len(data) != payload || !strings.HasSuffix(string(data), tail) {
		t.Fatalf("файл %d байт, ожидалось %d с хвостом %q", len(data), payload, tail)
	}
	if strings.Contains(string(data[len(data)-64:]), "файл обрезан") {
		t.Fatalf("в файле остался маркер обрезки")
	}
}

// A directory that cannot be written to leaves no half-written dump behind.
func TestTruncateResultLeavesNoFileOnWriteError(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	dir := t.TempDir()
	dumpDir(t, dir)
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	if _, err := (&Manager{}).truncateResult(context.Background(), textResult(defaultMaxBytes+1), defaultMaxBytes); err == nil {
		t.Fatal("ожидалась ошибка записи полного ответа")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("readdir: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("в каталоге остались файлы: %d", len(entries))
	}
}
func TestTruncateResultReportsDumpDirError(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatalf("blocker: %v", err)
	}
	dumpDir(t, filepath.Join(blocker, "sub"))

	_, err := (&Manager{}).truncateResult(context.Background(), textResult(defaultMaxBytes+1), defaultMaxBytes)
	if err == nil || !strings.Contains(err.Error(), "каталог выгрузки") {
		t.Fatalf("ожидалась ошибка каталога выгрузки, получено %v", err)
	}
}

// Over HTTP with a key the marker names the /tool-out URL: a path on the
// server's disk is unreachable for the client that was told it.
func TestTruncateMarkerNamesToolOutURL(t *testing.T) {
	dir := t.TempDir()
	dumpDir(t, dir)

	m := &Manager{ToolOutURL: true}
	res, err := m.truncateResult(context.Background(), textResult(defaultMaxBytes+1), defaultMaxBytes)
	if err != nil {
		t.Fatalf("truncateResult: %v", err)
	}
	text := res.Content[0].(*mcp.TextContent).Text
	if !strings.Contains(text, "/tool-out/") || !strings.Contains(text, "тот же ключ, которым вызван инструмент") {
		t.Fatalf("в маркере нет адреса: %q", text)
	}
	if strings.Contains(text, dir) {
		t.Errorf("в маркере остался путь на диске: %q", text)
	}
	name := dumpPath(t, text)
	if head, _, _ := strings.Cut(name, " "); len(head) != len("/tool-out/")+16 {
		t.Errorf("адрес в маркере: %q", name)
	}
}

// stdio keeps the path: that file is on the caller's own filesystem.
func TestTruncateMarkerKeepsPathWithoutHTTP(t *testing.T) {
	dir := t.TempDir()
	dumpDir(t, dir)

	res, err := (&Manager{}).truncateResult(context.Background(), textResult(defaultMaxBytes+1), defaultMaxBytes)
	if err != nil {
		t.Fatalf("truncateResult: %v", err)
	}
	text := res.Content[0].(*mcp.TextContent).Text
	if strings.Contains(text, "/tool-out/") {
		t.Fatalf("stdio-маркер обещает HTTP-адрес: %q", text)
	}
	if got := dumpPath(t, text); !strings.HasPrefix(got, dir) {
		t.Errorf("путь в маркере %q, ожидался под %q", got, dir)
	}
}

// A dump belongs to the key whose call produced it: the sidecar carries that
// key's fingerprint, so another key cannot read the answer by name alone.
func TestTruncateWritesOwnerFingerprint(t *testing.T) {
	dir := t.TempDir()
	dumpDir(t, dir)

	ctx := stats.WithClientKey(context.Background(), "abc123")
	res, err := (&Manager{}).truncateResult(ctx, textResult(defaultMaxBytes+1), defaultMaxBytes)
	if err != nil {
		t.Fatalf("truncateResult: %v", err)
	}
	path := dumpPath(t, res.Content[0].(*mcp.TextContent).Text)
	owner, err := os.ReadFile(toolout.OwnerPath(path))
	if err != nil {
		t.Fatalf("владелец: %v", err)
	}
	if got := strings.TrimSpace(string(owner)); got != "abc123" {
		t.Fatalf("владелец %q, ожидался отпечаток ключа", got)
	}

	// Без ключа (открытый набор, stdio) владелец — аноним: такой выгрузкой
	// распоряжается тот, у кого ключа тоже нет.
	res, err = (&Manager{}).truncateResult(context.Background(), textResult(defaultMaxBytes+1), defaultMaxBytes)
	if err != nil {
		t.Fatalf("truncateResult без ключа: %v", err)
	}
	path = dumpPath(t, res.Content[0].(*mcp.TextContent).Text)
	owner, err = os.ReadFile(toolout.OwnerPath(path))
	if err != nil {
		t.Fatalf("владелец: %v", err)
	}
	if got := strings.TrimSpace(string(owner)); got != toolout.AnonymousOwner {
		t.Fatalf("владелец %q, ожидался %q", got, toolout.AnonymousOwner)
	}
}

// detail: names отдаёт имена, а не каталог: 440 тулов arr-status весили ~90 КБ.
func TestFilterCommandsNamesOnly(t *testing.T) {
	cmds := []commandInfo{
		{Name: "get_torrent_list", Description: "long description"},
		{Name: "add_torrent", Description: "long description"},
	}
	got, ok := filterCommands(cmds, "get_", "names").([]string)
	if !ok || len(got) != 1 || got[0] != "get_torrent_list" {
		t.Fatalf("names: %#v", got)
	}
	full, ok := filterCommands(cmds, "", "full").([]commandInfo)
	if !ok || len(full) != 2 || full[1].Description == "" {
		t.Fatalf("полный каталог: %#v", full)
	}
}

// Уровни детализации обязаны ужимать ответ по порядку, а signatures —
// печатать только обязательные параметры.
func TestFilterCommandsDetailLevels(t *testing.T) {
	long := strings.Repeat("very long description that keeps going ", 4)
	cmds := []commandInfo{
		{Name: "find_symbol", Description: long + "\nsecond line", Params: []string{"name_path_pattern", "relative_path"}},
		{Name: "search", Description: long, Params: []string{"query"}},
		{Name: "ping", Description: long},
	}
	size := func(detail string) int {
		raw, err := json.Marshal(filterCommands(cmds, "", detail))
		if err != nil {
			t.Fatalf("%s: %v", detail, err)
		}
		return len(raw)
	}
	names, brief, sigs, full := size("names"), size("brief"), size("signatures"), size("full")
	// brief (80 символов описания) бывает тяжелее signatures (список обязательных
	// параметров), поэтому строгая цепочка проверяется по краям: names меньше
	// всех, full больше всех, middle не выродился.
	if names >= brief || names >= sigs || brief >= full || sigs >= full {
		t.Fatalf("уровни не экономят: names %d, brief %d, signatures %d, full %d", names, brief, sigs, full)
	}

	sig := filterCommands(cmds, "", "signatures").([]string)
	if len(sig) != 3 || sig[0] != "find_symbol(name_path_pattern, relative_path)" || sig[1] != "search(query)" {
		t.Fatalf("signatures: %#v", sig)
	}
	if sig[2] != "ping()" {
		t.Fatalf("без обязательных параметров ожидалось ping(): %q", sig[2])
	}

	br := filterCommands(cmds, "", "brief").([]commandInfo)
	for _, cmd := range br {
		if strings.Contains(cmd.Description, "\n") || len([]rune(cmd.Description)) > 80 {
			t.Fatalf("brief не урезан: %q", cmd.Description)
		}
	}
	if !strings.HasPrefix(cmds[0].Description, br[0].Description) {
		t.Fatalf("brief обязан быть началом описания: %q", br[0].Description)
	}
}

// detail доходит до вывода list_commands: namesOnly — его устаревший синоним,
// явный detail сильнее, неизвестное значение — ошибка.
func TestListCommandsDetail(t *testing.T) {
	var dials int32
	m := testManager(&config.Config{Servers: []*config.Server{stdio("alpha")}}, &dials, 0)
	defer m.Close()
	cs := clientFor(t, m.Server())

	names := call(t, cs, "list_commands", map[string]any{"server": "alpha", "detail": "names"})
	var list []string
	if err := json.Unmarshal([]byte(resultText(t, names)), &list); err != nil {
		t.Fatalf("detail names: %v", err)
	}
	if len(list) != 3 {
		t.Fatalf("detail names: %+v", list)
	}

	old := call(t, cs, "list_commands", map[string]any{"server": "alpha", "namesOnly": true})
	if resultText(t, old) != resultText(t, names) {
		t.Fatalf("namesOnly должен совпасть с detail names: %q / %q", resultText(t, old), resultText(t, names))
	}

	// Явный detail сильнее устаревшего namesOnly.
	both := call(t, cs, "list_commands", map[string]any{"server": "alpha", "namesOnly": true, "detail": "brief"})
	var brief []commandInfo
	if err := json.Unmarshal([]byte(resultText(t, both)), &brief); err != nil {
		t.Fatalf("detail brief с namesOnly должен вернуть каталог: %v", err)
	}

	bad := call(t, cs, "list_commands", map[string]any{"server": "alpha", "detail": "verbose"})
	if !bad.IsError || !strings.Contains(resultText(t, bad), "detail должен быть одним из: names, brief, signatures, full") {
		t.Fatalf("неизвестный detail: %q", resultText(t, bad))
	}
}

// MCPRIG_LIST_DETAIL_MAX — потолок каталога: явный full под потолком brief
// отвечает brief, names под тем же потолком остаётся names, мусор — ошибка.
func TestListCommandsDetailMax(t *testing.T) {
	var dials int32
	m := testManager(&config.Config{Servers: []*config.Server{stdio("alpha")}}, &dials, 0)
	defer m.Close()
	cs := clientFor(t, m.Server())

	t.Setenv("MCPRIG_LIST_DETAIL_MAX", "brief")
	full := call(t, cs, "list_commands", map[string]any{"server": "alpha", "detail": "full"})
	brief := call(t, cs, "list_commands", map[string]any{"server": "alpha", "detail": "brief"})
	if resultText(t, full) != resultText(t, brief) {
		t.Fatalf("потолок brief должен срезать full: %q / %q", resultText(t, full), resultText(t, brief))
	}

	names := call(t, cs, "list_commands", map[string]any{"server": "alpha", "detail": "names"})
	var list []string
	if err := json.Unmarshal([]byte(resultText(t, names)), &list); err != nil || len(list) != 3 {
		t.Fatalf("names под потолком brief должен остаться names: %q", resultText(t, names))
	}

	t.Setenv("MCPRIG_LIST_DETAIL_MAX", "verbose")
	bad := call(t, cs, "list_commands", map[string]any{"server": "alpha"})
	if !bad.IsError || !strings.Contains(resultText(t, bad), "MCPRIG_LIST_DETAIL_MAX должен быть одним из: names, brief, signatures, full") {
		t.Fatalf("невалидный потолок: %q", resultText(t, bad))
	}
}

// The dump file keeps the whole answer: it streams to disk, so there is no
// reason to cut it and promise a "full answer" that is not there.
func TestSpillWriterWritesWholeAnswer(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MCPRIG_DATA_DIR", dir)

	w := &spillWriter{headLimit: 10}
	if _, err := w.Write([]byte(strings.Repeat("a", 100))); err != nil {
		t.Fatalf("write: %v", err)
	}
	path := w.file.Name()
	if err := w.finish(); err != nil {
		t.Fatalf("finish: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("dump: %v", err)
	}
	if len(data) != 100 || data[0] != 'a' || data[99] != 'a' {
		t.Fatalf("файл не содержит весь ответ: %d байт", len(data))
	}
}

// Множество средних строк (ни одна не выше stringFloor) больше не режется
// сырым срезом: объект теряет целые записи, а оставшиеся значения равны
// исходным — никаких обрезков посреди строки.
func TestTruncateJSONDropsWholeObjectRecords(t *testing.T) {
	const n = 1000
	const value = "v" // + повтор ниже
	medium := strings.Repeat(value, 24)
	obj := make(map[string]any, n)
	for i := range n {
		obj[fmt.Sprintf("k%04d", i)] = medium
	}
	raw, err := json.Marshal(obj)
	if err != nil {
		t.Fatal(err)
	}
	const mark = "ответ усечён: 60000 байт, полный ответ — /tmp/full.txt"
	out, ok := truncateJSON(raw, defaultMaxBytes, mark)
	if !ok {
		t.Fatalf("объект из %d байт не усечён структурно", len(raw))
	}
	if len(out) > defaultMaxBytes {
		t.Fatalf("результат %d байт больше лимита", len(out))
	}
	var got map[string]any
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("усечённый объект перестал быть JSON: %v (%q)", err, out)
	}
	if got["_truncated"] != mark {
		t.Fatalf("нет маркера усечения: %+v", got["_truncated"])
	}
	if len(got) <= 1 || len(got) > n {
		t.Fatalf("записей осталось %d при исходных %d", len(got)-1, n)
	}
	for k, v := range got {
		if k == "_truncated" {
			continue
		}
		if v != medium {
			t.Fatalf("значение %s обрезано посреди записи: %q", k, v)
		}
	}
}

// Массив средних строк теряет целые элементы: значения остаются исходными,
// маркер — последним элементом.
func TestTruncateJSONDropsWholeArrayRecords(t *testing.T) {
	const n = 1000
	element := strings.Repeat("w", 32) // ровно на пороге: shrinkStrings не режет
	arr := make([]any, n)
	for i := range arr {
		arr[i] = element
	}
	raw, err := json.Marshal(arr)
	if err != nil {
		t.Fatal(err)
	}
	const mark = "ответ усечён: 40000 байт, полный ответ — /tmp/full.txt"
	out, ok := truncateJSON(raw, defaultMaxBytes, mark)
	if !ok {
		t.Fatalf("массив из %d байт не усечён структурно", len(raw))
	}
	var got []any
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("усечённый массив перестал быть JSON: %v (%q)", err, out)
	}
	if len(got) <= 1 || len(got) > n {
		t.Fatalf("элементов осталось %d при исходных %d", len(got)-1, n)
	}
	if last, _ := got[len(got)-1].(string); last != mark {
		t.Fatalf("маркер не последний: %q", got[len(got)-1])
	}
	for i, v := range got[:len(got)-1] {
		if v != element {
			t.Fatalf("элемент %d обрезан посреди значения: %q", i, v)
		}
	}
}
