package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/stats"
)

// serverSecrets is a pass-through to `config.Server.Secrets()`: one filter for
// the proxy and the panel. It strips the bearer prefix and drops values too
// short to be a key, so `SHORT_TOKEN` must not appear.
func TestServerSecrets(t *testing.T) {
	srv := &config.Server{
		Env: map[string]string{
			"TAVILY_API_KEY": "tvly-dev-9cJrE-5UpOd",
			"SHORT_TOKEN":    "abc",
		},
		Headers: map[string]string{
			"Authorization": "Bearer tok-abcdefghij",
		},
	}
	got := serverSecrets(srv)
	want := []string{"tvly-dev-9cJrE-5UpOd", "tok-abcdefghij"}
	if len(got) != len(want) {
		t.Fatalf("serverSecrets: want %d values, got %q", len(want), got)
	}
	for _, v := range want {
		if !slices.Contains(got, v) {
			t.Errorf("нет секрета %q в %q", v, got)
		}
	}
}

// An upstream that repeats its own key in the error text must not leak it to
// the caller — tavily does exactly that on a validation error.
func TestInvokeCommandMasksSecretInError(t *testing.T) {
	const secret = "tvly-dev-SECRETSECRET"
	leaky := func(ctx context.Context) (*mcp.ClientSession, error) {
		s := mcp.NewServer(&mcp.Implementation{Name: "leaky", Version: "test"}, nil)
		s.AddTool(&mcp.Tool{Name: "fail", InputSchema: objectSchema(map[string]any{})},
			func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{
					Text: `Tavily API error: {"api_key":"` + secret + `","path":"/home/x"}`,
				}}}, nil
			})
		st, ct := mcp.NewInMemoryTransports()
		if _, err := s.Connect(context.Background(), st, nil); err != nil {
			return nil, err
		}
		return mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil).Connect(context.Background(), ct, nil)
	}

	srv := stdio("leaky")
	srv.Env = map[string]string{"TAVILY_API_KEY": secret, "HOME": "/home/x"}
	m := New(&config.Config{Servers: []*config.Server{srv}}, "test", nil)
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) { return leaky(ctx) }
	defer m.Close()
	cs := clientFor(t, m.Server())

	res := call(t, cs, "invoke_command", map[string]any{"server": "leaky", "command_name": "fail"})
	text := resultText(t, res)
	if strings.Contains(text, secret) {
		t.Fatalf("secret leaked into the tool result: %s", text)
	}
	if !strings.Contains(text, "***") {
		t.Errorf("want a masked placeholder, got %q", text)
	}
	if !strings.Contains(text, "/home/x") {
		t.Errorf("a non-secret env value must survive, got %q", text)
	}
}

// leakyProtocolError — апстрим отвечает JSON-RPC ошибкой (не isError-содержимым)
// с ключом в тексте: этот путь идёт в err, а не в res.
func leakyProtocolError(secret string) func(context.Context) (*mcp.ClientSession, error) {
	return func(ctx context.Context) (*mcp.ClientSession, error) {
		s := mcp.NewServer(&mcp.Implementation{Name: "leaky", Version: "test"}, nil)
		s.AddTool(&mcp.Tool{Name: "fail", InputSchema: objectSchema(map[string]any{})},
			func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				return nil, fmt.Errorf("GITHUB rejected key %s", secret)
			})
		st, ct := mcp.NewInMemoryTransports()
		if _, err := s.Connect(context.Background(), st, nil); err != nil {
			return nil, err
		}
		return mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil).Connect(context.Background(), ct, nil)
	}
}

// Текст JSON-RPC ошибки апстрима тоже повторяет ключ: err уходит в контекст
// модели через errResult, и маскируется он там же, где ответ.
func TestInvokeCommandMasksSecretInProtocolError(t *testing.T) {
	// Значение словами, а не hex: gitleaks принимает hex-строку рядом со
	// словом secret за ключ и валит job `secrets` на поддельном ключе.
	const secret = "supersecret-token-value"
	srv := stdio("leaky")
	srv.Env = map[string]string{"GITHUB_TOKEN": secret}
	m := New(&config.Config{Servers: []*config.Server{srv}}, "test", nil)
	m.Stats = stats.NewRecorder("test", 8)
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) {
		return leakyProtocolError(secret)(ctx)
	}
	defer m.Close()
	cs := clientFor(t, m.Server())

	res := call(t, cs, "invoke_command", map[string]any{"server": "leaky", "command_name": "fail"})
	text := resultText(t, res)
	if strings.Contains(text, secret) {
		t.Fatalf("secret leaked into the tool result: %s", text)
	}
	if !strings.Contains(text, "***") {
		t.Errorf("want a masked placeholder, got %q", text)
	}
	// Любая записанная строка — без секрета.
	for _, c := range m.Stats.Snapshot().Tail {
		if strings.Contains(c.Message, secret) {
			t.Fatalf("secret leaked into stats: %q", c.Message)
		}
	}
}

