package registry

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/akrhin/mcprig/internal/atomicfile"
)

// Раунд 3, п.1: committed-ошибка (rename прошёл, fsync каталога нет) не
// оставляет память реестра впереди/позади диска: s.data обновляется, наружу
// возвращается явная durability-ошибка.
func TestPhase2RegistryCommitCommittedDurability(t *testing.T) {
	dir := t.TempDir()
	store := openStore(t, dir)
	// Первая запись создаёт registry.json, чтобы проверить и путь с .bak.
	addServer(t, store, `{"name":"seed","command":["/bin/true"]}`)

	t.Run("main write committed", func(t *testing.T) {
		prev := writeAtomic
		writeAtomic = func(path string, body []byte) error {
			if err := atomicfile.WriteNoSync(path, body); err != nil {
				return err
			}
			return &atomicfile.CommittedError{Err: errors.New("fsync каталога: injected")}
		}
		t.Cleanup(func() { writeAtomic = prev })

		_, err := store.AddServer(json.RawMessage(`{"name":"alpha","command":["/bin/true"]}`))
		if err == nil || !atomicfile.Committed(err) {
			t.Fatalf("AddServer err = %v, ждали committed-ошибку", err)
		}
		if !strings.Contains(err.Error(), "durability") || !strings.Contains(err.Error(), "injected") {
			t.Fatalf("ошибка без явной durability-причины: %v", err)
		}
		if store.Server("alpha") == nil {
			t.Fatal("in-memory store не обновлён после committed-ошибки")
		}
		raw, rerr := os.ReadFile(store.path)
		if rerr != nil || !strings.Contains(string(raw), `"alpha"`) {
			t.Fatalf("registry.json на диске: %s, %v", raw, rerr)
		}
	})

	t.Run("backup committed does not block main write", func(t *testing.T) {
		prev := writeAtomic
		writeAtomic = func(path string, body []byte) error {
			if err := atomicfile.WriteNoSync(path, body); err != nil {
				return err
			}
			if strings.HasSuffix(path, ".bak") {
				return &atomicfile.CommittedError{Err: errors.New("fsync .bak: injected")}
			}
			return nil
		}
		t.Cleanup(func() { writeAtomic = prev })

		if _, err := store.AddServer(json.RawMessage(`{"name":"beta","command":["/bin/true"]}`)); err != nil {
			t.Fatalf("committed-ошибка .bak не должна отменять основную запись: %v", err)
		}
		if store.Server("beta") == nil {
			t.Fatal("in-memory store не обновлён")
		}
	})

	t.Run("pre-rename error leaves memory unchanged", func(t *testing.T) {
		prev := writeAtomic
		writeAtomic = func(string, []byte) error { return errors.New("disk full") }
		t.Cleanup(func() { writeAtomic = prev })

		_, err := store.AddServer(json.RawMessage(`{"name":"gamma","command":["/bin/true"]}`))
		if err == nil || atomicfile.Committed(err) || !strings.Contains(err.Error(), "disk full") {
			t.Fatalf("AddServer err = %v, ждали обычную ошибку до rename", err)
		}
		if store.Server("gamma") != nil {
			t.Fatal("обычная ошибка записи не должна обновлять память")
		}
	})
}

// Раунд 4 (minor arbiter): saveLocked при committed-ошибке не даёт ложный
// отказ: Open логирует Warn и продолжает, явный Save возвращает durability.
func TestPhase2RegistrySaveCommittedDurability(t *testing.T) {
	committedSeam := func(t *testing.T) {
		t.Helper()
		prev := writeAtomic
		writeAtomic = func(path string, body []byte) error {
			if err := atomicfile.WriteNoSync(path, body); err != nil {
				return err
			}
			return &atomicfile.CommittedError{Err: errors.New("fsync каталога: injected")}
		}
		t.Cleanup(func() { writeAtomic = prev })
	}

	t.Run("saveLocked returns explicit durability error", func(t *testing.T) {
		dir := t.TempDir()
		store := openStore(t, dir)
		committedSeam(t)

		err := store.saveLocked()
		if err == nil || !atomicfile.Committed(err) {
			t.Fatalf("saveLocked err = %v, ждали committed-ошибку", err)
		}
		if !strings.Contains(err.Error(), "durability") || !strings.Contains(err.Error(), "injected") {
			t.Fatalf("saveLocked потерял явную durability-причину: %v", err)
		}
		if raw, rerr := os.ReadFile(store.path); rerr != nil || len(raw) == 0 {
			t.Fatalf("registry.json на диске: %q, %v", raw, rerr)
		}
	})

	t.Run("Open normalization logs durability and continues", func(t *testing.T) {
		t.Setenv("MANAGER_SEED_FILE", "")
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, RegistryFile), []byte(`{"version":0,"servers":[],"sets":[]}`), 0o600); err != nil {
			t.Fatal(err)
		}
		var buf bytes.Buffer
		old := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
		t.Cleanup(func() { slog.SetDefault(old) })
		committedSeam(t)

		store, err := Open(dir)
		if err != nil {
			t.Fatalf("Open при committed-нормализации не должен отказывать: %v", err)
		}
		if store == nil {
			t.Fatal("Open вернул nil store")
		}
		logged := buf.String()
		if !strings.Contains(logged, "level=WARN") || !strings.Contains(logged, "durability") ||
			!strings.Contains(logged, filepath.Join(dir, RegistryFile)) || !strings.Contains(logged, "injected") {
			t.Fatalf("в журнале нет Warn о durability с путём: %s", logged)
		}
		raw, rerr := os.ReadFile(filepath.Join(dir, RegistryFile))
		if rerr != nil || !strings.Contains(string(raw), `"version": 1`) {
			t.Fatalf("registry.json не нормализован на диске: %s, %v", raw, rerr)
		}
	})
}
