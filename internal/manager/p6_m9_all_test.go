package manager

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/akrhin/mcprig/internal/stats"
)

// M9: ошибка чтения части журнала остановленного набора не должна выбрасывать
// уже прочитанные строки: API отдаёт частичные данные вместе с unreachable/errors.
func TestP6CallsPartialJournalKeptWithError(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "fs")
	id := e.addSetBody(t, map[string]any{"name": "partial", "servers": []string{"fs"}})
	dir := e.m.statsDir(id)
	now := time.Now()
	writeHistory(t, dir, now,
		map[string]any{"client": "opencode", "server": "fs", "tool": "echo", "ms": 10, "failed": false},
	)
	yday := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local).AddDate(0, 0, -1)
	broken := filepath.Join(dir, "raw-"+yday.Format("2006-01-02")+".jsonl")
	if err := os.MkdirAll(broken, 0o700); err != nil {
		t.Fatal(err)
	}

	w := e.do(t, http.MethodGet, "/api/calls?set="+id, nil)
	status(t, w, http.StatusOK)
	got := decode[callsResponse](t, w)
	if len(got.Calls) != 1 || got.Calls[0].Tool != "echo" {
		t.Fatalf("частичные строки журнала потеряны: %s", w.Body.String())
	}
	if len(got.Counters) != 1 || got.Counters[0].Tool != "echo" {
		t.Fatalf("частичные счётчики потеряны: %s", w.Body.String())
	}
	if len(got.Unreachable) != 1 || got.Unreachable[0] != id {
		t.Fatalf("набор не помечен unreachable: %s", w.Body.String())
	}
	if len(got.Errors) != 1 || !strings.Contains(got.Errors[0], "raw-"+yday.Format("2006-01-02")) {
		t.Fatalf("причина ошибки чтения не в errors: %s", w.Body.String())
	}
}

// M10: панель работает без перезапуска, набор остановлен давно. Архив обязан
// увидеть сырой день старше окна 30 суток, который ротация не трогала.
func TestP6StatsArchiveSeesOldRawAfterStartup(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "fs")
	id := e.addSetBody(t, map[string]any{"name": "stopped-old", "servers": []string{"fs"}})
	now := time.Now()
	old := time.Date(now.Year(), now.Month(), now.Day(), 12, 0, 0, 0, time.Local).AddDate(0, 0, -40)
	writeHistory(t, e.m.statsDir(id), old,
		map[string]any{"client": "opencode", "server": "fs", "tool": "echo", "ms": 25, "failed": false},
	)

	w := e.do(t, http.MethodGet, "/api/stats?set="+id+"&period=archive", nil)
	status(t, w, http.StatusOK)
	var got stats.Result
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Totals.Calls != 1 {
		t.Fatalf("архив не увидел старый raw: totals=%+v body=%s", got.Totals, w.Body.String())
	}
	if len(got.Errors) != 0 {
		t.Fatalf("errors = %v", got.Errors)
	}
}

