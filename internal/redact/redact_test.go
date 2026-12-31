package redact

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// CallToolResult маскирует верхнеуровневый _meta и по имени секретного ключа,
// и по инвентарю значений, не портя форму Content/StructuredContent и не
// мутируя исходный результат.
func TestCallToolResultMasksMetaByNameAndInventory(t *testing.T) {
	const inventorySecret = "inventory-secret-value"
	res := &mcp.CallToolResult{
		Meta: mcp.Meta{
			"api_key":       "by-name",
			"authorization": "Bearer by-name",
			"token":         "tok-by-name",
			"note":          "value " + inventorySecret,
			"keep":          "ok",
			"nested": map[string]any{
				"secret":  "nested-by-name",
				"visible": "yes",
			},
		},
		Content: []mcp.Content{&mcp.TextContent{
			Text: "body " + inventorySecret,
			Meta: mcp.Meta{"api_key": "content-by-name", "keep": "content-ok"},
		}},
		StructuredContent: map[string]any{
			"api_key": "structured-by-name",
			"raw":     inventorySecret,
			"keep":    "structured-ok",
		},
	}
	got := CallToolResult(res, []string{inventorySecret})
	if got == res {
		t.Fatal("изменённый результат обязан быть копией")
	}
	for key, want := range map[string]string{
		"api_key":       "***",
		"authorization": "***",
		"token":         "***",
		"note":          "value ***",
		"keep":          "ok",
	} {
		if got.Meta[key] != want {
			t.Errorf("Meta[%q] = %#v, want %q", key, got.Meta[key], want)
		}
	}
	nested, ok := got.Meta["nested"].(map[string]any)
	if !ok || nested["secret"] != "***" || nested["visible"] != "yes" {
		t.Errorf("вложенный Meta испорчен: %#v", got.Meta["nested"])
	}
	text, ok := got.Content[0].(*mcp.TextContent)
	if !ok || text.Text != "body ***" || text.Meta["api_key"] != "***" || text.Meta["keep"] != "content-ok" {
		t.Errorf("Content испорчен: %#v", got.Content[0])
	}
	structured, ok := got.StructuredContent.(map[string]any)
	if !ok || structured["api_key"] != "***" || structured["raw"] != "***" || structured["keep"] != "structured-ok" {
		t.Errorf("StructuredContent испорчен: %#v", got.StructuredContent)
	}

	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	body := string(raw)
	for _, secret := range []string{"by-name", inventorySecret, "nested-by-name", "content-by-name", "structured-by-name"} {
		if strings.Contains(body, secret) {
			t.Errorf("секрет %q утёк в результат: %s", secret, body)
		}
	}

	// Исходный результат не изменён на месте.
	if res.Meta["api_key"] != "by-name" || res.Meta["note"] != "value "+inventorySecret {
		t.Errorf("исходный Meta изменён: %#v", res.Meta)
	}
	origNested := res.Meta["nested"].(map[string]any)
	if origNested["secret"] != "nested-by-name" {
		t.Errorf("вложенный исходный Meta изменён: %#v", origNested)
	}
	if origText := res.Content[0].(*mcp.TextContent); origText.Text != "body "+inventorySecret || origText.Meta["api_key"] != "content-by-name" {
		t.Errorf("исходный Content изменён: %#v", origText)
	}
	if origStructured := res.StructuredContent.(map[string]any); origStructured["api_key"] != "structured-by-name" || origStructured["raw"] != inventorySecret {
		t.Errorf("исходный StructuredContent изменён: %#v", origStructured)
	}
}

