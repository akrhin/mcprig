package mcpserver

import (
	"context"
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

// dataScrubUpstream serves the structured answer shapes used to prove that
// envelope.data is masked with the whole set's secrets.
func dataScrubUpstream(secretB string) func(context.Context) (*mcp.ClientSession, error) {
	return func(ctx context.Context) (*mcp.ClientSession, error) {
		s := mcp.NewServer(&mcp.Implementation{Name: "downstream", Version: "test"}, nil)
		empty := objectSchema(map[string]any{})
		s.AddTool(&mcp.Tool{Name: "plain-structured", InputSchema: empty}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{
				Content: []mcp.Content{&mcp.TextContent{Text: "plain log without secret"}},
				StructuredContent: map[string]any{
					"items":    []any{map[string]any{"note": "prefix " + secretB + " suffix", "count": float64(7), "ok": true}},
					"nested":   map[string]any{"other": secretB},
					"password": "shortval",
				},
			}, nil
		})
		s.AddTool(&mcp.Tool{Name: "fastmcp-secret", InputSchema: empty}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			raw, err := json.Marshal(map[string]any{"token_value": secretB, "n": 5})
			if err != nil {
				return nil, err
			}
			return &mcp.CallToolResult{
				Content:           []mcp.Content{&mcp.TextContent{Text: "log fastmcp"}},
				StructuredContent: map[string]any{"result": string(raw)},
			}, nil
		})
		st, ct := mcp.NewInMemoryTransports()
		if _, err := s.Connect(ctx, st, nil); err != nil {
			return nil, err
		}
		return mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil).
			Connect(ctx, ct, nil)
	}
}

