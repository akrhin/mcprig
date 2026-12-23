package httplisten

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/akrhin/mcprig/internal/stats"
	"github.com/akrhin/mcprig/internal/toolout"
)

func TestToolOutRefusesSymlinkDump(t *testing.T) {
	const proof = "SYMLINK_DUMP_TARGET_SECRET"
	srv, path := toolOutSet(t, testToken, false, "answer")
	target := filepath.Join(t.TempDir(), "secret.txt")
	if err := os.WriteFile(target, []byte(proof), 0o600); err != nil {
		t.Fatalf("write target: %v", err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatalf("remove dump: %v", err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}

	res := getToolOut(t, srv, testToolOutName, testToken, "")
	got := drain(t, res)
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("симлинк выгрузки: статус %d, ожидался 404, тело %q", res.StatusCode, got)
	}
	if strings.Contains(got, proof) {
		t.Fatalf("содержимое цели симлинка отдано: %q", got)
	}
}

func TestToolOutRefusesSymlinkOwner(t *testing.T) {
	srv, path := toolOutSet(t, testToken, false, "answer")
	targetOwner := filepath.Join(t.TempDir(), "owner")
	content := stats.Fingerprint(testToken) + " " + testDumpToken + "\n"
	if err := os.WriteFile(targetOwner, []byte(content), 0o600); err != nil {
		t.Fatalf("write target owner: %v", err)
	}
	if err := os.Remove(toolout.OwnerPath(path)); err != nil {
		t.Fatalf("remove owner: %v", err)
	}
	if err := os.Symlink(targetOwner, toolout.OwnerPath(path)); err != nil {
		t.Skipf("symlink unsupported: %v", err)
	}

	res := getToolOut(t, srv, testToolOutName, testToken, "")
	got := drain(t, res)
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("симлинк .owner: статус %d, ожидался 404, тело %q", res.StatusCode, got)
	}
	if strings.Contains(got, "answer") {
		t.Fatalf("выгрузка отдана через симлинк .owner: %q", got)
	}
}

func TestToolOutRegularServedAndExpiredGone(t *testing.T) {
	t.Setenv("MCPRIG_TOOLOUT_TTL", "1h")
	srv, path := toolOutSet(t, testToken, false, "regular answer")

	res := getToolOut(t, srv, testToolOutName, testToken, "")
	if got := drain(t, res); res.StatusCode != http.StatusOK || got != "regular answer" {
		t.Fatalf("обычный файл: статус %d, тело %q", res.StatusCode, got)
	}

	old := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatalf("chtimes: %v", err)
	}
	res = getToolOut(t, srv, testToolOutName, testToken, "")
	drain(t, res)
	if res.StatusCode != http.StatusGone {
		t.Fatalf("протухший файл: статус %d, ожидался 410", res.StatusCode)
	}
}
