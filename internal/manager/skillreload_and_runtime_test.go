package manager

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/akrhin/mcprig/internal/toollock"
)

// reloadOutcomeReason различает применённый reload, отказ процесса и
// неподдержанный живьём restart-needed.
func TestReloadOutcomeReason(t *testing.T) {
	for _, tc := range []struct {
		name string
		out  ReloadOutcome
		want string
	}{
		{"applied", ReloadOutcome{Generation: 2}, ""},
		{"process error", ReloadOutcome{Error: "процесс набора завершился"}, "процесс набора завершился"},
		{"restart needed", ReloadOutcome{RestartNeeded: []string{"process", "port"}}, "нужен перезапуск: process, port"},
		{"error wins over restart", ReloadOutcome{Error: "boom", RestartNeeded: []string{"process"}}, "boom"},
	} {
		if got := reloadOutcomeReason(tc.out); got != tc.want {
			t.Errorf("%s: reloadOutcomeReason = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// removeReloadFile молча пропускает отсутствующий файл, удаляет обычный и
// пишет Warn, если удалить не вышло (непустой каталог на Linux и Windows).
func TestRemoveReloadFile(t *testing.T) {
	var buf bytes.Buffer
	rt := NewRuntime(t.TempDir(), "/bin/true", "", nil, slog.New(slog.NewTextHandler(&buf, nil)))

	rt.removeReloadFile(filepath.Join(t.TempDir(), "absent"))
	if buf.Len() != 0 {
		t.Fatalf("отсутствующий файл дал лог: %s", buf.String())
	}

	file := filepath.Join(t.TempDir(), "reload.status")
	if err := os.WriteFile(file, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	rt.removeReloadFile(file)
	if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("обычный файл не удалён: %v", err)
	}
	if buf.Len() != 0 {
		t.Fatalf("удачный remove дал лог: %s", buf.String())
	}

	dir := filepath.Join(t.TempDir(), "not-empty")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "keep"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	rt.removeReloadFile(dir)
	logged := buf.String()
	for _, want := range []string{"level=WARN", "файл reload не удалён", "err="} {
		if !strings.Contains(logged, want) {
			t.Errorf("в журнале нет %q: %s", want, logged)
		}
	}
	if !logHasPath(logged, dir) {
		t.Errorf("в журнале нет пути %q: %s", dir, logged)
	}
}

// Старт нового процесса забывает метку и файлы прошлой перезагрузки: старый
// ack с поколением 5 не должен отбивать первый reload нового процесса.
func TestStartResetsStaleNonceAndReloadFiles(t *testing.T) {
	requirePOSIX(t, "фейковый набор и reload по SIGHUP живут на POSIX")
	shortenReloadBudget(t, 2*time.Second)
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "a")
	id := e.addSet(t, "freshstate", "a")

	e.m.rt.mu.Lock()
	e.m.rt.nonces[id] = "old"
	e.m.rt.mu.Unlock()
	dir := filepath.Join(e.dir, "sets", id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	staleStatus := `{"nonce":"old","generation":5,"applied":["old"],"restartNeeded":[]}`
	if err := os.WriteFile(ReloadStatusPath(e.dir, id), []byte(staleStatus), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ReloadRequestPath(e.dir, id), []byte(`{"nonce":"old"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	status(t, e.do(t, http.MethodPost, "/api/sets/"+id+"/start", nil), http.StatusOK)

	e.m.rt.mu.Lock()
	_, staleNonce := e.m.rt.nonces[id]
	e.m.rt.mu.Unlock()
	if staleNonce {
		t.Fatal("старт набора оставил метку прошлой перезагрузки")
	}
	for _, path := range []string{ReloadStatusPath(e.dir, id), ReloadRequestPath(e.dir, id)} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("старый файл %s пережил старт: %v", filepath.Base(path), err)
		}
	}

	// Запоздалый файл с той же старой меткой: без сброса метки Reload примет
	// generation 5 за прошлую попытку и не поверит новому поколению 1.
	if err := os.WriteFile(ReloadStatusPath(e.dir, id), []byte(staleStatus), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := e.m.rt.Reload(context.Background(), e.m.store.Set(id), e.m.store.Servers())
	if err != nil {
		t.Fatalf("reload: %v", err)
	}
	if out.Error != "" {
		t.Fatalf("reload после старта отвергнут из-за старого ack: %q", out.Error)
	}
	if out.Generation != 1 {
		t.Fatalf("поколение после старта = %d, want 1", out.Generation)
	}
}

// reloadSkillsForSet не глотает отказ процесса: причина уходит в Warn с
// санированным текстом, а не только в исчезающий out.
func TestReloadSkillsForSetLogsFailure(t *testing.T) {
	requirePOSIX(t, "живой reload идёт по SIGHUP")
	t.Run("process died", func(t *testing.T) {
		buf, log := phase2BufferLog(t)
		e := newEnvLog(t, AuthOptions{Off: true}, log)
		e.addServer(t, "a")
		id := e.addSet(t, "skilldie", "a")
		status(t, e.do(t, http.MethodPost, "/api/sets/"+id+"/start", nil), http.StatusOK)
		if err := os.WriteFile(filepath.Join(e.dir, "sets", id, "reload.die"), []byte("1"), 0o600); err != nil {
			t.Fatal(err)
		}
		e.m.reloadSkillsForSet(id)
		logged := buf.String()
		for _, want := range []string{"level=WARN", "skills: перезагрузка набора не применена", "завершился во время перезагрузки"} {
			if !strings.Contains(logged, want) {
				t.Errorf("в журнале нет %q: %s", want, logged)
			}
		}
	})
	t.Run("restart needed sanitized", func(t *testing.T) {
		buf, log := phase2BufferLog(t)
		e := newEnvLog(t, AuthOptions{Off: true}, log)
		e.addServer(t, "a")
		id := e.addSet(t, "skillrestart", "a")
		status(t, e.do(t, http.MethodPost, "/api/sets/"+id+"/start", nil), http.StatusOK)
		old := reloadUnsupportedReason
		reloadUnsupportedReason = func() string { return "отказ\nFAKE" }
		t.Cleanup(func() { reloadUnsupportedReason = old })
		e.m.reloadSkillsForSet(id)
		logged := buf.String()
		if !strings.Contains(logged, "level=WARN") || !strings.Contains(logged, "skills: перезагрузка набора не применена") {
			t.Fatalf("в журнале нет Warn об отказе reload: %s", logged)
		}
		if !strings.Contains(logged, "отказFAKE") || strings.Contains(logged, `отказ\nFAKE`) {
			t.Fatalf("ошибка в журнале не санирована: %s", logged)
		}
	})
}

// Одобрение скилла на работающем наборе ждёт reload: при отказе процесса
// ответ 200 несёт approved и reloadError, запись остаётся в skills.lock.json.
func TestSkillApproveSyncReloadFailure(t *testing.T) {
	requirePOSIX(t, "живой reload идёт по SIGHUP")
	buf, log := phase2BufferLog(t)
	e := newEnvLog(t, AuthOptions{Off: true}, log)
	e.addServer(t, "alpha")
	id := e.addSet(t, "approvefail", "alpha")
	status(t, e.do(t, http.MethodPost, "/api/sets/"+id+"/start", nil), http.StatusOK)
	path := writePendingSkill(t, e, id, "alpha", "sk")
	if err := os.WriteFile(filepath.Join(e.dir, "sets", id, "reload.die"), []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}

	w := e.do(t, http.MethodPost, "/api/sets/"+id+"/skills/approve", map[string]any{"server": "alpha", "skill": "sk"})
	status(t, w, http.StatusOK)
	resp := decode[struct {
		Approved    []string `json:"approved"`
		ReloadError string   `json:"reloadError"`
	}](t, w)
	if len(resp.Approved) != 1 || resp.Approved[0] != "alpha/sk" {
		t.Fatalf("одобрено не то: %+v", resp.Approved)
	}
	if !strings.Contains(resp.ReloadError, "завершился") {
		t.Fatalf("reloadError = %q, ожидалась причина отказа процесса", resp.ReloadError)
	}
	if got := toollock.ReadSkills(path).Skills["alpha/sk"]; got.Seen != "" || got.ApprovedBy != "panel" {
		t.Fatalf("запись одобрения потеряна при отказе reload: %+v", got)
	}
	logged := buf.String()
	if !strings.Contains(logged, "level=WARN") || !strings.Contains(logged, "отклонён") {
		t.Fatalf("отказ reload не попал в Warn журнала: %s", logged)
	}
}

// Успешное одобрение работающего набора ждёт подтверждения reload: поколение
// набора уже выросло к ответу, а тело остаётся только {"approved":[...]}.
func TestSkillApproveSyncReloadSuccess(t *testing.T) {
	requirePOSIX(t, "живой reload идёт по SIGHUP")
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "alpha")
	id := e.addSet(t, "approveok", "alpha")
	w := e.do(t, http.MethodPost, "/api/sets/"+id+"/start", nil)
	status(t, w, http.StatusOK)
	started := decode[RuntimeStatus](t, w)
	path := writePendingSkill(t, e, id, "alpha", "sk")

	w = e.do(t, http.MethodPost, "/api/sets/"+id+"/skills/approve", map[string]any{"server": "alpha", "skill": "sk"})
	status(t, w, http.StatusOK)
	resp := decode[struct {
		Approved    []string `json:"approved"`
		ReloadError string   `json:"reloadError"`
	}](t, w)
	if len(resp.Approved) != 1 || resp.Approved[0] != "alpha/sk" {
		t.Fatalf("одобрено не то: %+v", resp.Approved)
	}
	if resp.ReloadError != "" {
		t.Fatalf("успешный reload вернул reloadError: %q", resp.ReloadError)
	}
	if got := strings.TrimSpace(w.Body.String()); got != `{"approved":["alpha/sk"]}` {
		t.Fatalf("тело успешного approve = %s, want только approved", got)
	}
	if got := toollock.ReadSkills(path).Skills["alpha/sk"]; got.Seen != "" || got.ApprovedBy != "panel" {
		t.Fatalf("запись одобрения не сделана: %+v", got)
	}
	if applied := getApplied(t, started.Port); applied.Generation < 1 {
		t.Fatalf("к ответу approve reload не применён: generation = %d", applied.Generation)
	}
	if after := e.m.rt.status(e.m.store.Set(id)); after.PID != started.PID {
		t.Fatalf("approve перезапустил набор: pid %d → %d", started.PID, after.PID)
	}
}

// Остановленный набор: одобрение пишет запись, но reloadError не появляется —
// применять правку некуда, следующий старт прочитает каталог сам.
func TestSkillApproveStoppedSetNoReloadError(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "alpha")
	id := e.addSet(t, "approvestopped", "alpha")
	path := writePendingSkill(t, e, id, "alpha", "sk")

	w := e.do(t, http.MethodPost, "/api/sets/"+id+"/skills/approve", map[string]any{"server": "alpha", "skill": "sk"})
	status(t, w, http.StatusOK)
	resp := decode[struct {
		Approved    []string `json:"approved"`
		ReloadError string   `json:"reloadError"`
	}](t, w)
	if len(resp.Approved) != 1 || resp.Approved[0] != "alpha/sk" {
		t.Fatalf("одобрено не то: %+v", resp.Approved)
	}
	if resp.ReloadError != "" {
		t.Fatalf("остановленный набор вернул reloadError: %q", resp.ReloadError)
	}
	if got := strings.TrimSpace(w.Body.String()); got != `{"approved":["alpha/sk"]}` {
		t.Fatalf("тело approve остановленного набора = %s, want только approved", got)
	}
	if got := toollock.ReadSkills(path).Skills["alpha/sk"]; got.Seen != "" || got.ApprovedBy != "panel" {
		t.Fatalf("запись одобрения не сделана: %+v", got)
	}
}

// writePendingSkill пишет в skills.lock.json изменившийся манифест скилла.
func writePendingSkill(t *testing.T, e *env, id, server, skill string) string {
	t.Helper()
	uri := "skill://mcprig/" + skill + "/SKILL.md"
	v1 := toollock.SkillHash(toollock.Skill{URI: uri, Name: skill, Description: "v1", Frontmatter: map[string]any{"name": skill, "description": "v1"}})
	v2 := toollock.SkillHash(toollock.Skill{URI: uri, Name: skill, Description: "v2", Frontmatter: map[string]any{"name": skill, "description": "v2"}})
	path := toollock.SkillsPath(e.dir, id)
	if err := toollock.WriteSkills(path, toollock.SkillFile{Skills: map[string]toollock.Entry{
		server + "/" + skill: {Hash: v1, Seen: v2, ApprovedBy: "auto"},
	}}); err != nil {
		t.Fatalf("запись карантина: %v", err)
	}
	return path
}
