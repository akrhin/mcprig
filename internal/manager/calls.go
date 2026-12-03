package manager

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/akrhin/mcprig/internal/downstream"
	"github.com/akrhin/mcprig/internal/registry"
	"github.com/akrhin/mcprig/internal/stats"
)

const (
	callsDefaultLimit = 50
	callsMaxLimit     = 500
	callsTimeout      = 2 * time.Second
	callsConcurrency  = 4
	// callsTailDepth — сколько строк истории читается с диска у остановленного
	// набора: столько же отдаёт кольцо /stats запущенного.
	callsTailDepth = 512
)

// callRow — одна строка хвоста для панели. Error всегда в теле, даже пустой:
// так клиенту не надо отличать отсутствие поля от успеха.
type callRow struct {
	Time   time.Time `json:"time"`
	Set    string    `json:"set,omitempty"`
	Client string    `json:"client"`
	Server string    `json:"server"`
	Tool   string    `json:"tool"`
	MS     int64     `json:"ms"`
	Failed bool      `json:"failed"`
	Error  string    `json:"error"`
}

type counterRow struct {
	Client   string `json:"client"`
	Set      string `json:"set,omitempty"`
	Server   string `json:"server"`
	Tool     string `json:"tool"`
	Calls    int64  `json:"calls"`
	Failures int64  `json:"failures"`
	TotalMs  int64  `json:"totalMs"`
	P50Ms    int64  `json:"p50ms"`
	P95Ms    int64  `json:"p95ms"`
}

type callsResponse struct {
	Set         string        `json:"set,omitempty"`
	Calls       []callRow     `json:"calls"`
	Counters    []counterRow  `json:"counters"`
	Schema      *stats.Schema `json:"schema,omitempty"`
	Unreachable []string      `json:"unreachable,omitempty"`
	// Отказы лимита частоты: сумма по наборам ответа. В Calls и Counters их нет
	// — до нижестоящего сервера такой вызов не дошёл.
	Throttled      int64            `json:"throttled,omitempty"`
	ThrottledTools map[string]int64 `json:"throttledTools,omitempty"`
}

// apiCalls собирает /stats запущенных наборов в один ответ панели.
// Остановленный набор отдаёт свой журнал с диска: без каталога истории — пустые
// массивы, недоступный — только в unreachable: текст ошибки чужого набора
// клиенту панели не уходит.
func (m *Manager) apiCalls(req *request) error {
	q := req.r.URL.Query()
	limit := callsLimit(q.Get("limit"))
	before, after, err := callsWindow(q.Get("before"), q.Get("after"))
	if err != nil {
		return err
	}
	id := q.Get("set")
	out := callsResponse{Set: id, Calls: []callRow{}, Counters: []counterRow{}}

	type target struct {
		set  *registry.Set
		port int // 0 — набор остановлен, читаем историю с диска
	}
	targets := []target{}
	if id != "" {
		set := m.store.Set(id)
		if set == nil {
			return &httpError{http.StatusNotFound, "набор не найден"}
		}
		targets = append(targets, target{set, m.runningPort(set)})
	} else {
		for _, set := range m.store.Sets() {
			targets = append(targets, target{set, m.runningPort(set)})
		}
	}

	// Наборы опрашиваются параллельно: по два секунды таймаута на каждый,
	// последовательно это до десяти секунд на запрос панели при пяти наборах.
	snaps := make([]stats.Snapshot, len(targets))
	errs := make([]error, len(targets))
	var wg sync.WaitGroup
	slots := make(chan struct{}, callsConcurrency)
	for i, t := range targets {
		wg.Add(1)
		go func(i int, t target) {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			if t.port == 0 {
				// Остановленный набор: читаем его журнал. Журнала нет — пусто,
				// и в unreachable набор не идёт: это не недоступность.
				snaps[i].Tail, snaps[i].Counters = stats.TailFromDir(m.statsDir(t.set.ID), callsTailDepth)
				// Открытый набор живёт без ключа, поэтому живой /stats отдаёт
				// редакцию сам; журнал на диске — нет, редактируем здесь.
				if t.set.Token == "" {
					for j := range snaps[i].Tail {
						snaps[i].Tail[j].Client = stats.AnonymousLabel
						snaps[i].Tail[j].Message = ""
					}
					for j := range snaps[i].Counters {
						snaps[i].Counters[j].Client = stats.AnonymousLabel
					}
				}
				return
			}
			snaps[i], errs[i] = m.fetchSetStats(req.r.Context(), t.set, t.port)
		}(i, t)
	}
	wg.Wait()

	for i, t := range targets {
		snap, err := snaps[i], errs[i]
		if err != nil {
			out.Unreachable = append(out.Unreachable, t.set.ID)
			continue
		}
		// Вес схем — свойство одного набора: в объединённом ответе молчим.
		if id != "" && snap.Schema != nil {
			out.Schema = snap.Schema
		}
		out.Throttled += snap.Throttled
		for tool, n := range snap.ThrottledTools {
			if out.ThrottledTools == nil {
				out.ThrottledTools = make(map[string]int64, len(snap.ThrottledTools))
			}
			out.ThrottledTools[tool] += n
		}
		for _, c := range snap.Tail {
			// Окно по времени строки. Набор отдаёт только хвост своего /stats,
			// поэтому before за его пределы даёт пустой список, а не старые строки.
			// shortcut: глубина страниц ≤ 512 вызовов набора, глубже — только /api/stats.
			// shortcut: граница страницы сравнивает только время, при двух вызовах с
			// одинаковой меткой соседняя строка может потеряться; перейти на курсор
			// (time, seq), если stats.Call получит seq. Дублей при этом не бывает.
			if !before.IsZero() && !c.Time.Before(before) {
				continue
			}
			if !after.IsZero() && !c.Time.After(after) {
				continue
			}
			row := callRow{Time: c.Time, Client: c.Client, Server: c.Server, Tool: c.Tool, MS: c.Millis, Failed: c.Failed, Error: c.Message}
			if id == "" {
				row.Set = t.set.ID
			}
			out.Calls = append(out.Calls, row)
		}
		for _, c := range snap.Counters {
			row := counterRow{
				Client: c.Client, Server: c.Server, Tool: c.Tool,
				Calls: c.Calls, Failures: c.Failures, TotalMs: c.TotalMs, P50Ms: c.P50Ms, P95Ms: c.P95Ms,
			}
			if id == "" {
				row.Set = t.set.ID
			}
			out.Counters = append(out.Counters, row)
		}
	}

	sort.SliceStable(out.Calls, func(i, j int) bool { return out.Calls[i].Time.After(out.Calls[j].Time) })
	if len(out.Calls) > limit {
		out.Calls = out.Calls[:limit]
	}
	writeJSON(req.w, http.StatusOK, out)
	return nil
}