// TestEnvelopeDataScrubsOtherServerSecret: envelope.data (structuredContent,
// FastMCP result and both copies in content[0].text) is masked with the whole
// set's secrets, not only the server's own, and by secret key name as well.
func TestEnvelopeDataScrubsOtherServerSecret(t *testing.T) {
	const secretB = "Qp7K" + "3m9Qp2vN4bR6tY1"
	srvA := stdio("alpha")
	srvB := stdio("beta")
	srvB.Env = map[string]string{"OTHER_TOKEN": secretB}
	m := New(&config.Config{Servers: []*config.Server{srvA, srvB}}, "test", nil)
	defer m.Close()

	e := m.find("alpha")
	if e == nil {
		t.Fatal("нет записи alpha")
	}
	if slices.Contains(e.secretList(), secretB) {
		t.Fatalf("секрет beta не должен принадлежать alpha: %v", e.secretList())
	}
	if !slices.Contains(m.allSecrets(), secretB) {
		t.Fatalf("секрет beta не попал в allSecrets(): %v", m.allSecrets())
	}
	if !config.IsSecretName("password") {
		t.Fatal("password обязан считаться секретным именем ключа")
	}

	up := dataScrubUpstream(secretB)
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) { return up(ctx) }

	t.Run("plain structured content direct", func(t *testing.T) {
		res := &mcp.CallToolResult{
			Content: []mcp.Content{&mcp.TextContent{Text: "plain log without secret"}},
			StructuredContent: map[string]any{
				"items":    []any{map[string]any{"note": "prefix " + secretB + " suffix", "count": float64(7), "ok": true}},
				"nested":   map[string]any{"other": secretB},
				"password": "shortval",
			},
		}
		out := m.envelopeResult("alpha", "plain-structured", time.Now(), res, nil)
		if out == nil || out.IsError {
			t.Fatalf("envelopeResult вернул ошибку: %#v", out)
		}
		env, ok := out.StructuredContent.(map[string]any)
		if !ok {
			t.Fatalf("нет envelope в structuredContent: %T", out.StructuredContent)
		}
		contentText := out.Content[0].(*mcp.TextContent).Text
		if strings.Contains(contentText, secretB) || !strings.Contains(contentText, "***") {
			t.Fatalf("content[0].text содержит секрет B: %q", contentText)
		}
		structuredJSON, err := json.Marshal(out.StructuredContent)
		if err != nil {
			t.Fatalf("marshal envelope: %v", err)
		}
		if strings.Contains(string(structuredJSON), secretB) || !strings.Contains(string(structuredJSON), "***") {
			t.Fatalf("structuredContent содержит секрет B: %s", structuredJSON)
		}

		data, ok := env["data"].(map[string]any)
		if !ok {
			t.Fatalf("env.data не объект: %T %#v", env["data"], env["data"])
		}
		dataJSON, err := json.Marshal(env["data"])
		if err != nil {
			t.Fatalf("marshal data: %v", err)
		}
		if strings.Contains(string(dataJSON), secretB) || !strings.Contains(string(dataJSON), "***") {
			t.Fatalf("env.data содержит секрет B: %s", dataJSON)
		}
		items, ok := data["items"].([]any)
		if !ok || len(items) != 1 {
			t.Fatalf("data.items = %T %#v", data["items"], data["items"])
		}
		item, ok := items[0].(map[string]any)
		if !ok {
			t.Fatalf("data.items[0] = %T", items[0])
		}
		if item["note"] != "prefix *** suffix" {
			t.Fatalf("items[0].note = %q, ждали окружение с маской", item["note"])
		}
		if asInt(t, item["count"]) != 7 {
			t.Fatalf("items[0].count = %T %v, ждали 7", item["count"], item["count"])
		}
		if item["ok"] != true {
			t.Fatalf("items[0].ok = %#v", item["ok"])
		}
		nested, ok := data["nested"].(map[string]any)
		if !ok || nested["other"] != "***" {
			t.Fatalf("nested.other = %#v", data["nested"])
		}
		if data["password"] != "***" {
			t.Fatalf("password = %#v, ждали *** по секретному имени ключа", data["password"])
		}
		orig := res.StructuredContent.(map[string]any)
		if orig["password"] != "shortval" || orig["nested"].(map[string]any)["other"] != secretB {
			t.Fatalf("исходный structuredContent мутирован: %#v", orig)
		}
	})

	t.Run("plain structured content via invokeCommand", func(t *testing.T) {
		res, err := m.invokeCommand(context.Background(), toolReq("invoke_command", `{"server":"alpha","command_name":"plain-structured","envelope":true}`))
		if err != nil {
			t.Fatalf("invokeCommand: %v", err)
		}
		if res == nil || res.IsError {
			t.Fatalf("invokeCommand вернул ошибку: %#v", res)
		}
		env, ok := res.StructuredContent.(map[string]any)
		if !ok {
			t.Fatalf("нет envelope: %T", res.StructuredContent)
		}
		if text := resultText(t, res); strings.Contains(text, secretB) || !strings.Contains(text, "***") {
			t.Fatalf("content[0].text содержит секрет B: %q", text)
		}
		data, ok := env["data"].(map[string]any)
		if !ok {
			t.Fatalf("env.data не объект: %T %#v", env["data"], env["data"])
		}
		item, ok := data["items"].([]any)[0].(map[string]any)
		if !ok {
			t.Fatalf("data.items[0] = %#v", data["items"])
		}
		if item["note"] != "prefix *** suffix" || asInt(t, item["count"]) != 7 || item["ok"] != true {
			t.Fatalf("items[0] = %#v", item)
		}
		if data["nested"].(map[string]any)["other"] != "***" || data["password"] != "***" {
			t.Fatalf("секретные поля не закрыты: %#v", data)
		}
	})

	t.Run("fastmcp wrapped json", func(t *testing.T) {
		res, err := m.invokeCommand(context.Background(), toolReq("invoke_command", `{"server":"alpha","command_name":"fastmcp-secret","envelope":true}`))
		if err != nil {
			t.Fatalf("invokeCommand: %v", err)
		}
		if res == nil || res.IsError {
			t.Fatalf("invokeCommand вернул ошибку: %#v", res)
		}
		env, ok := res.StructuredContent.(map[string]any)
		if !ok {
			t.Fatalf("нет envelope: %T", res.StructuredContent)
		}
		if text := resultText(t, res); strings.Contains(text, secretB) || !strings.Contains(text, "***") {
			t.Fatalf("content[0].text содержит секрет B: %q", text)
		}
		data, ok := env["data"].(map[string]any)
		if !ok {
			t.Fatalf("env.data не развёрнут в объект: %T %#v", env["data"], env["data"])
		}
		if data["token_value"] != "***" {
			t.Fatalf("token_value = %#v, ждали ***", data["token_value"])
		}
		if asInt(t, data["n"]) != 5 {
			t.Fatalf("n = %T %v, ждали 5", data["n"], data["n"])
		}
	})
}