// Секрет только в Meta, Content/StructuredContent чистые: ветка metaChanged
// обязана скопировать результат, замаскировать Meta и не мутировать исходник.
func TestCallToolResultMasksMetaOnly(t *testing.T) {
	t.Run("by inventory", func(t *testing.T) {
		const secret = "meta-only-" + "inventory-secret"
		res := &mcp.CallToolResult{
			Meta:              mcp.Meta{"note": "value " + secret, "keep": "ok"},
			Content:           []mcp.Content{&mcp.TextContent{Text: "clean body"}},
			StructuredContent: map[string]any{"raw": "clean"},
		}
		got := CallToolResult(res, []string{secret})
		if got == res {
			t.Fatal("meta-only изменение обязано вернуть копию")
		}
		if got.Meta["note"] != "value ***" || got.Meta["keep"] != "ok" {
			t.Errorf("Meta = %#v", got.Meta)
		}
		if res.Meta["note"] != "value "+secret {
			t.Errorf("исходный Meta изменён: %#v", res.Meta)
		}
		if text := res.Content[0].(*mcp.TextContent); text.Text != "clean body" {
			t.Errorf("исходный Content изменён: %#v", text)
		}
		if structured := res.StructuredContent.(map[string]any); structured["raw"] != "clean" {
			t.Errorf("исходный StructuredContent изменён: %#v", structured)
		}
	})
	t.Run("by key name", func(t *testing.T) {
		res := &mcp.CallToolResult{
			Meta:              mcp.Meta{"api_key": "by-name-only", "keep": "ok"},
			Content:           []mcp.Content{&mcp.TextContent{Text: "clean body"}},
			StructuredContent: map[string]any{"raw": "clean"},
		}
		got := CallToolResult(res, nil)
		if got == res {
			t.Fatal("meta-only изменение по имени ключа обязано вернуть копию")
		}
		if got.Meta["api_key"] != "***" || got.Meta["keep"] != "ok" {
			t.Errorf("Meta = %#v", got.Meta)
		}
		if res.Meta["api_key"] != "by-name-only" {
			t.Errorf("исходный Meta изменён: %#v", res.Meta)
		}
	})
}

// Без совпадений результат возвращается тем же указателем: форма и данные не
// копируются и не меняются.
func TestCallToolResultNoSecretsReturnsSamePointer(t *testing.T) {
	benign := &mcp.CallToolResult{
		Meta:              mcp.Meta{"mode": "external", "keep": "ok"},
		Content:           []mcp.Content{&mcp.TextContent{Text: "plain text"}},
		StructuredContent: map[string]any{"raw": "plain"},
	}
	if got := CallToolResult(benign, nil); got != benign {
		t.Fatal("без секретов результат скопирован")
	}
	if got := CallToolResult(benign, []string{"unrelated-secret-value"}); got != benign {
		t.Fatal("без совпадений результат скопирован")
	}
	if got := CallToolResult(nil, []string{"unrelated-secret-value"}); got != nil {
		t.Fatal("nil-результат не сохранился")
	}
}

// A1: числовой секрет из инвентаря маскируется во всех числовых формах
// (json.Number, целые, float), а соседние большие числа остаются точными.
func TestStructuredMasksNumericSecretsKeepsLargeNumbers(t *testing.T) {
	const expSecret = "1e21"
	const intSecret = "9007199254740993"
	secrets := []string{expSecret, intSecret}
	in := map[string]any{
		"expNum":    json.Number(expSecret),
		"expFloat":  float64(1e21),
		"intNum":    json.Number(intSecret),
		"intValue":  int64(9007199254740993),
		"uintValue": uint64(9007199254740993),
		"huge":      json.Number("18446744073709551615"),
		"neighbor":  json.Number("9007199254740995"),
		"plain":     float64(2.5),
		"small":     int(7),
	}
	got, changed := Structured(in, secrets)
	if !changed {
		t.Fatal("числовые секреты не распознаны")
	}
	out := got.(map[string]any)
	for _, key := range []string{"expNum", "expFloat", "intNum", "intValue", "uintValue"} {
		if out[key] != "***" {
			t.Errorf("%s = %T %v, want ***", key, out[key], out[key])
		}
	}
	if n, ok := out["huge"].(json.Number); !ok || n.String() != "18446744073709551615" {
		t.Errorf("huge = %T %v, want exact json.Number", out["huge"], out["huge"])
	}
	if n, ok := out["neighbor"].(json.Number); !ok || n.String() != "9007199254740995" {
		t.Errorf("neighbor = %T %v, want exact json.Number", out["neighbor"], out["neighbor"])
	}
	if out["plain"] != float64(2.5) || out["small"] != int(7) {
		t.Errorf("обычные числа изменились: plain=%v small=%v", out["plain"], out["small"])
	}
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	for _, secret := range secrets {
		if strings.Contains(string(raw), secret) {
			t.Errorf("секрет %q утёк в JSON: %s", secret, raw)
		}
	}
	if !strings.Contains(string(raw), "18446744073709551615") {
		t.Errorf("большое число потерялось/округлилось: %s", raw)
	}
}

