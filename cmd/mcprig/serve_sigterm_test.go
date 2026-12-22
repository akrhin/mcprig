package main

import (
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// M3: SIGTERM в окне между Listen и select обязан поймать NotifyContext и
// завершить serve штатно (nil), а не убить процесс сигналом по умолчанию.
// Шов serveAfterListen синхронно шлёт SIGTERM сразу после Listen и ждёт
// доставки: без перехвата до Listen процесс умирает с signal: terminated.
func TestServeHandlesSIGTERMAfterListen(t *testing.T) {
	requirePOSIX(t, "SIGTERM не доставляется на Windows")
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	t.Setenv("MCPRIG_DATA_DIR", t.TempDir())
	t.Setenv("XDG_STATE_HOME", t.TempDir())
	cfgPath := filepath.Join(t.TempDir(), "servers.json")
	body, err := json.Marshal(map[string]any{
		"servers":   []any{},
		"transport": map[string]any{"type": "http", "port": port, "allowAnonymous": true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, body, 0o600); err != nil {
		t.Fatal(err)
	}

	orig := serveAfterListen
	t.Cleanup(func() { serveAfterListen = orig })
	serveAfterListen = func() {
		_ = syscall.Kill(os.Getpid(), syscall.SIGTERM)
		time.Sleep(50 * time.Millisecond)
	}
	show := false
	addr := ""
	done := make(chan error, 1)
	go func() { done <- runServeConfig(&cfgPath, &show, &addr) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("serve после SIGTERM вернул ошибку (не штатная остановка): %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal(fmt.Sprintf("serve не остановился по SIGTERM на порту %d", port))
	}
}
