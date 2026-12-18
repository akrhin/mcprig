package manager

import (
	"bufio"
	"bytes"
	"fmt"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func loginFailsCount(e *env, ip string) (int, bool) {
	e.m.auth.loginMu.Lock()
	defer e.m.auth.loginMu.Unlock()
	w, ok := e.m.auth.loginFails[ip]
	if !ok {
		return 0, false
	}
	return w.count, true
}

func TestLoginBodyLimitedBeforePasswordCheck(t *testing.T) {
	e := newEnv(t, AuthOptions{Password: "pw"})

	for _, tc := range []struct {
		name        string
		contentType string
		body        []byte
	}{
		{"form with valid password", "application/x-www-form-urlencoded", []byte("user=admin&password=pw&pad=" + strings.Repeat("a", maxBody+1))},
		{"form with bad password", "application/x-www-form-urlencoded", []byte("user=admin&password=bad&pad=" + strings.Repeat("a", maxBody+1))},
		{"json oversized", "application/json", []byte(fmt.Sprintf(`{"user":"admin","password":"%s"}`, strings.Repeat("a", maxBody+1)))},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/login", bytes.NewReader(tc.body))
			req.Header.Set("Content-Type", tc.contentType)
			w := httptest.NewRecorder()
			e.m.ServeHTTP(w, req)
			if w.Code != http.StatusRequestEntityTooLarge && w.Code != http.StatusBadRequest {
				t.Fatalf("код %d, ожидался 413 или 400: %s", w.Code, w.Body.String())
			}
			for _, c := range w.Result().Cookies() {
				if c.Name == sessionCookie && c.Value != "" {
					t.Fatal("большое тело создало сессию")
				}
			}
		})
	}
}

// Реальный TCP-клиент присылает заголовки и обрывается посреди формы: без
// дедлайна на чтение тела handleLogin висит до закрытия соединения клиентом.
func TestLoginBodyReadDeadline(t *testing.T) {
	old := loginBodyTimeout
	loginBodyTimeout = 200 * time.Millisecond
	t.Cleanup(func() { loginBodyTimeout = old })

	e := newEnv(t, AuthOptions{Password: "pw"})
	srv := httptest.NewServer(e.m)
	defer srv.Close()

	conn, err := net.DialTimeout("tcp", srv.Listener.Addr().String(), time.Second)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()
	_, err = fmt.Fprintf(conn, "POST /api/login HTTP/1.1\r\nHost: example.com\r\nContent-Type: application/x-www-form-urlencoded\r\nContent-Length: 100\r\n\r\nuser=admin&")
	if err != nil {
		t.Fatalf("write: %v", err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(2 * time.Second))
	start := time.Now()
	resp, err := http.ReadResponse(bufio.NewReader(conn), &http.Request{Method: http.MethodPost})
	if err != nil {
		t.Fatalf("сервер не завершил чтение тела по дедлайну: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusBadRequest && resp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("код %d, ожидался 400/413", resp.StatusCode)
	}
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("дедлайн сработал слишком поздно: %v", elapsed)
	}
	if got, _ := loginFailsCount(e, "127.0.0.1"); got != 1 {
		t.Fatalf("оборванное тело должно учитываться как неудача: count=%d", got)
	}
}

// Битый JSON и пустые поля возвращают 400, но наращивают loginFails: после
// лимита даже верный пароль получает 429, а заблокированный адрес не наращивает
// счётчик дальше.
func TestMalformedAndEmptyLoginsAreRateLimited(t *testing.T) {
	e := newEnv(t, AuthOptions{Password: "pw"})

	send := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		e.m.ServeHTTP(w, req)
		return w
	}

	for i := 0; i < loginMaxFails; i++ {
		body := `{broken`
		if i%2 == 1 {
			body = `{"user":"admin"}`
		}
		status(t, send(body), http.StatusBadRequest)
	}
	w := send(`{"user":"admin","password":"pw"}`)
	status(t, w, http.StatusTooManyRequests)
	if w.Header().Get("Retry-After") == "" {
		t.Fatal("нет Retry-After")
	}
	for _, c := range w.Result().Cookies() {
		if c.Name == sessionCookie && c.Value != "" {
			t.Fatal("заблокированный вход создал сессию")
		}
	}
	if got, _ := loginFailsCount(e, "192.0.2.1"); got != loginMaxFails {
		t.Fatalf("счётчик до блокировки: %d", got)
	}
	status(t, send(`{broken`), http.StatusTooManyRequests)
	if got, _ := loginFailsCount(e, "192.0.2.1"); got != loginMaxFails {
		t.Fatalf("заблокированный адрес не должен наращивать счётчик: %d", got)
	}
}

func TestMalformedURLencodedLoginCountsAsFailure(t *testing.T) {
	e := newEnv(t, AuthOptions{Password: "pw"})
	sendForm := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		w := httptest.NewRecorder()
		e.m.ServeHTTP(w, req)
		return w
	}

	// Первый запрос на свежем адресе проходит ParseForm и даёт 400, а не 429.
	status(t, sendForm("user=%zz&password=x"), http.StatusBadRequest)
	if got, _ := loginFailsCount(e, "192.0.2.1"); got != 1 {
		t.Fatalf("битая форма должна дать count=1, получено %d", got)
	}
	status(t, sendForm("user=admin&password="), http.StatusBadRequest)
	if got, _ := loginFailsCount(e, "192.0.2.1"); got != 2 {
		t.Fatalf("пустой пароль должен дать count=2, получено %d", got)
	}
	for i := 0; i < loginMaxFails-2; i++ {
		status(t, sendForm("user=%zz&password=x"), http.StatusBadRequest)
	}
	w := sendForm("user=admin&password=pw")
	status(t, w, http.StatusTooManyRequests)
	for _, c := range w.Result().Cookies() {
		if c.Name == sessionCookie && c.Value != "" {
			t.Fatal("заблокированный вход создал сессию")
		}
	}
}

func TestMultipartLoginRejectedWithoutTempFiles(t *testing.T) {
	e := newEnv(t, AuthOptions{Password: "pw"})
	tmpDir := t.TempDir()
	t.Setenv("TMPDIR", tmpDir)

	sendMultipart := func(pad int) *httptest.ResponseRecorder {
		var buf bytes.Buffer
		mw := multipart.NewWriter(&buf)
		_ = mw.WriteField("user", "admin")
		_ = mw.WriteField("password", "pw")
		if pad > 0 {
			_ = mw.WriteField("pad", strings.Repeat("a", pad))
		}
		_ = mw.Close()
		req := httptest.NewRequest(http.MethodPost, "/api/login", &buf)
		req.Header.Set("Content-Type", mw.FormDataContentType())
		w := httptest.NewRecorder()
		e.m.ServeHTTP(w, req)
		return w
	}

	status(t, sendMultipart(maxBody+1024), http.StatusBadRequest)
	status(t, sendMultipart(0), http.StatusBadRequest)
	if got, _ := loginFailsCount(e, "192.0.2.1"); got != 2 {
		t.Fatalf("multipart-запросы должны учитываться как неудачные: count=%d", got)
	}
	entries, err := os.ReadDir(tmpDir)
	if err != nil {
		t.Fatalf("ReadDir: %v", err)
	}
	if len(entries) != 0 {
		t.Fatalf("multipart-вход не должен писать временные файлы: %v", entries)
	}
}
