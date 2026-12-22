package manager

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/akrhin/mcprig/internal/toollock"
)

// errorBodyHidesDataDir: 500-ответ не содержит абсолютный dataDir, но сохраняет
// причину и относительный путь; полная причина с путём остаётся в журнале.
func errorBodyHidesDataDir(t *testing.T, body, logText, dataDir, want string) {
	t.Helper()
	if strings.Contains(body, dataDir) {
		t.Fatalf("ответ API содержит абсолютный dataDir: %s", body)
	}
	if want != "" && !strings.Contains(body, want) {
		t.Fatalf("ответ потерял причину %q: %s", want, body)
	}
	if !strings.Contains(logText, dataDir) {
		t.Fatalf("в журнале нет полного пути с dataDir: %s", logText)
	}
}

// PANEL-01: ошибка записи tools.lock.json не отдаёт абсолютный путь.
func TestToolsApproveErrorHidesDataDir(t *testing.T) {
	buf, log := phase2BufferLog(t)
	e := newEnvLog(t, AuthOptions{Off: true}, log)
	e.addServer(t, "alpha")
	id := e.addSet(t, "q", "alpha")
	// Каталог на месте .lock заставляет OpenFile упасть EISDIR с полным путём.
	if err := os.MkdirAll(toollock.Path(e.dir, id)+".lock", 0o700); err != nil {
		t.Fatal(err)
	}
	w := e.do(t, http.MethodPost, "/api/sets/"+id+"/tools/approve", map[string]any{"all": true})
	status(t, w, http.StatusInternalServerError)
	errorBodyHidesDataDir(t, w.Body.String(), buf.String(), e.dir, "запись tools.lock.json")
	if !strings.Contains(w.Body.String(), filepath.Join("sets", id, "tools.lock.json.lock")) {
		t.Fatalf("ответ потерял относительный путь файла: %s", w.Body.String())
	}
}

// PANEL-01/L2: ошибка записи skills.lock.json не отдаёт абсолютный путь.
func TestSkillsApproveErrorHidesDataDir(t *testing.T) {
	buf, log := phase2BufferLog(t)
	e := newEnvLog(t, AuthOptions{Off: true}, log)
	id := e.addSet(t, "sk")
	if err := os.MkdirAll(toollock.SkillsPath(e.dir, id)+".lock", 0o700); err != nil {
		t.Fatal(err)
	}
	w := e.do(t, http.MethodPost, "/api/sets/"+id+"/skills/approve", map[string]any{"all": true})
	status(t, w, http.StatusInternalServerError)
	errorBodyHidesDataDir(t, w.Body.String(), buf.String(), e.dir, "запись skills.lock.json")
	if !strings.Contains(w.Body.String(), filepath.Join("sets", id, "skills.lock.json.lock")) {
		t.Fatalf("ответ потерял относительный путь файла: %s", w.Body.String())
	}
}

// PANEL-01: ошибка MkdirAll каталога набора (создание скилла) не отдаёт dataDir.
func TestSkillCreateErrorHidesDataDir(t *testing.T) {
	buf, log := phase2BufferLog(t)
	e := newEnvLog(t, AuthOptions{Off: true}, log)
	id := e.addSet(t, "sk")
	setDir := filepath.Join(e.dir, "sets", id)
	if err := os.MkdirAll(filepath.Dir(setDir), 0o700); err != nil {
		t.Fatal(err)
	}
	// Каталог набора — обычный файл: MkdirAll падает ENOTDIR с абсолютным путём.
	if err := os.WriteFile(setDir, []byte("not a dir"), 0o600); err != nil {
		t.Fatal(err)
	}
	w := e.do(t, http.MethodPost, "/api/sets/"+id+"/skills",
		map[string]any{"name": "demo", "description": "Demo skill", "body": "body"})
	status(t, w, http.StatusInternalServerError)
	errorBodyHidesDataDir(t, w.Body.String(), buf.String(), e.dir, "каталог набора")
}

// PANEL-01: ошибка OpenRoot каталога набора (чтение/правка скилла) не отдаёт dataDir.
func TestSkillGetOpenRootErrorHidesDataDir(t *testing.T) {
	buf, log := phase2BufferLog(t)
	e := newEnvLog(t, AuthOptions{Off: true}, log)
	id := e.addSet(t, "sk")
	setDir := filepath.Join(e.dir, "sets", id)
	if err := os.MkdirAll(filepath.Dir(setDir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(setDir, []byte("not a dir"), 0o600); err != nil {
		t.Fatal(err)
	}
	w := e.do(t, http.MethodGet, "/api/sets/"+id+"/skills/demo", nil)
	status(t, w, http.StatusInternalServerError)
	errorBodyHidesDataDir(t, w.Body.String(), buf.String(), e.dir, "каталог набора")
}

// PANEL-01: отказ Root в skillFsError (ENOTDIR на skills.dir) не отдаёт dataDir.
func TestSkillFsErrorHidesDataDir(t *testing.T) {
	_, log := phase2BufferLog(t)
	e := newEnvLog(t, AuthOptions{Off: true}, log)
	id := e.addSet(t, "sk")
	setDir := filepath.Join(e.dir, "sets", id)
	if err := os.MkdirAll(setDir, 0o700); err != nil {
		t.Fatal(err)
	}
	// own — файл, поэтому root.Stat("own/skills") даёт ENOTDIR (не ENOENT).
	if err := os.WriteFile(filepath.Join(setDir, "own"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	w := e.do(t, http.MethodPut, "/api/sets/"+id, map[string]any{
		"skills": map[string]any{"enabled": true, "dir": "own/skills"},
	})
	status(t, w, http.StatusOK)

	w = e.do(t, http.MethodGet, "/api/sets/"+id+"/skills/demo", nil)
	status(t, w, http.StatusInternalServerError)
	body := w.Body.String()
	if strings.Contains(body, e.dir) {
		t.Fatalf("ответ API содержит абсолютный dataDir: %s", body)
	}
	if !strings.Contains(body, "каталог скиллов") || !strings.Contains(body, "not a directory") {
		t.Fatalf("ответ потерял причину: %s", body)
	}
}

// PANEL-01: ошибка чтения скилла (apiSkillGet) идёт через scrub и сохраняет причину.
func TestSkillGetReadErrorHidesDataDir(t *testing.T) {
	_, log := phase2BufferLog(t)
	e := newEnvLog(t, AuthOptions{Off: true}, log)
	id := e.addSet(t, "sk")
	// SKILL.md — каталог: readSkillFiles не находит документ и возвращает ошибку.
	docDir := filepath.Join(e.dir, "sets", id, "skills", "demo", "SKILL.md")
	if err := os.MkdirAll(docDir, 0o700); err != nil {
		t.Fatal(err)
	}
	w := e.do(t, http.MethodGet, "/api/sets/"+id+"/skills/demo", nil)
	status(t, w, http.StatusInternalServerError)
	body := w.Body.String()
	if strings.Contains(body, e.dir) {
		t.Fatalf("ответ API содержит абсолютный dataDir: %s", body)
	}
	if !strings.Contains(body, "чтение скилла demo") || !strings.Contains(body, "SKILL.md") {
		t.Fatalf("ответ потерял причину: %s", body)
	}
}
