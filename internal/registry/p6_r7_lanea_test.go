package registry

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/akrhin/mcprig/internal/atomicfile"
)

// R7 #1: post-commit durability failure in RevokeKey is a warning, not a
// pre-commit error: memory and disk already contain the revocation.
func TestP6R7RevokeKeyWithWarningSplit(t *testing.T) {
	dir := t.TempDir()
	store := openStore(t, dir)
	addServer(t, store, `{"name":"fs","command":["x"]}`)
	set := addSet(t, store, `{"name":"demo","servers":["fs"],"port":`+strconv.Itoa(freePort(t))+`}`)
	keyID := set.Keys[0].ID

	prev := writeAtomic
	t.Cleanup(func() { writeAtomic = prev })
	writeAtomic = func(string, []byte) error { return errors.New("disk full") }
	remaining, warning, err := store.RevokeKeyWithWarning("demo", keyID)
	if err == nil || warning != nil || remaining != 0 {
		t.Fatalf("pre-commit: remaining=%d warning=%v err=%v, ждали ошибку без предупреждения", remaining, warning, err)
	}
	if got := store.Set("demo"); got == nil || activeCount(got.Keys) != 1 || got.Keys[0].RevokedAt != "" {
		t.Fatalf("pre-commit ошибка изменила память: %+v", got)
	}

	writeAtomic = func(path string, body []byte) error {
		if werr := atomicfile.WriteNoSync(path, body); werr != nil {
			return werr
		}
		return &atomicfile.CommittedError{Err: errors.New("fsync каталога: injected")}
	}
	remaining, warning, err = store.RevokeKeyWithWarning("demo", keyID)
	if err != nil || warning == nil || !atomicfile.Committed(warning) || remaining != 0 {
		t.Fatalf("committed: remaining=%d warning=%v err=%v, ждали warning без ошибки", remaining, warning, err)
	}
	if !strings.Contains(warning.Error(), "durability") || !strings.Contains(warning.Error(), "injected") {
		t.Fatalf("warning потерял причину durability: %v", warning)
	}
	got := store.Set("demo")
	if got == nil || activeCount(got.Keys) != 0 || got.Keys[0].RevokedAt == "" {
		t.Fatalf("committed отзыв не применился в памяти: %+v", got)
	}
	raw, rerr := os.ReadFile(store.path)
	if rerr != nil || !strings.Contains(string(raw), `"revokedAt"`) {
		t.Fatalf("registry.json не содержит отзыв после committed: %s, %v", raw, rerr)
	}
}

// R7 #5: lookup with deadline does not block past ctx when another writer holds
// Store.mu (recursive cleanup never does after the fix; ordinary writers still
// hold it briefly).
func TestP6R7SetContextRespectsDeadline(t *testing.T) {
	store := openStore(t, t.TempDir())
	addServer(t, store, `{"name":"fs","command":["x"]}`)
	addSet(t, store, `{"name":"demo","servers":["fs"],"port":`+strconv.Itoa(freePort(t))+`}`)

	store.mu.Lock()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Millisecond)
	started := time.Now()
	got, err := store.SetContext(ctx, "demo")
	elapsed := time.Since(started)
	cancel()
	store.mu.Unlock()
	if !errors.Is(err, context.DeadlineExceeded) || got != nil {
		t.Fatalf("SetContext under held mu = (%v, %v), ждали DeadlineExceeded", got, err)
	}
	if elapsed > 500*time.Millisecond {
		t.Fatalf("SetContext ждал %s при дедлайне 60ms", elapsed)
	}
	got, err = store.SetContext(context.Background(), "demo")
	if err != nil || got == nil || got.ID != "demo" {
		t.Fatalf("SetContext после освобождения = (%v, %v)", got, err)
	}
}
