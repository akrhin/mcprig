package manager

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/akrhin/mcprig/internal/stats"
)

// TestCallsPagination — окно before/after режет хвост по времени строки:
// две страницы не пересекаются и не теряют строк, after оставляет только
// более новые, битое время — 400.
func TestCallsPagination(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "fs")
	id := e.addSetBody(t, map[string]any{"name": "paged", "servers": []string{"fs"}, "open": true})

	base := time.Date(2026, 11, 8, 12, 0, 0, 0, time.UTC)
	// Фикстура — 5 вызовов с шагом в секунду, в хвосте набора новее-первым.
	tail := make([]stats.Call, 0, 5)
	for i := 5; i >= 1; i-- {
		tail = append(tail, stats.Call{
			Time: base.Add(time.Duration(i) * time.Second), Client: stats.AnonymousLabel,
			Server: "fs", Tool: "echo", Millis: int64(i),
		})
	}
	srv, _ := fakeStats(t, stats.Snapshot{Set: id, Tail: tail})
	markRunning(e.m, id, serverPort(t, srv))

	at := func(i int) string {
		return url.QueryEscape(base.Add(time.Duration(i) * time.Second).Format(time.RFC3339Nano))
	}
	page := func(q string) (callsBody, string) {
		w := e.do(t, http.MethodGet, "/api/calls?set="+id+q, nil)
		if w.Code != http.StatusOK {
			return callsBody{}, w.Body.String()
		}
		return decode[callsBody](t, w), ""
	}
	times := func(b callsBody) []string {
		out := make([]string, 0, len(b.Calls))
		for _, c := range b.Calls {
			out = append(out, c.Time)
		}
		return out
	}
	want := func(b callsBody, secs ...int) {
		t.Helper()
		got := times(b)
		if len(got) != len(secs) {
			t.Fatalf("строк = %d (%v), ожидалось %d (%v)", len(got), got, len(secs), secs)
		}
		for i, s := range secs {
			if got[i] != base.Add(time.Duration(s)*time.Second).Format(time.RFC3339Nano) {
				t.Fatalf("строка %d = %s, ожидалась +%d с: %v", i, got[i], s, got)
			}
		}
	}

	// Первая страница — две самые новые строки.
	first, errBody := page("&limit=2")
	if errBody != "" {
		t.Fatalf("страница 1: %s", errBody)
	}
	want(first, 5, 4)

	// Вторая и третья страницы идут от времени последней строки предыдущей:
	// пересечений нет, хвост выбран целиком.
	second, errBody := page("&limit=2&before=" + at(4))
	if errBody != "" {
		t.Fatalf("страница 2: %s", errBody)
	}
	want(second, 3, 2)
	third, errBody := page("&before=" + at(2))
	if errBody != "" {
		t.Fatalf("страница 3: %s", errBody)
	}
	want(third, 1)

	seen := map[string]bool{}
	for _, b := range []callsBody{first, second, third} {
		for _, ts := range times(b) {
			if seen[ts] {
				t.Fatalf("строка %s пришла дважды: страницы пересекаются", ts)
			}
			seen[ts] = true
		}
	}
	if len(seen) != 5 {
		t.Fatalf("страницы покрыли %d строк из 5: %v", len(seen), seen)
	}

	// before за пределы хвоста — честно пусто, а не старые строки.
	empty, errBody := page("&before=" + at(0))
	if errBody != "" {
		t.Fatalf("before за хвостом: %s", errBody)
	}
	want(empty)

	// after — строго позже: сама граница в ответ не входит.
	newer, errBody := page("&after=" + at(3))
	if errBody != "" {
		t.Fatalf("after: %s", errBody)
	}
	want(newer, 5, 4)

	// Дробная часть времени (RFC3339Nano) разбирается.
	frac, errBody := page("&before=" + url.QueryEscape(base.Add(3500*time.Millisecond).Format(time.RFC3339Nano)))
	if errBody != "" {
		t.Fatalf("before с наносекундами: %s", errBody)
	}
	want(frac, 3, 2, 1)

	// limit действует вместе с окном.
	capped, errBody := page("&limit=1&before=" + at(5))
	if errBody != "" {
		t.Fatalf("limit с before: %s", errBody)
	}
	want(capped, 4)

	// Битое время, seq без времени и оба окна сразу — 400 с указанием параметра.
	bad := []struct{ q, param string }{
		{"&before=вчера", "before"},
		{"&after=2026-11-08", "after"},
		{"&before=" + at(4) + "&after=" + at(1), "before"},
		{"&before_seq=3", "before_seq"},
		{"&before=" + at(4) + "&before_seq=три", "before_seq"},
		{"&after_seq=3", "after_seq"},
	}
	for _, c := range bad {
		w := e.do(t, http.MethodGet, "/api/calls?set="+id+c.q, nil)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("%s: код %d, ожидался 400: %s", c.q, w.Code, w.Body.String())
		}
		if !strings.Contains(w.Body.String(), c.param) {
			t.Fatalf("%s: текст ошибки без имени параметра: %s", c.q, w.Body.String())
		}
	}

	// seq без set: нумерация внутри набора, в общем списке курсор не определить.
	for _, q := range []string{"&before=" + at(4) + "&before_seq=1", "&after=" + at(1) + "&after_seq=1"} {
		w := e.do(t, http.MethodGet, "/api/calls?limit=2"+q, nil)
		if w.Code != http.StatusBadRequest {
			t.Fatalf("%s без set: код %d, ожидался 400: %s", q, w.Code, w.Body.String())
		}
		if !strings.Contains(w.Body.String(), "set") {
			t.Fatalf("%s без set: ошибка не называет set: %s", q, w.Body.String())
		}
	}
}

