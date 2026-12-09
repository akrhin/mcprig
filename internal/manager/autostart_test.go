package manager

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

// TestSetAddAutostartDetachedFromRequestContext: обрыв клиента не отменяет
// autostart. Отменённый контекст запроса воспроизводит ушедшего клиента без
// гонки с сетью: если старт привязан к нему, набор убивают, а клиент получает
// running:false и теряет единственный токен.
func TestSetAddAutostartDetachedFromRequestContext(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r := httptest.NewRequest(http.MethodPost, "/api/sets",
		strings.NewReader(`{"name":"detach","servers":[],"autostart":true}`)).WithContext(ctx)
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	e.m.ServeHTTP(w, r)

	status(t, w, http.StatusCreated)
	got := decode[struct {
		Token   string        `json:"token"`
		Runtime RuntimeStatus `json:"runtime"`
	}](t, w)
	if !got.Runtime.Running {
		t.Fatalf("autostart отменён вместе с контекстом запроса: %s", w.Body.String())
	}
	if len(got.Token) < 8 {
		t.Fatalf("токен потерян: %s", w.Body.String())
	}
}

// TestSetAddAutostartFailureReturnsStatusAndToken: неудачный старт — не 201.
// Конфликт состояния — 409 с причиной, прочее — 500 без внутренностей, но оба
// ответа несут выданный один раз токен: набор уже в реестре, и оператор должен
// получить к нему ключ.
func TestSetAddAutostartFailureReturnsStatusAndToken(t *testing.T) {
	type addResp struct {
		ID      string        `json:"id"`
		Token   string        `json:"token"`
		Error   string        `json:"error"`
		Runtime RuntimeStatus `json:"runtime"`
	}
	checkBody := func(t *testing.T, w *httptest.ResponseRecorder) addResp {
		t.Helper()
		got := decode[addResp](t, w)
		if len(got.Token) < 8 {
			t.Fatalf("ответ на неудачный autostart без токена: %s", w.Body.String())
		}
		if got.Error == "" {
			t.Fatalf("ответ без причины: %s", w.Body.String())
		}
		if got.ID == "" {
			t.Fatalf("ответ без набора: %s", w.Body.String())
		}
		return got
	}

	t.Run("conflict", func(t *testing.T) {
		e := newEnv(t, AuthOptions{Off: true})
		e.addServerWithEnv(t, "db", map[string]string{"PASSWORD": "${TEST_AUTOSTART_ABSENT}"})
		w := e.do(t, http.MethodPost, "/api/sets", map[string]any{
			"name": "conflict", "servers": []string{"db"}, "autostart": true,
		})
		status(t, w, http.StatusConflict)
		got := checkBody(t, w)
		if !strings.Contains(got.Error, "TEST_AUTOSTART_ABSENT") {
			t.Fatalf("причина не названа: %s", w.Body.String())
		}
		// Создание не отменяется: набор остаётся в реестре и виден в списке.
		if set := e.m.store.Set(got.ID); set == nil {
			t.Fatalf("набор %s не остался в реестре", got.ID)
		}
		list := decode[[]struct {
			ID      string        `json:"id"`
			Runtime RuntimeStatus `json:"runtime"`
		}](t, e.do(t, http.MethodGet, "/api/sets", nil))
		found := false
		for _, s := range list {
			if s.ID == got.ID {
				found = true
				if s.Runtime.Running {
					t.Fatalf("набор %s запущен без переменной", got.ID)
				}
			}
		}
		if !found {
			t.Fatalf("набора %s нет в GET /api/sets", got.ID)
		}
	})

	t.Run("unknown", func(t *testing.T) {
		e := newEnv(t, AuthOptions{Off: true})
		e.m.rt.cliPath = filepath.Join(t.TempDir(), "missing")
		w := e.do(t, http.MethodPost, "/api/sets", map[string]any{
			"name": "broken", "servers": []string{}, "autostart": true,
		})
		status(t, w, http.StatusInternalServerError)
		got := checkBody(t, w)
		if strings.Contains(got.Error, "missing") {
			t.Fatalf("внутренности ушли клиенту: %s", w.Body.String())
		}
	})
}
