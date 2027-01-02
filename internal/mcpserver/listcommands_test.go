package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

// Один упавший сервер в списке не скрывает ответы остальных.
func TestListCommandsPartialFailure(t *testing.T) {
	var dials int32
	m := testManager(&config.Config{Servers: []*config.Server{stdio("alpha")}}, &dials, 0)
	defer m.Close()
	cs := clientFor(t, m.Server())

	res := call(t, cs, "list_commands", map[string]any{"servers": []string{"alpha", "nope"}})
	if res.IsError {
		t.Fatalf("упал один — ошибка не должна скрывать ответ остальных: %s", resultText(t, res))
	}
	var out map[string]json.RawMessage
	if err := json.Unmarshal([]byte(resultText(t, res)), &out); err != nil {
		t.Fatalf("ответ не карта: %v (%s)", err, resultText(t, res))
	}
	var cmds []struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal(out["alpha"], &cmds); err != nil || len(cmds) != 3 {
		t.Fatalf("alpha: %v, %s", err, out["alpha"])
	}
	var bad struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(out["nope"], &bad); err != nil || !strings.Contains(bad.Error, "неизвестный сервер") {
		t.Fatalf("nope: %v, %s", err, out["nope"])
	}

	all := call(t, cs, "list_commands", map[string]any{"servers": []string{"nope", "gone"}})
	if !all.IsError {
		t.Fatalf("все упали — ожидалась ошибка, получили %s", resultText(t, all))
	}
}

// prefix keeps only names starting with it, in both forms, without touching
// the cache used by later calls.
func TestListCommandsPrefixFilter(t *testing.T) {
	var dials int32
	m := testManager(&config.Config{Servers: []*config.Server{stdio("alpha"), stdio("beta")}}, &dials, 0)
	defer m.Close()
	cs := clientFor(t, m.Server())

	single := call(t, cs, "list_commands", map[string]any{"server": "alpha", "prefix": "DA"})
	var one []struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal([]byte(resultText(t, single)), &one); err != nil {
		t.Fatalf("ответ не массив: %v", err)
	}
	if len(one) != 1 || one[0].Name != "danger-zone" {
		t.Fatalf("prefix case-insensitive: got %+v", one)
	}

	multi := call(t, cs, "list_commands", map[string]any{
		"servers": []string{"alpha", "beta"}, "prefix": "ec",
	})
	var many map[string][]struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal([]byte(resultText(t, multi)), &many); err != nil {
		t.Fatalf("ответ не карта: %v", err)
	}
	for _, server := range []string{"alpha", "beta"} {
		if len(many[server]) != 1 || many[server][0].Name != "echo" {
			t.Fatalf("%s: prefix не отфильтровал: %+v", server, many[server])
		}
	}

	if empty := call(t, cs, "list_commands", map[string]any{"server": "alpha", "prefix": "zzz"}); empty.IsError ||
		strings.TrimSpace(resultText(t, empty)) != "[]" {
		t.Fatalf("пустой фильтр должен дать [], получили %s", resultText(t, empty))
	}

	unfiltered := call(t, cs, "list_commands", map[string]any{"server": "alpha"})
	var all []struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal([]byte(resultText(t, unfiltered)), &all); err != nil || len(all) != 3 {
		t.Fatalf("кэш схем испорчен фильтром: %v, %s", err, resultText(t, unfiltered))
	}
}