// TestCallsPaginationEqualTime — курсор (time, seq): две строки с одинаковой
// меткой на границе страницы не теряются и не дублируются. Без seq хвост той
// же метки не отличить от границы, поэтому клиент передаёт seq последней
// строки страницы.
func TestCallsPaginationEqualTime(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "fs")
	id := e.addSetBody(t, map[string]any{"name": "tie", "servers": []string{"fs"}, "open": true})

	base := time.Date(2026, 11, 8, 12, 0, 0, 0, time.UTC)
	tie := base.Add(3 * time.Second)
	// echo-twin-a и echo-twin-b — одна и та же метка времени на границе;
	// seq приходит из кольца набора и упорядочивает пару.
	srv, _ := fakeStats(t, stats.Snapshot{Set: id, Tail: []stats.Call{
		{Time: base.Add(5 * time.Second), Client: stats.AnonymousLabel, Server: "fs", Tool: "echo-five", Seq: 4},
		{Time: tie, Client: stats.AnonymousLabel, Server: "fs", Tool: "echo-twin-a", Seq: 3},
		{Time: tie, Client: stats.AnonymousLabel, Server: "fs", Tool: "echo-twin-b", Seq: 2},
		{Time: base.Add(time.Second), Client: stats.AnonymousLabel, Server: "fs", Tool: "echo-one", Seq: 1},
	}})
	markRunning(e.m, id, serverPort(t, srv))

	page := func(q string) callsBody {
		t.Helper()
		w := e.do(t, http.MethodGet, "/api/calls?set="+id+q, nil)
		if w.Code != http.StatusOK {
			t.Fatalf("%s: код %d: %s", q, w.Code, w.Body.String())
		}
		return decode[callsBody](t, w)
	}
	tools := func(b callsBody) []string {
		out := make([]string, 0, len(b.Calls))
		for _, c := range b.Calls {
			out = append(out, c.Tool)
		}
		return out
	}
	// Клиент листает по одной строке: before — время последней строки, before_seq
	// — её seq. Оба пришли из ответа как есть, без пересчёта.
	at := func(timeStr string, seq uint64) string {
		return "&before=" + url.QueryEscape(timeStr) + "&before_seq=" + strconv.FormatUint(seq, 10)
	}

	first := page("&limit=1")
	if got := tools(first); len(got) != 1 || got[0] != "echo-five" {
		t.Fatalf("страница 1 = %v, ожидался echo-five", got)
	}
	second := page("&limit=1" + at(first.Calls[0].Time, first.Calls[0].Seq))
	if got := tools(second); len(got) != 1 || got[0] != "echo-twin-a" {
		t.Fatalf("страница 2 = %v, ожидался echo-twin-a", got)
	}
	third := page("&limit=1" + at(second.Calls[0].Time, second.Calls[0].Seq))
	if got := tools(third); len(got) != 1 || got[0] != "echo-twin-b" {
		t.Fatalf("страница 3 = %v, ожидался echo-twin-b: строка с равной меткой потеряна", got)
	}
	fourth := page("&limit=1" + at(third.Calls[0].Time, third.Calls[0].Seq))
	if got := tools(fourth); len(got) != 1 || got[0] != "echo-one" {
		t.Fatalf("страница 4 = %v, ожидался echo-one", got)
	}

	// after_seq — строго новее курсора: пара (time, seq) отсекает обе строки
	// с той же меткой, что и граница.
	newer := page("&after=" + url.QueryEscape(third.Calls[0].Time) + "&after_seq=" + strconv.FormatUint(third.Calls[0].Seq, 10))
	if got := tools(newer); len(got) != 2 || got[0] != "echo-five" || got[1] != "echo-twin-a" {
		t.Fatalf("after_seq = %v, ожидались echo-five, echo-twin-a", got)
	}

	// Старый клиент без seq: граница строго по времени — вторая строка пары не
	// приходит. Это прежний контракт; курсор (time, seq) его не ломает.
	legacy := page("&before=" + url.QueryEscape(third.Calls[0].Time))
	if got := tools(legacy); len(got) != 1 || got[0] != "echo-one" {
		t.Fatalf("before без seq = %v, ожидался только echo-one", got)
	}

	all := map[string]bool{}
	for _, b := range []callsBody{first, second, third, fourth} {
		for _, tool := range tools(b) {
			if all[tool] {
				t.Fatalf("%s пришёл дважды: страницы дублируют строки", tool)
			}
			all[tool] = true
		}
	}
	if len(all) != 4 {
		t.Fatalf("страницы покрыли %d строк из 4: %v", len(all), all)
	}
}

