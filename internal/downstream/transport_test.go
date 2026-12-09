package downstream

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/akrhin/mcprig/internal/stats"
)

type requestRecord struct {
	auth, caller, proof, path string
}

type recorder struct {
	mu   sync.Mutex
	list []requestRecord
}

func (r *recorder) add(req *http.Request) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.list = append(r.list, requestRecord{
		auth:   req.Header.Get("Authorization"),
		caller: req.Header.Get(stats.ServiceCallHeader),
		proof:  req.Header.Get(stats.ServiceTokenHeader),
		path:   req.URL.Path,
	})
}

func (r *recorder) all() []requestRecord {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]requestRecord(nil), r.list...)
}

// HTTPTransport должен нести токен на каждый запрос, включая повторный после
// редиректа внутри хоста, и не выпускать его на чужой хост.
func TestHTTPTransportBearerAndRedirects(t *testing.T) {
	var rec recorder
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.add(r)
		if r.URL.Path == "/mcp" {
			http.Redirect(w, r, "/mcp2", http.StatusFound)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	tr := HTTPTransport(srv.URL+"/mcp", "probe-token", stats.ServiceCallerPanel, "probe-service", 3*time.Second)
	if tr.Endpoint != srv.URL+"/mcp" {
		t.Fatalf("endpoint = %q", tr.Endpoint)
	}
	if !tr.DisableStandaloneSSE {
		t.Fatal("DisableStandaloneSSE не выставлен")
	}
	if tr.HTTPClient.Timeout != 3*time.Second {
		t.Fatalf("timeout = %v, ждём 3s", tr.HTTPClient.Timeout)
	}

	resp, err := tr.HTTPClient.Get(tr.Endpoint)
	if err != nil {
		t.Fatalf("same-host редирект отклонён: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || resp.Request.URL.Path != "/mcp2" {
		t.Fatalf("редирект не выполнен: status=%d path=%s", resp.StatusCode, resp.Request.URL.Path)
	}
	got := rec.all()
	if len(got) != 2 || got[0].path != "/mcp" || got[1].path != "/mcp2" {
		t.Fatalf("запросы: %+v", got)
	}
	for i, r := range got {
		if r.auth != "Bearer probe-token" {
			t.Fatalf("запрос %d без bearer: %q", i, r.auth)
		}
		if r.caller != stats.ServiceCallerPanel {
			t.Fatalf("запрос %d без метки панели: %q", i, r.caller)
		}
		if r.proof != "probe-service" {
			t.Fatalf("запрос %d без доказательства панели: %q", i, r.proof)
		}
	}
}

// Кросс-хостовый редирект унёс бы Authorization чужому серверу — он должен
// быть отклонён до второго запроса.
func TestHTTPTransportRejectsCrossHostRedirect(t *testing.T) {
	var hits atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer other.Close()

	start := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/collect", http.StatusFound)
	}))
	defer start.Close()

	tr := HTTPTransport(start.URL+"/mcp", "probe-token", "", "", time.Second)
	resp, err := tr.HTTPClient.Get(tr.Endpoint)
	if resp != nil {
		resp.Body.Close()
	}
	if err == nil || !strings.Contains(err.Error(), "другой хост") {
		t.Fatalf("кросс-хостовый редирект не отклонён: %v", err)
	}
	if n := hits.Load(); n != 0 {
		t.Fatalf("чужой хост получил запросов: %d", n)
	}
}

// Без метки панели служебный заголовок не ставится: warm — обычный клиент.
func TestHTTPTransportOmitsCallerWhenEmpty(t *testing.T) {
	var rec recorder
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.add(r)
	}))
	defer srv.Close()

	tr := HTTPTransport(srv.URL, "", "", "", time.Second)
	resp, err := tr.HTTPClient.Get(srv.URL)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	resp.Body.Close()
	got := rec.all()
	if len(got) != 1 {
		t.Fatalf("запросов: %d", len(got))
	}
	if got[0].caller != "" {
		t.Fatalf("служебная метка без caller: %q", got[0].caller)
	}
	if got[0].proof != "" {
		t.Fatalf("доказательство без caller: %q", got[0].proof)
	}
}

// Заявка без секрета не несёт доказательства: набор посчитает вызов обычным.
func TestHTTPTransportOmitsProofWhenTokenEmpty(t *testing.T) {
	var rec recorder
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.add(r)
	}))
	defer srv.Close()

	tr := HTTPTransport(srv.URL, "", stats.ServiceCallerPanel, "", time.Second)
	resp, err := tr.HTTPClient.Get(srv.URL)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	resp.Body.Close()
	got := rec.all()
	if len(got) != 1 || got[0].caller != stats.ServiceCallerPanel {
		t.Fatalf("запросы: %+v", got)
	}
	if got[0].proof != "" {
		t.Fatalf("доказательство без секрета: %q", got[0].proof)
	}
}

// HTTPTransport — общий клиент набора (health, промт, warm), а не только
// connect.go: потолок тела обязан действовать и здесь. 20 МиБ JSON больше
// MaxHTTPBodyBytes — чтение упирается в ошибку, маленький ответ и bearer
// при этом не страдают.
func TestHTTPTransportCapsHugeResponseBody(t *testing.T) {
	huge := append([]byte("["), bytes.Repeat([]byte("0,"), 10<<20)...)
	huge = append(huge, []byte("0]")...)
	var rec recorder
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec.add(r)
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/small" {
			_, _ = w.Write([]byte(`{"ok":true}`))
			return
		}
		_, _ = w.Write(huge)
	}))
	defer srv.Close()

	tr := HTTPTransport(srv.URL, "tok", "", "", time.Second)
	resp, err := tr.HTTPClient.Get(srv.URL)
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	data, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err == nil || !strings.Contains(err.Error(), "ответ слишком велик") {
		t.Fatalf("20 МиБ прочитаны без потолка: err=%v, %d байт", err, len(data))
	}

	resp, err = tr.HTTPClient.Get(srv.URL + "/small")
	if err != nil {
		t.Fatalf("small get: %v", err)
	}
	data, err = io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil || string(data) != `{"ok":true}` {
		t.Fatalf("маленький ответ испорчен: err=%v body=%q", err, data)
	}

	got := rec.all()
	if len(got) != 2 {
		t.Fatalf("запросов: %d", len(got))
	}
	for i, r := range got {
		if r.auth != "Bearer tok" {
			t.Fatalf("запрос %d без bearer: %q", i, r.auth)
		}
	}
}
