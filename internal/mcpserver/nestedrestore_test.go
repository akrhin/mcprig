package mcpserver

// Внутренний набор режет ответ своим truncateResult на 1 МиБ раньше внешнего.
// Внешний обязан забрать полный ответ из выгрузки внутреннего набора и
// положить его в свою: иначе хвост теряется, а маркер ведёт в чужую выгрузку.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/platform"
	"github.com/akrhin/mcprig/internal/toolout"
)

// 2 МиБ от ребёнка: внутренний набор усекает до 1 МиБ со своим маркером,
// внешний восстанавливает полный ответ и режет его один раз — маркер клиента
// ведёт в дамп внешнего набора, где лежат все 2 МиБ.
func TestNestedRestoreFullAnswer(t *testing.T) {
	dir := t.TempDir()
	dumpDir(t, dir)
	const tail = "уникальный-хвост-2МиБ"
	full := strings.Repeat("x", 2<<20-len(tail)) + tail

	f := newNestedFixture(t)
	f.tools["big"] = []nestedToolSpec{{name: "big", text: full}}
	inner := newNestedInner(t, []*config.Server{stdio("big")}, f)
	f.sets["infra"] = inner
	outer := newNestedOuter(t, &config.Config{Servers: []*config.Server{stdio("infra")}}, f)
	cs := clientFor(t, outer.Server())

	res := call(t, cs, "invoke_command", map[string]any{"server": "infra/big", "command_name": "big"})
	path := dumpPath(t, resultText(t, res))
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("клиентский дамп: %v", err)
	}
	if len(data) != len(full) || !strings.HasSuffix(string(data), tail) {
		t.Fatalf("клиентский дамп не равен полному ответу: %d байт, хвост %q", len(data), tailOf(data))
	}
	// Внутренний дамп полного ответа и внешний — оба целые.
	dumps, err := filepath.Glob(filepath.Join(dir, "*.txt"))
	if err != nil || len(dumps) != 2 {
		t.Fatalf("дампов %d, ожидалось 2: %v", len(dumps), err)
	}
	for _, d := range dumps {
		body, err := os.ReadFile(d)
		if err != nil || !strings.HasSuffix(string(body), tail) {
			t.Fatalf("дамп %s без хвоста полного ответа: %v", d, err)
		}
	}
}

// Ответ под внутренним пределом восстановление не запускает: клиент получает
// ровно то, что отдал ребёнок, и один внешний дамп.
func TestNestedSmallAnswerNotRestored(t *testing.T) {
	dir := t.TempDir()
	dumpDir(t, dir)
	const tail = "малый-хвост"
	full := strings.Repeat("y", 500<<10-len(tail)) + tail

	f := newNestedFixture(t)
	f.tools["big"] = []nestedToolSpec{{name: "big", text: full}}
	inner := newNestedInner(t, []*config.Server{stdio("big")}, f)
	f.sets["infra"] = inner
	outer := newNestedOuter(t, &config.Config{Servers: []*config.Server{stdio("infra")}}, f)
	cs := clientFor(t, outer.Server())

	res := call(t, cs, "invoke_command", map[string]any{"server": "infra/big", "command_name": "big"})
	data, err := os.ReadFile(dumpPath(t, resultText(t, res)))
	if err != nil {
		t.Fatalf("клиентский дамп: %v", err)
	}
	if string(data) != full {
		t.Fatalf("дамп %d байт, ожидался ответ ребенка %d байт", len(data), len(full))
	}
	if dumps, _ := filepath.Glob(filepath.Join(dir, "*.txt")); len(dumps) != 1 {
		t.Fatalf("дампов %d, ожидался один внешний", len(dumps))
	}
}

// Локальный дамп выгрузки внутреннего набора: имя по форме createToolOut,
// владелец — AnonymousOwner (stdio-вызов ключа не несёт), токен — в .owner и ?t=.
func TestRestoreNestedAnswerLocal(t *testing.T) {
	dir := t.TempDir()
	dumpDir(t, dir)
	const name = "0123456789abcdef"
	const token = "3c7e9a1b5d2f4e6a8c0b1d3f5a7e9c2d"
	path := filepath.Join(dir, name+".txt")
	if err := os.WriteFile(path, []byte("полный ответ"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(toolout.OwnerPath(path), []byte(toolout.AnonymousOwner+" "+token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	text := "голова\n[обрезано: 6 из 12 байт, полный ответ — " + path + "?t=" + token + "]"
	res := (&Manager{}).restoreNestedAnswer(context.Background(), newEntry(stdio("inner")),
		&mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}})
	if got := resultText(t, res); got != "полный ответ" {
		t.Fatalf("восстановлено %q", got)
	}
}

// Сырой срез ответа, у которого был structuredContent: внутренний набор
// дописывает после маркера строку-пояснение. Ссылка обязана извлечься, а
// локальный дамп — восстановиться, иначе честная пометка врёт про недоступность.
func TestRestoreNestedAnswerRawStructuredSuffix(t *testing.T) {
	dir := t.TempDir()
	dumpDir(t, dir)
	const name = "0123456789abcdef"
	const token = "3c7e9a1b5d2f4e6a8c0b1d3f5a7e9c2d"
	path := filepath.Join(dir, name+".txt")
	if err := os.WriteFile(path, []byte("полный ответ"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(toolout.OwnerPath(path), []byte(toolout.AnonymousOwner+" "+token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	text := "голова\n[обрезано: 6 из 12 байт, полный ответ — " + path + "?t=" + token + "]" + structuredCutNote
	res := (&Manager{}).restoreNestedAnswer(context.Background(), newEntry(stdio("inner")),
		&mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}})
	if got := resultText(t, res); got != "полный ответ" {
		t.Fatalf("восстановлено %q", got)
	}
}

// HTTP-выгрузка внутреннего набора: GET по адресу конфига с его заголовками,
// host закреплён. Тот же ключ, которым внешний набор ходит в этот набор.
func TestRestoreNestedAnswerHTTP(t *testing.T) {
	const name = "0123456789abcdef"
	const token = "3c7e9a1b5d2f4e6a8c0b1d3f5a7e9c2d"
	const full = "полный ответ из HTTP-набора"
	var gotAuth, gotToken string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/tool-out/"+name || r.URL.Query().Get("t") != token {
			http.NotFound(w, r)
			return
		}
		gotToken = r.URL.Query().Get("t")
		gotAuth = r.Header.Get("Authorization")
		_, _ = io.WriteString(w, full)
	}))
	defer ts.Close()

	e := newEntry(&config.Server{
		Name: "inner", Transport: config.TransportHTTP, URL: ts.URL, Enabled: true,
		Headers: map[string]string{"Authorization": "Bearer inner-key"},
	})
	text := `{"data":1,"_truncated":"ответ усечён: 20 байт, полный ответ — /tool-out/` + name +
		`?t=` + token + `"}`
	res := (&Manager{}).restoreNestedAnswer(context.Background(), e,
		&mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}})
	if got := resultText(t, res); got != full {
		t.Fatalf("восстановлено %q", got)
	}
	if gotAuth != "Bearer inner-key" {
		t.Fatalf("GET /tool-out без ключа набора: %q", gotAuth)
	}
	if gotToken != token {
		t.Fatalf("GET /tool-out без токена выгрузки: %q", gotToken)
	}
}

// HTTP-выгрузка приходит и абсолютным адресом: набор на своём порту пишет его
// в маркер. Хост из маркера — не довод: GET идёт по адресу из конфига, поэтому
// чужой хост в тексте ответа не превращает восстановление в запрос наружу.
func TestRestoreNestedAnswerHTTPAbsoluteMarker(t *testing.T) {
	const name = "0123456789abcdef"
	const token = "3c7e9a1b5d2f4e6a8c0b1d3f5a7e9c2d"
	const full = "полный ответ из HTTP-набора"
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/tool-out/"+name || r.URL.Query().Get("t") != token {
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, full)
	}))
	defer ts.Close()

	e := newEntry(&config.Server{Name: "inner", Transport: config.TransportHTTP, URL: ts.URL, Enabled: true})
	text := `{"data":1,"_truncated":"ответ усечён: 20 байт, полный ответ — http://192.0.2.99:9220/tool-out/` +
		name + `?t=` + token + `"}`
	res := (&Manager{}).restoreNestedAnswer(context.Background(), e,
		&mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}})
	if got := resultText(t, res); got != full {
		t.Fatalf("восстановлено %q", got)
	}
}

// Абсолютный URL не с /tool-out/ — не выгрузка: ссылку не превращаем в
// локальный путь и не ходим по ней.
func TestRestoreNestedAnswerForeignAbsoluteRef(t *testing.T) {
	e := newEntry(&config.Server{Name: "inner", Transport: config.TransportHTTP, URL: "http://192.0.2.99:9220/mcp", Enabled: true})
	text := `{"_truncated":"ответ усечён: 3 байт, полный ответ — http://192.0.2.99:9220/steal"}`
	res := (&Manager{}).restoreNestedAnswer(context.Background(), e,
		&mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}})
	out := resultText(t, res)
	if !strings.Contains(out, "маркер не называет выгрузку набора") {
		t.Fatalf("чужой абсолютный адрес: %q", out)
	}
}

