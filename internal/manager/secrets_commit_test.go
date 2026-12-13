package manager

import (
	"os"
	"path/filepath"
	"testing"
)

// Неудачная запись env.json не оставляет значения в памяти: иначе PUT /api/env
// отдаёт 400, а фантом уходит в следующие старты наборов. Писать файл первым,
// память менять только после успеха (как registry.commitLocked).
func TestEnvFileFailedWriteLeavesMemoryClean(t *testing.T) {
	dir := t.TempDir()
	blocker := filepath.Join(dir, "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	f := &envFile{path: filepath.Join(blocker, "env.json"), values: map[string]string{"KEEP": "1"}}

	if err := f.set("PHANTOM", "v"); err == nil {
		t.Fatal("set в непишемый путь вернул nil")
	}
	if _, ok := f.get("PHANTOM"); ok {
		t.Fatal("неудачный set оставил PHANTOM в памяти")
	}
	if _, err := f.delete("KEEP"); err == nil {
		t.Fatal("delete в непишемый путь вернул nil")
	}
	if v, ok := f.get("KEEP"); !ok || v != "1" {
		t.Fatalf("неудачный delete тронул память: %q, %v", v, ok)
	}
	if _, err := os.Stat(f.path); err == nil {
		t.Fatal("при ошибке на диске появился файл")
	}

	// Последующая успешная запись пишет только реальное состояние.
	f.path = filepath.Join(dir, "env.json")
	if err := f.set("REAL", "2"); err != nil {
		t.Fatalf("успешный set: %v", err)
	}
	disk, err := loadEnvFile(f.path)
	if err != nil {
		t.Fatalf("env.json: %v", err)
	}
	if _, ok := disk.get("PHANTOM"); ok {
		t.Fatal("фантом ушёл на диск со следующей записью")
	}
	if v, ok := disk.get("KEEP"); !ok || v != "1" {
		t.Fatalf("KEEP на диске = %q, %v", v, ok)
	}
	if v, ok := disk.get("REAL"); !ok || v != "2" {
		t.Fatalf("REAL на диске = %q, %v", v, ok)
	}
}