// A catalog over maxBytes is cut like any other answer, and the whole one lands
// in a file the marker names.
func TestListCommandsTruncatesHugeCatalog(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MCPRIG_DATA_DIR", dir)
	m := New(&config.Config{Servers: []*config.Server{stdio("wide")}}, "test", nil)
	m.dial = func(context.Context, *config.Server) (*mcp.ClientSession, error) {
		s := mcp.NewServer(&mcp.Implementation{Name: "wide", Version: "test"}, nil)
		for i := range 40 {
			s.AddTool(&mcp.Tool{
				Name:        fmt.Sprintf("tool-%02d", i),
				Description: strings.Repeat("d", 1000),
				InputSchema: objectSchema(map[string]any{}),
			}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
				return &mcp.CallToolResult{}, nil
			})
		}
		st, ct := mcp.NewInMemoryTransports()
		if _, err := s.Connect(context.Background(), st, nil); err != nil {
			return nil, err
		}
		return mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil).
			Connect(context.Background(), ct, nil)
	}
	t.Cleanup(func() { _ = m.Close() })
	cs := clientFor(t, m.Server())

	// Without maxBytes the catalog arrives whole: the old contract, untouched.
	whole := resultText(t, call(t, cs, "list_commands", map[string]any{"server": "wide"}))
	var catalog []any
	if err := json.Unmarshal([]byte(whole), &catalog); err != nil {
		t.Fatalf("без maxBytes каталог должен быть целым JSON: %v", err)
	}
	if len(catalog) != 40 {
		t.Fatalf("без maxBytes в каталоге %d команд, ожидалось 40", len(catalog))
	}
	if !strings.Contains(whole, "tool-39") || strings.Contains(whole, "[обрезано: ") {
		t.Fatalf("без maxBytes каталог обрезан")
	}

	// Text-only каталог режется как текст: голова плюс маркер, полный — в файле.
	text := resultText(t, call(t, cs, "list_commands", map[string]any{"server": "wide", "maxBytes": 2000}))
	if len(text) > 2000 {
		t.Fatalf("ответ %d байт при maxBytes 2000", len(text))
	}
	i := strings.Index(text, "\n[обрезано: ")
	if i <= 0 || !strings.HasPrefix(whole, text[:i]) {
		t.Fatalf("усечённый каталог не голова полного: %q", text)
	}
	path := dumpPath(t, text)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("полный каталог не выгружен: %v", err)
	}
	if len(data) < 2000 || !strings.Contains(string(data), "tool-39") {
		t.Fatalf("файл не содержит полный каталог: %d байт", len(data))
	}

	// describe_commands takes the same cap.
	fullDesc := resultText(t, call(t, cs, "describe_commands", map[string]any{
		"server": "wide", "command_names": []string{"tool-00", "tool-01"},
	}))
	if len(fullDesc) <= 100 || !strings.Contains(fullDesc, "tool-00") || !strings.Contains(fullDesc, "tool-01") {
		t.Fatalf("полный describe_commands неожиданный: %d байт %q", len(fullDesc), fullDesc)
	}
	// Крупный лимит, чтобы длинный путь каталога данных не выталкивал
	// полный локальный маркер в fallback; проверяем контракт, а не весь текст.
	const describeCap = 1024
	if len(fullDesc) <= describeCap {
		t.Fatalf("полный describe_commands %d байт не превышает лимит %d", len(fullDesc), describeCap)
	}
	described := resultText(t, call(t, cs, "describe_commands", map[string]any{
		"server": "wide", "command_names": []string{"tool-00", "tool-01"}, "maxBytes": describeCap,
	}))
	i = strings.Index(described, "\n[обрезано: ")
	if i <= 0 || !strings.HasSuffix(described, "]") {
		t.Fatalf("describe_commands без головы/маркера: %q", described)
	}
	head, marker := described[:i], described[i+1:]
	if !strings.HasPrefix(fullDesc, head) {
		t.Fatalf("голова describe_commands не префикс полного: %q", head)
	}
	path = dumpPath(t, described)
	token := ownerPartsFile(t, path)
	prefix := fmt.Sprintf("[обрезано: %d из %d байт, ", len(head), len(fullDesc))
	if !strings.HasPrefix(marker, prefix) || !strings.HasSuffix(marker, "]") {
		t.Fatalf("маркер describe_commands: %q", marker)
	}
	if !strings.Contains(marker, path+"?t="+token) {
		t.Fatalf("маркер describe_commands не называет дамп %s?t=%s: %q", path, token, marker)
	}
	if len(described) > describeCap {
		t.Fatalf("ответ %d байт при maxBytes %d (маркер %d)", len(described), describeCap, len(marker))
	}
	data, err = os.ReadFile(path)
	if err != nil {
		t.Fatalf("дамп describe_commands: %v", err)
	}
	if string(data) != fullDesc {
		t.Fatalf("дамп describe_commands %d байт != полный %d", len(data), len(fullDesc))
	}
	if !strings.Contains(string(data), "tool-00") || !strings.Contains(string(data), "tool-01") {
		t.Fatalf("в дампе нет имён инструментов фикстуры")
	}

	// Граница maxBytes 255/256: ниже минимума схемы — отказ, на 256 — режет
	// и выгружает полный каталог.
	below := call(t, cs, "list_commands", map[string]any{"server": "wide", "maxBytes": 255})
	if !below.IsError || !strings.Contains(resultText(t, below), "256") {
		t.Fatalf("list_commands maxBytes=255: isError=%v %q", below.IsError, resultText(t, below))
	}
	at := call(t, cs, "list_commands", map[string]any{"server": "wide", "maxBytes": 256})
	if at.IsError {
		t.Fatalf("list_commands maxBytes=256 refused: %s", resultText(t, at))
	}
	atText := resultText(t, at)
	if len(atText) > 256 || !strings.Contains(atText, "\n[обрезано: ") {
		t.Fatalf("list_commands maxBytes=256 shape: len=%d %q", len(atText), atText)
	}
	atPath := dumpPath(t, atText)
	if dumped, err := os.ReadFile(atPath); err != nil || !strings.Contains(string(dumped), "tool-39") {
		t.Fatalf("list_commands maxBytes=256 dump: err=%v len=%d", err, len(dumped))
	}
}

