package oauth

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"golang.org/x/oauth2"
)

// Молчащий token endpoint не держит обновление сохранённого токена вечно:
// клиент, переданный источнику, обязан иметь таймаут. Без него refresh уходит
// в http.DefaultClient и висит до конца процесса — тест упирается в свой
// предел и падает.
func TestSavedTokenRefreshHasTimeout(t *testing.T) {
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		<-release // ответа нет, пока тест не отпустит запрос
	}))
	t.Cleanup(func() {
		close(release)
		srv.Close()
	})

	old := refreshClient
	refreshClient = &http.Client{Timeout: 100 * time.Millisecond}
	t.Cleanup(func() { refreshClient = old })

	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const key = "refresh"
	tok := &oauth2.Token{
		AccessToken:  "old",
		RefreshToken: "refresh-token",
		TokenType:    "Bearer",
		Expiry:       time.Now().Add(-time.Minute),
	}
	if err := store.Save(key, tok); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveClient(key, ClientInfo{ClientID: "client", TokenURL: srv.URL}); err != nil {
		t.Fatal(err)
	}

	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	src := savedTokenSource(store, key, tok, log, "srv")
	done := make(chan error, 1)
	go func() {
		_, err := src.Token()
		done <- err
	}()

	select {
	case err := <-done:
		if err == nil {
			t.Fatal("молчащий token endpoint обновил токен без ошибки")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Token() висит: у клиента обновления нет таймаута")
	}
}
