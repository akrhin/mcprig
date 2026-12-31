package toollock

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/akrhin/mcprig/internal/platform"
)

// A4: *Context waits are bounded by local defaultLockWait even when the
// caller has no deadline, and an earlier caller deadline still wins.
func TestP6ContextLockWaitBoundedByCeiling(t *testing.T) {
	old := defaultLockWait
	defaultLockWait = 90 * time.Millisecond
	t.Cleanup(func() { defaultLockWait = old })

	path := testPath(t)
	fh, err := os.OpenFile(path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := platform.LockFile(fh); err != nil {
		_ = fh.Close()
		t.Fatalf("hold lock: %v", err)
	}
	release := func() {
		_ = platform.UnlockFile(fh)
		_ = fh.Close()
	}
	t.Cleanup(release)

	check := func(name string, call func(context.Context, string, func() bool) error, ctx context.Context, min, max time.Duration) {
		t.Helper()
		start := time.Now()
		err := call(ctx, path, func() bool {
			t.Fatalf("%s: fn ran while the file lock was held", name)
			return false
		})
		elapsed := time.Since(start)
		if err == nil {
			t.Fatalf("%s: busy lock returned nil", name)
		}
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("%s: err = %v, want DeadlineExceeded", name, err)
		}
		if elapsed < min || elapsed > max {
			t.Fatalf("%s: wait %v, want within [%v,%v]", name, elapsed, min, max)
		}
	}

	check("UpdateContext no deadline", func(ctx context.Context, p string, fn func() bool) error {
		return UpdateContext(ctx, p, func(*File) bool { return fn() })
	}, context.Background(), 70*time.Millisecond, 2*time.Second)
	check("UpdateSkillsContext no deadline", func(ctx context.Context, p string, fn func() bool) error {
		return UpdateSkillsContext(ctx, p, func(*SkillFile) bool { return fn() })
	}, context.Background(), 70*time.Millisecond, 2*time.Second)
	check("Update no deadline", func(ctx context.Context, p string, fn func() bool) error {
		return Update(p, func(*File) bool { return fn() })
	}, context.Background(), 70*time.Millisecond, 2*time.Second)
	check("UpdateSkills no deadline", func(ctx context.Context, p string, fn func() bool) error {
		return UpdateSkills(p, func(*SkillFile) bool { return fn() })
	}, context.Background(), 70*time.Millisecond, 2*time.Second)

	// Caller deadline shorter than the ceiling wins.
	short, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
	defer cancel()
	check("UpdateContext short deadline", func(ctx context.Context, p string, fn func() bool) error {
		return UpdateContext(ctx, p, func(*File) bool { return fn() })
	}, short, 15*time.Millisecond, 70*time.Millisecond)

	// Explicit cancellation returns Canceled promptly.
	cancelCtx, cancelNow := context.WithCancel(context.Background())
	go func() {
		time.Sleep(20 * time.Millisecond)
		cancelNow()
	}()
	start := time.Now()
	err = UpdateContext(cancelCtx, path, func(*File) bool { return false })
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled UpdateContext: %v, want Canceled", err)
	}
	if time.Since(start) > 70*time.Millisecond {
		t.Fatalf("canceled wait took %v, ceiling 90ms", time.Since(start))
	}

	// After release the same path updates normally.
	release()
	if err := UpdateContext(context.Background(), path, func(f *File) bool {
		f.Tools["alpha/big"] = Entry{Hash: "h", ApprovedAt: "2026-12-31T00:00:00Z", ApprovedBy: "auto"}
		return true
	}); err != nil {
		t.Fatalf("after release: %v", err)
	}
	if Read(path).Tools["alpha/big"].Hash != "h" {
		t.Fatal("update after release not written")
	}
}
