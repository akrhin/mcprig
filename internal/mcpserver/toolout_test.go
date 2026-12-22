package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/stats"
	"github.com/akrhin/mcprig/internal/toolout"
)

// dumpDir points the dump at a test directory and restores it afterwards.
// Каталог ужимается до 0700, как его создаёт EnsureDir: t.TempDir() с umask
// 002 даёт 0775, а читатель доверенного tool-out отвергает широкие права.
func dumpDir(t *testing.T, dir string) {
	t.Helper()
	if fi, err := os.Lstat(dir); err == nil && fi.IsDir() {
		if err := os.Chmod(dir, 0o700); err != nil {
			t.Fatalf("chmod dump dir: %v", err)
		}
	}
	orig := toolOutDir
	toolOutDir = func() string { return dir }
	t.Cleanup(func() { toolOutDir = orig })
}

// toolOutManager — Manager с включённым маркером /tool-out: atomic.Bool нельзя
// выставить в литерале, а тесты собирают менеджер без New.
func toolOutManager(base, setID string) *Manager {
	m := &Manager{ToolOutBase: base, SetID: setID}
	m.ToolOutURL.Store(true)
	return m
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
	// Локальный маркер несёт ?t=<token> для восстановления вложенным набором;
	// файловый путь — до query. URL-маркер токен сохраняет.
	if !strings.Contains(rest, "://") {
		if j := strings.IndexByte(rest, '?'); j >= 0 {
			rest = rest[:j]
		}
	}
	// Внутри JSON обратные слэши Windows-пути экранированы; в сыром маркере
	// путь лежит как есть, и Unquote вернёт ошибку.
	if s, err := strconv.Unquote(`"` + rest + `"`); err == nil {
		return s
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

// Каталог выгрузки с узкими/ручными правами чинится ProtectDir до 0700, и
// выгрузка пишется, а не падает из-за старого 0500.
func TestTruncateResultRepairsDumpDirPermissions(t *testing.T) {
	requirePOSIX(t, "chmod 0500 не запрещает запись на Windows")
	dir := t.TempDir()
	dumpDir(t, dir)
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatalf("chmod: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	res, err := (&Manager{}).truncateResult(context.Background(), textResult(defaultMaxBytes+1), defaultMaxBytes)
	if err != nil {
		t.Fatalf("усечение после 0500: %v", err)
	}
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if got := info.Mode().Perm(); got != 0o700 {
		t.Fatalf("права каталога выгрузки %o, ждали 0700", got)
	}
	data, err := os.ReadFile(dumpPath(t, res.Content[0].(*mcp.TextContent).Text))
	if err != nil || len(data) == 0 {
		t.Fatalf("выгрузка не прочитана: len=%d err=%v", len(data), err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("readdir: %v", err)
	}
	if len(entries) != 2 {
		t.Fatalf("ждали .txt и .owner, в каталоге файлов: %d", len(entries))
	}
}

// Ошибка записи полного ответа не оставляет в каталоге выгрузки полудокачанную
// пару .txt/.owner: truncateResult возвращает ошибку и чистит за собой.
func TestTruncateResultLeavesNoFileOnWriteError(t *testing.T) {
	dir := t.TempDir()
	dumpDir(t, dir)
	orig := spillWrite
	t.Cleanup(func() { spillWrite = orig })
	writes := 0
	spillWrite = func(f *os.File, p []byte) (int, error) {
		writes++
		if writes > 1 { // первая запись — голова в файл, вторая — поток тела
			return 0, errors.New("write boom")
		}
		return orig(f, p)
	}

	_, err := (&Manager{}).truncateResult(context.Background(), textResult(defaultMaxBytes+100), defaultMaxBytes)
	if err == nil {
		t.Fatal("truncateResult проглотил ошибку записи")
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("readdir: %v", err)
	}
	if len(entries) != 0 {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("после ошибки записи остались файлы выгрузки: %v", names)
	}
}

// Ошибка закрытия также не оставляет выгрузку на диске.
func TestTruncateResultLeavesNoFileOnCloseError(t *testing.T) {
	dir := t.TempDir()
	dumpDir(t, dir)
	orig := spillClose
	t.Cleanup(func() { spillClose = orig })
	spillClose = func(*os.File) error { return errors.New("close boom") }

	_, err := (&Manager{}).truncateResult(context.Background(), textResult(defaultMaxBytes+1), defaultMaxBytes)
	if err == nil || !strings.Contains(err.Error(), "запись полного ответа") {
		t.Fatalf("ожидалась ошибка записи полного ответа, получено %v", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("readdir: %v", err)
	}
	if len(entries) != 0 {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Fatalf("после ошибки закрытия остались файлы выгрузки: %v", names)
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

// isDumpToken reports whether s is the per-dump secret shape: 32 hex chars.
func isDumpToken(s string) bool {
	return len(s) == 32 && strings.Trim(s, "0123456789abcdef") == ""
}

// ownerParts reads the sidecar: the key fingerprint and the dump token.
func ownerParts(t *testing.T, dump string) (fp, token string) {
	t.Helper()
	raw, err := os.ReadFile(toolout.OwnerPath(dump))
	if err != nil {
		t.Fatalf("владелец: %v", err)
	}
	fields := strings.Fields(string(raw))
	if len(fields) != 2 {
		t.Fatalf(".owner %q, ожидались отпечаток и токен", raw)
	}
	return fields[0], fields[1]
}

// Over HTTP with a key the marker names the /tool-out URL with the dump's own
// token: a path on the server's disk is unreachable for the client that was
// told it, and the key alone would let any holder of it read by name.
func TestTruncateMarkerNamesToolOutURL(t *testing.T) {
	dir := t.TempDir()
	dumpDir(t, dir)

	m := toolOutManager("http://192.0.2.10:9220", "")
	res, err := m.truncateResult(context.Background(), textResult(defaultMaxBytes+1), defaultMaxBytes)
	if err != nil {
		t.Fatalf("truncateResult: %v", err)
	}
	text := res.Content[0].(*mcp.TextContent).Text
	ref := dumpPath(t, text)
	if !strings.HasPrefix(ref, "http://192.0.2.10:9220/tool-out/") || !strings.Contains(ref, "?t=") {
		t.Fatalf("в маркере нет абсолютного адреса с токеном: %q", text)
	}
	if strings.Contains(text, dir) {
		t.Errorf("в маркере остался путь на диске: %q", text)
	}
	rest, _ := strings.CutPrefix(ref, "http://192.0.2.10:9220/tool-out/")
	name, token, ok := strings.Cut(rest, "?t=")
	if !ok || len(name) != 16 || !isDumpToken(token) {
		t.Fatalf("адрес в маркере: %q", ref)
	}
	dump := filepath.Join(dir, name+".txt")
	_, ownerToken := ownerParts(t, dump)
	if token != ownerToken {
		t.Fatalf("токен в маркере %q, в .owner %q", token, ownerToken)
	}
}

// Перезагрузка меняет флаг из другой горутины, а обработчик вызова читает его
// на маркере усечения: под -race любой неатомарный доступ — гонка.
func TestToolOutURLConcurrentReloadRead(t *testing.T) {
	dir := t.TempDir()
	m := toolOutManager("http://192.0.2.10:9220", "")
	path := filepath.Join(dir, "dump.txt")
	wantURL := "http://192.0.2.10:9220/tool-out/dump?t=token"

	m.ToolOutURL.Store(false)
	wantLocal := path + "?t=token"
	if got := m.toolOutRef(context.Background(), path, "token"); got != wantLocal {
		t.Fatalf("ToolOutURL=false: %q, ждали %q", got, wantLocal)
	}
	m.ToolOutURL.Store(true)
	if got := m.toolOutRef(context.Background(), path, "token"); got != wantURL {
		t.Fatalf("ToolOutURL=true: %q, ждали %q", got, wantURL)
	}

	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				m.ToolOutURL.Store(true)
				m.ToolOutURL.Store(false)
			}
		}
	}()
	for i := 0; i < 200; i++ {
		got := m.toolOutRef(context.Background(), path, "token")
		if got != wantLocal && got != wantURL {
			t.Fatalf("toolOutRef вернул %q, ждали %q или %q", got, wantLocal, wantURL)
		}
	}
	close(stop)
	wg.Wait()
}

// N4: у набора под панелью маркер несёт id набора в пути — один HTTPS-origin
// на все наборы, и прокси разводит их по /tool-out/<set>/<dump>. Ручной serve
// без id и некорректный id оставляют прежний путь: в путь попадает только
// проверенный id, иначе сегмент с «/» или «..» увёл бы чтение.
func TestTruncateMarkerNamesSetInPath(t *testing.T) {
	cases := []struct {
		name  string
		setID string
	}{
		{"panel set", "main"},
		{"no set id keeps legacy", ""},
		{"slash is not a set id", "../evil"},
		{"dot dot is not a set id", ".."},
		{"uppercase is not a set id", "Main"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dumpDir(t, t.TempDir())
			m := toolOutManager("https://mcp.example.com", c.setID)
			res, err := m.truncateResult(context.Background(), textResult(defaultMaxBytes+1), defaultMaxBytes)
			if err != nil {
				t.Fatalf("truncateResult: %v", err)
			}
			text := res.Content[0].(*mcp.TextContent).Text
			ref := dumpPath(t, text)
			if !strings.Contains(ref, "?t=") {
				t.Fatalf("set id %q: маркер без токена: %q", c.setID, ref)
			}
			path, _, _ := strings.Cut(ref, "?")
			want := "https://mcp.example.com/tool-out/"
			if toolout.ValidSetID(c.setID) {
				want += c.setID + "/"
			}
			name := strings.TrimPrefix(path, want)
			if name == path || len(name) != 16 || strings.Contains(name, "/") {
				t.Fatalf("set id %q: маркер %q, ожидался ровно один сегмент после %q", c.setID, ref, want)
			}
		})
	}
}

// Без внешнего адреса маркер остаётся относительным: набор, собранный не
// панелью, не знает, каким именем его видят, и не должен выдумывать хост.
func TestTruncateMarkerKeepsRelativeURLWithoutBase(t *testing.T) {
	dir := t.TempDir()
	dumpDir(t, dir)

	res, err := toolOutManager("", "").truncateResult(context.Background(), textResult(defaultMaxBytes+1), defaultMaxBytes)
	if err != nil {
		t.Fatalf("truncateResult: %v", err)
	}
	text := res.Content[0].(*mcp.TextContent).Text
	ref := dumpPath(t, text)
	if !strings.HasPrefix(ref, "/tool-out/") || strings.Contains(ref, "://") {
		t.Fatalf("маркер без внешнего адреса: %q", ref)
	}
}

// На wildcard-bind'е внешнего адреса нет, но маркер всё равно обязан быть
// абсолютным: хост запроса — ровно тот адрес, по которому клиент уже дошёл
// до набора, и клиент разрешит маркер по нему, а не по origin панели.
func TestTruncateMarkerUsesRequestHost(t *testing.T) {
	cases := []struct {
		host string
		want string
	}{
		{"192.0.2.10:9220", "http://192.0.2.10:9220/tool-out/"},
		{"panel.example", "http://panel.example/tool-out/"},
		{"[::1]:9220", "http://[::1]:9220/tool-out/"},
	}
	for _, c := range cases {
		t.Run(c.host, func(t *testing.T) {
			dumpDir(t, t.TempDir())
			ctx := stats.WithRequestHost(context.Background(), c.host)
			res, err := toolOutManager("", "").truncateResult(ctx, textResult(defaultMaxBytes+1), defaultMaxBytes)
			if err != nil {
				t.Fatalf("truncateResult: %v", err)
			}
			ref := res.Content[0].(*mcp.TextContent).Text
			if !strings.Contains(ref, c.want) || !strings.Contains(ref, "?t=") {
				t.Fatalf("маркер не назвал хост запроса %q: %q", c.host, ref)
			}
		})
	}
}

// Пустой или испорченный Host (stdio, заголовок без authority) не даёт
// абсолютного адреса: относительный маркер — честный ответ.
func TestTruncateMarkerKeepsRelativeURLWithoutRequestHost(t *testing.T) {
	cases := []struct{ name, host string }{
		{"empty", ""},
		{"space", "bad host"},
		{"path", "host/path"},
		{"userinfo", "user@host"},
		{"crlf", "host:9220\r\nX: 1"},
		{"query", "host?q=1"},
		{"fragment", "host#f"},
		{"scheme in host", "http://host"},
		{"escaped slash", "host%2fpath"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dumpDir(t, t.TempDir())
			ctx := stats.WithRequestHost(context.Background(), c.host)
			res, err := toolOutManager("", "").truncateResult(ctx, textResult(defaultMaxBytes+1), defaultMaxBytes)
			if err != nil {
				t.Fatalf("truncateResult: %v", err)
			}
			ref := dumpPath(t, res.Content[0].(*mcp.TextContent).Text)
			if !strings.HasPrefix(ref, "/tool-out/") || strings.Contains(ref, "://") {
				t.Fatalf("хост %q дал абсолютный маркер: %q", c.host, ref)
			}
		})
	}
}

// Публичный адрес (MCPRIG_PUBLIC_URL) старше хоста запроса: набор за прокси
// обязан называть себя так, как его знает внешний мир.
func TestTruncateMarkerPrefersToolOutBaseOverRequestHost(t *testing.T) {
	dumpDir(t, t.TempDir())
	ctx := stats.WithRequestHost(context.Background(), "10.0.0.5:9221")
	m := toolOutManager("http://192.0.2.10:9220/", "")
	res, err := m.truncateResult(ctx, textResult(defaultMaxBytes+1), defaultMaxBytes)
	if err != nil {
		t.Fatalf("truncateResult: %v", err)
	}
	ref := dumpPath(t, res.Content[0].(*mcp.TextContent).Text)
	if !strings.HasPrefix(ref, "http://192.0.2.10:9220/tool-out/") {
		t.Fatalf("хост запроса перебил внешний адрес: %q", ref)
	}
}

// stdio keeps the path (never a /tool-out URL) and, for nested restore, carries
// ?t=<token> so the outer set can prove the dump is the one it was handed.
func TestTruncateMarkerKeepsPathWithoutHTTP(t *testing.T) {
	dir := t.TempDir()
	dumpDir(t, dir)

	ctx := stats.WithRequestHost(context.Background(), "192.0.2.10:9220")
	res, err := (&Manager{}).truncateResult(ctx, textResult(defaultMaxBytes+1), defaultMaxBytes)
	if err != nil {
		t.Fatalf("truncateResult: %v", err)
	}
	text := res.Content[0].(*mcp.TextContent).Text
	if strings.Contains(text, "/tool-out/") {
		t.Fatalf("stdio-маркер обещает HTTP-адрес: %q", text)
	}
	path := dumpPath(t, text)
	if !strings.HasPrefix(path, dir) {
		t.Errorf("путь в маркере %q, ожидался под %q", path, dir)
	}
	if _, token := ownerParts(t, path); !isDumpToken(token) {
		t.Errorf("в .owner нет токена: в маркере %q", text)
	} else if !strings.Contains(text, "?t="+token) {
		t.Errorf("в stdio-маркере нет токена %q: %q", token, text)
	}
}

// A dump belongs to the key whose call produced it and carries a token of its
// own: the sidecar holds the fingerprint and the token, so neither the key nor
// the name alone reads the answer.
func TestTruncateWritesOwnerFingerprint(t *testing.T) {
	dir := t.TempDir()
	dumpDir(t, dir)

	ctx := stats.WithClientKey(context.Background(), "abc123")
	res, err := (&Manager{}).truncateResult(ctx, textResult(defaultMaxBytes+1), defaultMaxBytes)
	if err != nil {
		t.Fatalf("truncateResult: %v", err)
	}
	path := dumpPath(t, res.Content[0].(*mcp.TextContent).Text)
	fp, token := ownerParts(t, path)
	if fp != "abc123" {
		t.Fatalf("владелец %q, ожидался отпечаток ключа", fp)
	}
	if !isDumpToken(token) {
		t.Fatalf("токен %q, ожидались 32 hex-символа", token)
	}

	// Без ключа (открытый набор, stdio) владелец — аноним: такой выгрузкой
	// распоряжается тот, у кого ключа тоже нет, но токен он предъявляет.
	res, err = (&Manager{}).truncateResult(context.Background(), textResult(defaultMaxBytes+1), defaultMaxBytes)
	if err != nil {
		t.Fatalf("truncateResult без ключа: %v", err)
	}
	path = dumpPath(t, res.Content[0].(*mcp.TextContent).Text)
	fp, token = ownerParts(t, path)
	if fp != toolout.AnonymousOwner {
		t.Fatalf("владелец %q, ожидался %q", fp, toolout.AnonymousOwner)
	}
	if !isDumpToken(token) {
		t.Fatalf("анонимный токен %q, ожидались 32 hex-символа", token)
	}
}

// Two dumps of one caller never share a token: a marker opens exactly the dump
// it names, and a leaked token does not open the next answer.
func TestTruncateTokensAreUnique(t *testing.T) {
	dir := t.TempDir()
	dumpDir(t, dir)

	ctx := stats.WithClientKey(context.Background(), "abc123")
	seen := make(map[string]bool, 2)
	for range 2 {
		res, err := (&Manager{}).truncateResult(ctx, textResult(defaultMaxBytes+1), defaultMaxBytes)
		if err != nil {
			t.Fatalf("truncateResult: %v", err)
		}
		path := dumpPath(t, res.Content[0].(*mcp.TextContent).Text)
		_, token := ownerParts(t, path)
		if !isDumpToken(token) {
			t.Fatalf("токен %q, ожидались 32 hex-символа", token)
		}
		if seen[token] {
			t.Fatalf("токен повторён между выгрузками: %q", token)
		}
		seen[token] = true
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

// MCP-01: tool-out, подменённый симлинком, не должен принимать выгрузки:
// MkdirAll/ProtectDir по ссылке создали бы файл в чужом каталоге.
func TestTruncateResultRefusesSymlinkedDumpDir(t *testing.T) {
	victim := t.TempDir()
	target := filepath.Join(t.TempDir(), "tool-out")
	if err := os.Symlink(victim, target); err != nil {
		t.Skipf("symlink: %v", err)
	}
	dumpDir(t, target)

	res, err := (&Manager{}).truncateResult(context.Background(), textResult(defaultMaxBytes+1), defaultMaxBytes)
	if err == nil {
		t.Fatalf("выгрузка в симлинк принята: %+v", res)
	}
	entries, rerr := os.ReadDir(victim)
	if rerr != nil {
		t.Fatalf("чтение каталога жертвы: %v", rerr)
	}
	if len(entries) != 0 {
		names := make([]string, len(entries))
		for i, e := range entries {
			names[i] = e.Name()
		}
		t.Fatalf("в чужом каталоге появились файлы: %v", names)
	}
}
