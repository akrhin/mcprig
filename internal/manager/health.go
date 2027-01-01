package manager

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strconv"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/downstream"
	"github.com/akrhin/mcprig/internal/healthconst"
	"github.com/akrhin/mcprig/internal/stats"
)

const (
	// Числа общие с internal/mcpserver через healthconst: панель и прокси
	// обязаны одинаково решать, кто «здоров».
	healthTTL     = healthconst.TTL
	healthTimeout = healthconst.Timeout
	// healthLoadTimeout — бюджет самого запроса: набор тратит до healthTimeout
	// на пробу и ещё немного на ответ, поэтому внешний ровно тот же 15 с
	// истекал одновременно с внутренним и панель показывала «не ответил».
	healthLoadTimeout = 2 * healthTimeout
	// healthStopGrace — предел ожидания остановки фонового опроса в Close:
	// systemd TimeoutStopSec=15 не должен истекать из-за пробы, которая не
	// приняла отмену; такая проба после грейса остаётся за спиной.
	healthStopGrace = 2 * time.Second
)

type serverHealth struct {
	Name    string `json:"name"`
	Healthy *bool  `json:"healthy"`
	Error   string `json:"error,omitempty"`
	// Isolation повторяет пометку list_servers: «без изоляции: …» видно и в
	// health, а не только в логе набора.
	Isolation string `json:"isolation,omitempty"`
	// Unknown — проба набора не началась: healthy тут значит «не больной»,
	// и панель обязана показать «не проверено», а не «health ok».
	Unknown bool `json:"unknown,omitempty"`
}

type setHealth struct {
	Running bool           `json:"running"`
	Servers []serverHealth `json:"servers"`
}

type healthEntry struct {
	at   time.Time
	view setHealth
	wait chan struct{}
}

// healthCache — 15 с кэш и single-flight на набор.
type healthCache struct {
	log *slog.Logger
	// base — контекст менеджера: его отмена при остановке прерывает и
	// зависшую загрузку health, чтобы HTTP-обработчик не держал Shutdown.
	base    context.Context
	mu      sync.Mutex
	entries map[string]*healthEntry
	// loadTimeout — бюджет одной пробы (healthLoadTimeout); тесты подменяют
	// его коротким значением, чтобы не ждать 30 с.
	loadTimeout time.Duration
	// last — последнее известное состояние серверов набора: журнал пишет
	// только смену healthy → unhealthy, а не каждый цикл опроса.
	last map[string]map[string]bool
}

func newHealthCache(log *slog.Logger) *healthCache {
	return &healthCache{log: log, entries: map[string]*healthEntry{}, last: map[string]map[string]bool{}}
}

func (c *healthCache) baseCtx() context.Context {
	if c.base != nil {
		return c.base
	}
	return context.Background()
}

func (c *healthCache) probeTimeout() time.Duration {
	if c.loadTimeout > 0 {
		return c.loadTimeout
	}
	return healthLoadTimeout
}

func (c *healthCache) clear(id string) {
	c.mu.Lock()
	delete(c.entries, id)
	delete(c.last, id)
	c.mu.Unlock()
}

func (c *healthCache) get(ctx context.Context, id string, load func(context.Context) setHealth) setHealth {
	for {
		c.mu.Lock()
		e := c.entries[id]
		if e == nil {
			e = &healthEntry{}
			c.entries[id] = e
		}
		if e.view.Servers != nil && time.Since(e.at) < healthTTL {
			v := e.view
			c.mu.Unlock()
			return v
		}
		if e.wait != nil {
			wait := e.wait
			c.mu.Unlock()
			select {
			case <-wait:
				continue
			case <-ctx.Done():
				// Пустой вид — сигнал «ответа нет»: обработчик решает,
				// молчать (клиент ушёл) или отдать серверы с ошибкой.
				return setHealth{}
			}
		}
		wait := make(chan struct{})
		e.wait = wait
		c.mu.Unlock()

		// Лидер грузит под своим ctx: отмена запроса клиента не должна
		// попадать в кэш как «context canceled» на весь healthTTL. Контекст
		// наследует base менеджера: остановка панели отменяет зависшую пробу.
		base := c.baseCtx()
		loadCtx, cancel := context.WithTimeout(base, c.probeTimeout())
		view, panicked, abandoned := c.loadGuarded(loadCtx, base, id, load)
		cancel()

		c.mu.Lock()
		if panicked || abandoned {
			// Паника/остановка — не ответ: wait закрывается, вид остаётся
			// пустым (Servers nil), поэтому следующий запрос повторит пробу, а
			// не получит пустоту как валидный кэш на весь TTL.
			e.view, e.wait = setHealth{}, nil
		} else {
			e.view, e.at, e.wait = view, time.Now(), nil
		}
		c.mu.Unlock()
		close(wait)
		if abandoned {
			return setHealth{}
		}
		return view
	}
}