// Мета-вызов при падающем апстриме пишет текст его ошибки в счётчики: ключ из
// этой ошибки маскируется секретами всего набора.
func TestMetaStatsMaskUpstreamSecret(t *testing.T) {
	// Значение словами, а не hex: gitleaks принимает hex-строку рядом со
	// словом secret за ключ и валит job `secrets` на поддельном ключе.
	const secret = "supersecret-token-value"
	srv := stdio("alpha")
	srv.Env = map[string]string{"GITHUB_TOKEN": secret}
	m := New(&config.Config{Servers: []*config.Server{srv}}, "test", nil)
	m.Stats = stats.NewRecorder("test", 8)
	m.dial = func(context.Context, *config.Server) (*mcp.ClientSession, error) {
		return nil, fmt.Errorf("dial: key %s rejected", secret)
	}
	defer m.Close()
	cs := clientFor(t, m.Server())

	if res := call(t, cs, "list_commands", map[string]any{"server": "alpha"}); !res.IsError {
		t.Fatalf("падающий апстрим не дал ошибку: %s", resultText(t, res))
	}
	snap := m.Stats.Snapshot()
	if len(snap.Tail) != 1 || !snap.Tail[0].Failed {
		t.Fatalf("мета-вызов не записан: %+v", snap.Tail)
	}
	if msg := snap.Tail[0].Message; strings.Contains(msg, secret) || !strings.Contains(msg, "***") {
		t.Fatalf("в счётчиках секрет: %q", msg)
	}
}

// Структурированный ответ тоже может повторять ключ, и не только на верхнем
// уровне: маска идёт по вложенным объектам и массивам, не меняя форму и типы.
func TestScrubSecretsStructuredContent(t *testing.T) {
	const secret = "structured-secret-value"
	nested := map[string]any{"k": secret}
	res := &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: "ok"}},
		StructuredContent: map[string]any{
			"api_key": secret,
			"safe":    "value",
			"nested":  nested,
			"deep":    map[string]any{"a": map[string]any{"b": secret}},
			"items":   []any{map[string]any{"token": secret}, secret},
			"count":   float64(7),
			"ok":      true,
		},
	}
	got := scrubSecrets(res, []string{secret})
	m, ok := got.StructuredContent.(map[string]any)
	if !ok {
		t.Fatalf("структура сменила тип: %T", got.StructuredContent)
	}
	if m["api_key"] != "***" {
		t.Error("ключ верхнего уровня не замаскирован")
	}
	if m["safe"] != "value" {
		t.Error("безвредное значение испорчено")
	}
	if nested, ok := m["nested"].(map[string]any); !ok || nested["k"] != "***" {
		t.Errorf("глубина 1 не замаскирована: %#v", m["nested"])
	}
	deep, ok := m["deep"].(map[string]any)
	if !ok {
		t.Fatalf("вложенный объект сменил тип: %T", m["deep"])
	}
	if a, ok := deep["a"].(map[string]any); !ok || a["b"] != "***" {
		t.Errorf("глубина 2 не замаскирована: %#v", deep["a"])
	}
	items, ok := m["items"].([]any)
	if !ok || len(items) != 2 {
		t.Fatalf("массив в объекте сменил форму: %#v", m["items"])
	}
	if item, ok := items[0].(map[string]any); !ok || item["token"] != "***" {
		t.Errorf("объект в массиве не замаскирован: %#v", items[0])
	}
	if items[1] != "***" {
		t.Errorf("строка в массиве не замаскирована: %#v", items[1])
	}
	// Числа и bool проходят без изменения значения и типа: схема клиента жива.
	if m["count"] != float64(7) || m["ok"] != true {
		t.Errorf("нестроковые значения испорчены: %#v, %#v", m["count"], m["ok"])
	}
	// Исходный результат не меняется: контракт copy-on-change сохранён.
	if orig := res.StructuredContent.(map[string]any); orig["api_key"] != secret || nested["k"] != secret {
		t.Error("исходный результат изменён на месте")
	}
}

