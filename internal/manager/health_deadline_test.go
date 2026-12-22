package manager

import (
	"context"
	"testing"
	"time"
)

// L7: дедлайн loadCtx обязан возвращать управление, даже если проба
// игнорирует контекст: иначе зависшая проба держит HTTP-обработчик до
// остановки менеджера. Пустой вид — сигнал «ответа нет», обработчик отдаёт
// серверы с ошибкой таймаута.
func TestHealthLoadGuardedHonorsDeadline(t *testing.T) {
	c := newHealthCache(nil)
	base := context.Background()
	ctx, cancel := context.WithTimeout(base, 50*time.Millisecond)
	defer cancel()

	started := make(chan struct{})
	release := make(chan struct{})
	defer close(release)
	load := func(context.Context) setHealth {
		close(started)
		<-release // отмену контекста проба нарочно игнорирует
		return setHealth{Servers: []serverHealth{{Name: "late"}}}
	}
	type result struct {
		view      setHealth
		panicked  bool
		abandoned bool
	}
	resCh := make(chan result, 1)
	go func() {
		view, panicked, abandoned := c.loadGuarded(ctx, base, "set", load)
		resCh <- result{view, panicked, abandoned}
	}()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("проба не началась")
	}
	select {
	case got := <-resCh:
		if !got.abandoned || got.panicked || got.view.Servers != nil {
			t.Fatalf("после дедлайна: view=%+v panicked=%v abandoned=%v, ждали пустой вид и abandoned",
				got.view, got.panicked, got.abandoned)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("loadGuarded не вернулся после дедлайна ctx: зависшая проба держит health")
	}
}

// L7: get не кэширует пустой вид после таймаута пробы — следующий запрос
// повторяет пробу и получает живой ответ.
func TestHealthCacheTimeoutNotCached(t *testing.T) {
	c := newHealthCache(nil)
	c.loadTimeout = 50 * time.Millisecond
	started := make(chan struct{})
	release := make(chan struct{})
	defer close(release)
	var calls int
	first := func(context.Context) setHealth {
		calls++
		close(started)
		<-release
		return setHealth{Servers: []serverHealth{{Name: "late"}}}
	}
	resCh := make(chan setHealth, 1)
	go func() { resCh <- c.get(context.Background(), "set", first) }()
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("проба не началась")
	}
	select {
	case got := <-resCh:
		if got.Servers != nil {
			t.Fatalf("по таймауту отдан вид: %+v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("get не вернулся после таймаута пробы")
	}
	got := c.get(context.Background(), "set", func(context.Context) setHealth {
		calls++
		return setHealth{Servers: []serverHealth{{Name: "fresh"}}}
	})
	if calls != 2 {
		t.Fatalf("load вызван %d раз, ожидалось 2 (повтор после таймаута)", calls)
	}
	if len(got.Servers) != 1 || got.Servers[0].Name != "fresh" {
		t.Fatalf("повторный get вернул %+v", got)
	}
}