// all: новый набор с id all запрещён; set=all всегда общий срез, а старый
// существующий набор all выбирается только явным селектором set=id:all.
func TestP6StatsLegacyAllSetSelector(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "fs")
	alpha := e.addSetBody(t, map[string]any{"name": "alpha", "servers": []string{"fs"}, "open": true})
	beta := e.addSetBody(t, map[string]any{"name": "beta", "servers": []string{"fs"}, "open": true})

	w := e.do(t, http.MethodPost, "/api/sets", map[string]any{"name": "all", "servers": []string{"fs"}})
	status(t, w, http.StatusBadRequest)
	if !strings.Contains(w.Body.String(), "all") {
		t.Fatalf("отказ создания all без объяснения: %s", w.Body.String())
	}

	// Без набора all селектор set=all остаётся общим срезом (совместимость).
	now := time.Now()
	writeHistory(t, e.m.statsDir(alpha), now,
		map[string]any{"client": "opencode", "server": "fs", "tool": "echo", "ms": 10, "failed": false},
	)
	writeHistory(t, e.m.statsDir(beta), now,
		map[string]any{"client": "opencode", "server": "fs", "tool": "echo", "ms": 20, "failed": false},
		map[string]any{"client": "opencode", "server": "fs", "tool": "echo", "ms": 30, "failed": false},
	)
	w = e.do(t, http.MethodGet, "/api/stats?set=all&period=today", nil)
	status(t, w, http.StatusOK)
	var got stats.Result
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Totals.Calls != 3 {
		t.Fatalf("set=all без набора all должен быть общим срезом: %+v", got.Totals)
	}

	// Существующая запись all: переименовываем в registry.json и перезапускаем.
	e.m.Close()
	regPath := filepath.Join(e.dir, "registry.json")
	raw, err := os.ReadFile(regPath)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	sets, _ := doc["sets"].([]any)
	renamed := false
	for _, s := range sets {
		m, _ := s.(map[string]any)
		if m != nil && m["id"] == alpha {
			m["id"] = "all"
			renamed = true
		}
	}
	if !renamed {
		t.Fatalf("набор %s не найден в registry.json", alpha)
	}
	body, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(regPath, body, 0o600); err != nil {
		t.Fatal(err)
	}
	m2, err := New(Options{
		DataDir: e.dir,
		Version: "test",
		CLIPath: fakeBin,
		Auth:    AuthOptions{Off: true, AllowedHosts: []string{"example.com"}},
		Log:     slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(m2.Close)
	if m2.store.Set("all") == nil {
		t.Fatal("существующий набор all не пережил загрузку реестра")
	}
	e2 := &env{m: m2, dir: e.dir}
	writeHistory(t, m2.statsDir("all"), now,
		map[string]any{"client": "opencode", "server": "fs", "tool": "only", "ms": 5, "failed": false},
	)

	// set=all — всегда общий срез, даже когда старый набор all существует.
	for _, query := range []string{"/api/stats?set=all&period=today", "/api/stats?set=*&period=today", "/api/stats?period=today"} {
		w = e2.do(t, http.MethodGet, query, nil)
		status(t, w, http.StatusOK)
		got = stats.Result{}
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if got.Totals.Calls != 3 {
			t.Fatalf("%s: calls=%d, ожидалось 3 (1 all + 2 beta); body=%s", query, got.Totals.Calls, w.Body.String())
		}
		if len(got.BySet) != 2 {
			t.Fatalf("%s: bySet=%+v", query, got.BySet)
		}
	}

	// Старый набор all доступен только явным селектором id:all.
	w = e2.do(t, http.MethodGet, "/api/stats?set=id:all&period=today", nil)
	status(t, w, http.StatusOK)
	got = stats.Result{}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Totals.Calls != 1 || len(got.Tools) != 1 || got.Tools[0].Tool != "only" {
		t.Fatalf("set=id:all не выбрал существующий набор all: totals=%+v tools=%+v", got.Totals, got.Tools)
	}
	if len(got.BySet) != 0 {
		t.Fatalf("bySet у одного набора = %+v", got.BySet)
	}

	// id:<id> работает для любого набора; голый id (кроме all/*) сохранён.
	for _, query := range []string{"/api/stats?set=id:beta&period=today", "/api/stats?set=beta&period=today"} {
		w = e2.do(t, http.MethodGet, query, nil)
		status(t, w, http.StatusOK)
		got = stats.Result{}
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatal(err)
		}
		if got.Totals.Calls != 2 || len(got.BySet) != 0 {
			t.Fatalf("%s: calls=%d bySet=%+v", query, got.Totals.Calls, got.BySet)
		}
	}
	status(t, e2.do(t, http.MethodGet, "/api/stats?set=id:missing&period=today", nil), http.StatusNotFound)
	status(t, e2.do(t, http.MethodGet, "/api/stats?set=missing&period=today", nil), http.StatusNotFound)
}