// runningPort — порт работающего набора; остановленный набор не опрашиваем.
func (m *Manager) runningPort(set *registry.Set) int {
	st := m.rt.status(set)
	if !st.Running {
		return 0
	}
	return st.Port
}

// fetchSetStats читает /stats набора. Заголовок служебного вызова нужен: набор
// отдаёт полный снимок только панели, а анонимизацию открытого набора (метка
// клиента и текст ошибки) делает apiCalls на своей стороне.
func (m *Manager) fetchSetStats(ctx context.Context, set *registry.Set, port int) (stats.Snapshot, error) {
	ctx, cancel := context.WithTimeout(ctx, callsTimeout)
	defer cancel()

	addr := net.JoinHostPort(m.rt.probeAddr, strconv.Itoa(port))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/stats", nil)
	if err != nil {
		return stats.Snapshot{}, err
	}
	// Набор проверяет Host: без имени из allowlist он ответит «forbidden host».
	if hosts := m.rt.allowedHosts; len(hosts) > 0 {
		req.Host = hosts[0]
	}
	if set.Token != "" {
		req.Header.Set("Authorization", "Bearer "+set.Token)
	}
	// Полный снимок /stats — только служебному вызову панели: открытому набору
	// без заголовка он теперь отвечает редактированным снимком. Одной заявки
	// мало — нужен секрет набора: держатель ключа может послать ту же заявку.
	req.Header.Set(stats.ServiceCallHeader, stats.ServiceCallerPanel)
	if set.ServiceToken != "" {
		req.Header.Set(stats.ServiceTokenHeader, set.ServiceToken)
	}
	// Свой клиент: доказательство не должно уходить на другой хост или порт за
	// редиректом. Правило то же, что у клиента набора.
	client := &http.Client{CheckRedirect: downstream.SameHostRedirect}
	res, err := client.Do(req)
	if err != nil {
		return stats.Snapshot{}, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return stats.Snapshot{}, fmt.Errorf("набор %s: /stats вернул %d", set.ID, res.StatusCode)
	}
	var snap stats.Snapshot
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&snap); err != nil {
		return stats.Snapshot{}, err
	}
	return snap, nil
}

func callsLimit(raw string) int {
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return callsDefaultLimit
	}
	if n > callsMaxLimit {
		return callsMaxLimit
	}
	return n
}

// callsWindow разбирает окно пагинации: before — строго раньше строки,
// after — строго позже. Два окна сразу не имеют смысла — это ошибка клиента.
// Нулевое время значит «границы нет».
func callsWindow(rawBefore, rawAfter string) (before, after time.Time, err error) {
	if rawBefore != "" && rawAfter != "" {
		return before, after, badRequest("before и after сразу не задаются — нужно одно окно")
	}
	if before, err = callsTime("before", rawBefore); err != nil {
		return before, after, err
	}
	after, err = callsTime("after", rawAfter)
	return before, after, err
}

// callsTime принимает и RFC3339, и RFC3339Nano: наносекундная раскладка
// переваривает время без дробной части, поэтому одного разбора хватает.
func callsTime(name, raw string) (time.Time, error) {
	if raw == "" {
		return time.Time{}, nil
	}
	t, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		return time.Time{}, badRequest(name + ": ожидается время RFC3339, получено " + strconv.Quote(raw))
	}
	return t, nil
}