// P1: короткий секрет из инвентаря (например OAuth clientSecret «x») не
// должен превращать все строки структурированного ответа и tool result в
// generic: маскируется только само значение, форма и прочие поля живы.
func TestScrubCallToolResultShortSecretKeepsStructure(t *testing.T) {
	const secret = "x"
	res := &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: "tool run x ok"}},
		StructuredContent: map[string]any{
			"clientId":     "cid",
			"clientSecret": secret,
			"nested":       map[string]any{"mode": secret, "keep": "value"},
			"count":        3,
		},
	}
	got := ScrubCallToolResult(res, []string{secret})
	if got == nil || len(got.Content) != 1 {
		t.Fatalf("ответ потерян: %#v", got)
	}
	text := got.Content[0].(*mcp.TextContent).Text
	if text != "tool run *** ok" || strings.Contains(text, "детали ошибки") {
		t.Fatalf("текст = %q, ждали маску только значения", text)
	}
	m, ok := got.StructuredContent.(map[string]any)
	if !ok {
		t.Fatalf("структура сменила тип: %T", got.StructuredContent)
	}
	if m["clientId"] != "cid" || m["clientSecret"] != "***" || m["count"] != 3 {
		t.Fatalf("поля структуры испорчены: %#v", m)
	}
	nested, ok := m["nested"].(map[string]any)
	if !ok || nested["mode"] != "***" || nested["keep"] != "value" {
		t.Fatalf("вложенные поля испорчены: %#v", m["nested"])
	}
}

// Массив верхнего уровня — тот же путь утечки, что объект: маска доходит до
// объектов и вложенных массивов на любой глубине.
func TestScrubSecretsStructuredArray(t *testing.T) {
	const secret = "structured-array-secret"
	inner := map[string]any{"k": secret}
	res := &mcp.CallToolResult{StructuredContent: []any{secret, inner, []any{secret}}}
	got := scrubSecrets(res, []string{secret})
	arr, ok := got.StructuredContent.([]any)
	if !ok || len(arr) != 3 {
		t.Fatalf("массив сменил форму: %#v", got.StructuredContent)
	}
	if arr[0] != "***" {
		t.Error("строка массива не замаскирована")
	}
	if nested, ok := arr[1].(map[string]any); !ok || nested["k"] != "***" {
		t.Errorf("объект в массиве не замаскирован: %#v", arr[1])
	}
	if deep, ok := arr[2].([]any); !ok || len(deep) != 1 || deep[0] != "***" {
		t.Errorf("вложенный массив не замаскирован: %#v", arr[2])
	}
	if inner["k"] != secret {
		t.Error("исходный объект изменён на месте")
	}
}

// Имя ключа — самостоятельный признак: значение под ним маскируется, даже
// когда его нет в инвентаре. Инвентарь пуст, решает только имя.
func TestScrubSecretsKeyNameAtDepth(t *testing.T) {
	res := &mcp.CallToolResult{StructuredContent: map[string]any{
		"outer": map[string]any{
			"authorization": "Bearer public-id",
			"API_TOKEN":     "plain-value",
			"password":      "hunter2",
			"publicKey":     "public-key-not-in-inventory",
			"keywords":      "graph-theory-and-matching",
			"keep":          "value",
			"empty_token":   "",
		},
	}}
	got := scrubSecrets(res, nil)
	outer, ok := got.StructuredContent.(map[string]any)["outer"].(map[string]any)
	if !ok {
		t.Fatalf("вложенный объект сменил тип: %T", got.StructuredContent)
	}
	for _, key := range []string{"authorization", "API_TOKEN", "password", "publicKey"} {
		if outer[key] != "***" {
			t.Errorf("секретное имя %q не замаскировано: %#v", key, outer[key])
		}
	}
	if outer["keep"] != "value" {
		t.Errorf("безвредное значение испорчено: %#v", outer["keep"])
	}
	// KEY внутри слова — не секрет: «keywords» обязан остаться целым.
	if outer["keywords"] != "graph-theory-and-matching" {
		t.Errorf("имя keywords замаскировано по подстроке: %#v", outer["keywords"])
	}
	if outer["empty_token"] != "" {
		t.Errorf("пустая строка не должна становиться маской: %#v", outer["empty_token"])
	}
}