// TestCallsPaginationEqualTimePages — журнал глубже страницы: пачка строк с
// одной меткой времени листается через HTTP-хендлер целиком, без потерь и
// дублей. Без курсора (time, seq) вторая страница была бы пустой.
func TestCallsPaginationEqualTimePages(t *testing.T) {
	const total = 600
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "fs")
	id := e.addSetBody(t, map[string]any{"name": "deep", "servers": []string{"fs"}, "open": true})

	tie := time.Date(2026, 11, 8, 12, 0, 0, 0, time.UTC)
	tail := make([]stats.Call, 0, total)
	for i := total; i >= 1; i-- {
		tail = append(tail, stats.Call{
			Time: tie, Client: stats.AnonymousLabel, Server: "fs",
			Tool: "echo-" + strconv.Itoa(i), Millis: int64(i), Seq: uint64(i),
		})
	}
	srv, _ := fakeStats(t, stats.Snapshot{Set: id, Tail: tail})
	markRunning(e.m, id, serverPort(t, srv))

	seen := map[string]bool{}
	query := "&limit=50"
	for pages := 1; ; pages++ {
		w := e.do(t, http.MethodGet, "/api/calls?set="+id+query, nil)
		if w.Code != http.StatusOK {
			t.Fatalf("страница %d: код %d: %s", pages, w.Code, w.Body.String())
		}
		page := decode[callsBody](t, w)
		if len(page.Calls) == 0 {
			break
		}
		for _, c := range page.Calls {
			if seen[c.Tool] {
				t.Fatalf("%s пришёл дважды на странице %d: страницы пересекаются", c.Tool, pages)
			}
			seen[c.Tool] = true
		}
		if len(page.Calls) < 50 {
			break
		}
		last := page.Calls[len(page.Calls)-1]
		query = "&limit=50&before=" + url.QueryEscape(last.Time) +
			"&before_seq=" + strconv.FormatUint(last.Seq, 10)
	}
	if len(seen) != total {
		t.Fatalf("страницы покрыли %d строк из %d: граница страницы теряет строки", len(seen), total)
	}
}

