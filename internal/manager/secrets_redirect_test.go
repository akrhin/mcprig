package manager

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
)

// MCP-04: клиент OpenBao не отправляет X-Vault-Token на другой хост и не
// понижает https до http по редиректу.
func TestNewBaoClientRedirectGuard(t *testing.T) {
	otherHit := false
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		otherHit = true
		w.WriteHeader(http.StatusOK)
	}))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/v1/secret/data/mcp/x", http.StatusTemporaryRedirect)
	}))
	defer srv.Close()

	client := newBaoClient()
	req, err := http.NewRequest(http.MethodGet, srv.URL+"/v1/secret/data/mcp/x", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Vault-Token", "tok")
	resp, err := client.Do(req)
	if err == nil {
		_ = resp.Body.Close()
		t.Fatal("307 на другой хост выполнен")
	}
	if otherHit {
		t.Fatal("X-Vault-Token ушёл чужому хосту")
	}
	dst, _ := http.NewRequest(http.MethodGet, "http://bao.example/v1/secret/data/mcp/x", nil)
	base, _ := url.Parse("https://bao.example/v1/secret/data/mcp/x")
	via := []*http.Request{{URL: base}}
	if err := client.CheckRedirect(dst, via); err == nil {
		t.Fatal("понижение https→http разрешено")
	}
}