// Недоступный или битый REF не валит вызов: усечённый текст остаётся, ложная
// подсказка заменяется честной пометкой, JSON остаётся валидным.
func TestRestoreNestedAnswerUnavailableRef(t *testing.T) {
	dir := t.TempDir()
	dumpDir(t, dir)
	e := newEntry(stdio("inner"))
	missing := filepath.Join(dir, "0123456789abcdef.txt")
	cases := []struct {
		name string
		text string
		want string
	}{
		{
			"json missing file",
			`{"a":1,"_truncated":` + jsonString(t, "ответ усечён: 10 байт, полный ответ — "+missing) + `}`,
			"полный ответ внутреннего набора недоступен",
		},
		{
			"raw missing file",
			"голова\n[обрезано: 10 из 20 байт, полный ответ — " + missing + "]",
			"не найдена",
		},
		{
			"crafted path",
			`{"_truncated":"ответ усечён: 1 байт, полный ответ — /etc/passwd"}`,
			"маркер не называет выгрузку набора",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res := (&Manager{}).restoreNestedAnswer(context.Background(), e,
				&mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: c.text}}})
			out := resultText(t, res)
			if res.StructuredContent != nil {
				t.Fatalf("text-only ответ получил StructuredContent: %#v", res.StructuredContent)
			}
			if !strings.Contains(out, c.want) {
				t.Fatalf("нет пометки %q: %q", c.want, out)
			}
			if strings.Contains(out, "root:") {
				t.Fatalf("крафченый маркер прочитал чужой файл: %q", out)
			}
			if json.Valid([]byte(c.text)) && !json.Valid([]byte(out)) {
				t.Fatalf("пометка сломала JSON: %q", out)
			}
		})
	}
}

// Чужой ключ — не наш дамп: файл с валидным именем, но чужим .owner не
// отдаётся, и вызов не падает.
func TestRestoreNestedAnswerForeignOwner(t *testing.T) {
	dir := t.TempDir()
	dumpDir(t, dir)
	const name = "0123456789abcdef"
	path := filepath.Join(dir, name+".txt")
	if err := os.WriteFile(path, []byte("секрет"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(toolout.OwnerPath(path), []byte("deadbeef\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	text := `{"_truncated":` + jsonString(t, "ответ усечён: 3 байт, полный ответ — "+path) + `}`
	res := (&Manager{}).restoreNestedAnswer(context.Background(), newEntry(stdio("inner")),
		&mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}})
	out := resultText(t, res)
	if !strings.Contains(out, "принадлежит другому ключу") || strings.Contains(out, "секрет") {
		t.Fatalf("чужой дамп: %q", out)
	}
}

// HTTP-отказ (410) — честная пометка, вызов жив.
func TestRestoreNestedAnswerHTTPGone(t *testing.T) {
	const token = "3c7e9a1b5d2f4e6a8c0b1d3f5a7e9c2d"
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "полный ответ больше не хранится", http.StatusGone)
	}))
	defer ts.Close()
	e := newEntry(&config.Server{Name: "inner", Transport: config.TransportHTTP, URL: ts.URL, Enabled: true})
	text := `{"_truncated":"ответ усечён: 20 байт, полный ответ — /tool-out/0123456789abcdef?t=` + token + `"}`
	res := (&Manager{}).restoreNestedAnswer(context.Background(), e,
		&mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}})
	out := resultText(t, res)
	if !strings.Contains(out, "полный ответ внутреннего набора недоступен: запрос выгрузки внутреннего набора: HTTP 410") {
		t.Fatalf("нет честной пометки: %q", out)
	}
	for _, leak := range []string{"?t=", token, ts.URL, "127.0.0.1", "/tool-out", "0123456789abcdef"} {
		if strings.Contains(out, leak) {
			t.Fatalf("клиентский текст раскрывает %q: %q", leak, out)
		}
	}
	if !json.Valid([]byte(out)) {
		t.Fatalf("пометка сломала JSON: %q", out)
	}
}

func tailOf(data []byte) string {
	if len(data) < 32 {
		return string(data)
	}
	return string(data[len(data)-32:])
}

// Усечённая ошибка восстанавливается как успех: внутренний truncateResult
// режет и isError-ответ, а его маркер ведёт в недоступную клиенту выгрузку.
// Клиент обязан получить isError и свой полный дамп, а не ~1 МиБ чужого среза.
func TestNestedRestoreErrorAnswerFull(t *testing.T) {
	dir := t.TempDir()
	dumpDir(t, dir)
	const tail = "уникальный-хвост-ошибки-2МиБ"
	full := strings.Repeat("e", 2<<20-len(tail)) + tail

	f := newNestedFixture(t)
	f.tools["big"] = []nestedToolSpec{{name: "big", text: full, isError: true}}
	inner := newNestedInner(t, []*config.Server{stdio("big")}, f)
	f.sets["infra"] = inner
	outer := newNestedOuter(t, &config.Config{Servers: []*config.Server{stdio("infra")}}, f)
	cs := clientFor(t, outer.Server())

	res := call(t, cs, "invoke_command", map[string]any{"server": "infra/big", "command_name": "big"})
	if !res.IsError {
		t.Fatalf("ответ ребёнка потерял isError: %q", tailOf([]byte(resultText(t, res))))
	}
	path := dumpPath(t, resultText(t, res))
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("клиентский дамп: %v", err)
	}
	if len(data) != len(full) || !strings.HasSuffix(string(data), tail) {
		t.Fatalf("клиентский дамп не равен полному ответу: %d байт, хвост %q", len(data), tailOf(data))
	}
	// Маркер клиента — выгрузка внешнего набора: своё имя, а не срез с маркером
	// внутреннего набора и не честная пометка о недоступности.
	base := filepath.Base(path)
	if !strings.HasSuffix(base, ".txt") || !isDumpName(strings.TrimSuffix(base, ".txt")) {
		t.Fatalf("маркер клиента не называет выгрузку набора: %q", path)
	}
	if out := resultText(t, res); strings.Contains(out, "недоступен") {
		t.Fatalf("клиент получил пометку о недоступности вместо ответа: %q", tailOf([]byte(out)))
	}
}

