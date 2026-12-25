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