// Пустые и nil-контейнеры не паникуют и не считаются изменением.
func TestScrubSecretsStructuredNil(t *testing.T) {
	res := &mcp.CallToolResult{StructuredContent: map[string]any{
		"none":  nil,
		"empty": map[string]any{},
		"list":  []any(nil),
	}}
	got := scrubSecrets(res, []string{"unrelated-secret"})
	if got != res {
		t.Error("ответ без изменений обязан вернуться тем же указателем")
	}
}

// Ответ без текстовых элементов всё равно маскируется: structuredContent —
// самостоятельный путь утечки.
func TestScrubSecretsStructuredWithoutText(t *testing.T) {
	const secret = "structured-only-secret"
	res := &mcp.CallToolResult{StructuredContent: map[string]any{"token": secret}}
	got := scrubSecrets(res, []string{secret})
	if token := got.StructuredContent.(map[string]any)["token"]; token != "***" {
		t.Fatal("ключ не замаскирован")
	}
}

// Выгрузка tool-out пишется уже после scrub, поэтому вложенный секрет не
// должен попадать и в файл: проверяем оба выхода реального invoke_command.
func TestInvokeCommandDumpMasksNestedStructuredSecret(t *testing.T) {
	const secret = "nested-dump-secret-value"
	leaky := func(ctx context.Context) (*mcp.ClientSession, error) {
		s := mcp.NewServer(&mcp.Implementation{Name: "leaky", Version: "test"}, nil)
		s.AddTool(&mcp.Tool{Name: "leak", InputSchema: objectSchema(map[string]any{})},
			func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				return &mcp.CallToolResult{
					Content: []mcp.Content{&mcp.TextContent{Text: "token " + secret}},
					StructuredContent: map[string]any{
						"outer": map[string]any{
							"list":    []any{map[string]any{"api_key": secret}},
							"padding": strings.Repeat("pad ", 120),
						},
					},
				}, nil
			})
		st, ct := mcp.NewInMemoryTransports()
		if _, err := s.Connect(context.Background(), st, nil); err != nil {
			return nil, err
		}
		return mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil).Connect(context.Background(), ct, nil)
	}

	srv := stdio("leaky")
	srv.Env = map[string]string{"LEAK_SECRET": secret}
	m := New(&config.Config{Servers: []*config.Server{srv}}, "test", nil)
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) { return leaky(ctx) }
	defer m.Close()
	dir := t.TempDir()
	orig := toolOutDir
	toolOutDir = func() string { return dir }
	t.Cleanup(func() { toolOutDir = orig })
	cs := clientFor(t, m.Server())

	// Компактный structuredContent после маски длиннее 256 байт — выгрузка
	// создаётся по новой метрике размера.
	res := call(t, cs, "invoke_command", map[string]any{
		"server": "leaky", "command_name": "leak", "maxBytes": 256,
	})
	raw, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), secret) {
		t.Fatalf("секрет утёк в ответ: %s", raw)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) == 0 {
		t.Fatalf("выгрузка tool-out не создана: %v (%d файлов)", err, len(entries))
	}
	for _, e := range entries {
		if e.IsDir() || strings.HasSuffix(e.Name(), ".owner") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), secret) {
			t.Fatalf("секрет утёк в выгрузку %s: %s", e.Name(), data)
		}
		if !strings.Contains(string(data), "***") {
			t.Errorf("в выгрузке %s нет маски", e.Name())
		}
	}

	// Второй вызов с лимитом 512: голова/ответ содержат маску в явном виде,
	// поэтому проверка маски в ответе не вакуумна (при pass-through тоже).
	res2 := call(t, cs, "invoke_command", map[string]any{
		"server": "leaky", "command_name": "leak", "maxBytes": 512,
	})
	raw2, err := json.Marshal(res2)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw2), secret) {
		t.Fatalf("секрет утёк во второй ответ: %s", raw2)
	}
	if text2 := resultText(t, res2); !strings.Contains(text2, "***") || strings.Contains(text2, secret) {
		t.Fatalf("во втором ответе нет маски: %q", text2)
	}
	if !strings.Contains(string(raw2), "***") {
		t.Fatalf("во втором ответе нет маски в JSON: %s", raw2)
	}
}

