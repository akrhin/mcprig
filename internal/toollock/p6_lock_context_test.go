package toollock

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/akrhin/mcprig/internal/platform"
)

// holdLock takes the inter-process lock another process would hold.
func holdLock(t *testing.T, path string) func() {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	fh, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := platform.LockFile(fh); err != nil {
		_ = fh.Close()
		t.Fatalf("hold lock: %v", err)
	}
	return func() {
		_ = platform.UnlockFile(fh)
		_ = fh.Close()
	}
}

// H5: a busy inter-process lock honours the caller's context: deadline and
// cancel stop waiting, close the fd, return the context error and never run fn.
func TestUpdateContextBusyLockDeadlineAndCancel(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "tools.lock.json")
	release := holdLock(t, path+".lock")
	defer release()

	t.Run("deadline", func(t *testing.T) {
		called := false
		ctx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
		defer cancel()
		started := time.Now()
		err := UpdateContext(ctx, path, func(*File) bool {
			called = true
			return true
		})
		elapsed := time.Since(started)
		if err == nil {
			t.Fatal("busy lock must fail on deadline")
		}
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("err = %v, want DeadlineExceeded", err)
		}
		if called {
			t.Fatal("fn ran without the lock")
		}
		if elapsed > 2*time.Second {
			t.Fatalf("wait took %v for 80ms deadline", elapsed)
		}
	})

	t.Run("cancel while waiting", func(t *testing.T) {
		called := false
		ctx, cancel := context.WithCancel(context.Background())
		time.AfterFunc(40*time.Millisecond, cancel)
		defer cancel()
		started := time.Now()
		err := UpdateContext(ctx, path, func(*File) bool {
			called = true
			return true
		})
		elapsed := time.Since(started)
		if err == nil {
			t.Fatal("busy lock must fail on cancel")
		}
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want Canceled", err)
		}
		if called {
			t.Fatal("fn ran after cancel")
		}
		if elapsed > 2*time.Second {
			t.Fatalf("wait took %v for 40ms cancel", elapsed)
		}
	})

	t.Run("cancel before call", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		err := UpdateSkillsContext(ctx, filepath.Join(dir, "skills.lock.json"), func(*SkillFile) bool {
			t.Fatal("fn ran on canceled context")
			return true
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v, want Canceled", err)
		}
	})
}

// H5: after the holder releases the lock the same call succeeds, so a canceled
// attempt leaves no broken state and the wrapper still works.
func TestUpdateContextSucceedsAfterLockReleased(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "tools.lock.json")
	release := holdLock(t, path+".lock")

	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	err := UpdateContext(ctx, path, func(*File) bool { return true })
	cancel()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want DeadlineExceeded", err)
	}
	release()

	ran := false
	if err := UpdateContext(context.Background(), path, func(f *File) bool {
		ran = true
		f.Tools["alpha/echo"] = Entry{Hash: "h", ApprovedAt: "now", ApprovedBy: "test"}
		return true
	}); err != nil {
		t.Fatalf("update after release: %v", err)
	}
	if !ran {
		t.Fatal("fn did not run")
	}
	f, err := ReadFile(path)
	if err != nil {
		t.Fatalf("read back: %v", err)
	}
	if _, ok := f.Tools["alpha/echo"]; !ok {
		t.Fatalf("entry not written: %#v", f.Tools)
	}
}
