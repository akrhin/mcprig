package manager

import (
	"context"
	"sync"
	"testing"
	"time"
)

// Отмена запроса лидера не должна оседать в кэше как «context canceled»:
// иначе 15 секунд панель показывает ложную ошибку.
func TestHealthCacheLeaderCancelNotCached(t *testing.T) {
	c := newHealthCache(nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // лидер уже отменён до загрузки

	load := func(ctx context.Context) setHealth {
		if err := ctx.Err(); err != nil {
			return setHealth{Servers: []serverHealth{{Name: "s", Error: err.Error()}}}
		}
		return setHealth{Servers: []serverHealth{{Name: "s"}}}
	}
	if got := c.get(ctx, "s", load); got.Servers[0].Error != "" {
		t.Fatalf("отмена лидера попала в ответ: %+v", got)
	}

	got := c.get(context.Background(), "s", func(context.Context) setHealth {
		t.Fatal("загрузка повторилась: отмена закэширована")
		return setHealth{}
	})
	if got.Servers[0].Error != "" {
		t.Fatalf("в кэше отмена: %+v", got)
	}
}

// Паника пробы не оставляет wait открытым: первый запрос получает пустой вид, а
// следующий не висит и повторяет пробу.
func TestHealthCachePanicDoesNotHang(t *testing.T) {
	c := newHealthCache(nil)
	calls := 0
	load := func(context.Context) setHealth {
		calls++
		if calls == 1 {
			panic("проба упала")
		}
		return setHealth{Servers: []serverHealth{{Name: "s"}}}
	}
	if got := c.get(context.Background(), "s", load); got.Servers != nil {
		t.Fatalf("паника отдала вид: %+v", got)
	}

	done := make(chan setHealth, 1)
	go func() { done <- c.get(context.Background(), "s", load) }()
	select {
	case got := <-done:
		if len(got.Servers) != 1 || got.Servers[0].Name != "s" {
			t.Fatalf("повторный вызов: %+v", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("второй get повис после паники пробы")
	}
	if calls != 2 {
		t.Fatalf("проб = %d, ожидалось 2", calls)
	}
}

// Отмена base (остановка менеджера) возвращает get сразу, даже если проба
// игнорирует контекст, и не оставляет пустой вид в кэше: следующий запрос
// повторяет пробу.
func TestHealthCacheBaseCancelAbandonsHangingLoad(t *testing.T) {
	base, cancelBase := context.WithCancel(context.Background())
	c := newHealthCache(nil)
	c.base = base

	loadStarted := make(chan struct{})
	releaseLoad := make(chan struct{})
	var releaseOnce sync.Once
	release := func() { releaseOnce.Do(func() { close(releaseLoad) }) }
	defer release()
	loadDone := make(chan struct{})
	firstLoad := func(context.Context) setHealth {
		close(loadStarted)
		defer close(loadDone)
		<-releaseLoad // отмену контекста проба нарочно игнорирует
		return setHealth{Servers: []serverHealth{{Name: "hung"}}}
	}
	resCh := make(chan setHealth, 1)
	go func() { resCh <- c.get(context.Background(), "set", firstLoad) }()
	select {
	case <-loadStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("проба не началась")
	}

	start := time.Now()
	cancelBase()
	select {
	case got := <-resCh:
		if got.Servers != nil || got.Running {
			t.Fatalf("отмена base вернула вид: %+v", got)
		}
		if elapsed := time.Since(start); elapsed > time.Second {
			t.Fatalf("get после отмены base ждал %s", elapsed)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("get не вернулся после отмены base: зависшая проба держит health")
	}

	// Кэш не заполнен отменённой пробой: живой запрос обязан звать load заново.
	c.base = context.Background()
	secondCalls := 0
	got := c.get(context.Background(), "set", func(context.Context) setHealth {
		secondCalls++
		return setHealth{Running: true, Servers: []serverHealth{{Name: "fresh"}}}
	})
	if secondCalls != 1 {
		t.Fatalf("после отмены base load вызван %d раз, ожидалась 1 повторная проба", secondCalls)
	}
	if len(got.Servers) != 1 || got.Servers[0].Name != "fresh" {
		t.Fatalf("повторный get вернул %+v", got)
	}
	release()
	select {
	case <-loadDone:
	case <-time.After(2 * time.Second):
		t.Fatal("зависшая проба не завершилась после освобождения")
	}
}