// A1: строка с JSON внутри (обёртка FastMCP) маскируется как JSON: числовой
// секрет становится "***", а не голым ***, соседнее большое число точно.
func TestStructuredStringJSONMasksNumericSecret(t *testing.T) {
	raw := `{"api_key":1e21,"big":18446744073709551616,"nested":{"n":12345678901234567890}}`
	in := map[string]any{"result": raw}
	got, changed := Structured(in, []string{"1e21", "12345678901234567890"})
	if !changed {
		t.Fatal("изменений нет")
	}
	s, ok := got.(map[string]any)["result"].(string)
	if !ok {
		t.Fatalf("result не строка: %T", got.(map[string]any)["result"])
	}
	var parsed map[string]any
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	if err := dec.Decode(&parsed); err != nil {
		t.Fatalf("после маски JSON сломан: %v (%s)", err, s)
	}
	if parsed["api_key"] != "***" {
		t.Errorf("api_key = %#v, want ***", parsed["api_key"])
	}
	if n, ok := parsed["big"].(json.Number); !ok || n.String() != "18446744073709551616" {
		t.Errorf("big = %#v, want exact number", parsed["big"])
	}
	nested := parsed["nested"].(map[string]any)
	if nested["n"] != "***" {
		t.Errorf("nested.n = %#v, want ***", nested["n"])
	}
	for _, secret := range []string{"1e21", "12345678901234567890"} {
		if strings.Contains(s, secret) {
			t.Errorf("секрет %q остался в строке: %s", secret, s)
		}
	}
}

// A1: SchemaValues маскирует числовые значения схемы так же.
func TestSchemaValuesMasksNumericSecret(t *testing.T) {
	got, changed := SchemaValues(map[string]any{
		"const": json.Number("1e21"),
		"x":     json.Number("18446744073709551616"),
		"y":     float64(1e21),
	}, []string{"1e21"})
	if !changed {
		t.Fatal("SchemaValues не увидел числовой секрет")
	}
	m := got.(map[string]any)
	if m["const"] != "***" || m["y"] != "***" {
		t.Errorf("const=%#v y=%#v, want ***", m["const"], m["y"])
	}
	if n, ok := m["x"].(json.Number); !ok || n.String() != "18446744073709551616" {
		t.Errorf("x = %#v, want exact", m["x"])
	}
}

// A1: текстовый JSON-блок с числовым секретом остаётся валидным JSON с "***",
// а не с голым *** (иначе envelope теряет data).
func TestContentJSONTextMasksNumericSecret(t *testing.T) {
	raw := `{"api_key":1e21,"big":18446744073709551616}`
	res := &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: raw}}}
	got := CallToolResult(res, []string{"1e21"})
	text := got.Content[0].(*mcp.TextContent).Text
	var parsed map[string]any
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	if err := dec.Decode(&parsed); err != nil {
		t.Fatalf("JSON text broken by mask: %v (%s)", err, text)
	}
	if parsed["api_key"] != "***" {
		t.Fatalf("api_key = %#v, want ***", parsed["api_key"])
	}
	if n, ok := parsed["big"].(json.Number); !ok || n.String() != "18446744073709551616" {
		t.Fatalf("big = %#v, want exact", parsed["big"])
	}
}