// loadGuarded зовёт пробу так, что паника не оставляет wait открытым: иначе
// каждое следующее обращение к набору висело бы до перезапуска панели.
// Проба выполняется в горутине: отмена base (остановка панели) и дедлайн
// loadCtx возвращают управление сразу, даже если проба игнорирует контекст.
func (c *healthCache) loadGuarded(ctx context.Context, base context.Context, id string, load func(context.Context) setHealth) (view setHealth, panicked, abandoned bool) {
	type result struct {
		view     setHealth
		panicked bool
	}
	ch := make(chan result, 1)
	go func() {
		res := result{}
		defer func() {
			if r := recover(); r != nil {
				if c.log != nil {
					c.log.Warn("проба здоровья набора паникнула", "set", id, "panic", fmt.Sprint(r))
				}
				res = result{panicked: true}
			}
			ch <- res
		}()
		res.view = load(ctx)
	}()
	select {
	case res := <-ch:
		return res.view, res.panicked, false
	case <-base.Done():
		return setHealth{}, false, true
	case <-ctx.Done():
		if base.Err() != nil {
			return setHealth{}, false, true
		}
		// Бюджет пробы (loadCtx) истёк, а панель жива: пустой вид — сигнал
		// «ответа нет», обработчик отдаст серверы с ошибкой таймаута.
		if c.log != nil {
			c.log.Warn("проба здоровья набора не ответила за отведённое время", "set", id, "error", ctx.Err())
		}
		return setHealth{}, false, true
	}
}

// fetchSetHealth спрашивает list_servers у самого набора. Сетевая ошибка —
// healthy:null: это «неизвестно», а не «сломан».
func fetchSetHealth(ctx context.Context, host string, port int, token, serviceToken string, open bool, names []string, version string) setHealth {
	out := setHealth{Running: true, Servers: make([]serverHealth, len(names))}
	for i, name := range names {
		out.Servers[i] = serverHealth{Name: name}
	}
	if token == "" && !open {
		errText := "у набора нет активного ключа"
		for i := range out.Servers {
			out.Servers[i].Error = errText
		}
		return out
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "mcprig", Version: version}, downstream.ClientOptions(nil, nil))
	transport := downstream.HTTPTransport(
		"http://"+net.JoinHostPort(host, strconv.Itoa(port))+"/mcp",
		token, stats.ServiceCallerPanel, serviceToken, healthLoadTimeout,
	)
	// Бюджет запроса — healthLoadTimeout, а не healthTimeout: неразогретый набор
	// тратит до healthTimeout на пробу каждого сервера, и внешний таймаут,
	// равный внутреннему, истекал одновременно с ним — панель показывала
	// «context deadline exceeded» у всех серверов, хотя часть уже поднялась.
	ctx, cancel := context.WithTimeout(ctx, healthLoadTimeout)
	defer cancel()
	session, err := client.Connect(ctx, transport, nil)
	if err != nil {
		return healthError(out, err)
	}
	defer session.Close()

	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "list_servers"})
	if err != nil {
		return healthError(out, err)
	}
	if res.IsError {
		return healthError(out, errors.New(toolErrorText(res)))
	}
	text := FirstText(res)
	var known map[string]serverHealth
	if text != "" {
		var err error
		known, err = decodeSetHealth(text)
		if err != nil {
			return healthError(out, err)
		}
	}
	for i := range out.Servers {
		if s, ok := known[out.Servers[i].Name]; ok {
			if s.Healthy != nil {
				healthy := *s.Healthy
				out.Servers[i].Healthy = &healthy
			}
			out.Servers[i].Unknown = s.Unknown
			out.Servers[i].Error = s.Error
			out.Servers[i].Isolation = s.Isolation
			continue
		}
		errText := fmt.Sprintf("набор не ответил за %s", healthLoadTimeout)
		if text != "" {
			errText = "нет в ответе list_servers"
		}
		out.Servers[i].Error = errText
	}
	return out
}

// decodeSetHealth разбирает текст list_servers по имени сервера: healthy:null
// (unknown) остаётся nil, а не превращается в false.
func decodeSetHealth(text string) (map[string]serverHealth, error) {
	var payload struct {
		Servers []struct {
			Name      string `json:"name"`
			Healthy   *bool  `json:"healthy"`
			Unknown   bool   `json:"unknown"`
			Error     string `json:"error"`
			Isolation string `json:"isolation"`
		} `json:"servers"`
	}
	if err := json.Unmarshal([]byte(text), &payload); err != nil {
		return nil, err
	}
	known := make(map[string]serverHealth, len(payload.Servers))
	for _, s := range payload.Servers {
		known[s.Name] = serverHealth{
			Name:      s.Name,
			Healthy:   s.Healthy,
			Unknown:   s.Unknown,
			Error:     truncate(s.Error, 500),
			Isolation: s.Isolation,
		}
	}
	return known, nil
}