// richUpstream — in-memory сервер с аннотациями и схемой входа; secret, если
// задан, попадает в описание схемы и заголовок аннотаций.
func richUpstream(ctx context.Context, secret string) (*mcp.ClientSession, error) {
	title := "Lookup tool"
	cityDesc := "city to look up"
	cityDefault := "msk"
	if secret != "" {
		title = "annotations " + secret
		cityDesc = "city for " + secret
		cityDefault = secret
	}
	s := mcp.NewServer(&mcp.Implementation{Name: "rich", Version: "test"}, nil)
	s.AddTool(&mcp.Tool{
		Name:        "lookup",
		Description: "find a thing",
		InputSchema: objectSchema(map[string]any{
			"city":  map[string]any{"type": "string", "description": cityDesc, "default": cityDefault},
			"count": map[string]any{"type": "integer", "default": 42},
		}, "city"),
		Annotations: &mcp.ToolAnnotations{Title: title},
	}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok"}}}, nil
	})
	st, ct := mcp.NewInMemoryTransports()
	if _, err := s.Connect(ctx, st, nil); err != nil {
		return nil, err
	}
	return mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil).Connect(ctx, ct, nil)
}

func richManager(t *testing.T, secret string) *Manager {
	t.Helper()
	srv := stdio("rich")
	if secret != "" {
		srv.Env = map[string]string{"API_TOKEN": secret}
	}
	m := New(&config.Config{Servers: []*config.Server{srv}}, "test", nil)
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) {
		return richUpstream(ctx, secret)
	}
	t.Cleanup(func() { _ = m.Close() })
	return m
}

func cmdEntries(t *testing.T, res *mcp.CallToolResult) []map[string]json.RawMessage {
	t.Helper()
	if res.IsError {
		t.Fatalf("list_commands: %s", resultText(t, res))
	}
	var out []map[string]json.RawMessage
	if err := json.Unmarshal([]byte(resultText(t, res)), &out); err != nil {
		t.Fatalf("каталог не JSON: %v", err)
	}
	return out
}

