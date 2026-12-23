package manager

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPanelSlowJSONBodyIsCut(t *testing.T) {
	old := loginBodyTimeout
	loginBodyTimeout = 200 * time.Millisecond
	t.Cleanup(func() { loginBodyTimeout = old })

	e := newEnv(t, AuthOptions{Off: true})
	srv := httptest.NewServer(e.m)
	defer srv.Close()

	conn, err := net.DialTimeout("tcp", srv.Listener.Addr().String(), time.Second)
	if err != nil {
		t.Fatalf("dial: %v", err)
	}
	defer conn.Close()
	const partial = `{"name":"slow"`
	_, err = fmt.Fprintf(conn,
		"POST /api/servers HTTP/1.1\r\nHost: example.com\r\nContent-Type: application/json\r\nContent-Length: 1000\r\nConnection: close\r\n\r\n%s",
		partial)
	if err != nil {
		t.Fatalf("write: %v", err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(1500 * time.Millisecond))
	start := time.Now()
	res, err := http.ReadResponse(bufio.NewReader(conn), &http.Request{Method: http.MethodPost})
	elapsed := time.Since(start)
	if err != nil {
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			t.Fatalf("сервер не оборвал медленное тело за %v: %v", elapsed, err)
		}
		if elapsed > time.Second {
			t.Fatalf("соединение оборвано слишком поздно: %v", elapsed)
		}
		return
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode < 400 {
		t.Fatalf("код %d, ожидалась ошибка: %s", res.StatusCode, body)
	}
	if elapsed > time.Second {
		t.Fatalf("дедлайн сработал слишком поздно: %v", elapsed)
	}
	t.Logf("slow JSON body cut: status %d in %v, body %q", res.StatusCode, elapsed, strings.TrimSpace(string(body)))
}