// TestEnvelopeDataScrubPreservesUnchangedAndTruncationMarker: redaction leaves
// harmless data alone and keeps the structural truncation marker intact.
func TestEnvelopeDataScrubPreservesUnchangedAndTruncationMarker(t *testing.T) {
	t.Run("unchanged", func(t *testing.T) {
		if config.IsSecretName("remark") {
			t.Fatal("remark не должен считаться секретным именем ключа")
		}
		m := New(&config.Config{Servers: []*config.Server{stdio("s")}}, "test", nil)
		defer m.Close()
		original := map[string]any{"data": map[string]any{"list": []any{map[string]any{"remark": "abc-123-uuid"}}}}
		res := &mcp.CallToolResult{
			Content:           []mcp.Content{&mcp.TextContent{Text: "plain log"}},
			StructuredContent: original,
		}
		out := m.envelopeResult("s", "unchanged", time.Now(), res, nil)
		env, ok := out.StructuredContent.(map[string]any)
		if !ok {
			t.Fatalf("нет envelope: %T", out.StructuredContent)
		}
		if env["truncated"] != false {
			t.Fatalf("truncated = %#v, ждали false", env["truncated"])
		}
		if !reflect.DeepEqual(env["data"], original) {
			t.Fatalf("env.data изменён: %#v, исходный %#v", env["data"], original)
		}
	})

	t.Run("truncation marker", func(t *testing.T) {
		t.Setenv("MCPRIG_DATA_DIR", t.TempDir())
		m := fixManager(t, &config.Config{Servers: []*config.Server{stdio("s")}}, nil, "")
		cs := clientFor(t, m.Server())

		res := call(t, cs, "invoke_command", map[string]any{
			"server": "s", "command_name": "big-structured",
			"parameters": map[string]any{"n": 30}, "maxBytes": 1000, "envelope": true,
		})
		if res.IsError {
			t.Fatalf("envelope до truncate вернул ошибку: %s", resultText(t, res))
		}
		env := envelopeOf(t, res)
		if env["ok"] != true || env["truncated"] != true {
			t.Fatalf("ok=%v truncated=%v, ждали true/true: %v", env["ok"], env["truncated"], env)
		}
		data, ok := env["data"].(map[string]any)
		if !ok {
			t.Fatalf("env.data не объект: %T %#v", env["data"], env["data"])
		}
		meta, ok := data["_mcprig_truncated"].(map[string]any)
		if !ok {
			t.Fatalf("в data нет _mcprig_truncated: %#v", data)
		}
		total := asInt(t, meta["total_items"])
		returned := asInt(t, meta["returned_items"])
		originalBytes := asInt(t, meta["original_bytes"])
		if total != 30 || returned <= 0 || returned >= total {
			t.Fatalf("маркер: total=%d returned=%d, ждали 30 и 0<returned<30", total, returned)
		}
		if originalBytes <= 1000 {
			t.Fatalf("original_bytes = %d, ждали > 1000", originalBytes)
		}
		inner, ok := data["data"].(map[string]any)
		if !ok {
			t.Fatalf("data.data = %T", data["data"])
		}
		list, ok := inner["list"].([]any)
		if !ok || len(list) != returned {
			t.Fatalf("list = %T len %d, ждали %d", inner["list"], len(list), returned)
		}
		if first, ok := list[0].(string); !ok || first != strings.Repeat("z", 100) {
			t.Fatalf("list[0] искажён: %T %q", list[0], list[0])
		}
		ref, ok := meta["ref"].(string)
		if !ok || ref == "" || strings.Contains(ref, "***") {
			t.Fatalf("ref искажён: %#v", meta["ref"])
		}
		if lp, exists := meta["local_path"]; exists {
			s, ok := lp.(string)
			if !ok || s == "" || strings.Contains(s, "***") {
				t.Fatalf("local_path искажён: %#v", lp)
			}
		}

		f1 := call(t, cs, "invoke_command", map[string]any{
			"server": "s", "command_name": "small-structured-big-text",
			"parameters": map[string]any{"n": 5000}, "maxBytes": 1000, "envelope": true,
		})
		if f1.IsError {
			t.Fatalf("ветка C F1 вернула ошибку: %s", resultText(t, f1))
		}
		f1Env := envelopeOf(t, f1)
		if f1Env["ok"] != true || f1Env["truncated"] != true {
			t.Fatalf("ветка C F1: ok=%v truncated=%v", f1Env["ok"], f1Env["truncated"])
		}
		if !sameJSON(t, f1Env["data"], map[string]any{"ok": true, "value": "small"}) {
			t.Fatalf("ветка C F1 data = %#v", f1Env["data"])
		}
	})
}

