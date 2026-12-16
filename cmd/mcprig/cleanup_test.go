package main

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Зависшая фаза cleanup не тянет остановку за дедлайн, а остальные фазы всё
// равно вызываются ровно по одному разу; после освобождения зависшая
// горутина завершается.
func TestRunCleanupHangingPhaseBounded(t *testing.T) {
	cases := []string{"manager", "serverLogs", "history", "tracing"}
	for _, hang := range cases {
		t.Run(hang, func(t *testing.T) {
			const budget = 150 * time.Millisecond
			var managerCalls, logsCalls, historyCalls, tracingCalls atomic.Int32
			release := make(chan struct{})
			var releaseOnce sync.Once
			releasePhase := func() { releaseOnce.Do(func() { close(release) }) }
			t.Cleanup(releasePhase)
			finished := make(chan struct{})
			phase := func(name string, calls *atomic.Int32) func() error {
				return func() error {
					calls.Add(1)
					if name == hang {
						<-release
						close(finished)
					}
					return nil
				}
			}

			ctx, cancel := context.WithTimeout(context.Background(), budget)
			defer cancel()
			log := slog.New(slog.NewTextHandler(io.Discard, nil))
			start := time.Now()
			done := make(chan struct{})
			go func() {
				defer close(done)
				runCleanup(ctx, log, cleanupPhases{
					manager:    phase("manager", &managerCalls),
					serverLogs: phase("serverLogs", &logsCalls),
					history:    phase("history", &historyCalls),
					tracing:    phase("tracing", &tracingCalls),
				})
			}()
			select {
			case <-done:
			case <-time.After(budget + 2*time.Second):
				t.Fatal("runCleanup не вернулся при зависшей фазе")
			}
			elapsed := time.Since(start)
			if elapsed < budget/2 {
				t.Fatalf("runCleanup вернулся за %s, не дождавшись дедлайна %s", elapsed, budget)
			}
			if elapsed > budget+500*time.Millisecond {
				t.Fatalf("runCleanup вернулся за %s, бюджет %s", elapsed, budget)
			}

			deadline := time.Now().Add(time.Second)
			for managerCalls.Load() != 1 || logsCalls.Load() != 1 || historyCalls.Load() != 1 || tracingCalls.Load() != 1 {
				if time.Now().After(deadline) {
					t.Fatalf("фазы вызваны: manager=%d logs=%d history=%d tracing=%d",
						managerCalls.Load(), logsCalls.Load(), historyCalls.Load(), tracingCalls.Load())
				}
				time.Sleep(5 * time.Millisecond)
			}
			releasePhase()
			select {
			case <-finished:
			case <-time.After(time.Second):
				t.Fatal("зависшая фаза не завершилась после освобождения")
			}
			time.Sleep(20 * time.Millisecond)
			if managerCalls.Load() != 1 || logsCalls.Load() != 1 || historyCalls.Load() != 1 || tracingCalls.Load() != 1 {
				t.Fatalf("повторный вызов фаз: manager=%d logs=%d history=%d tracing=%d",
					managerCalls.Load(), logsCalls.Load(), historyCalls.Load(), tracingCalls.Load())
			}
		})
	}
}

// nil-фазы пропускаются: cleanup stdio, где нет логов серверов, не запускает
// для них горутину и не логирует таймаут.
func TestRunCleanupSkipsNilPhases(t *testing.T) {
	var managerCalls, historyCalls atomic.Int32
	runCleanup(context.Background(), slog.New(slog.NewTextHandler(io.Discard, nil)), cleanupPhases{
		manager: func() error { managerCalls.Add(1); return nil },
		history: func() error { historyCalls.Add(1); return nil },
	})
	if managerCalls.Load() != 1 || historyCalls.Load() != 1 {
		t.Fatalf("вызовы: manager=%d history=%d", managerCalls.Load(), historyCalls.Load())
	}
}
