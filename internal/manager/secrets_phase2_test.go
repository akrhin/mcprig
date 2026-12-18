package manager

import (
	"bytes"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newFakeBaoServer(t *testing.T, h http.Handler) string {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv.URL
}

// Фаза 2, п.7: 404 одной переменной не стирает реальную ошибку OpenBao другой;
// последующий обход без сбоев снимает remoteErr.
func TestPhase2ResolveKeepsBaoErrorWhenOtherKeyMissing(t *testing.T) {
	sec := newPhase2Secrets(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/data/mcp/A"):
			http.Error(w, "boom", http.StatusInternalServerError)
		case strings.HasSuffix(r.URL.Path, "/data/mcp/C"):
			_, _ = w.Write([]byte(`{"data":{"data":{"value":"ok"}}}`))
		default:
			http.NotFound(w, r)
		}
	})

	sec.Resolve([]string{"A", "B"})
	if got := sec.RemoteError(); !strings.Contains(got, "500") || !strings.Contains(got, "boom") {
		t.Fatalf("RemoteError после A=500, B=404 = %q", got)
	}
	sec.Resolve([]string{"D"})
	if got := sec.RemoteError(); !strings.Contains(got, "boom") {
		t.Fatalf("RemoteError после 404 = %q, ошибка не должна затираться", got)
	}
	sec.Resolve([]string{"C"})
	if got := sec.RemoteError(); got != "" {
		t.Fatalf("RemoteError после успешного ответа = %q, ждали очистку", got)
	}
}

func newPhase2Secrets(t *testing.T, h http.HandlerFunc) *Secrets {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	local, err := loadEnvFile(filepath.Join(t.TempDir(), "env.json"))
	if err != nil {
		t.Fatal(err)
	}
	return &Secrets{
		local: local,
		bao:   &bao{addr: srv.URL, token: "t", mount: "secret", prefix: "mcp", client: newBaoClient()},
	}
}

// Arbiter 7: Get тоже не затирает ошибку OpenBao ответом 404; снимает её
// только успешный ответ со значением.
func TestPhase2GetKeepsBaoErrorOn404(t *testing.T) {
	sec := newPhase2Secrets(t, func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/data/mcp/A"):
			http.Error(w, "boom", http.StatusInternalServerError)
		case strings.HasSuffix(r.URL.Path, "/data/mcp/C"):
			_, _ = w.Write([]byte(`{"data":{"data":{"value":"ok"}}}`))
		default:
			http.NotFound(w, r)
		}
	})

	if v, src := sec.Get("A"); v != "" || src != "" {
		t.Fatalf("Get(A) = %q, %q", v, src)
	}
	if got := sec.RemoteError(); !strings.Contains(got, "500") || !strings.Contains(got, "boom") {
		t.Fatalf("RemoteError после Get(A) = %q", got)
	}
	if v, src := sec.Get("B"); v != "" || src != "" {
		t.Fatalf("Get(B) = %q, %q", v, src)
	}
	if got := sec.RemoteError(); !strings.Contains(got, "boom") {
		t.Fatalf("RemoteError после Get(B)=404 = %q, ошибка не должна затираться", got)
	}
	if v, src := sec.Get("C"); v != "ok" || src != sourceOpenBao {
		t.Fatalf("Get(C) = %q, %q", v, src)
	}
	if got := sec.RemoteError(); got != "" {
		t.Fatalf("RemoteError после успешного Get(C) = %q, ждали очистку", got)
	}
}

// Фаза 2, п.9: нестроковое поле env.json пропускается с Warn и именем ключа.
func TestPhase2LoadEnvFileWarnsOnNonString(t *testing.T) {
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })

	path := filepath.Join(t.TempDir(), "env.json")
	if err := os.WriteFile(path, []byte(`{"GOOD":"ok","BAD":123}`), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := loadEnvFile(path)
	if err != nil {
		t.Fatalf("loadEnvFile: %v", err)
	}
	if f.values["GOOD"] != "ok" {
		t.Fatalf("GOOD = %q", f.values["GOOD"])
	}
	if _, ok := f.values["BAD"]; ok {
		t.Fatal("нестроковое значение не должно попадать в values")
	}
	if log := buf.String(); !strings.Contains(log, "WARN") || !strings.Contains(log, "BAD") || !strings.Contains(log, "нестроковое значение") {
		t.Fatalf("в журнале нет Warn с ключом BAD: %s", log)
	}
}