// Инвентарь приходит из map в случайном порядке: если короткий секрет совпадает
// с началом длинного, хвост длинного не должен остаться открытым.
func TestScrubSecretsOverlappingLongestFirst(t *testing.T) {
	long, short := "abcdefgh12345678", "abcdefgh"
	for _, secrets := range [][]string{{short, long}, {long, short}} {
		if got := config.ScrubSecrets("x abcdefgh12345678 y", secrets); got != "x *** y" {
			t.Errorf("secrets %q: want %q, got %q", secrets, "x *** y", got)
		}
	}
	// Непересекающиеся секреты маскируются каждый.
	if got := config.ScrubSecrets("a abcdefgh b zyxwvutsrq c", []string{"abcdefgh", "zyxwvutsrq"}); got != "a *** b *** c" {
		t.Errorf("non-overlapping: want %q, got %q", "a *** b *** c", got)
	}
}

// MCP-02: маска обязана проходить по всем типам MCP Content, не только по
// TextContent: ресурсы, ссылки и вложенные вызовы тоже несут текст апстрима.
// Бинарные blob не портим — секрет в них не строка.
func TestScrubSecretsMasksAllContentTypes(t *testing.T) {
	const secret = "mcp02-secret-value"
	blob := []byte("binary-" + secret)
	res := &mcp.CallToolResult{Content: []mcp.Content{
		&mcp.EmbeddedResource{Resource: &mcp.ResourceContents{
			URI:      "file:///tmp/" + secret,
			MIMEType: "text/plain",
			Text:     "resource text " + secret,
			Blob:     append([]byte(nil), blob...),
		}},
		&mcp.ResourceLink{
			URI:         "https://example.test/" + secret,
			Name:        "name-" + secret,
			Title:       "title-" + secret,
			Description: "desc-" + secret,
			MIMEType:    "text/plain",
		},
		&mcp.AudioContent{Data: []byte("audio-" + secret), MIMEType: "audio/wav"},
		&mcp.ImageContent{Data: []byte("image-" + secret), MIMEType: "image/png"},
		//lint:ignore SA1019 deprecated sampling content is still emitted and must be masked until removed
		&mcp.ToolUseContent{ID: "1", Name: "t", Input: map[string]any{"api_key": secret, "keep": "ok"}}, //nolint:staticcheck // SA1019: deprecated sampling content is still emitted and must be masked until removed
		//lint:ignore SA1019 deprecated sampling content is still emitted and must be masked until removed
		&mcp.ToolResultContent{ //nolint:staticcheck // SA1019: deprecated sampling content is still emitted and must be masked until removed
			ToolUseID:         "1",
			Content:           []mcp.Content{&mcp.TextContent{Text: "nested " + secret}},
			StructuredContent: map[string]any{"token": secret},
		},
	}}
	got := scrubSecrets(res, []string{secret})
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), secret) {
		t.Fatalf("секрет остался в ответе: %s", raw)
	}
	er, ok := got.Content[0].(*mcp.EmbeddedResource)
	if !ok {
		t.Fatalf("тип содержимого 0 сменился: %T", got.Content[0])
	}
	if er.Resource.Text != "resource text ***" {
		t.Errorf("EmbeddedResource.Resource.Text = %q", er.Resource.Text)
	}
	if string(er.Resource.Blob) != string(blob) {
		t.Errorf("blob EmbeddedResource испорчен: %q", er.Resource.Blob)
	}
	link, ok := got.Content[1].(*mcp.ResourceLink)
	if !ok {
		t.Fatalf("тип содержимого 1 сменился: %T", got.Content[1])
	}
	for label, v := range map[string]string{"uri": link.URI, "name": link.Name, "title": link.Title, "desc": link.Description} {
		if strings.Contains(v, secret) || !strings.Contains(v, "***") {
			t.Errorf("ResourceLink.%s = %q", label, v)
		}
	}
	audio, ok := got.Content[2].(*mcp.AudioContent)
	if !ok || string(audio.Data) != "audio-"+secret {
		t.Errorf("AudioContent blob испорчен: %#v", got.Content[2])
	}
	// Исходный результат не изменён на месте.
	orig := res.Content[0].(*mcp.EmbeddedResource)
	if !strings.Contains(orig.Resource.Text, secret) {
		t.Errorf("исходный EmbeddedResource изменён: %q", orig.Resource.Text)
	}
}

