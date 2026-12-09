package downstream

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

// readThrough отдаёт тело ответа обёрнутого транспорта целиком.
func readThrough(t *testing.T, rt http.RoundTripper) ([]byte, error) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, "https://mcp.example/mcp", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := rt.RoundTrip(req)
	if err != nil {
		t.Fatalf("round trip: %v", err)
	}
	defer resp.Body.Close()
	return io.ReadAll(resp.Body)
}

func bodyTransport(status int, contentType string, payload []byte, limit int64) http.RoundTripper {
	return limitHTTPBody(roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{
			StatusCode: status,
			Header:     http.Header{"Content-Type": []string{contentType}},
			Body:       io.NopCloser(bytes.NewReader(payload)),
		}, nil
	}), limit)
}

// Потолок сравнивает байты, а не размер тела из заголовка: под лимитом тело
// проходит целиком, сверх — явная ошибка, а не тихий EOF от LimitReader.
func TestLimitHTTPBody(t *testing.T) {
	const limit = 64

	t.Run("под потолком проходит целиком", func(t *testing.T) {
		payload := bytes.Repeat([]byte("a"), limit-10)
		body, err := readThrough(t, bodyTransport(200, "application/json", payload, limit))
		if err != nil {
			t.Fatalf("чтение: %v", err)
		}
		if !bytes.Equal(body, payload) {
			t.Fatalf("тело искажено: %d из %d байт", len(body), len(payload))
		}
	})

	t.Run("ровно в потолок проходит", func(t *testing.T) {
		payload := bytes.Repeat([]byte("a"), limit)
		body, err := readThrough(t, bodyTransport(200, "application/json", payload, limit))
		if err != nil {
			t.Fatalf("чтение: %v", err)
		}
		if len(body) != limit {
			t.Fatalf("тело %d байт, ждали %d", len(body), limit)
		}
	})

	t.Run("сверх потолка — явная ошибка", func(t *testing.T) {
		payload := bytes.Repeat([]byte("a"), limit+100)
		body, err := readThrough(t, bodyTransport(200, "application/json", payload, limit))
		if err == nil || !strings.Contains(err.Error(), "ответ слишком велик") {
			t.Fatalf("ждали ошибку «ответ слишком велик», получили %v", err)
		}
		if !strings.Contains(err.Error(), "mcp.example/mcp") || !strings.Contains(err.Error(), "64") {
			t.Fatalf("в ошибке нет адреса или предела: %v", err)
		}
		if len(body) > limit+1 {
			t.Fatalf("прочитано %d байт при потолке %d", len(body), limit)
		}
		// Не EOF и не сетевая ошибка: с ними SDK либо примет обрыв за конец
		// ответа, либо mcpserver повторит вызов как после обрыва.
		if errors.Is(err, io.EOF) {
			t.Fatal("ошибка потолка не должна быть EOF")
		}
		var ne net.Error
		if errors.As(err, &ne) {
			t.Fatalf("ошибка потолка не должна быть net.Error: %v", err)
		}
	})

	t.Run("2xx SSE-поток не ограничен", func(t *testing.T) {
		// GET event-stream читается инкрементально и живёт всю сессию:
		// общий потолок оборвал бы его на 16 МиБ.
		payload := bytes.Repeat([]byte("a"), limit+100)
		body, err := readThrough(t, bodyTransport(200, "text/event-stream; charset=utf-8", payload, limit))
		if err != nil {
			t.Fatalf("SSE-поток ограничен: %v", err)
		}
		if len(body) != len(payload) {
			t.Fatalf("SSE-тело %d из %d байт", len(body), len(payload))
		}
	})

	t.Run("не-2xx SSE ограничен", func(t *testing.T) {
		// На ошибке SDK буферизует тело в checkResponse, потоком его никто
		// не читает — потолок обязателен.
		payload := bytes.Repeat([]byte("a"), limit+100)
		_, err := readThrough(t, bodyTransport(500, "text/event-stream", payload, limit))
		if err == nil || !strings.Contains(err.Error(), "ответ слишком велик") {
			t.Fatalf("тело ошибки не ограничено: %v", err)
		}
	})
}

// hugeBodyMiddleware подменяет ответ на tools/call бесконечным потоком:
// сервер пишет, пока клиент не закроет соединение.
func hugeBodyMiddleware(next http.Handler, written *atomic.Int64) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			next.ServeHTTP(w, r)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		var msg struct {
			Method string `json:"method"`
		}
		if json.Unmarshal(body, &msg) != nil || msg.Method != "tools/call" {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		chunk := bytes.Repeat([]byte("x"), 64<<10)
		for {
			n, err := w.Write(chunk)
			written.Add(int64(n))
			if err != nil {
				return
			}
			if f, ok := w.(http.Flusher); ok {
				f.Flush()
			}
			select {
			case <-r.Context().Done():
				return
			default:
			}
		}
	})
}

// Зеркало находки E-P1-1: SDK читает HTTP-ответ целиком. Клиент из connect.go
// обязан упереться в потолок и вернуть ошибку, не вычитывая многогигабайтное
// тело; сервер при этом успевает отдать заметно больше потолка.
func TestConnectHTTPCapsHugeResponseBody(t *testing.T) {
	var written atomic.Int64
	upstream := newEchoServer()
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return upstream }, nil)
	srv := httptest.NewServer(hugeBodyMiddleware(handler, &written))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	session, err := (&Connector{Version: "test"}).Connect(ctx, &config.Server{
		Name:      "huge",
		Transport: config.TransportHTTP,
		URL:       srv.URL,
	})
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer session.Close()

	start := time.Now()
	_, err = session.CallTool(ctx, &mcp.CallToolParams{Name: "echo"})
	elapsed := time.Since(start)
	if err == nil || !strings.Contains(err.Error(), "ответ слишком велик") {
		t.Fatalf("ждали ошибку потолка, получили %v", err)
	}
	if elapsed > 10*time.Second {
		t.Fatalf("ошибка пришла за %v — тело читалось слишком долго", elapsed)
	}
	if got := written.Load(); got <= int64(MaxHTTPBodyBytes) {
		t.Fatalf("сервер отдал %d байт при потолке %d — клиент не вычитал лишнее", got, MaxHTTPBodyBytes)
	}
	t.Logf("сервер отдал %d байт при потолке %d, ошибка за %v", written.Load(), MaxHTTPBodyBytes, elapsed)
}

// Потолок не ломает обычный ответ, а заголовки srv.Headers доходят до сервера
// на каждом запросе.
func TestConnectHTTPKeepsSmallBodyAndHeaders(t *testing.T) {
	var withHeader atomic.Int32
	upstream := newEchoServer()
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return upstream }, nil)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Test") == "secret" {
			withHeader.Add(1)
		}
		handler.ServeHTTP(w, r)
	}))
	defer srv.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	session, err := (&Connector{Version: "test"}).Connect(ctx, &config.Server{
		Name:      "small",
		Transport: config.TransportHTTP,
		URL:       srv.URL,
		Headers:   map[string]string{"X-Test": "secret"},
	})
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer session.Close()

	res, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "echo"})
	if err != nil {
		t.Fatalf("tools/call: %v", err)
	}
	if res == nil || len(res.Content) == 0 {
		t.Fatalf("пустой результат: %+v", res)
	}
	if withHeader.Load() == 0 {
		t.Fatal("заголовок X-Test не дошёл до сервера")
	}
}
