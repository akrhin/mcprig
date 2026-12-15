package downstream

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
)

func TestSameHostRedirect(t *testing.T) {
	parse := func(raw string) *url.URL {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatalf("parse %q: %v", raw, err)
		}
		return u
	}
	for _, tc := range []struct {
		name    string
		via     []string
		target  string
		wantErr string
	}{
		{"https same host", []string{"https://mcp.example/sse"}, "https://mcp.example/sse2", ""},
		{"https downgrade", []string{"https://mcp.example/sse"}, "http://mcp.example/sse2", "схемы"},
		{"https cross host", []string{"https://mcp.example/sse"}, "https://attacker.example/collect", "другой хост"},
		{"https downgrade cross host", []string{"https://mcp.example/sse"}, "http://attacker.example/collect", "другой хост"},
		{"http upgrade", []string{"http://mcp.example/sse"}, "https://mcp.example/sse2", ""},
		{"http same host", []string{"http://mcp.example/sse"}, "http://mcp.example/sse2", ""},
		{"http other port", []string{"http://mcp.example:8080/sse"}, "http://mcp.example:9090/sse2", "другой хост"},
		{"http then https then downgrade", []string{"http://mcp.example/sse", "https://mcp.example/tls"}, "http://mcp.example/back", "схемы"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var via []*http.Request
			for _, raw := range tc.via {
				via = append(via, &http.Request{URL: parse(raw)})
			}
			err := SameHostRedirect(&http.Request{URL: parse(tc.target)}, via)
			if tc.wantErr == "" && err != nil {
				t.Fatalf("редирект отклонён: %v", err)
			}
			if tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
				t.Fatalf("ожидалась ошибка с %q, получено %v", tc.wantErr, err)
			}
		})
	}

	via := make([]*http.Request, 10)
	for i := range via {
		via[i] = &http.Request{URL: parse("https://mcp.example/hop")}
	}
	if err := SameHostRedirect(&http.Request{URL: parse("https://mcp.example/next")}, via); err == nil {
		t.Fatal("11-й редирект должен отклоняться")
	}
}

// Настроенные заголовки сервера ставятся только на первый запрос: на хопе
// редиректа того же хоста Authorization и прочие секреты не повторяются.
func TestWithHeadersNotReplayedOnRedirect(t *testing.T) {
	var mu sync.Mutex
	seen := map[string]http.Header{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen[r.URL.Path] = r.Header.Clone()
		mu.Unlock()
		if r.URL.Path == "/mcp" {
			http.Redirect(w, r, "/step2", http.StatusFound)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	rt := withHeaders(http.DefaultTransport, map[string]string{
		"Authorization": "Bearer top-secret",
		"X-API-Key":     "key-secret",
	})
	client := &http.Client{Transport: rt, CheckRedirect: SameHostRedirect}
	req, err := http.NewRequest(http.MethodGet, srv.URL+"/mcp", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("редирект: %v", err)
	}
	resp.Body.Close()

	if seen["/mcp"].Get("Authorization") != "Bearer top-secret" || seen["/mcp"].Get("X-API-Key") != "key-secret" {
		t.Fatalf("первый запрос без заголовков: %+v", seen["/mcp"])
	}
	if got := seen["/step2"]; got.Get("Authorization") != "" || got.Get("X-API-Key") != "" {
		t.Fatalf("заголовки повторно отправлены на редирект: %+v", got)
	}
	if req.Header.Get("Authorization") != "" || req.Header.Get("X-API-Key") != "" {
		t.Fatalf("RoundTripper мутировал исходный запрос: %+v", req.Header)
	}
}

func TestRedirectDowngradeNotSentWithHeaders(t *testing.T) {
	var tlsSrv *httptest.Server
	tlsSrv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Тот же хост и порт, но http: проверка Host пропускает, режет схема.
		http.Redirect(w, r, "http://"+r.Host+"/collect", http.StatusFound)
	}))
	defer tlsSrv.Close()

	base := http.DefaultTransport.(*http.Transport).Clone()
	base.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} //nolint:gosec // тестовый self-signed
	client := &http.Client{
		Transport:     withHeaders(base, map[string]string{"Authorization": "Bearer top-secret"}),
		CheckRedirect: SameHostRedirect,
	}
	resp, err := client.Get(tlsSrv.URL + "/mcp")
	if resp != nil {
		resp.Body.Close()
	}
	if err == nil || !strings.Contains(err.Error(), "схемы") {
		t.Fatalf("ожидался отказ редиректа https→http, получено %v", err)
	}
}