// TestCallsPaginationStoppedEqualTime — вторая половина E-P1-5 на реальной
// генерации: TailFromDir нумерует строки остановленного набора, и apiCalls
// листает журнал с равными метками без потерь и дублей.
func TestCallsPaginationStoppedEqualTime(t *testing.T) {
	const total = 120
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "fs")
	id := e.addSetBody(t, map[string]any{"name": "stopped-deep", "servers": []string{"fs"}})

	now := time.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	tie := today.Add(2 * time.Hour)
	var raw strings.Builder
	for i := 1; i <= total; i++ {
		line, err := json.Marshal(map[string]any{
			"time": tie, "client": "opencode", "server": "fs",
			"tool": "echo-" + strconv.Itoa(i), "ms": i,
		})
		if err != nil {
			t.Fatal(err)
		}
		raw.Write(line)
		raw.WriteByte('\n')
	}
	dir := e.m.statsDir(id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "raw-"+tie.Format("2006-01-02")+".jsonl")
	if err := os.WriteFile(path, []byte(raw.String()), 0o600); err != nil {
		t.Fatal(err)
	}

	seen := map[string]bool{}
	query := "&limit=25"
	for pages := 1; ; pages++ {
		w := e.do(t, http.MethodGet, "/api/calls?set="+id+query, nil)
		if w.Code != http.StatusOK {
			t.Fatalf("страница %d: код %d: %s", pages, w.Code, w.Body.String())
		}
		page := decode[callsBody](t, w)
		if len(page.Calls) == 0 {
			break
		}
		for _, c := range page.Calls {
			if c.Seq == 0 {
				t.Fatalf("строка %s без seq: остановленный журнал не пронумерован", c.Tool)
			}
			if seen[c.Tool] {
				t.Fatalf("%s пришёл дважды на странице %d: страницы пересекаются", c.Tool, pages)
			}
			seen[c.Tool] = true
		}
		if len(page.Calls) < 25 {
			break
		}
		last := page.Calls[len(page.Calls)-1]
		query = "&limit=25&before=" + url.QueryEscape(last.Time) +
			"&before_seq=" + strconv.FormatUint(last.Seq, 10)
	}
	if len(seen) != total {
		t.Fatalf("страницы покрыли %d строк из %d: граница страницы теряет строки", len(seen), total)
	}
}

// TestCallsPaginationWholeStoppedJournal — журнал остановленного набора глубже
// прежних 512 строк листается курсором до конца: ни одна строка не теряется за
// потолком глубины и не приходит дважды.
func TestCallsPaginationWholeStoppedJournal(t *testing.T) {
	const (
		total    = 2000
		pageSize = 100
	)
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "fs")
	id := e.addSetBody(t, map[string]any{"name": "whole-journal", "servers": []string{"fs"}})

	now := time.Now()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location())
	start := today.Add(time.Hour)
	var raw strings.Builder
	for i := 1; i <= total; i++ {
		line, err := json.Marshal(map[string]any{
			"time": start.Add(time.Duration(i) * time.Second), "client": "opencode", "server": "fs",
			"tool": "echo-" + strconv.Itoa(i), "ms": i,
		})
		if err != nil {
			t.Fatal(err)
		}
		raw.Write(line)
		raw.WriteByte('\n')
	}
	dir := e.m.statsDir(id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "raw-"+today.Format("2006-01-02")+".jsonl")
	if err := os.WriteFile(path, []byte(raw.String()), 0o600); err != nil {
		t.Fatal(err)
	}

	seen := map[string]bool{}
	query := "&limit=" + strconv.Itoa(pageSize)
	for pages := 1; ; pages++ {
		w := e.do(t, http.MethodGet, "/api/calls?set="+id+query, nil)
		if w.Code != http.StatusOK {
			t.Fatalf("страница %d: код %d: %s", pages, w.Code, w.Body.String())
		}
		page := decode[callsBody](t, w)
		if len(page.Calls) == 0 {
			break
		}
		for _, c := range page.Calls {
			if seen[c.Tool] {
				t.Fatalf("%s пришёл дважды на странице %d: страницы пересекаются", c.Tool, pages)
			}
			seen[c.Tool] = true
		}
		if len(page.Calls) < pageSize {
			break
		}
		last := page.Calls[len(page.Calls)-1]
		query = "&limit=" + strconv.Itoa(pageSize) + "&before=" + url.QueryEscape(last.Time) +
			"&before_seq=" + strconv.FormatUint(last.Seq, 10)
	}
	if len(seen) != total {
		t.Fatalf("страницы покрыли %d строк из %d: потолок глубины теряет старые записи", len(seen), total)
	}
}
