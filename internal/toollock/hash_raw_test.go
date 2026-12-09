package toollock

import (
	"encoding/json"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// keepExactSchemas подменяет схему на json.RawMessage; хэш обязан остаться
// каноническим — как у SDK-декода в map, иначе старые tools.lock.json и панель
// (свой map-декод) перестанут совпадать с набором и карантин закроет вызовы.
func TestHashRawSchemaMatchesDecoded(t *testing.T) {
	raw := json.RawMessage(`{"type":"object","properties":{` +
		`"nested":{"type":"object","properties":{"num":{"type":"number","default":12345678901234567890},"safe":{"type":"integer","default":42}}},` +
		`"safe":{"type":"integer","default":42}}}`)
	var decoded any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("разбор схемы: %v", err)
	}
	decodedTool := &mcp.Tool{Name: "run", Description: "d", InputSchema: decoded}
	rawTool := &mcp.Tool{Name: "run", Description: "d", InputSchema: raw}
	if a, b := Hash(decodedTool), Hash(rawTool); a != b {
		t.Fatalf("хэш RawMessage %s != хэш map %s", b, a)
	}

	// Тот же смысл в другом порядке ключей — тот же хэш.
	reordered := json.RawMessage(`{"properties":{"safe":{"default":42,"type":"integer"},` +
		`"nested":{"properties":{"safe":{"default":42,"type":"integer"},"num":{"default":12345678901234567890,"type":"number"}},"type":"object"}},` +
		`"type":"object"}`)
	if a, b := Hash(decodedTool), Hash(&mcp.Tool{Name: "run", Description: "d", InputSchema: reordered}); a != b {
		t.Fatalf("порядок ключей RawMessage поменял хэш: %s != %s", b, a)
	}

	// OutputSchema нормализуется так же.
	outRaw := json.RawMessage(`{"type":"object","properties":{"x":{"type":"number","default":9007199254740993}}}`)
	var outDecoded any
	if err := json.Unmarshal(outRaw, &outDecoded); err != nil {
		t.Fatalf("разбор outputSchema: %v", err)
	}
	if a, b := Hash(&mcp.Tool{Name: "run", OutputSchema: outDecoded}), Hash(&mcp.Tool{Name: "run", OutputSchema: outRaw}); a != b {
		t.Fatalf("хэш RawMessage outputSchema %s != хэш map %s", b, a)
	}
}