// Локальная выгрузка в маркере привязана к записи, которая её создала:
// локальный путь читается только у stdio-набора, а ?t=<token> обязан совпасть
// со вторым полем .owner. Иначе полу-доверенный HTTP-набор крафченым маркером
// прочитал бы любой анонимный дамп на этом хосте.
func TestNestedLocalDumpBoundToRecordingEntry(t *testing.T) {
	const name = "0123456789abcdef"
	writeDump := func(t *testing.T, body, owner string) string {
		t.Helper()
		dir := t.TempDir()
		dumpDir(t, dir)
		path := filepath.Join(dir, name+".txt")
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(toolout.OwnerPath(path), []byte(owner+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	restore := func(t *testing.T, srv *config.Server, ref string) string {
		t.Helper()
		text := `{"_truncated":` + jsonString(t, "ответ усечён: 3 байт, полный ответ — "+ref) + `}`
		res := (&Manager{}).restoreNestedAnswer(context.Background(), newEntry(srv),
			&mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}})
		return resultText(t, res)
	}

	t.Run("HTTP entry refuses a local marker", func(t *testing.T) {
		const body = "локальный-секрет"
		path := writeDump(t, body, toolout.AnonymousOwner+" 3c7e9a1b5d2f4e6a8c0b1d3f5a7e9c2d")
		e := &config.Server{Name: "inner", Transport: config.TransportHTTP, URL: "http://192.0.2.1", Enabled: true}
		out := restore(t, e, path)
		if strings.Contains(out, body) {
			t.Fatalf("HTTP-набор прочитал локальную выгрузку: %q", out)
		}
		if !strings.Contains(out, "полный ответ внутреннего набора недоступен") {
			t.Fatalf("нет честной пометки: %q", out)
		}
	})

	t.Run("stdio entry with a foreign token", func(t *testing.T) {
		const body = "чужой-секрет"
		path := writeDump(t, body, toolout.AnonymousOwner+" owner-token")
		out := restore(t, stdio("inner"), path+"?t=foreign-token")
		if strings.Contains(out, body) {
			t.Fatalf("чужой токен прочитал выгрузку: %q", out)
		}
		if !strings.Contains(out, "токен выгрузки не совпадает") {
			t.Fatalf("нет отказа по токену: %q", out)
		}
	})
}

// jsonString — JSON-строка для путей с обратными слэшами Windows.
func jsonString(t *testing.T, s string) string {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// MCP-05: локальный маркер не выводит за tool-out этого процесса — путь в
// чужом каталоге (с валидным именем) отклоняется, даже если .owner совпадает.
func TestRestoreNestedLocalRejectsPathOutsideToolOut(t *testing.T) {
	dir := t.TempDir()
	dumpDir(t, dir)
	const name = "0123456789abcdef"
	const token = "3c7e9a1b5d2f4e6a8c0b1d3f5a7e9c2d"
	outside := filepath.Join(t.TempDir(), name+".txt")
	if err := os.WriteFile(outside, []byte("чужой секрет"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(toolout.OwnerPath(outside), []byte(toolout.AnonymousOwner+" "+token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	text := `{"_truncated":` + jsonString(t, "ответ усечён: 3 байт, полный ответ — "+outside+"?t="+token) + `}`
	res := (&Manager{}).restoreNestedAnswer(context.Background(), newEntry(stdio("inner")),
		&mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}})
	out := resultText(t, res)
	if strings.Contains(out, "чужой секрет") {
		t.Fatalf("маркер прочитал файл вне tool-out: %q", out)
	}
	if !strings.Contains(out, "маркер не называет выгрузку набора") {
		t.Fatalf("нет отказа по пути: %q", out)
	}
}

// MCP-05: токен обязателен всегда: отсутствие ?t= не отключает сверку с .owner.
func TestRestoreNestedLocalRequiresToken(t *testing.T) {
	dir := t.TempDir()
	dumpDir(t, dir)
	const name = "0123456789abcdef"
	const token = "3c7e9a1b5d2f4e6a8c0b1d3f5a7e9c2d"
	path := filepath.Join(dir, name+".txt")
	if err := os.WriteFile(path, []byte("полный ответ"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(toolout.OwnerPath(path), []byte(toolout.AnonymousOwner+" "+token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	text := `{"_truncated":` + jsonString(t, "ответ усечён: 6 байт, полный ответ — "+path) + `}`
	res := (&Manager{}).restoreNestedAnswer(context.Background(), newEntry(stdio("inner")),
		&mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}})
	out := resultText(t, res)
	if strings.Contains(out, "полный ответ") && !strings.Contains(out, "недоступен") {
		t.Fatalf("выгрузка прочитана без токена: %q", out)
	}
	if !strings.Contains(out, "токен выгрузки не совпадает") {
		t.Fatalf("нет отказа по токену: %q", out)
	}
}

// MCP-05: симлинк в tool-out с валидным именем не должен открыть файл жертвы.
func TestRestoreNestedLocalRejectsSymlinkDump(t *testing.T) {
	dir := t.TempDir()
	dumpDir(t, dir)
	const name = "0123456789abcdef"
	const token = "3c7e9a1b5d2f4e6a8c0b1d3f5a7e9c2d"
	victim := filepath.Join(t.TempDir(), "victim.txt")
	if err := os.WriteFile(victim, []byte("секрет жертвы"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, name+".txt")
	if err := os.Symlink(victim, link); err != nil {
		t.Skipf("symlink: %v", err)
	}
	if err := os.WriteFile(toolout.OwnerPath(link), []byte(toolout.AnonymousOwner+" "+token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	text := `{"_truncated":` + jsonString(t, "ответ усечён: 3 байт, полный ответ — "+link+"?t="+token) + `}`
	res := (&Manager{}).restoreNestedAnswer(context.Background(), newEntry(stdio("inner")),
		&mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}})
	out := resultText(t, res)
	if strings.Contains(out, "секрет жертвы") {
		t.Fatalf("симлинк выгрузки прочитал чужой файл: %q", out)
	}
}

func setDefaultStateHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	if runtime.GOOS == "windows" {
		t.Setenv("LOCALAPPDATA", home)
	} else {
		t.Setenv("XDG_STATE_HOME", home)
	}
	return platform.DefaultStateDir()
}

// B2: панельный деплой даёт внешнему набору MCPRIG_DATA_DIR=<data>/sets/<id>,
// а вложенный stdio-процесс MCPRIG_* не наследует и пишет выгрузку в
// DefaultStateDir/tool-out. Восстановление обязано читать этот второй
// доверенный корень, а не деградировать в пометку.
func TestRestoreNestedLocalFromDefaultStateDir(t *testing.T) {
	dataDir := t.TempDir()
	t.Setenv("MCPRIG_DATA_DIR", filepath.Join(dataDir, "sets", "s1"))
	stateDir := setDefaultStateHome(t)
	const name = "0123456789abcdef"
	const token = "3c7e9a1b5d2f4e6a8c0b1d3f5a7e9c2d"
	dir := toolout.Dir(stateDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name+".txt")
	if err := os.WriteFile(path, []byte("полный ответ вложенного stdio"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(toolout.OwnerPath(path), []byte(toolout.AnonymousOwner+" "+token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	text := `{"_truncated":` + jsonString(t, "ответ усечён: 12 байт, полный ответ — "+path+"?t="+token) + `}`
	res := (&Manager{}).restoreNestedAnswer(context.Background(), newEntry(stdio("inner")),
		&mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}})
	if got := resultText(t, res); got != "полный ответ вложенного stdio" {
		t.Fatalf("restore из DefaultStateDir/tool-out не сработал: %q", got)
	}
}

// B2: второй корень принимает только реальный каталог текущего пользователя с
// безопасными правами и прямой обычный файл; симлинки, чужой/соседский
// каталог и маркер без токена по-прежнему отклоняются.
func TestRestoreNestedLocalStateDirRejectsUnsafe(t *testing.T) {
	const name = "0123456789abcdef"
	const token = "3c7e9a1b5d2f4e6a8c0b1d3f5a7e9c2d"
	writeDump := func(t *testing.T, dir, body string) string {
		t.Helper()
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, name+".txt")
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(toolout.OwnerPath(path), []byte(toolout.AnonymousOwner+" "+token+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	restore := func(ref string) string {
		text := `{"_truncated":` + jsonString(t, "ответ усечён: 3 байт, полный ответ — "+ref) + `}`
		res := (&Manager{}).restoreNestedAnswer(context.Background(), newEntry(stdio("inner")),
			&mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}})
		return resultText(t, res)
	}

	t.Run("symlink file in state root", func(t *testing.T) {
		t.Setenv("MCPRIG_DATA_DIR", "")
		stateDir := setDefaultStateHome(t)
		dir := toolout.Dir(stateDir)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		victim := filepath.Join(t.TempDir(), "victim.txt")
		if err := os.WriteFile(victim, []byte("секрет жертвы"), 0o600); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(dir, name+".txt")
		if err := os.Symlink(victim, link); err != nil {
			t.Skipf("symlink: %v", err)
		}
		if err := os.WriteFile(toolout.OwnerPath(link), []byte(toolout.AnonymousOwner+" "+token+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if out := restore(link + "?t=" + token); strings.Contains(out, "секрет жертвы") {
			t.Fatalf("симлинк в DefaultStateDir/tool-out прочитал жертву: %q", out)
		}
	})

	t.Run("symlink state root", func(t *testing.T) {
		t.Setenv("MCPRIG_DATA_DIR", "")
		stateDir := setDefaultStateHome(t)
		if err := os.MkdirAll(stateDir, 0o700); err != nil {
			t.Fatal(err)
		}
		victimDir := t.TempDir()
		path := writeDump(t, victimDir, "секрет жертвы")
		if err := os.Symlink(victimDir, toolout.Dir(stateDir)); err != nil {
			t.Skipf("symlink: %v", err)
		}
		if out := restore(path + "?t=" + token); strings.Contains(out, "секрет жертвы") {
			t.Fatalf("symlink-корень прочитал жертву: %q", out)
		}
	})

	t.Run("sibling set tool-out", func(t *testing.T) {
		dataDir := t.TempDir()
		t.Setenv("MCPRIG_DATA_DIR", filepath.Join(dataDir, "sets", "s1"))
		_ = setDefaultStateHome(t)
		path := writeDump(t, filepath.Join(dataDir, "sets", "s2", "tool-out"), "секрет соседа")
		out := restore(path + "?t=" + token)
		if strings.Contains(out, "секрет соседа") || !strings.Contains(out, "маркер не называет выгрузку набора") {
			t.Fatalf("соседский tool-out не отклонён: %q", out)
		}
	})

	t.Run("missing token", func(t *testing.T) {
		t.Setenv("MCPRIG_DATA_DIR", "")
		stateDir := setDefaultStateHome(t)
		path := writeDump(t, toolout.Dir(stateDir), "полный ответ")
		out := restore(path)
		if strings.Contains(out, "полный ответ") && !strings.Contains(out, "недоступен") {
			t.Fatalf("выгрузка без токена прочитана: %q", out)
		}
		if !strings.Contains(out, "токен выгрузки не совпадает") {
			t.Fatalf("нет отказа по токену: %q", out)
		}
	})

	t.Run("insecure state root perms", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("unix permission bits")
		}
		t.Setenv("MCPRIG_DATA_DIR", "")
		stateDir := setDefaultStateHome(t)
		dir := toolout.Dir(stateDir)
		path := writeDump(t, dir, "полный ответ")
		if err := os.Chmod(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		out := restore(path + "?t=" + token)
		if strings.Contains(out, "полный ответ") && !strings.Contains(out, "недоступен") {
			t.Fatalf("каталог с правами 0755 принят: %q", out)
		}
	})
}

// Structured-ответ внутреннего набора: _mcprig_truncated.ref ведёт на
// локальный stdio-дамп; внешний набор возвращает полную структуру и её
// компактный JSON в Content, сохраняя IsError и Meta.
func TestRestoreNestedAnswerStructuredLocal(t *testing.T) {
	dir := t.TempDir()
	dumpDir(t, dir)
	const name = "0123456789abcdef"
	const token = "3c7e9a1b5d2f4e6a8c0b1d3f5a7e9c2d"
	path := filepath.Join(dir, name+".txt")
	const full = `{"big":9007199254740993,"items":["alpha","beta"],"message":"ok"}`
	if err := os.WriteFile(path, []byte(full), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(toolout.OwnerPath(path), []byte(toolout.AnonymousOwner+" "+token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	orig := map[string]any{
		"big":     json.Number("9007199254740993"),
		"items":   []any{"alpha", "beta"},
		"message": "ok",
	}
	truncated := cloneShallowMap(orig)
	truncated["_mcprig_truncated"] = map[string]any{
		"original_bytes": len(full),
		"returned_items": 0,
		"total_items":    2,
		"ref":            path + "?t=" + token,
		"local_path":     path,
	}
	res := (&Manager{}).restoreNestedAnswer(context.Background(), newEntry(stdio("inner")),
		&mcp.CallToolResult{
			IsError:           true,
			Meta:              mcp.Meta{"trace": "keep"},
			StructuredContent: truncated,
			Content:           []mcp.Content{&mcp.TextContent{Text: `{"message":"truncated"}`}},
		})
	if res.IsError != true || res.Meta["trace"] != "keep" {
		t.Fatalf("IsError/Meta потеряны: %+v", res)
	}
	root, ok := res.StructuredContent.(map[string]any)
	if !ok || len(root) != 3 {
		t.Fatalf("StructuredContent: %#v", res.StructuredContent)
	}
	if _, exists := root["_mcprig_truncated"]; exists {
		t.Fatalf("внутренний _mcprig_truncated остался: %v", root)
	}
	if !sameJSON(t, root, orig) {
		t.Fatalf("восстановленная структура не равна оригиналу: %s", compactJSON(t, root))
	}
	content := resultText(t, res)
	if !json.Valid([]byte(content)) || !sameJSON(t, decodeNumberJSON(t, []byte(content)), root) {
		t.Fatalf("Content не равен StructuredContent: %s", content)
	}
}

// Ветка C внутреннего усечения: крупный Content урезан текстом (маркер
// ведёт к дампу), а StructuredContent — маленький объект без
// _mcprig_truncated. Восстановление обязано идти по текстовому маркеру и
// сохранять структуру, IsError и Meta.
func TestRestoreNestedAnswerBranchCTextMarkerWithStructured(t *testing.T) {
	dir := t.TempDir()
	dumpDir(t, dir)
	const name = "0123456789abcdef"
	const token = "3c7e9a1b5d2f4e6a8c0b1d3f5a7e9c2d"
	path := filepath.Join(dir, name+".txt")
	full := "голова" + strings.Repeat("x", 200000) + "TAIL"
	if err := os.WriteFile(path, []byte(full), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(toolout.OwnerPath(path), []byte(toolout.AnonymousOwner+" "+token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	text := "голова\n[обрезано: 200000 из 200000 байт, локальный файл — " + path + ", полный ответ — " + path + "?t=" + token + "]"
	structured := map[string]any{"ok": true}
	res := &mcp.CallToolResult{
		IsError:           true,
		Meta:              mcp.Meta{"trace": "keep"},
		Content:           []mcp.Content{&mcp.TextContent{Text: text}},
		StructuredContent: structured,
	}
	out := (&Manager{}).restoreNestedAnswer(context.Background(), newEntry(stdio("inner")), res)
	if got := resultText(t, out); got != full {
		t.Fatalf("восстановлено %d байт, ждали полный %d", len(got), len(full))
	}
	if !sameJSON(t, out.StructuredContent, map[string]any{"ok": true}) {
		t.Fatalf("StructuredContent ветки C изменён: %#v", out.StructuredContent)
	}
	if root, ok := out.StructuredContent.(map[string]any); !ok || len(root) != 1 {
		t.Fatalf("в StructuredContent появились лишние поля: %#v", out.StructuredContent)
	}
	if !out.IsError || out.Meta["trace"] != "keep" {
		t.Fatalf("IsError/Meta потеряны: %+v", out)
	}
	if resultText(t, res) != text || !sameJSON(t, res.StructuredContent, structured) {
		t.Fatal("исходный ответ мутирован")
	}
}

// Ветка C при недоступном дампе: структура и флаги целы, к тексту дописана
// пометка; replaceResultText/annotateNestedCut не обнуляют StructuredContent.
func TestRestoreNestedAnswerBranchCUnavailablePreservesStructured(t *testing.T) {
	const token = "3c7e9a1b5d2f4e6a8c0b1d3f5a7e9c2d"
	text := "голова\n[обрезано: 6 из 12 байт, полный ответ — /tool-out/0123456789abcdef?t=" + token + "]"
	res := &mcp.CallToolResult{
		IsError:           true,
		Meta:              mcp.Meta{"trace": "keep"},
		Content:           []mcp.Content{&mcp.TextContent{Text: text}},
		StructuredContent: map[string]any{"ok": true},
	}
	out := (&Manager{}).restoreNestedAnswer(context.Background(), newEntry(stdio("inner")), res)
	got := resultText(t, out)
	stripped := "голова\n[обрезано: 6 из 12 байт, полный ответ — " + nestedHiddenRef + "]"
	wantPrefix := stripped + "\n[полный ответ внутреннего набора недоступен: "
	if !strings.HasPrefix(got, wantPrefix) || !strings.HasSuffix(got, "]") {
		t.Fatalf("пометка недоступности: %q", got)
	}
	if strings.Contains(got, "?t=") || strings.Contains(got, token) || strings.Contains(got, "/tool-out/") || strings.Contains(got, "0123456789abcdef") {
		t.Fatalf("адрес/токен выгрузки утёк в ветку C: %q", got)
	}
	if !strings.Contains(got, "токен выгрузки убран") {
		t.Fatalf("note не объясняет судьбу токена: %q", got)
	}
	if !sameJSON(t, out.StructuredContent, map[string]any{"ok": true}) {
		t.Fatalf("StructuredContent потерян/изменён: %#v", out.StructuredContent)
	}
	if root, ok := out.StructuredContent.(map[string]any); !ok || len(root) != 1 {
		t.Fatalf("в StructuredContent появились лишние поля: %#v", out.StructuredContent)
	}
	if !out.IsError || out.Meta["trace"] != "keep" {
		t.Fatalf("IsError/Meta потеряны: %+v", out)
	}
	if resultText(t, res) != text || !sameJSON(t, res.StructuredContent, map[string]any{"ok": true}) {
		t.Fatal("исходный ответ мутирован")
	}
}

// Текст без маркера (невалидный JSON или чужой _mcprig_truncated) при
// StructuredContent != nil и text-only не инициирует восстановление.
func TestRestoreNestedAnswerTextWithoutMarkerUnchanged(t *testing.T) {
	raw := `{"data":"keep","_mcprig_truncated":{"original_bytes":10,"returned_items":0,"total_items":1,"ref":"/tool-out/0123456789abcdef?t=3c7e9a1b5d2f4e6a8c0b1d3f5a7e9c2d"}}`
	for _, tc := range []struct {
		name       string
		text       string
		structured any
	}{
		{"invalid json with structured", "{not-json", map[string]any{"ok": true}},
		{"foreign truncated json with structured", raw, map[string]any{"ok": true}},
		{"foreign truncated json text only", raw, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := &mcp.CallToolResult{
				IsError:           true,
				Meta:              mcp.Meta{"trace": "keep"},
				Content:           []mcp.Content{&mcp.TextContent{Text: tc.text}},
				StructuredContent: tc.structured,
			}
			out := (&Manager{}).restoreNestedAnswer(context.Background(), newEntry(stdio("inner")), res)
			if out != res || resultText(t, out) != tc.text {
				t.Fatalf("ответ без маркера изменён: %+v", out)
			}
			if tc.structured != nil && !sameJSON(t, out.StructuredContent, tc.structured) {
				t.Fatalf("StructuredContent изменён: %#v", out.StructuredContent)
			}
		})
	}
}

// Structured-ответ с полным маркером _mcprig_truncated в самом
// StructuredContent: HTTP test-server отдаёт полный compact JSON, внешний
// набор возвращает полную структуру, Content равен её компактному JSON,
// IsError/Meta целы.
func TestRestoreNestedAnswerStructuredHTTP(t *testing.T) {
	const name = "0123456789abcdef"
	const token = "3c7e9a1b5d2f4e6a8c0b1d3f5a7e9c2d"
	const full = `{"items":[1,2,3],"message":"ok"}`
	var gotAuth, gotToken string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/tool-out/"+name || r.URL.Query().Get("t") != token {
			http.NotFound(w, r)
			return
		}
		gotAuth = r.Header.Get("Authorization")
		gotToken = r.URL.Query().Get("t")
		_, _ = io.WriteString(w, full)
	}))
	defer ts.Close()
	e := newEntry(&config.Server{
		Name: "inner", Transport: config.TransportHTTP, URL: ts.URL, Enabled: true,
		Headers: map[string]string{"Authorization": "Bearer inner-key"},
	})
	res := &mcp.CallToolResult{
		IsError: true,
		Meta:    mcp.Meta{"trace": "keep"},
		StructuredContent: map[string]any{
			"items": []any{},
			"_mcprig_truncated": map[string]any{
				"original_bytes": len(full),
				"returned_items": 0,
				"total_items":    3,
				"ref":            ts.URL + "/tool-out/" + name + "?t=" + token,
			},
		},
		Content: []mcp.Content{&mcp.TextContent{Text: `{"items":[]}`}},
	}
	out := (&Manager{}).restoreNestedAnswer(context.Background(), e, res)
	if !out.IsError || out.Meta["trace"] != "keep" {
		t.Fatalf("IsError/Meta потеряны: %+v", out)
	}
	root, ok := out.StructuredContent.(map[string]any)
	if !ok || root["message"] != "ok" {
		t.Fatalf("StructuredContent: %#v", out.StructuredContent)
	}
	if _, exists := root["_mcprig_truncated"]; exists {
		t.Fatalf("внутренний _mcprig_truncated остался: %#v", root)
	}
	items, ok := root["items"].([]any)
	if !ok || len(items) != 3 {
		t.Fatalf("items: %#v", root["items"])
	}
	content := resultText(t, out)
	if !json.Valid([]byte(content)) || !sameJSON(t, decodeNumberJSON(t, []byte(content)), root) {
		t.Fatalf("Content не равен StructuredContent: %s", content)
	}
	if gotAuth != "Bearer inner-key" || gotToken != token {
		t.Fatalf("HTTP-чтение: auth=%q token=%q", gotAuth, gotToken)
	}
}

// Text-only ответ со структурированным JSON и _mcprig_truncated в тексте, но
// без старого маркера не восстанавливается как структура: ответ не меняется,
// StructuredContent остаётся nil, HTTP-запроса нет.
func TestRestoreNestedAnswerTextOnlyStructuredMarkerUnchanged(t *testing.T) {
	const name = "0123456789abcdef"
	const token = "3c7e9a1b5d2f4e6a8c0b1d3f5a7e9c2d"
	requests := 0
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests++
		_, _ = io.WriteString(w, `{"items":[1,2,3],"message":"ok"}`)
	}))
	defer ts.Close()
	e := newEntry(&config.Server{Name: "inner", Transport: config.TransportHTTP, URL: ts.URL, Enabled: true})
	rawObject := `{"items":[],"_mcprig_truncated":{"original_bytes":30,"returned_items":0,"total_items":3,"ref":"` +
		ts.URL + `/tool-out/` + name + `?t=` + token + `"}}`
	res := &mcp.CallToolResult{
		IsError: true,
		Content: []mcp.Content{&mcp.TextContent{Text: rawObject}},
	}
	out := (&Manager{}).restoreNestedAnswer(context.Background(), e, res)
	if out != res || out.StructuredContent != nil || resultText(t, out) != rawObject {
		t.Fatalf("text-only ответ изменён: %+v", out)
	}
	if requests != 0 {
		t.Fatalf("был HTTP-запрос к выгрузке: %d", requests)
	}
}

// StructuredContent без _mcprig_truncated: маркер в Content[0].Text не
// запускает восстановление (fallback убран), ответ возвращается как есть.
func TestRestoreNestedAnswerStructuredWithoutMarkerUnchanged(t *testing.T) {
	const name = "0123456789abcdef"
	const token = "3c7e9a1b5d2f4e6a8c0b1d3f5a7e9c2d"
	requests := 0
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests++
		_, _ = io.WriteString(w, `{"items":[1,2,3],"message":"ok"}`)
	}))
	defer ts.Close()
	e := newEntry(&config.Server{Name: "inner", Transport: config.TransportHTTP, URL: ts.URL, Enabled: true})
	rawObject := `{"items":[],"_mcprig_truncated":{"original_bytes":30,"returned_items":0,"total_items":3,"ref":"` +
		ts.URL + `/tool-out/` + name + `?t=` + token + `"}}`
	res := &mcp.CallToolResult{
		IsError:           true,
		StructuredContent: map[string]any{"items": []any{}, "message": "truncated"},
		Content:           []mcp.Content{&mcp.TextContent{Text: rawObject}},
	}
	out := (&Manager{}).restoreNestedAnswer(context.Background(), e, res)
	if out != res || resultText(t, out) != rawObject {
		t.Fatalf("structured без маркера изменён: %+v", out)
	}
	if root, ok := out.StructuredContent.(map[string]any); !ok || root["message"] != "truncated" {
		t.Fatalf("StructuredContent изменён: %#v", out.StructuredContent)
	}
	if requests != 0 {
		t.Fatalf("был HTTP-запрос к выгрузке: %d", requests)
	}
}

// Недоступный/битый дамп structured-ответа: исходные ключи и метаданные
// сохраняются, в _mcprig_truncated добавляется note, Content остаётся
// валидным компактным JSON, равным StructuredContent.
func TestRestoreNestedAnswerStructuredUnavailable(t *testing.T) {
	dir := t.TempDir()
	dumpDir(t, dir)
	const name = "0123456789abcdef"
	const token = "3c7e9a1b5d2f4e6a8c0b1d3f5a7e9c2d"
	missing := filepath.Join(dir, name+".txt")
	broken := filepath.Join(dir, "fedcba9876543210.txt")
	if err := os.WriteFile(broken, []byte(`{"items":[1,2`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(toolout.OwnerPath(broken), []byte(toolout.AnonymousOwner+" "+token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		ref  string
	}{
		{"missing dump", missing + "?t=" + token},
		{"invalid json dump", broken + "?t=" + token},
	} {
		t.Run(tc.name, func(t *testing.T) {
			origMeta := map[string]any{
				"original_bytes": 100,
				"returned_items": 0,
				"total_items":    3,
				"ref":            tc.ref,
			}
			res := &mcp.CallToolResult{
				IsError: true,
				Meta:    mcp.Meta{"trace": "fail"},
				StructuredContent: map[string]any{
					"data":              map[string]any{"list": []any{}},
					"message":           "ok",
					"_mcprig_truncated": origMeta,
				},
				Content: []mcp.Content{&mcp.TextContent{Text: `{"data":{"list":[]},"message":"ok"}`}},
			}
			out := (&Manager{}).restoreNestedAnswer(context.Background(), newEntry(stdio("inner")), res)
			if !out.IsError || out.Meta["trace"] != "fail" {
				t.Fatalf("IsError/Meta потеряны: %+v", out)
			}
			root, ok := out.StructuredContent.(map[string]any)
			if !ok || root["message"] != "ok" {
				t.Fatalf("StructuredContent: %#v", out.StructuredContent)
			}
			meta, ok := root["_mcprig_truncated"].(map[string]any)
			if !ok {
				t.Fatalf("нет _mcprig_truncated: %#v", root)
			}
			note, _ := meta["note"].(string)
			if !strings.Contains(note, "полный ответ внутреннего набора недоступен") {
				t.Fatalf("note = %q", note)
			}
			for _, k := range []string{"original_bytes", "returned_items", "total_items"} {
				if !reflect.DeepEqual(meta[k], origMeta[k]) {
					t.Fatalf("метаданное %s потеряно: %v", k, meta)
				}
			}
			// Указатель внутренней выгрузки (ref) в ответе внешнего клиента не
			// остаётся: на неудачном restore он недоступен и несёт токен.
			for _, k := range []string{"ref", "local_path"} {
				if _, leaked := meta[k]; leaked {
					t.Fatalf("метаданное %s утекло после неудачного restore: %v", k, meta)
				}
			}
			content := resultText(t, out)
			if !json.Valid([]byte(content)) || !sameJSON(t, decodeNumberJSON(t, []byte(content)), root) {
				t.Fatalf("Content не равен StructuredContent: %s", content)
			}
			if _, leaked := origMeta["note"]; leaked {
				t.Fatalf("note попал в исходный маркер: %v", origMeta)
			}
			origRoot, _ := res.StructuredContent.(map[string]any)
			if _, leaked := origRoot["_mcprig_truncated"].(map[string]any)["note"]; leaked {
				t.Fatalf("аннотация мутировала исходный StructuredContent: %v", origRoot)
			}
		})
	}
}

// Сквозной structured-ответ >1 МиБ: внутренний truncateResult пишет свой дамп,
// внешний restoreNestedAnswer восстанавливает полную структуру, внешний
// truncateResult режет её один раз и пишет НОВЫЙ внешний дамп.
func TestNestedRestoreStructuredFullAnswer(t *testing.T) {
	dir := t.TempDir()
	dumpDir(t, dir)
	items := make([]any, 200)
	for i := range items {
		items[i] = strings.Repeat("s", 10000)
	}
	structured := map[string]any{"items": items, "message": "ok"}
	fullCompact := compactJSON(t, structured)
	if len(fullCompact) < 1<<20 {
		t.Fatalf("фикстура меньше 1 МиБ: %d", len(fullCompact))
	}
	f := newNestedFixture(t)
	f.tools["big"] = []nestedToolSpec{{name: "big", handler: func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{
			IsError:           true,
			Content:           []mcp.Content{&mcp.TextContent{Text: "truncated-by-inner"}},
			StructuredContent: structured,
		}, nil
	}}}
	inner := newNestedInner(t, []*config.Server{stdio("big")}, f)
	f.sets["infra"] = inner
	outer := newNestedOuter(t, &config.Config{Servers: []*config.Server{stdio("infra")}}, f)
	cs := clientFor(t, outer.Server())

	res := call(t, cs, "invoke_command", map[string]any{
		"server": "infra/big", "command_name": "big", "maxBytes": 65536,
	})
	if !res.IsError {
		t.Fatal("IsError потерян")
	}
	root, ok := res.StructuredContent.(map[string]any)
	if !ok {
		t.Fatalf("StructuredContent: %T", res.StructuredContent)
	}
	if root["message"] != "ok" {
		t.Fatalf("message = %v", root["message"])
	}
	arr, ok := root["items"].([]any)
	if !ok || len(arr) == 0 || len(arr) >= len(items) {
		t.Fatalf("items не усечён внешним: %d", len(arr))
	}
	meta, ok := root["_mcprig_truncated"].(map[string]any)
	if !ok {
		t.Fatalf("нет внешнего _mcprig_truncated: %v", root)
	}
	if got := asInt(t, meta["original_bytes"]); got != len(fullCompact) {
		t.Fatalf("outer original_bytes = %d, ждали %d", got, len(fullCompact))
	}
	if got := asInt(t, meta["total_items"]); got != len(items) {
		t.Fatalf("outer total_items = %d, ждали %d", got, len(items))
	}
	local, _ := meta["local_path"].(string)
	if local == "" || !filepath.IsAbs(local) {
		t.Fatalf("outer local_path = %q", local)
	}
	ref, _ := meta["ref"].(string)
	if !strings.HasPrefix(ref, local+"?t=") || len(dumpToken(strings.TrimPrefix(ref, local+"?"))) != 32 {
		t.Fatalf("outer ref = %q, local_path = %q", ref, local)
	}
	body, err := os.ReadFile(local)
	if err != nil || len(body) != len(fullCompact) {
		t.Fatalf("внешний дамп: err=%v len=%d (ждали %d)", err, len(body), len(fullCompact))
	}
	content := resultText(t, res)
	if !json.Valid([]byte(content)) || !sameJSON(t, decodeNumberJSON(t, []byte(content)), root) {
		t.Fatal("Content не равен StructuredContent")
	}
	dumps, err := filepath.Glob(filepath.Join(dir, "*.txt"))
	if err != nil || len(dumps) != 2 {
		t.Fatalf("дампов %d, ждали внутренний + внешний: %v", len(dumps), err)
	}
	for _, d := range dumps {
		if d == local {
			continue
		}
		// Второй дамп внутренний; его ref не должен остаться в финальном ответе.
		if strings.Contains(content, filepath.Base(d)) {
			t.Fatalf("внутренний дамп %s утёк в финальный ответ", d)
		}
	}
}

// Structured-ответ при HTTP 404/410 внутреннего дампа: структура остаётся
// объектом, в _mcprig_truncated добавляется note, Content валиден.
func TestRestoreNestedAnswerStructuredHTTPGone(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "gone", http.StatusGone)
	}))
	defer ts.Close()
	e := newEntry(&config.Server{Name: "inner", Transport: config.TransportHTTP, URL: ts.URL, Enabled: true})
	res := &mcp.CallToolResult{
		IsError: true,
		StructuredContent: map[string]any{
			"items": []any{},
			"_mcprig_truncated": map[string]any{
				"original_bytes": 50, "returned_items": 0, "total_items": 4,
				"ref": ts.URL + "/tool-out/0123456789abcdef?t=3c7e9a1b5d2f4e6a8c0b1d3f5a7e9c2d",
			},
		},
	}
	out := (&Manager{}).restoreNestedAnswer(context.Background(), e, res)
	root, ok := out.StructuredContent.(map[string]any)
	if !ok || !out.IsError {
		t.Fatalf("ответ: %+v", out)
	}
	meta, ok := root["_mcprig_truncated"].(map[string]any)
	if !ok {
		t.Fatalf("нет метаданных: %v", root)
	}
	if note, _ := meta["note"].(string); !strings.Contains(note, "полный ответ внутреннего набора недоступен") {
		t.Fatalf("note = %q", note)
	}
	text := resultText(t, out)
	if !json.Valid([]byte(text)) || !sameJSON(t, decodeNumberJSON(t, []byte(text)), root) {
		t.Fatalf("Content не равен StructuredContent: %s", text)
	}
}

// Неполная форма _mcprig_truncated (без числовых счётчиков) — не наш маркер:
// ответ возвращается как есть, без чтения выгрузки и без смены типа.
func TestRestoreNestedAnswerRejectsIncompleteTruncatedMarker(t *testing.T) {
	dir := t.TempDir()
	dumpDir(t, dir)
	const name = "0123456789abcdef"
	const token = "3c7e9a1b5d2f4e6a8c0b1d3f5a7e9c2d"
	path := filepath.Join(dir, name+".txt")
	if err := os.WriteFile(path, []byte(`{"restored":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(toolout.OwnerPath(path), []byte(toolout.AnonymousOwner+" "+token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ref := path + "?t=" + token
	cases := []struct {
		name string
		meta map[string]any
	}{
		{"only ref", map[string]any{"ref": ref}},
		{"missing original_bytes", map[string]any{"ref": ref, "returned_items": 0, "total_items": 2}},
		{"missing returned_items", map[string]any{"ref": ref, "original_bytes": 20, "total_items": 2}},
		{"missing total_items", map[string]any{"ref": ref, "original_bytes": 20, "returned_items": 0}},
		{"string counters", map[string]any{"ref": ref, "original_bytes": "20", "returned_items": 0, "total_items": 2}},
		{"negative counter", map[string]any{"ref": ref, "original_bytes": -1, "returned_items": 0, "total_items": 2}},
		{"fractional counter", map[string]any{"ref": ref, "original_bytes": 20, "returned_items": 1.5, "total_items": 2}},
		{"json.Number fraction", map[string]any{"ref": ref, "original_bytes": 20, "returned_items": json.Number("1.5"), "total_items": 2}},
		{"json.Number negative", map[string]any{"ref": ref, "original_bytes": json.Number("-1"), "returned_items": 0, "total_items": 2}},
		{"string digit", map[string]any{"ref": ref, "original_bytes": 20, "returned_items": 0, "total_items": "5"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			body := map[string]any{"data": "keep", "_mcprig_truncated": tc.meta}
			raw := compactJSON(t, body)
			res := &mcp.CallToolResult{
				IsError: true,
				Content: []mcp.Content{&mcp.TextContent{Text: raw}},
			}
			out := (&Manager{}).restoreNestedAnswer(context.Background(), newEntry(stdio("inner")), res)
			if out != res || out.StructuredContent != nil || resultText(t, out) != raw {
				t.Fatalf("неполный маркер изменён: %+v", out)
			}

			sres := &mcp.CallToolResult{
				IsError: true,
				StructuredContent: map[string]any{
					"data":              "keep",
					"_mcprig_truncated": tc.meta,
				},
				Content: []mcp.Content{&mcp.TextContent{Text: compactJSON(t, map[string]any{"data": "keep"})}},
			}
			sout := (&Manager{}).restoreNestedAnswer(context.Background(), newEntry(stdio("inner")), sres)
			if sout != sres || !sameJSON(t, sout.StructuredContent, sres.StructuredContent) {
				t.Fatalf("structured с неполным маркером изменён: %+v", sout)
			}
		})
	}
}

// Text-only ответ со старым/сырым маркером при недоступном дампе остаётся
// text-only: StructuredContent nil, в текст добавляется честная пометка.
func TestRestoreNestedAnswerTextOnlyOldMarkerUnavailable(t *testing.T) {
	dir := t.TempDir()
	dumpDir(t, dir)
	missing := filepath.Join(dir, "0123456789abcdef.txt")
	const token = "3c7e9a1b5d2f4e6a8c0b1d3f5a7e9c2d"
	text := "голова\n[обрезано: 6 из 12 байт, полный ответ — " + missing + "?t=" + token + "]"
	res := &mcp.CallToolResult{
		IsError: true,
		Meta:    mcp.Meta{"trace": "text-fail"},
		Content: []mcp.Content{&mcp.TextContent{Text: text}},
	}
	out := (&Manager{}).restoreNestedAnswer(context.Background(), newEntry(stdio("inner")), res)
	if out.StructuredContent != nil {
		t.Fatalf("text-only ответ получил StructuredContent: %#v", out.StructuredContent)
	}
	if !out.IsError || out.Meta["trace"] != "text-fail" {
		t.Fatalf("IsError/Meta потеряны: %+v", out)
	}
	got := resultText(t, out)
	if !strings.Contains(got, "полный ответ внутреннего набора недоступен") {
		t.Fatalf("нет пометки: %q", got)
	}
	if strings.Contains(got, "?t=") || strings.Contains(got, token) {
		t.Fatalf("токен выгрузки утёк в текстовый ответ: %q", got)
	}
	if !strings.Contains(got, "токен выгрузки убран") {
		t.Fatalf("note не объясняет судьбу токена: %q", got)
	}
}

// JSON-объект с _truncated строкой и JSON-массив со старым маркером: при
// недоступном restore annotateNestedCut чистит все ?t= внутри строки маркера
// и оставляет валидный JSON с note; токены не утекают.
func TestRestoreNestedAnswerAnnotateNestedCutStripsAllTokens(t *testing.T) {
	const tok1 = "11111111111111111111111111111111"
	const tok2 = "22222222222222222222222222222222"
	missing := filepath.Join(t.TempDir(), "0123456789abcdef.txt")
	mark := "ответ усечён: 6 из 12 байт; чужой URL https://example.test/data?t=" + tok1 +
		"; полный ответ — " + missing + "?t=" + tok2
	t.Run("json object _truncated string", func(t *testing.T) {
		text := `{"data":"keep","_truncated":` + jsonString(t, mark) + `}`
		res := &mcp.CallToolResult{
			IsError: true,
			Meta:    mcp.Meta{"trace": "map"},
			Content: []mcp.Content{&mcp.TextContent{Text: text}},
		}
		out := (&Manager{}).restoreNestedAnswer(context.Background(), newEntry(stdio("inner")), res)
		if out.StructuredContent != nil {
			t.Fatalf("text-only получил StructuredContent: %#v", out.StructuredContent)
		}
		got := resultText(t, out)
		if strings.Contains(got, "?t=") || strings.Contains(got, tok1) || strings.Contains(got, tok2) {
			t.Fatalf("токены выгрузки утекли: %q", got)
		}
		if !json.Valid([]byte(got)) {
			t.Fatalf("map-ветка сломала JSON: %q", got)
		}
		var parsed map[string]any
		if err := json.Unmarshal([]byte(got), &parsed); err != nil {
			t.Fatal(err)
		}
		if parsed["data"] != "keep" {
			t.Fatalf("данные ответа изменены: %#v", parsed)
		}
		gotMark, _ := parsed["_truncated"].(string)
		if !strings.Contains(gotMark, "полный ответ внутреннего набора недоступен") ||
			!strings.Contains(gotMark, "токен выгрузки убран, указатель на выгрузку внутреннего набора убран") {
			t.Fatalf("note map-ветки: %q", gotMark)
		}
		if strings.Contains(gotMark, missing) || strings.Contains(gotMark, filepath.Dir(missing)) || strings.Contains(gotMark, "0123456789abcdef") {
			t.Fatalf("map-ветка раскрыла абсолютный путь: %q", gotMark)
		}
		if resultText(t, res) != text {
			t.Fatal("исходный текст изменён")
		}
	})
	t.Run("json array old marker", func(t *testing.T) {
		raw, err := json.Marshal([]any{"keep", mark})
		if err != nil {
			t.Fatal(err)
		}
		text := string(raw)
		res := &mcp.CallToolResult{
			IsError: true,
			Content: []mcp.Content{&mcp.TextContent{Text: text}},
		}
		out := (&Manager{}).restoreNestedAnswer(context.Background(), newEntry(stdio("inner")), res)
		got := resultText(t, out)
		if strings.Contains(got, "?t=") || strings.Contains(got, tok1) || strings.Contains(got, tok2) {
			t.Fatalf("токены выгрузки утекли: %q", got)
		}
		if !json.Valid([]byte(got)) {
			t.Fatalf("array-ветка сломала JSON: %q", got)
		}
		var parsed []any
		if err := json.Unmarshal([]byte(got), &parsed); err != nil || len(parsed) != 2 || parsed[0] != "keep" {
			t.Fatalf("array-ветка: %v / %#v", err, parsed)
		}
		gotMark, _ := parsed[1].(string)
		if !strings.Contains(gotMark, "полный ответ внутреннего набора недоступен") {
			t.Fatalf("note array-ветки: %q", gotMark)
		}
		if strings.Contains(gotMark, missing) || strings.Contains(gotMark, filepath.Dir(missing)) || strings.Contains(gotMark, "0123456789abcdef") {
			t.Fatalf("array-ветка раскрыла абсолютный путь: %q", gotMark)
		}
	})
}

func TestStripNestedSpillTokenAllOccurrences(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   string
		want string
	}{
		{"no marker", "обычный текст https://example.test/a?x=1&y=2", "обычный текст https://example.test/a?x=1&y=2"},
		{"one marker", "a ?t=one b", "a  b"},
		{"adjacent markers", "?t=one?t=two tail", " tail"},
		{"all boundaries", "A ?t=a1 B]?t=b2 C\t?t=c3\nD\"?t=d4\"E(?t=e5)F,?t=f6, G", "A  B] C\t\nD\"\"E()F,, G"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := stripNestedSpillToken(tc.in)
			if got != tc.want {
				t.Fatalf("stripNestedSpillToken(%q) = %q, want %q", tc.in, got, tc.want)
			}
			if strings.Contains(got, "?t=") {
				t.Fatalf("остался ?t=: %q", got)
			}
		})
	}
}

// Старый маркер последним элементом JSON-массива («ответ усечён: N байт,
// полный ответ — ref»): ссылка извлекается, text-only ответ восстанавливается
// из дампа, StructuredContent остаётся nil.
func TestRestoreNestedAnswerOldArrayMarker(t *testing.T) {
	dir := t.TempDir()
	dumpDir(t, dir)
	const name = "0123456789abcdef"
	const token = "3c7e9a1b5d2f4e6a8c0b1d3f5a7e9c2d"
	path := filepath.Join(dir, name+".txt")
	const full = "полный ответ массива"
	if err := os.WriteFile(path, []byte(full), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(toolout.OwnerPath(path), []byte(toolout.AnonymousOwner+" "+token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	mark := "ответ усечён: 12 байт, полный ответ — " + path + "?t=" + token
	raw, err := json.Marshal([]any{"первый элемент", mark})
	if err != nil {
		t.Fatal(err)
	}
	res := &mcp.CallToolResult{
		IsError: true,
		Meta:    mcp.Meta{"trace": "keep"},
		Content: []mcp.Content{&mcp.TextContent{Text: string(raw)}},
	}
	out := (&Manager{}).restoreNestedAnswer(context.Background(), newEntry(stdio("inner")), res)
	if out.StructuredContent != nil {
		t.Fatalf("text-only получил StructuredContent: %#v", out.StructuredContent)
	}
	if got := resultText(t, out); got != full {
		t.Fatalf("восстановлено %q, ждали %q", got, full)
	}
	if !out.IsError || out.Meta["trace"] != "keep" {
		t.Fatalf("IsError/Meta потеряны: %+v", out)
	}
}

// local_path в _mcprig_truncated никогда не читается: восстановление идёт
// только по ref (/tool-out/... или путь stdio-выгрузки). Секретный файл по
// local_path (и symlink на него) не попадает в ответ ни одним полем; при
// негодном ref вызов получает note.
func TestRestoreNestedAnswerStructuredLocalPathNeverRead(t *testing.T) {
	dir := t.TempDir()
	dumpDir(t, dir)
	const token = "3c7e9a1b5d2f4e6a8c0b1d3f5a7e9c2d"
	const secret = "СЕКРЕТНЫЙ-ТЕКСТ-НЕ-ДОЛЖЕН-УТЕЧЬ"
	secretPath := filepath.Join(dir, "secret.txt")
	if err := os.WriteFile(secretPath, []byte(secret), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "0123456789abcdef.txt")
	type localPathCase struct {
		name      string
		ref       string
		localPath string
		wantNote  bool
	}
	check := func(t *testing.T, tc localPathCase) {
		t.Helper()
		origMeta := map[string]any{
			"original_bytes": 100,
			"returned_items": 0,
			"total_items":    2,
			"ref":            tc.ref,
			"local_path":     tc.localPath,
		}
		orig := map[string]any{
			"data":              "keep",
			"_mcprig_truncated": origMeta,
		}
		res := &mcp.CallToolResult{
			IsError:           true,
			Meta:              mcp.Meta{"trace": "keep"},
			StructuredContent: orig,
			Content:           []mcp.Content{&mcp.TextContent{Text: `{"data":"keep"}`}},
		}
		out := (&Manager{}).restoreNestedAnswer(context.Background(), newEntry(stdio("inner")), res)
		raw := compactJSON(t, out)
		if strings.Contains(raw, secret) {
			t.Fatalf("секрет из local_path утёк в ответ: %s", raw)
		}
		if strings.Contains(raw, "root:") {
			t.Fatalf("содержимое /etc/passwd утекло в ответ: %s", raw)
		}
		root, ok := out.StructuredContent.(map[string]any)
		if !ok {
			t.Fatalf("StructuredContent: %#v", out.StructuredContent)
		}
		meta, _ := root["_mcprig_truncated"].(map[string]any)
		note, _ := meta["note"].(string)
		if tc.wantNote {
			if !strings.Contains(note, "полный ответ внутреннего набора недоступен") {
				t.Fatalf("note = %q, ответ: %s", note, raw)
			}
			if got := resultText(t, out); !json.Valid([]byte(got)) || !sameJSON(t, decodeNumberJSON(t, []byte(got)), root) {
				t.Fatalf("Content не равен StructuredContent после note: %s", got)
			}
		} else {
			if note != "" {
				t.Fatalf("неожиданная note = %q", note)
			}
			if out != res || resultText(t, out) != `{"data":"keep"}` {
				t.Fatalf("невалидный маркер изменил ответ: %+v", out)
			}
		}
		if _, leaked := origMeta["note"]; leaked {
			t.Fatalf("note попал в исходный маркер: %v", origMeta)
		}
	}
	for _, tc := range []localPathCase{
		{"empty ref with local_path", "", secretPath, false},
		{"ref outside tool-out", "/etc/passwd", secretPath, true},
		{"ref is secret file", secretPath + "?t=" + token, secretPath, true},
	} {
		t.Run(tc.name, func(t *testing.T) { check(t, tc) })
	}
	t.Run("local_path symlink", func(t *testing.T) {
		if err := os.Symlink(secretPath, link); err != nil {
			t.Skipf("symlink: %v", err)
		}
		check(t, localPathCase{"local_path symlink", "/etc/passwd", link, true})
	})
}

// StructuredContent не map (массив) с маркером в тексте: annotate не
// синтезирует map из текста, restore ответ не меняет, исходные данные целы.
func TestAnnotateStructuredCutNonMapUnchanged(t *testing.T) {
	origContent := `{"data":1,"_mcprig_truncated":{"original_bytes":10,"returned_items":0,"total_items":1,"ref":"/etc/passwd"}}`
	arr := []any{"keep", map[string]any{"k": "v"}}
	res := &mcp.CallToolResult{
		IsError:           true,
		Meta:              mcp.Meta{"trace": "keep"},
		StructuredContent: arr,
		Content:           []mcp.Content{&mcp.TextContent{Text: origContent}},
	}
	if out, ok := annotateStructuredCut(res, "note"); ok || out != nil {
		t.Fatalf("annotateStructuredCut синтезировал structured из текста: %#v", out)
	}
	out := (&Manager{}).restoreNestedAnswer(context.Background(), newEntry(stdio("inner")), res)
	if out != res {
		t.Fatalf("restore изменил ответ с non-map StructuredContent: %+v", out)
	}
	gotArr, ok := out.StructuredContent.([]any)
	if !ok || len(gotArr) != 2 {
		t.Fatalf("форма StructuredContent изменена: %#v", out.StructuredContent)
	}
	if resultText(t, out) != origContent || out.Meta["trace"] != "keep" || !out.IsError {
		t.Fatalf("ответ изменён: %+v", out)
	}
}

// A read failure of an already-open stdio dump must not expose its absolute
// path or raw PathError to the client; the cause stays reachable via errors.As
// and the marker's pointer/token is scrubbed.
func TestRestoreNestedAnswerReadErrorNeutral(t *testing.T) {
	dir := t.TempDir()
	dumpDir(t, dir)
	const name = "0123456789abcdef"
	const token = "3c7e9a1b5d2f4e6a8c0b1d3f5a7e9c2d"
	path := filepath.Join(dir, name+".txt")
	if err := os.WriteFile(path, []byte("полный ответ"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(toolout.OwnerPath(path), []byte(toolout.AnonymousOwner+" "+token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	sentinel := errors.New("io boom")
	orig := nestedReadAll
	t.Cleanup(func() { nestedReadAll = orig })
	nestedReadAll = func(io.Reader) ([]byte, error) {
		return nil, &fs.PathError{Op: "read", Path: path, Err: sentinel}
	}

	if _, _, err := readLocalNestedDumpKind(path, token); !errors.Is(err, sentinel) {
		t.Fatalf("cause unreachable: %v", err)
	} else {
		var pe *fs.PathError
		if !errors.As(err, &pe) || pe.Path != path {
			t.Fatalf("PathError lost: %#v %v", pe, err)
		}
	}
	text := "голова\n[обрезано: 6 из 12 байт, локальный файл — " + path + ", полный ответ — " + path + "?t=" + token + "]"
	out := (&Manager{}).restoreNestedAnswer(context.Background(), newEntry(stdio("inner")),
		&mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}})
	got := resultText(t, out)
	if !strings.Contains(got, "полный ответ внутреннего набора недоступен: чтение выгрузки внутреннего набора") {
		t.Fatalf("neutral note missing: %q", got)
	}
	for _, leak := range []string{dir, path, name, token, "io boom"} {
		if strings.Contains(got, leak) {
			t.Fatalf("read failure leaked %q: %q", leak, got)
		}
	}
}

// The nested-marker scrub must be linear in token count and must clean only
// recognized marker sections: a decoy local clause in preview text stays,
// repeated markers lose their real path/token, and re-scrubbing is safe.
func TestStripNestedSpillTokenLinearAllocs(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 5000; i++ {
		b.WriteString("a ?t=token ")
	}
	in := b.String()
	var got string
	allocs := testing.AllocsPerRun(3, func() { got = stripNestedSpillToken(in) })
	if strings.Contains(got, "?t=") {
		t.Fatalf("spill marker left: %q", got[:60])
	}
	if strings.Contains(got, "token") {
		t.Fatalf("token text left: %q", got[:60])
	}
	if allocs > 8 {
		t.Fatalf("stripNestedSpillToken allocs = %v, want linear single-pass (<=8)", allocs)
	}
}

func TestRestoreNestedAnswerScrubsAllMarkersScoped(t *testing.T) {
	dir := t.TempDir()
	dumpDir(t, dir)
	const name = "0123456789abcdef"
	const token = "3c7e9a1b5d2f4e6a8c0b1d3f5a7e9c2d"
	path := filepath.Join(dir, name+".txt") // absent: restore fails
	text := "превью: локальный файл — DECOY, полный ответ — DECOY, ?t=tokA и ?t=tokB\n" +
		"[обрезано: 1 из 100 байт, локальный файл — " + path + ", полный ответ — " + path + "?t=" + token + "]\n" +
		"[обрезано: 2 из 100 байт, локальный файл — " + path + ", полный ответ — " + path + "?t=" + token + "]"
	out := (&Manager{}).restoreNestedAnswer(context.Background(), newEntry(stdio("inner")),
		&mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}})
	got := resultText(t, out)
	for _, leak := range []string{path, dir, name, token, "tokA", "tokB", "?t="} {
		if strings.Contains(got, leak) {
			t.Fatalf("restore failure leaked %q: %q", leak, got)
		}
	}
	if !strings.Contains(got, "DECOY") {
		t.Fatalf("preview decoy clause was wrongly removed: %q", got)
	}
	if !strings.Contains(got, "полный ответ внутреннего набора недоступен: выгрузка внутреннего набора не найдена") {
		t.Fatalf("neutral note missing: %q", got)
	}
	again := scrubNestedRef(got, path+"?t="+token)
	if strings.Contains(again, path) || strings.Contains(again, token) || strings.Contains(again, "?t=") {
		t.Fatalf("re-scrub leaked pointer: %q", again)
	}
	if again != got {
		t.Fatalf("scrub not idempotent: %q != %q", again, got)
	}
}

// A fake «[обрезано:» in the middle of a preview line must not turn the
// following preview local-file clause into a scrub target; a real marker at
// the start of a line is still cleaned.
func TestScrubLocalFileClausesAnchorsMarkersToLineStart(t *testing.T) {
	decoy1 := "превью [обрезано: fake локальный файл — DECOY]"
	if got := scrubLocalFileClausesInMarkers(decoy1); got != decoy1 {
		t.Fatalf("mid-line marker stripped preview clause: %q", got)
	}
	decoy2 := "превью [обрезано: fake\nлокальный файл — DECOY, полный ответ — DECOY2"
	if got := scrubLocalFileClausesInMarkers(decoy2); got != decoy2 {
		t.Fatalf("mid-line marker on previous line stripped preview clause: %q", got)
	}
	real := "голова\n[обрезано: 1 из 2 байт, локальный файл — /secret.txt, полный ответ — /secret.txt]"
	want := "голова\n[обрезано: 1 из 2 байт, полный ответ — /secret.txt]"
	if got := scrubLocalFileClausesInMarkers(real); got != want {
		t.Fatalf("real marker local clause not scrubbed: %q", got)
	}
}

func TestFetchNestedDumpConnectFailureNeutral(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	baseURL := ts.URL
	ts.Close()
	const name = "0123456789abcdef"
	const token = "3c7e9a1b5d2f4e6a8c0b1d3f5a7e9c2d"
	e := newEntry(&config.Server{Name: "inner", Transport: config.TransportHTTP, URL: baseURL, Enabled: true})
	_, err := (&Manager{}).fetchNestedDump(context.Background(), e, name, token)
	if err == nil {
		t.Fatal("expected connect failure")
	}
	msg := err.Error()
	if !strings.Contains(msg, "запрос выгрузки внутреннего набора") {
		t.Fatalf("error not neutral: %q", msg)
	}
	for _, leak := range []string{baseURL, strings.TrimPrefix(baseURL, "http://"), "/tool-out", name, token, "?t="} {
		if strings.Contains(msg, leak) {
			t.Fatalf("error leaked %q: %q", leak, msg)
		}
	}
	var ue *url.Error
	if !errors.As(err, &ue) {
		t.Fatalf("network cause unreachable via errors.As: %v", err)
	}

	ref := baseURL + "/tool-out/" + name + "?t=" + token
	text := "голова\n[обрезано: 6 из 12 байт, локальный файл — " + filepath.Join(t.TempDir(), name+".txt") +
		", полный ответ — " + ref + "]"
	out := (&Manager{}).restoreNestedAnswer(context.Background(), e,
		&mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}})
	got := resultText(t, out)
	if !strings.Contains(got, "полный ответ внутреннего набора недоступен: запрос выгрузки внутреннего набора") {
		t.Fatalf("restore note not neutral: %q", got)
	}
	for _, leak := range []string{baseURL, strings.TrimPrefix(baseURL, "http://"), "/tool-out", name, token, "?t="} {
		if strings.Contains(got, leak) {
			t.Fatalf("restore text leaked %q: %q", leak, got)
		}
	}
}

// Scrub on a large preview with many markers/tokens stays linear: allocations
// do not grow with the number of ?t= occurrences or marker sections, and no
// inner path/token survives repeated markers.
func TestScrubNestedRefLinearAllocs(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 2000; i++ {
		b.WriteString("a ?t=tok [обрезано: 1 из 2 байт, локальный файл — /inner/0123456789abcdef.txt, полный ответ — /inner/0123456789abcdef.txt?t=tok]\n")
	}
	in := b.String()
	const ref = "/inner/0123456789abcdef.txt?t=tok"
	var got string
	allocs := testing.AllocsPerRun(3, func() { got = scrubNestedRef(in, ref) })
	if strings.Contains(got, "/inner/") || strings.Contains(got, "?t=") || strings.Contains(got, "0123456789abcdef") {
		t.Fatalf("scrub leaked inner path/token")
	}
	if allocs > 12 {
		t.Fatalf("scrubNestedRef allocs = %v, want linear single-pass (<=12)", allocs)
	}
}
