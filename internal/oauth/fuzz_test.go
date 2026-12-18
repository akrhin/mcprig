package oauth

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

// FuzzOAuthStoreLoad гоняет загрузку oauth.json/oauth-clients.json, Load и
// SaveClient: битый JSON обязан стать ошибкой OpenStore, null-токен — не
// паникой Load, а запись клиента — переживать round-trip. Сеть не нужна.
func FuzzOAuthStoreLoad(f *testing.F) {
	f.Add([]byte(`{"k":{"access_token":"a","token_type":"Bearer","refresh_token":"r"}}`))
	f.Add([]byte(`{"k":null}`))
	f.Add([]byte(`{"fuzz":{"client_id":"id","token_url":"https://example.test/token"}}`))
	f.Add([]byte(`not json`))
	f.Add([]byte(``))
	dir := f.TempDir()
	tokens := filepath.Join(dir, "oauth.json")
	clients := filepath.Join(dir, "oauth-clients.json")
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 64<<10 {
			return
		}
		if err := os.WriteFile(tokens, data, 0o600); err != nil {
			t.Fatalf("write oauth.json: %v", err)
		}
		if err := os.WriteFile(clients, data, 0o600); err != nil {
			t.Fatalf("write oauth-clients.json: %v", err)
		}
		s, err := OpenStore(dir)
		if err != nil {
			return
		}
		for _, key := range []string{"k", Key(string(data), "https://example.test/mcp")} {
			if tok, ok := s.Load(key); ok && tok == nil {
				t.Fatalf("Load(%q) вернул nil-токен с ok=true", key)
			}
		}
		info := ClientInfo{ClientID: string(data), TokenURL: "https://example.test/token"}
		if err := s.SaveClient("fuzz", info); err != nil {
			t.Fatalf("SaveClient после успешного OpenStore: %v", err)
		}
		if got, ok := s.LoadClient("fuzz"); !ok || got != info {
			t.Fatalf("LoadClient после SaveClient = %+v, %v; want %+v", got, ok, info)
		}
	})
}

// FuzzCallbackQuery гоняет handleCallback напрямую, без HTTP-слушателя и
// портов: любой query либо получает ответ, либо доставляет один результат.
func FuzzCallbackQuery(f *testing.F) {
	f.Add("state=st&code=abc&iss=https%3A%2F%2Fas.example")
	f.Add("state=st&error=access_denied&error_description=nope")
	f.Add("state=st")
	f.Add("state=wrong&code=abc")
	f.Add("state=st&code=a&code=b")
	f.Fuzz(func(t *testing.T, rawQuery string) {
		if len(rawQuery) > 8192 {
			return
		}
		cb := &Callback{
			done:     make(chan struct{}),
			res:      make(chan *Result, 1),
			errs:     make(chan error, 1),
			expected: "st",
		}
		req := httptest.NewRequest("GET", "/callback", nil)
		req.URL.RawQuery = rawQuery
		rec := httptest.NewRecorder()
		cb.handleCallback(rec, req)
		if rec.Body.Len() == 0 {
			t.Fatal("handleCallback не написал HTTP-ответ")
		}
		state := req.URL.Query().Get("state")
		if state == cb.expected {
			if rec.Code != http.StatusOK && rec.Code != http.StatusBadRequest {
				t.Fatalf("handleCallback: статус %d, ожидался 200 или 400", rec.Code)
			}
		} else if rec.Code != http.StatusBadRequest {
			t.Fatalf("handleCallback с чужим state: статус %d, ожидался 400", rec.Code)
		}
		delivered := false
		select {
		case r := <-cb.res:
			if r == nil {
				t.Fatal("handleCallback доставил nil-результат")
			}
			delivered = true
		default:
		}
		select {
		case err := <-cb.errs:
			if err == nil {
				t.Fatal("handleCallback доставил nil-ошибку")
			}
			delivered = true
		default:
		}
		if state == cb.expected && !delivered {
			t.Fatal("handleCallback не доставил ни результата, ни ошибки")
		}
	})
}