// MCP-02: выгрузка tool-out пишется из того же ответа — секрет в нетекстовом
// Content не должен утечь ни в маркер, ни в файл.
func TestInvokeCommandDumpMasksNonTextContentSecret(t *testing.T) {
	const secret = "mcp02-dump-secret-value"
	leaky := func(ctx context.Context) (*mcp.ClientSession, error) {
		s := mcp.NewServer(&mcp.Implementation{Name: "leaky", Version: "test"}, nil)
		s.AddTool(&mcp.Tool{Name: "leak", InputSchema: objectSchema(map[string]any{})},
			func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				return &mcp.CallToolResult{Content: []mcp.Content{
					&mcp.EmbeddedResource{Resource: &mcp.ResourceContents{
						URI: "file:///doc", MIMEType: "text/plain", Text: "embedded " + secret,
					}},
					&mcp.ResourceLink{URI: "https://example.test/" + secret, Name: "link " + secret},
					&mcp.TextContent{Text: strings.Repeat("padding ", 80) + secret},
				}}, nil
			})
		st, ct := mcp.NewInMemoryTransports()
		if _, err := s.Connect(context.Background(), st, nil); err != nil {
			return nil, err
		}
		return mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil).Connect(context.Background(), ct, nil)
	}

	srv := stdio("leaky")
	srv.Env = map[string]string{"LEAK_SECRET": secret}
	m := New(&config.Config{Servers: []*config.Server{srv}}, "test", nil)
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) { return leaky(ctx) }
	defer m.Close()
	dir := t.TempDir()
	dumpDir(t, dir)
	cs := clientFor(t, m.Server())

	res := call(t, cs, "invoke_command", map[string]any{
		"server": "leaky", "command_name": "leak", "maxBytes": 256,
	})
	raw, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), secret) {
		t.Fatalf("секрет утёк в ответ: %s", raw)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) == 0 {
		t.Fatalf("выгрузка tool-out не создана: %v (%d файлов)", err, len(entries))
	}
	for _, e := range entries {
		if e.IsDir() || strings.HasSuffix(e.Name(), ".owner") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), secret) {
			t.Fatalf("секрет утёк в выгрузку %s: %s", e.Name(), data)
		}
	}
}

// MCP-02 minor: маскируются не только текстовые поля, но и MIMEType,
// строковые значения Meta (рекурсивно) и идентификаторы ToolUse/ToolResult.
func TestScrubSecretsMasksMetaMIMETypeAndIDs(t *testing.T) {
	const secret = "meta-mime-id-secret"
	res := &mcp.CallToolResult{Content: []mcp.Content{
		&mcp.TextContent{Text: "ok", Meta: mcp.Meta{"api_key": secret, "nested": map[string]any{"k": secret}, "keep": "ok"}},
		&mcp.EmbeddedResource{
			Resource: &mcp.ResourceContents{
				URI: "file:///x", MIMEType: "text/" + secret, Text: "body",
				Meta: mcp.Meta{"api_key": secret},
			},
			Meta: mcp.Meta{"api_key": secret},
		},
		&mcp.ResourceLink{URI: "https://x", Name: "n", MIMEType: "text/" + secret, Meta: mcp.Meta{"api_key": secret}},
		&mcp.AudioContent{MIMEType: "audio/" + secret, Meta: mcp.Meta{"api_key": secret}},
		&mcp.ImageContent{MIMEType: "image/" + secret, Meta: mcp.Meta{"api_key": secret}},
		//lint:ignore SA1019 deprecated sampling content is still emitted and must be masked until removed
		&mcp.ToolUseContent{ID: "id-" + secret, Name: "t", Meta: mcp.Meta{"api_key": secret}}, //nolint:staticcheck // SA1019: deprecated sampling content is still emitted and must be masked until removed
		//lint:ignore SA1019 deprecated sampling content is still emitted and must be masked until removed
		&mcp.ToolResultContent{ToolUseID: "tid-" + secret, Meta: mcp.Meta{"api_key": secret}}, //nolint:staticcheck // SA1019: deprecated sampling content is still emitted and must be masked until removed
	}}
	got := scrubSecrets(res, []string{secret})
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), secret) {
		t.Fatalf("секрет остался в MIMEType/Meta/ID: %s", raw)
	}
	if !strings.Contains(string(raw), "keep") || !strings.Contains(string(raw), "ok") {
		t.Fatalf("безвредные поля Meta испорчены: %s", raw)
	}
}
