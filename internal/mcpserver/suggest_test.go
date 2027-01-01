package mcpserver

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

func TestLevenshtein(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"", "", 0},
		{"", "abc", 3},
		{"abc", "", 3},
		{"samwa", "samwaf", 1},
		{"Serena", "serena", 0},
		{"kit", "kitten", 3},
		{"flaw", "lawn", 2},
		{"серена", "серен", 1},
	}
	for _, c := range cases {
		if got := levenshtein(c.a, c.b); got != c.want {
			t.Errorf("levenshtein(%q, %q) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestSuggestNames(t *testing.T) {
	got := suggestNames("samwa", []string{"samwaf", "xerj", "serena"})
	if len(got) != 1 || got[0] != "samwaf" {
		t.Fatalf("samwa: %v", got)
	}
	if got := suggestNames("s", []string{"samwaf"}); got != nil {
		t.Fatalf("короткий вход не должен подсказывать: %v", got)
	}
	if got := suggestNames("samwaf", []string{"samwaf", "samwa"}); len(got) != 1 || got[0] != "samwa" {
		t.Fatalf("точное совпадение не предлагается: %v", got)
	}
	if got := suggestNames("SAMWA", []string{"samwaf"}); len(got) != 1 || got[0] != "samwaf" {
		t.Fatalf("регистр: %v", got)
	}
	if got := suggestNames("ecko", []string{"Echo", "echo"}); len(got) != 1 || got[0] != "Echo" {
		t.Fatalf("дубли должны схлопываться: %v", got)
	}
	// Не больше трёх, порядок — расстояние, затем имя.
	got = suggestNames("tool_x", []string{"tool_b", "tool_c", "tool_a", "tool_d"})
	if strings.Join(got, ",") != "tool_a,tool_b,tool_c" {
		t.Fatalf("top-3: %v", got)
	}
	// Порог: длина 5 даёт max(2, 1) = 2; расстояние 2 подсказывается, 3 — нет.
	if got := suggestNames("samwa", []string{"sam"}); len(got) != 1 || got[0] != "sam" {
		t.Fatalf("samwa→sam dist=2 обязан подсказываться: %v", got)
	}
	if got := suggestNames("samwa", []string{"sa"}); len(got) != 0 {
		t.Fatalf("samwa→sa dist=3 не подсказывается: %v", got)
	}
	// Кириллица считается по рунам: «серен» — 5 рун, порог max(2, 1) = 2.
	if got := suggestNames("серен", []string{"серена"}); len(got) != 1 || got[0] != "серена" {
		t.Fatalf("кириллица: %v", got)
	}
	// По байтам длина 10 дала бы порог 3 и пропустила бы расстояние 3.
	if got := suggestNames("серен", []string{"се"}); len(got) != 0 {
		t.Fatalf("порог посчитан по байтам: %v", got)
	}
}

// unknownServerError перечисляет все имена до 20, а сверх — первые 20 с
// пометкой, и добавляет top-3 близких имён.
func TestUnknownServerErrorListsAllUpToTwenty(t *testing.T) {
	cfg := &config.Config{}
	for i := range 20 {
		cfg.Servers = append(cfg.Servers, stdio(fmt.Sprintf("srv-%02d", i)))
	}
	m := New(cfg, "test", nil)
	defer m.Close()
	cs := clientFor(t, m.Server())

	res := call(t, cs, "list_commands", map[string]any{"server": "zzz"})
	if !res.IsError {
		t.Fatalf("неизвестный сервер принят: %s", resultText(t, res))
	}
	text := resultText(t, res)
	for i := range 20 {
		name := fmt.Sprintf("srv-%02d", i)
		if !strings.Contains(text, name) {
			t.Fatalf("нет имени %s: %s", name, text)
		}
	}
	if strings.Contains(text, "показаны первые") {
		t.Fatalf("при 20 именах обрезки быть не должно: %s", text)
	}
	if strings.Contains(text, "возможно, вы имели в виду") {
		t.Fatalf("zzz далеко от имён, подсказки быть не должно: %s", text)
	}
}

// Граница перечисления: ровно 21 сервер — показываются первые 20 с пометкой
// и счётчиком, 21-й отдельным именем не попадает.
func TestUnknownServerErrorListsExactlyTwentyOfTwentyOne(t *testing.T) {
	cfg := &config.Config{}
	for i := range 21 {
		cfg.Servers = append(cfg.Servers, stdio(fmt.Sprintf("srv-%02d", i)))
	}
	m := New(cfg, "test", nil)
	defer m.Close()
	cs := clientFor(t, m.Server())

	text := resultText(t, call(t, cs, "list_commands", map[string]any{"server": "zzz"}))
	if !strings.Contains(text, "серверы набора (21): ") {
		t.Fatalf("нет счётчика 21: %s", text)
	}
	if !strings.Contains(text, "srv-19") {
		t.Fatalf("нет 20-го имени srv-19: %s", text)
	}
	if strings.Contains(text, "srv-20") {
		t.Fatalf("21-е имя попало в список: %s", text)
	}
	if !strings.Contains(text, ", … (показаны первые 20 из 21)") {
		t.Fatalf("нет пометки обрезки: %s", text)
	}
}

func TestUnknownServerErrorTruncatesAboveTwenty(t *testing.T) {
	cfg := &config.Config{}
	for i := range 25 {
		cfg.Servers = append(cfg.Servers, stdio(fmt.Sprintf("srv-%02d", i)))
	}
	m := New(cfg, "test", nil)
	defer m.Close()
	cs := clientFor(t, m.Server())

	text := resultText(t, call(t, cs, "list_commands", map[string]any{"server": "zzz"}))
	if !strings.Contains(text, "серверы набора (25): ") {
		t.Fatalf("нет счётчика: %s", text)
	}
	for i := range 20 {
		if name := fmt.Sprintf("srv-%02d", i); !strings.Contains(text, name) {
			t.Fatalf("нет имени %s: %s", name, text)
		}
	}
	if strings.Contains(text, "srv-20") || strings.Contains(text, "srv-24") {
		t.Fatalf("сверх первых 20 имя попало в список: %s", text)
	}
	if !strings.Contains(text, ", … (показаны первые 20 из 25)") {
		t.Fatalf("нет честной пометки обрезки: %s", text)
	}
	if !strings.Contains(text, `например: list_commands {"server": "srv-00"}`) {
		t.Fatalf("пример пропал: %s", text)
	}
}

func TestUnknownServerErrorSuggestsCloseNames(t *testing.T) {
	m := New(&config.Config{Servers: []*config.Server{
		stdio("samwaf"), stdio("xerj"), stdio("serena"),
	}}, "test", nil)
	defer m.Close()
	cs := clientFor(t, m.Server())

	text := resultText(t, call(t, cs, "list_commands", map[string]any{"server": "samwa"}))
	if !strings.Contains(text, `неизвестный сервер "samwa"`) {
		t.Fatalf("нет исходного отказа: %s", text)
	}
	if !strings.Contains(text, "; возможно, вы имели в виду: samwaf") {
		t.Fatalf("нет подсказки samwaf: %s", text)
	}
	if !strings.Contains(text, `например: list_commands {"server": "samwaf"}`) {
		t.Fatalf("пример не на первом имени: %s", text)
	}
	// Тот же хелпер у list_resources.
	text = resultText(t, call(t, cs, "list_resources", map[string]any{"server": "samwa"}))
	if !strings.Contains(text, "возможно, вы имели в виду: samwaf") {
		t.Fatalf("list_resources без подсказки: %s", text)
	}
}

// Неизвестный инструмент подсказывается из тёплого кэша, без dial; при
// холодном/пустом кэше подсказки нет и сеть не поднимается.
func TestUnknownToolSuggestsFromCacheWithoutDial(t *testing.T) {
	var dials int32
	m := testManager(&config.Config{Servers: []*config.Server{stdio("alpha")}}, &dials, 0)
	defer m.Close()
	if err := m.storeTools(context.Background(), m.find("alpha"), []*mcp.Tool{
		{Name: "echo"}, {Name: "echo_upper"}, {Name: "search"},
	}); err != nil {
		t.Fatalf("storeTools: %v", err)
	}
	cs := clientFor(t, m.Server())

	res := call(t, cs, "invoke_command", map[string]any{
		"server": "alpha", "command_name": "ecko", "parameters": map[string]any{},
	})
	if !res.IsError {
		t.Fatalf("опечатка прошла: %s", resultText(t, res))
	}
	text := resultText(t, res)
	if !strings.HasPrefix(text, `неизвестный инструмент "ecko" у сервера "alpha"`) {
		t.Fatalf("исходный текст изменён: %q", text)
	}
	if !strings.Contains(text, `; возможно, вы имели в виду: "echo"`) {
		t.Fatalf("нет подсказки echo: %q", text)
	}
	if strings.Contains(text, "echo_upper") {
		t.Fatalf("далёкое имя попало в подсказку: %q", text)
	}
	if got := atomic.LoadInt32(&dials); got != 0 {
		t.Fatalf("подсказка подняла сервер: %d соединений", got)
	}
}

// Подсказка неизвестного инструмента экранирует управляющие символы в именах
// (никакого лишнего перевода строки) и маскирует секреты набора, даже если
// секрет пришёл из имени инструмента апстрима.
func TestUnknownToolSuggestionEscapesAndMasks(t *testing.T) {
	const secret = "f2-" + "9z7k2x"
	var dials int32
	srv := stdio("alpha")
	srv.Env = map[string]string{"API_TOKEN": secret}
	m := testManager(&config.Config{Servers: []*config.Server{srv}}, &dials, 0)
	defer m.Close()
	e := m.find("alpha")
	if err := m.storeTools(context.Background(), e, []*mcp.Tool{
		{Name: "x-" + secret + "-tool"},
		{Name: "read\nonly"},
	}); err != nil {
		t.Fatalf("storeTools: %v", err)
	}
	cs := clientFor(t, m.Server())

	// Близкое имя с секретом: секрет маскируется и в запрошенном, и в подсказанном.
	res := call(t, cs, "invoke_command", map[string]any{
		"server": "alpha", "command_name": "x-" + secret + "-too", "parameters": map[string]any{},
	})
	if !res.IsError {
		t.Fatalf("опечатка прошла: %s", resultText(t, res))
	}
	text := resultText(t, res)
	if strings.Contains(text, secret) {
		t.Fatalf("секрет утёк в подсказку: %q", text)
	}
	if !strings.Contains(text, "***") {
		t.Fatalf("нет маски секрета: %q", text)
	}
	if strings.Contains(text, "\n") {
		t.Fatalf("подсказка с секретом дала лишнюю строку: %q", text)
	}

	// Имя с переводом строки: подсказка экранирует его, а не рвёт сообщение.
	res = call(t, cs, "invoke_command", map[string]any{
		"server": "alpha", "command_name": "read\nonl", "parameters": map[string]any{},
	})
	if !res.IsError {
		t.Fatalf("опечатка с newline прошла: %s", resultText(t, res))
	}
	text = resultText(t, res)
	if !strings.Contains(text, `"read\nonly"`) || strings.Contains(text, "\n") {
		t.Fatalf("newline в имени не экранирован: %q", text)
	}
	if got := atomic.LoadInt32(&dials); got != 0 {
		t.Fatalf("подсказка подняла сервер: %d соединений", got)
	}
}

func TestUnknownToolWithoutCloseNameOrWarmCache(t *testing.T) {
	var dials int32
	m := testManager(&config.Config{Servers: []*config.Server{stdio("alpha")}}, &dials, 0)
	defer m.Close()
	e := m.find("alpha")
	if err := m.storeTools(context.Background(), e, []*mcp.Tool{{Name: "echo"}}); err != nil {
		t.Fatalf("storeTools: %v", err)
	}
	cs := clientFor(t, m.Server())

	res := call(t, cs, "invoke_command", map[string]any{
		"server": "alpha", "command_name": "nope", "parameters": map[string]any{},
	})
	if !res.IsError || resultText(t, res) != `неизвестный инструмент "nope" у сервера "alpha"` {
		t.Fatalf("без близких имён текст должен быть прежним: %q", resultText(t, res))
	}

	// Пустой кэш: сервер не поднимается, подсказки нет.
	if err := m.storeTools(context.Background(), e, []*mcp.Tool{}); err != nil {
		t.Fatalf("storeTools: %v", err)
	}
	res = call(t, cs, "invoke_command", map[string]any{
		"server": "alpha", "command_name": "ecko", "parameters": map[string]any{},
	})
	if !res.IsError {
		t.Fatalf("пустой кэш пропустил имя: %s", resultText(t, res))
	}
	if text := resultText(t, res); text != `неизвестный инструмент "ecko" у сервера "alpha"` {
		t.Fatalf("пустой кэш дал подсказку: %q", text)
	}
	if got := atomic.LoadInt32(&dials); got != 0 {
		t.Fatalf("пустой кэш поднял сервер: %d соединений", got)
	}
	if got := suggestToolNames("echo", nil); got != nil {
		t.Fatalf("nil-кэш дал подсказку: %v", got)
	}
}