// TestEnvelopeTextJSONParsesBeforeScrub: JSON text is parsed from the raw
// upstream text before text scrubbing, so a short secret matching a JSON
// number token (1e21 in count and password) does not corrupt the parse;
// data keeps the exact number (json.Number, literal 1e21) and masks only the
// secret string, while text is still masked.
func TestEnvelopeTextJSONParsesBeforeScrub(t *testing.T) {
	const numStr = "1e21"
	srvA := stdio("alpha")
	srvB := stdio("beta")
	srvB.Env = map[string]string{"API_TOKEN": numStr}
	m := New(&config.Config{Servers: []*config.Server{srvA, srvB}}, "test", nil)
	defer m.Close()

	if slices.Contains(m.find("alpha").secretList(), numStr) {
		t.Fatalf("секрет beta не должен принадлежать alpha: %v", m.find("alpha").secretList())
	}
	if !slices.Contains(srvB.ExplicitSecrets(), numStr) {
		t.Fatalf("секрет %q не попал в ExplicitSecrets(): %v", numStr, srvB.ExplicitSecrets())
	}
	if !slices.Contains(m.allSecrets(), numStr) {
		t.Fatalf("секрет %q не попал в allSecrets(): %v", numStr, m.allSecrets())
	}

	raw, err := json.Marshal(map[string]any{
		"count":    json.Number(numStr),
		"password": numStr,
		"ratio":    2.5,
	})
	if err != nil {
		t.Fatalf("marshal ответа: %v", err)
	}
	if !strings.Contains(string(raw), ":"+numStr+",") {
		t.Fatalf("сырой JSON не содержит числовой токен %q: %s", numStr, raw)
	}

	res := &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: string(raw)}},
	}
	if res.StructuredContent != nil {
		t.Fatal("StructuredContent должен быть nil")
	}
	out := m.envelopeResult("alpha", "text-json", time.Now(), res, nil)
	if out == nil || out.IsError {
		t.Fatalf("envelopeResult вернул ошибку: %#v", out)
	}
	env, ok := out.StructuredContent.(map[string]any)
	if !ok {
		t.Fatalf("нет envelope в structuredContent: %T", out.StructuredContent)
	}
	if env["ok"] != true || env["truncated"] != false {
		t.Fatalf("ok=%v truncated=%v, ждали true/false", env["ok"], env["truncated"])
	}
	data, ok := env["data"].(map[string]any)
	if !ok || data == nil {
		t.Fatalf("env.data не объект: %T %#v", env["data"], env["data"])
	}
	if count, ok := data["count"].(json.Number); !ok || count.String() != numStr {
		t.Fatalf("data.count = %T %v, ждали json.Number(%q)", data["count"], data["count"], numStr)
	}
	if data["password"] != "***" {
		t.Fatalf("data.password = %#v, ждали ***", data["password"])
	}
	if ratio, ok := data["ratio"].(json.Number); !ok || ratio.String() != "2.5" {
		t.Fatalf("data.ratio = %T %v, ждали json.Number(2.5)", data["ratio"], data["ratio"])
	}
	envText, ok := env["text"].(string)
	if !ok || strings.Contains(envText, numStr) || !strings.Contains(envText, "***") {
		t.Fatalf("env.text содержит секрет или без маски: %q", envText)
	}
	contentText := out.Content[0].(*mcp.TextContent).Text
	structuredJSON, err := json.Marshal(env)
	if err != nil {
		t.Fatalf("marshal envelope: %v", err)
	}
	if !strings.Contains(string(structuredJSON), `"count":1e21`) {
		t.Fatalf("data.count потерял точный литерал 1e21: %s", structuredJSON)
	}
	for _, got := range []string{contentText, string(structuredJSON)} {
		if !strings.Contains(got, "***") {
			t.Fatalf("текст конверта без маски: %s", got)
		}
		if strings.Contains(got, `"password":"`+numStr+`"`) || strings.Contains(got, `\"password\":\"`+numStr+`\"`) {
			t.Fatalf("секрет в password не замаскирован: %s", got)
		}
	}
}
