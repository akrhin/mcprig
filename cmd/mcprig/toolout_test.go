package main

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/toolout"
)

// staleToolout writes one file into <dir>/tool-out, backdated past the size
// sweep's minAge.
func staleToolout(t *testing.T, dir string, age time.Duration) string {
	t.Helper()
	out := filepath.Join(dir, "tool-out")
	if err := os.MkdirAll(out, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(out, "stale.txt")
	if err := os.WriteFile(path, make([]byte, 100), 0o600); err != nil {
		t.Fatal(err)
	}
	when := time.Now().Add(-age)
	if err := os.Chtimes(path, when, when); err != nil {
		t.Fatal(err)
	}
	return path
}

// Под панелью каталог набора чистит панель: второй хозяин того же каталога
// только писал бы ENOENT в лог каждые десять минут.
func TestStartTooloutSkipsUnderPanel(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MCPRIG_DATA_DIR", dir)
	t.Setenv("MCPRIG_SET", "main")
	stale := staleToolout(t, dir, 48*time.Hour)

	if done := startToolout(context.Background(), slog.New(slog.DiscardHandler), nil); done != nil {
		t.Fatal("набор под панелью запустил свою чистку")
	}
	if _, err := os.Stat(stale); err != nil {
		t.Fatalf("файл исчез, хотя чистить должен был только панель: %v", err)
	}
}

// Набор без панели чистит каталог сам и берёт объём из своего конфига: панели,
// которая прочитала бы операторский MCPRIG_TOOLOUT_MAX, рядом нет.
func TestStartTooloutAppliesTransportMax(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MCPRIG_DATA_DIR", dir)
	t.Setenv("MCPRIG_SET", "")
	t.Setenv("MCPRIG_TOOLOUT_TTL", "")
	t.Setenv("MCPRIG_TOOLOUT_MAX", "")
	stale := staleToolout(t, dir, 10*time.Minute)

	prev := tooloutInterval
	tooloutInterval = 20 * time.Millisecond
	t.Cleanup(func() { tooloutInterval = prev })

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := startToolout(ctx, slog.New(slog.DiscardHandler), &config.HTTPTransport{ToolOutMax: "1"})
	if done == nil {
		t.Fatal("набор без панели не запустил чистку")
	}

	deadline := time.Now().Add(3 * time.Second)
	for {
		if _, err := os.Stat(stale); errors.Is(err, fs.ErrNotExist) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("объём из transport.toolOutMax не применён")
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("горутина чистки не завершилась после отмены")
	}
}

// startToolout — общая для serve и stdio чистка: свип идёт сразу, поэтому
// истёкший файл в базовом каталоге убирается без ожидания тикера.
func TestStartTooloutSweepsImmediately(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("MCPRIG_DATA_DIR", dir)
	t.Setenv("MCPRIG_SET", "")
	// Каталог тот же, куда пишет прокси: stdio не должен заводить свой.
	out := filepath.Join(dir, "tool-out")
	if err := os.MkdirAll(out, 0o700); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(out, "stale.txt")
	if err := os.WriteFile(stale, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-48 * time.Hour)
	if err := os.Chtimes(stale, old, old); err != nil {
		t.Fatal(err)
	}

	prev := tooloutInterval
	tooloutInterval = 20 * time.Millisecond
	t.Cleanup(func() { tooloutInterval = prev })

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	startToolout(ctx, slog.New(slog.NewTextHandler(io.Discard, nil)), nil)

	deadline := time.Now().Add(3 * time.Second)
	for {
		if _, err := os.Stat(stale); errors.Is(err, fs.ErrNotExist) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("истёкший файл tool-out не убран")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := os.Stat(toolout.Dir(toolout.Base())); err != nil {
		t.Fatalf("каталог tool-out: %v", err)
	}
}