// detail не указан — прежний компактный список с annotations и без
// inputSchema; явный full — с inputSchema; brief/names не меняются; потолок
// MCPRIG_LIST_DETAIL_MAX срезает схему.
func TestListCommandsAnnotationsAndFullSchema(t *testing.T) {
	m := richManager(t, "")
	cs := clientFor(t, m.Server())

	compact := cmdEntries(t, call(t, cs, "list_commands", map[string]any{"server": "rich"}))
	if len(compact) != 1 {
		t.Fatalf("ожидалась одна команда: %v", compact)
	}
	if _, ok := compact[0]["annotations"]; !ok {
		t.Fatalf("по умолчанию нет annotations: %v", compact[0])
	}
	if _, ok := compact[0]["inputSchema"]; ok {
		t.Fatalf("по умолчанию inputSchema протёк: %v", compact[0])
	}

	full := cmdEntries(t, call(t, cs, "list_commands", map[string]any{"server": "rich", "detail": "full"}))
	if len(full) != 1 {
		t.Fatalf("full: %v", full)
	}
	if _, ok := full[0]["annotations"]; !ok {
		t.Fatalf("full без annotations: %v", full[0])
	}
	raw, ok := full[0]["inputSchema"]
	if !ok {
		t.Fatalf("full без inputSchema: %v", full[0])
	}
	var schema struct {
		Type       string         `json:"type"`
		Properties map[string]any `json:"properties"`
		Required   []string       `json:"required"`
	}
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatalf("inputSchema не JSON: %v (%s)", err, raw)
	}
	if schema.Type != "object" || len(schema.Properties) != 2 || len(schema.Required) != 1 || schema.Required[0] != "city" {
		t.Fatalf("inputSchema потеряла структуру: %s", raw)
	}
	var ann struct {
		Title string `json:"title"`
	}
	if err := json.Unmarshal(full[0]["annotations"], &ann); err != nil || ann.Title != "Lookup tool" {
		t.Fatalf("annotations: %v (%s)", err, full[0]["annotations"])
	}

	brief := cmdEntries(t, call(t, cs, "list_commands", map[string]any{"server": "rich", "detail": "brief"}))
	if _, ok := brief[0]["inputSchema"]; ok {
		t.Fatalf("brief получил inputSchema: %v", brief[0])
	}
	if _, ok := brief[0]["annotations"]; !ok {
		t.Fatalf("brief потерял ключ annotations: %v", brief[0])
	}
	var names []string
	if err := json.Unmarshal([]byte(resultText(t, call(t, cs, "list_commands", map[string]any{"server": "rich", "detail": "names"}))), &names); err != nil || len(names) != 1 || names[0] != "lookup" {
		t.Fatalf("names: %v (%v)", names, err)
	}

	// Ветка servers: без detail схема не течёт, с явным full — приходит.
	many := call(t, cs, "list_commands", map[string]any{"servers": []string{"rich"}})
	var compactMap map[string][]map[string]json.RawMessage
	if err := json.Unmarshal([]byte(resultText(t, many)), &compactMap); err != nil {
		t.Fatalf("servers: %v", err)
	}
	if _, ok := compactMap["rich"][0]["inputSchema"]; ok {
		t.Fatalf("servers без detail вернул inputSchema: %v", compactMap["rich"][0])
	}
	if _, ok := compactMap["rich"][0]["annotations"]; !ok {
		t.Fatalf("servers без detail потерял annotations: %v", compactMap["rich"][0])
	}
	fullMany := call(t, cs, "list_commands", map[string]any{"servers": []string{"rich"}, "detail": "full"})
	var fullMap map[string][]map[string]json.RawMessage
	if err := json.Unmarshal([]byte(resultText(t, fullMany)), &fullMap); err != nil {
		t.Fatalf("servers full: %v", err)
	}
	if _, ok := fullMap["rich"][0]["inputSchema"]; !ok {
		t.Fatalf("servers full без inputSchema: %v", fullMap["rich"][0])
	}

	// Потолок brief срезает явный full: схема не течёт.
	t.Setenv("MCPRIG_LIST_DETAIL_MAX", "brief")
	capped := cmdEntries(t, call(t, cs, "list_commands", map[string]any{"server": "rich", "detail": "full"}))
	if _, ok := capped[0]["inputSchema"]; ok {
		t.Fatalf("потолок brief пропустил inputSchema: %v", capped[0])
	}
	if _, ok := capped[0]["annotations"]; !ok {
		t.Fatalf("потолок brief потерял annotations: %v", capped[0])
	}
}

// Секреты в inputSchema и annotations.title маскируются в commandListWithSchema до
// упаковки: metadata_scrub.go не трогали, но list_commands их не отдаёт.
func TestListCommandsFullMasksSchemaAndAnnotationSecrets(t *testing.T) {
	const secret = "schema-mask-value-9f2c"
	m := richManager(t, secret)
	cs := clientFor(t, m.Server())

	text := resultText(t, call(t, cs, "list_commands", map[string]any{"server": "rich", "detail": "full"}))
	if strings.Contains(text, secret) {
		t.Fatalf("секрет утёк в list_commands: %s", text)
	}
	if !strings.Contains(text, "***") {
		t.Fatalf("нет маски: %s", text)
	}
	var entries []struct {
		InputSchema map[string]any `json:"inputSchema"`
		Annotations struct {
			Title string `json:"title"`
		} `json:"annotations"`
	}
	if err := json.Unmarshal([]byte(text), &entries); err != nil {
		t.Fatalf("ответ не JSON: %v (%s)", err, text)
	}
	if len(entries) != 1 {
		t.Fatalf("записей %d", len(entries))
	}
	props, _ := entries[0].InputSchema["properties"].(map[string]any)
	city, _ := props["city"].(map[string]any)
	if city["type"] != "string" || city["default"] != "***" {
		t.Fatalf("схема не замаскирована: %#v", props["city"])
	}
	count, _ := props["count"].(map[string]any)
	if count["default"] != float64(42) {
		t.Fatalf("числовой default испорчен: %#v", props["count"])
	}
	if !strings.Contains(entries[0].Annotations.Title, "***") {
		t.Fatalf("annotations.title не замаскирован: %q", entries[0].Annotations.Title)
	}
}
