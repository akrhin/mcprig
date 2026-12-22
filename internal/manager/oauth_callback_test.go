package manager

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/akrhin/mcprig/internal/oauth"
)

// L8: callback с одноразовым state не показывает успех, если код не доставлен
// (канал полон/повторный callback) — первый код побеждает, state одноразовый.
func TestAuthCallbackDoesNotReportSuccessWhenUndelivered(t *testing.T) {
	m := &Manager{}
	m.authWait = map[string]chan authOutcome{"st": make(chan authOutcome, 1)}
	// Заполненный буфер: доставка не пройдёт (как при повторном callback,
	// пока waiter ещё не забрал первый код).
	m.authWait["st"] <- authOutcome{res: &oauth.Result{Code: "first"}}

	req := httptest.NewRequest(http.MethodGet, "/oauth/callback?state=st&code=second", nil)
	w := httptest.NewRecorder()
	m.handleAuthCallback(w, req)
	if w.Code != http.StatusConflict {
		t.Fatalf("недоставленный код: код %d, ждали 409; тело: %s", w.Code, w.Body.String())
	}
	if strings.Contains(w.Body.String(), "Авторизация завершена") {
		t.Fatalf("страница успеха при недоставленном коде: %s", w.Body.String())
	}
}

// L8: state одноразовый: после первого callback повторный с тем же state не
// получает страницу успеха.
func TestAuthCallbackStateIsOneTime(t *testing.T) {
	m := &Manager{}
	ch := make(chan authOutcome, 1)
	m.authWait = map[string]chan authOutcome{"st": ch}

	first := httptest.NewRequest(http.MethodGet, "/oauth/callback?state=st&code=one", nil)
	w := httptest.NewRecorder()
	m.handleAuthCallback(w, first)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "Авторизация завершена") {
		t.Fatalf("первый callback: код %d, тело %s", w.Code, w.Body.String())
	}
	if got := <-ch; got.res == nil || got.res.Code != "one" {
		t.Fatalf("первый код не доставлен: %+v", got)
	}

	second := httptest.NewRequest(http.MethodGet, "/oauth/callback?state=st&code=two", nil)
	w2 := httptest.NewRecorder()
	m.handleAuthCallback(w2, second)
	if w2.Code == http.StatusOK || strings.Contains(w2.Body.String(), "Авторизация завершена") {
		t.Fatalf("повторный callback получил успех: код %d, тело %s", w2.Code, w2.Body.String())
	}
}
