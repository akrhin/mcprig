package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"sync/atomic"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

// list_servers на проводе: content[0].text — полный валидный JSON;
// healthy/error несут true/false, unknown (probe:false) — healthy:null.
func TestListServersWireJSON(t *testing.T) {
	cfg := &config.Config{Servers: []*config.Server{stdio("ok"), stdio("bad")}}
	var dials int32
	m := New(cfg, "test", nil)
	m.dial = func(ctx context.Context, srv *config.Server) (*mcp.ClientSession, error) {
		atomic.AddInt32(&dials, 1)
		if srv.Name == "bad" {
			return nil, errors.New("dial refused")
		}
		return upstream(ctx)
	}
	t.Cleanup(func() { _ = m.Close() })
	cs := clientFor(t, m.Server())

	res := call(t, cs, "list_servers", nil)
	if res.IsError {
		t.Fatalf("list_servers isError: %s", resultText(t, res))
	}
	text := resultText(t, res)
	if text == "" {
		t.Fatal("list_servers вернул пустой content[0].text")
	}
	var top map[string]any
	if err := json.Unmarshal([]byte(text), &top); err != nil {
		t.Fatalf("content[0].text не JSON: %v", err)
	}
	// jsonResult (result.go) кладёт ответ только в Content; если
	// StructuredContent появится, он обязан совпадать с текстом.
	if res.StructuredContent == nil {
		t.Log("StructuredContent отсутствует: jsonResult отдаёт только content[0].text")
	} else {
		raw, err := json.Marshal(res.StructuredContent)
		if err != nil {
			t.Fatalf("marshal StructuredContent: %v", err)
		}
		var structured map[string]any
		if err := json.Unmarshal(raw, &structured); err != nil {
			t.Fatalf("unmarshal StructuredContent: %v", err)
		}
		if !reflect.DeepEqual(structured, top) {
			t.Fatalf("StructuredContent не совпадает с текстом:\n%v\n%v", structured, top)
		}
	}
	rows := wireRows(t, top)
	ok, bad := rows["ok"], rows["bad"]
	if ok == nil || bad == nil {
		t.Fatalf("нет строк ok/bad: %v", rows)
	}
	if h, isBool := ok["healthy"].(bool); !isBool || !h || ok["state"] != "ready" {
		t.Fatalf("ok: healthy=%v state=%v", ok["healthy"], ok["state"])
	}
	if h, isBool := bad["healthy"].(bool); !isBool || h || bad["state"] != "error" {
		t.Fatalf("bad: healthy=%v state=%v (%v)", bad["healthy"], bad["state"], bad)
	}
	if msg, _ := bad["error"].(string); msg == "" {
		t.Fatalf("bad: нет error: %v", bad)
	}

	// probe:false — здоровье не проверялось: healthy:null и unknown:true.
	res = call(t, cs, "list_servers", map[string]any{"probe": false})
	if res.IsError {
		t.Fatalf("list_servers probe:false isError: %s", resultText(t, res))
	}
	text = resultText(t, res)
	if err := json.Unmarshal([]byte(text), &top); err != nil {
		t.Fatalf("probe:false content[0].text не JSON: %v", err)
	}
	for name, row := range wireRows(t, top) {
		healthy, present := row["healthy"]
		if !present || healthy != nil {
			t.Fatalf("%s: healthy=%v present=%v, ждём null", name, healthy, present)
		}
		if unknown, _ := row["unknown"].(bool); !unknown {
			t.Fatalf("%s: unknown=%v, ждём true", name, row["unknown"])
		}
		if row["state"] != "unknown" {
			t.Fatalf("%s: state=%v, ждём unknown", name, row["state"])
		}
	}
}

func wireRows(t *testing.T, top map[string]any) map[string]map[string]any {
	t.Helper()
	list, ok := top["servers"].([]any)
	if !ok {
		t.Fatalf("нет массива servers: %v", top)
	}
	rows := make(map[string]map[string]any, len(list))
	for _, item := range list {
		row, ok := item.(map[string]any)
		if !ok {
			t.Fatalf("строка сервера не объект: %v", item)
		}
		name, _ := row["name"].(string)
		rows[name] = row
	}
	return rows
}