func healthError(out setHealth, err error) setHealth {
	for i := range out.Servers {
		out.Servers[i].Error = truncate(err.Error(), 500)
	}
	return out
}

// startHealthLoop опрашивает запущенные наборы в фоне; Close останавливает.
func (m *Manager) startHealthLoop() {
	m.healthStop = make(chan struct{})
	m.healthDone = make(chan struct{})
	go func() {
		defer close(m.healthDone)
		t := time.NewTicker(m.healthEvery)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				// Просроченные сессии убирает тот же тикер: иначе карта растёт
				// до рестарта менеджера.
				if m.auth != nil && m.auth.sessions != nil {
					m.auth.sessions.gc()
				}
				// Тот же тик (30 с) убирает сессии осмотра старше TTL 15 мин,
				// чтобы они не ждали следующего открытия browse.
				if m.browse != nil {
					m.browse.sweep()
				}
				m.pollHealth(m.ctx)
			case <-m.healthStop:
				return
			}
		}
	}()
}

func (m *Manager) stopHealthLoop(ctx context.Context) {
	m.healthOnce.Do(func() {
		if m.healthStop == nil {
			return
		}
		close(m.healthStop)
		select {
		case <-m.healthDone:
			return
		default:
		}
		grace := remaining(ctx, scalePhase(healthStopGrace, m.effectiveShutdownBudget(), 6))
		if grace <= 0 {
			m.log.Warn("фоновый опрос здоровья не остановился за отведённое время — выхожу не дожидаясь", "grace", grace)
			return
		}
		t := time.NewTimer(grace)
		defer t.Stop()
		select {
		case <-m.healthDone:
		case <-t.C:
			m.log.Warn("фоновый опрос здоровья не остановился за отведённое время — выхожу не дожидаясь", "grace", grace)
		case <-ctx.Done():
			select {
			case <-m.healthDone:
			default:
				m.log.Warn("фоновый опрос здоровья не остановился за отведённое время — выхожу не дожидаясь", "grace", grace)
			}
		}
	})
}

// pollHealth — тот же путь, что GET /api/sets/<id>/servers, но мимо кэша
// панели: журналу нужен переход, а не ответ браузеру. ctx — контекст
// менеджера: Close отменяет его до остановки опроса, и проба не держит выход.
func (m *Manager) pollHealth(ctx context.Context) {
	for _, set := range m.store.Sets() {
		if ctx.Err() != nil {
			return
		}
		if !m.rt.status(set).Running {
			continue
		}
		view := m.probe(ctx, set)
		// Отменённая проба — не «нездоровый» сервер: иначе остановка панели
		// писала бы в журнал по строке на каждый сервер.
		if ctx.Err() != nil {
			return
		}
		view.Running = true
		m.noteHealth(set.ID, view)
	}
}

// noteHealth пишет в stdout (его забирает systemd) только смену состояния:
// сервер снова здоров — молчим, стал нездоровым — одна строка. Иначе журнал
// забивается одной и той же строкой каждый цикл опроса.
func (m *Manager) noteHealth(id string, view setHealth) {
	c := m.health
	c.mu.Lock()
	prev := c.last[id]
	if prev == nil {
		prev = map[string]bool{}
		c.last[id] = prev
	}
	type bad struct{ name, reason string }
	var became []bad
	var recovered []string
	for _, s := range view.Servers {
		if s.Healthy == nil {
			continue
		}
		if *s.Healthy {
			prev[s.Name] = true
			recovered = append(recovered, s.Name)
			continue
		}
		if was, known := prev[s.Name]; !known || was {
			became = append(became, bad{s.Name, s.Error})
		}
		prev[s.Name] = false
	}
	c.mu.Unlock()
	webhook := webhookOf(m.store.Set(id))
	for _, name := range recovered {
		m.rt.notify.clear(id, name)
	}
	for _, b := range became {
		m.log.Warn("набор "+id+": сервер "+b.name+" unhealthy", "reason", b.reason)
		m.rt.notify.emit(webhook, id, b.name, "server.unhealthy", 0)
	}
}

// toolErrorText — причина отказа инструмента, вернувшего IsError без текста.
func toolErrorText(res *mcp.CallToolResult) string {
	if text := FirstText(res); text != "" {
		return text
	}
	return "инструмент вернул ошибку без текста"
}

// FirstText returns the first text block of a tool result: панель и CLI читают
// один текст одинаково.
func FirstText(res *mcp.CallToolResult) string {
	if res == nil {
		return ""
	}
	for _, c := range res.Content {
		if text, ok := c.(*mcp.TextContent); ok {
			return text.Text
		}
	}
	return ""
}
