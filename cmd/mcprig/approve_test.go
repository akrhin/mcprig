package main

// mcprig approve: разбор аргументов (позиционные server/tool, --all) и вход в
// панель. Панель с аутентификацией проверяется настоящая: CSRF требует Origin,
// и CLI обязан слать его как браузер.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/akrhin/mcprig/internal/manager"
	"github.com/akrhin/mcprig/internal/toollock"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// panelRecorder — панель-двойник: записывает запросы одобрения и отвечает так,
// как велел тест. POST без Origin отбивает, как checkCSRF настоящей панели.
type panelRecorder struct {
	mu     sync.Mutex
	paths  []string
	bodies []string
	reply  func() (int, string)
}

func (p *panelRecorder) handler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/login" {
			http.SetCookie(w, &http.Cookie{Name: "oc_ui_session_9091", Value: "s", Path: "/"})
			w.WriteHeader(http.StatusOK)
			return
		}
		if r.Header.Get("Origin") == "" {
			http.Error(w, `{"error":"не хватает заголовка Origin"}`, http.StatusForbidden)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		p.mu.Lock()
		p.paths = append(p.paths, r.URL.Path)
		p.bodies = append(p.bodies, string(raw))
		p.mu.Unlock()
		code, body := http.StatusOK, `{"approved":[]}`
		if p.reply != nil {
			code, body = p.reply()
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_, _ = io.WriteString(w, body)
	}
}

func newFakePanel(t *testing.T, reply func() (int, string)) (*httptest.Server, *panelRecorder) {
	t.Helper()
	p := &panelRecorder{reply: reply}
	srv := httptest.NewServer(p.handler())
	t.Cleanup(srv.Close)
	return srv, p
}

func TestApprovePositionalTargets(t *testing.T) {
	srv, panel := newFakePanel(t, func() (int, string) { return http.StatusOK, `{"approved":["x"]}` })

	err := runApprove([]string{"-panel", srv.URL, "-password", "pw", "-set", "main", "alpha/echo", "beta/x"})
	if err != nil {
		t.Fatalf("approve: %v", err)
	}
	if len(panel.bodies) != 2 {
		t.Fatalf("запросов %d, ожидалось 2: %+v", len(panel.bodies), panel.bodies)
	}
	for i, want := range []string{`"server":"alpha"`, `"server":"beta"`} {
		if !strings.Contains(panel.bodies[i], want) {
			t.Fatalf("тело %d: %s", i, panel.bodies[i])
		}
	}
}

func TestApproveAllSendsOneRequest(t *testing.T) {
	srv, panel := newFakePanel(t, func() (int, string) { return http.StatusOK, `{"approved":["a/x","b/y"]}` })

	if err := runApprove([]string{"-panel", srv.URL, "-password", "pw", "-all"}); err != nil {
		t.Fatalf("approve --all: %v", err)
	}
	if len(panel.bodies) != 1 || !strings.Contains(panel.bodies[0], `"all":true`) {
		t.Fatalf("--all ушёл не одним запросом: %+v", panel.bodies)
	}
}

// Ничего не менялось — не ошибка: одобрять нечего.
func TestApproveAllWithNothingToDo(t *testing.T) {
	srv, _ := newFakePanel(t, func() (int, string) { return http.StatusOK, `{"approved":[]}` })
	if err := runApprove([]string{"-panel", srv.URL, "-password", "pw", "-all"}); err != nil {
		t.Fatalf("пустой --all: %v", err)
	}
}

// Неизвестный или неизменившийся инструмент — отказ: «одобрено» без записи
// обмануло бы человека.
func TestApproveUnknownToolFails(t *testing.T) {
	srv, _ := newFakePanel(t, func() (int, string) {
		return http.StatusConflict, `{"error":"нечего одобрять: alpha/nope не менялся или неизвестен"}`
	})
	err := runApprove([]string{"-panel", srv.URL, "-password", "pw", "alpha/nope"})
	if err == nil {
		t.Fatal("отказ панели проглочен")
	}
}

// Панель ответила 200, но фактически не одобрила ничего: процесс набора успел
// записать новое изменение. Молчаливое «одобрен» обмануло бы человека.
func TestApproveSingleEmptyApprovedFails(t *testing.T) {
	srv, _ := newFakePanel(t, func() (int, string) { return http.StatusOK, `{"approved":[]}` })
	err := runApprove([]string{"-panel", srv.URL, "-password", "pw", "-set", "main", "alpha/echo"})
	if err == nil {
		t.Fatal("пустой approved проглочен: CLI сказал «одобрен» без записи")
	}
	if !strings.Contains(err.Error(), "не одобрен") {
		t.Fatalf("ошибка без причины: %v", err)
	}
}

func TestApproveUsageErrors(t *testing.T) {
	for _, args := range [][]string{
		{"--all", "alpha/echo"},
		{},
		{"alpha"},
		{"--skill"},
		{"--skill", "--all", "alpha/echo"},
		{"--skill", "alpha"},
	} {
		var usage *usageError
		if err := runApprove(args); !errors.As(err, &usage) {
			t.Fatalf("%v: ожидалась ошибка использования, получено %v", args, err)
		}
	}
}

// --skill шлёт сервер, скилл и маршрут скиллов; --skill --all — один запрос
// на весь набор.
func TestApproveSkillTargets(t *testing.T) {
	srv, panel := newFakePanel(t, func() (int, string) { return http.StatusOK, `{"approved":["alpha/shared"]}` })
	if err := runApprove([]string{"-panel", srv.URL, "-password", "pw", "-set", "life", "--skill", "alpha/shared"}); err != nil {
		t.Fatalf("approve --skill: %v", err)
	}
	if len(panel.paths) != 1 || panel.paths[0] != "/api/sets/life/skills/approve" {
		t.Fatalf("путь не скиллов: %+v", panel.paths)
	}
	if body := panel.bodies[0]; !strings.Contains(body, `"server":"alpha"`) || !strings.Contains(body, `"skill":"shared"`) {
		t.Fatalf("тело не скилла: %s", body)
	}

	panel.paths, panel.bodies = nil, nil
	if err := runApprove([]string{"-panel", srv.URL, "-password", "pw", "-set", "life", "--skill", "--all"}); err != nil {
		t.Fatalf("approve --skill --all: %v", err)
	}
	if len(panel.paths) != 1 || panel.paths[0] != "/api/sets/life/skills/approve" || !strings.Contains(panel.bodies[0], `"all":true`) {
		t.Fatalf("--skill --all ушёл не туда: %+v %+v", panel.paths, panel.bodies)
	}
}

// Целиком через настоящую панель с паролем: вход, Origin против CSRF, запись
// одобрения в файл набора.
func TestApproveThroughPanelWithAuth(t *testing.T) {
	dir := t.TempDir()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	mgr, err := manager.New(manager.Options{
		DataDir: dir,
		Version: "test",
		CLIPath: "/bin/true",
		Auth:    manager.AuthOptions{Password: "pw"},
		Log:     log,
	})
	if err != nil {
		t.Fatalf("менеджер: %v", err)
	}
	t.Cleanup(mgr.Close)
	srv := httptest.NewServer(mgr)
	t.Cleanup(srv.Close)

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	post := func(path string, body any, origin bool) *http.Response {
		t.Helper()
		raw, _ := json.Marshal(body)
		req, err := http.NewRequest(http.MethodPost, srv.URL+path, strings.NewReader(string(raw)))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		if origin {
			req.Header.Set("Origin", srv.URL)
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	login := post("/api/login", map[string]string{"user": "admin", "password": "pw"}, false)
	defer login.Body.Close()
	if login.StatusCode != http.StatusOK {
		t.Fatalf("вход: %d", login.StatusCode)
	}
	added := post("/api/servers", map[string]any{"name": "alpha", "command": []string{"downstream"}}, true)
	defer added.Body.Close()
	if added.StatusCode != http.StatusCreated {
		t.Fatalf("сервер: %d", added.StatusCode)
	}
	res := post("/api/sets", map[string]any{"name": "quar", "servers": []string{"alpha"}}, true)
	defer res.Body.Close()
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("набор: %d", res.StatusCode)
	}
	var created struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(res.Body).Decode(&created); err != nil {
		t.Fatalf("набор: %v", err)
	}

	path := toollock.Path(dir, created.ID)
	v1 := toollock.Hash(&mcp.Tool{Name: "echo", Description: "v1"})
	v2 := toollock.Hash(&mcp.Tool{Name: "echo", Description: "v2"})
	if err := toollock.Write(path, toollock.File{Tools: map[string]toollock.Entry{
		"alpha/echo": {Hash: v1, Seen: v2, ApprovedBy: "auto"},
	}}); err != nil {
		t.Fatalf("запись карантина: %v", err)
	}

	if err := runApprove([]string{"-panel", srv.URL, "-password", "pw", "-set", created.ID, "alpha/echo"}); err != nil {
		t.Fatalf("approve: %v", err)
	}
	if got := toollock.Read(path).Tools["alpha/echo"]; got.Hash != v2 || got.Seen != "" || got.ApprovedBy != "panel" {
		t.Fatalf("одобрение не записано: %+v", got)
	}
}

// Целиком через настоящую панель: CLI --skill одобряет изменившийся манифест
// скилла, файл карантина получает одобренный хэш и пустой seen.
func TestApproveSkillThroughPanelWithAuth(t *testing.T) {
	dir := t.TempDir()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	mgr, err := manager.New(manager.Options{
		DataDir: dir,
		Version: "test",
		CLIPath: "/bin/true",
		Auth:    manager.AuthOptions{Password: "pw"},
		Log:     log,
	})
	if err != nil {
		t.Fatalf("менеджер: %v", err)
	}
	t.Cleanup(mgr.Close)
	srv := httptest.NewServer(mgr)
	t.Cleanup(srv.Close)

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	post := func(path string, body any, origin bool) *http.Response {
		t.Helper()
		raw, _ := json.Marshal(body)
		req, err := http.NewRequest(http.MethodPost, srv.URL+path, strings.NewReader(string(raw)))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		if origin {
			req.Header.Set("Origin", srv.URL)
		}
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	login := post("/api/login", map[string]string{"user": "admin", "password": "pw"}, false)
	defer login.Body.Close()
	if login.StatusCode != http.StatusOK {
		t.Fatalf("вход: %d", login.StatusCode)
	}
	added := post("/api/servers", map[string]any{"name": "alpha", "command": []string{"downstream"}}, true)
	defer added.Body.Close()
	if added.StatusCode != http.StatusCreated {
		t.Fatalf("сервер: %d", added.StatusCode)
	}
	res := post("/api/sets", map[string]any{"name": "quar", "servers": []string{"alpha"}}, true)
	defer res.Body.Close()
	if res.StatusCode != http.StatusCreated {
		t.Fatalf("набор: %d", res.StatusCode)
	}
	var created struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(res.Body).Decode(&created); err != nil {
		t.Fatalf("набор: %v", err)
	}

	path := toollock.SkillsPath(dir, created.ID)
	v1 := toollock.SkillHash(toollock.Skill{URI: "skill://x/shared/SKILL.md", Name: "shared", Description: "v1", Frontmatter: map[string]any{"name": "shared", "description": "v1"}})
	v2 := toollock.SkillHash(toollock.Skill{URI: "skill://x/shared/SKILL.md", Name: "shared", Description: "v2", Frontmatter: map[string]any{"name": "shared", "description": "v2"}})
	if err := toollock.WriteSkills(path, toollock.SkillFile{Skills: map[string]toollock.Entry{
		"alpha/shared": {Hash: v1, Seen: v2, ApprovedBy: "auto"},
	}}); err != nil {
		t.Fatalf("запись карантина: %v", err)
	}

	if err := runApprove([]string{"-panel", srv.URL, "-password", "pw", "-set", created.ID, "--skill", "alpha/shared"}); err != nil {
		t.Fatalf("approve --skill: %v", err)
	}
	if got := toollock.ReadSkills(path).Skills["alpha/shared"]; got.Hash != v2 || got.Seen != "" || got.ApprovedBy != "panel" {
		t.Fatalf("одобрение скилла не записано: %+v", got)
	}
}

// Панель записала одобрение скилла, но набор не применил reload: CLI обязан
// вернуть ошибку с причиной и не печатать ложное «одобрен».
func TestApproveSkillReloadErrorFails(t *testing.T) {
	srv, panel := newFakePanel(t, func() (int, string) {
		return http.StatusOK, `{"approved":["alpha/shared"],"reloadError":"процесс набора завершился во время перезагрузки"}`
	})
	var err error
	out := captureStdout(t, func() {
		err = runApprove([]string{"-panel", srv.URL, "-password", "pw", "-set", "life", "--skill", "alpha/shared"})
	})
	if err == nil {
		t.Fatal("reloadError проглочен: CLI напечатал успех")
	}
	for _, want := range []string{
		"панель ", "/api/sets/life/skills/approve", "одобрение записано",
		"не применил перезагрузку", "процесс набора завершился во время перезагрузки",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("ошибка без %q: %v", want, err)
		}
	}
	if strings.Contains(out, "одобрен") {
		t.Fatalf("CLI напечатал ложный успех: %q", out)
	}
	if len(panel.paths) != 1 || panel.paths[0] != "/api/sets/life/skills/approve" {
		t.Fatalf("путь запроса: %+v", panel.paths)
	}
}

// То же для --skill --all: reloadError отбивает печать «одобрено N».
func TestApproveAllSkillReloadErrorFails(t *testing.T) {
	srv, panel := newFakePanel(t, func() (int, string) {
		return http.StatusOK, `{"approved":["alpha/shared","beta/other"],"reloadError":"набор не подтвердил перезагрузку за 3s"}`
	})
	var err error
	out := captureStdout(t, func() {
		err = runApprove([]string{"-panel", srv.URL, "-password", "pw", "-set", "life", "--skill", "--all"})
	})
	if err == nil {
		t.Fatal("reloadError --all проглочен")
	}
	if !strings.Contains(err.Error(), "одобрение записано, но набор не применил перезагрузку") ||
		!strings.Contains(err.Error(), "набор не подтвердил перезагрузку за 3s") {
		t.Fatalf("ошибка без причины: %v", err)
	}
	if strings.Contains(out, "одобрено") || strings.Contains(out, "alpha/shared") {
		t.Fatalf("CLI напечатал ложный успех: %q", out)
	}
	if len(panel.paths) != 1 || panel.paths[0] != "/api/sets/life/skills/approve" || !strings.Contains(panel.bodies[0], `"all":true`) {
		t.Fatalf("запрос --skill --all: %+v %+v", panel.paths, panel.bodies)
	}
}

// Успешное одобрение скилла без reloadError по-прежнему печатает «одобрен».
func TestApproveSkillSuccessOutputsApproved(t *testing.T) {
	srv, _ := newFakePanel(t, func() (int, string) {
		return http.StatusOK, `{"approved":["alpha/shared"]}`
	})
	var err error
	out := captureStdout(t, func() {
		err = runApprove([]string{"-panel", srv.URL, "-password", "pw", "-set", "life", "--skill", "alpha/shared"})
	})
	if err != nil {
		t.Fatalf("approve --skill: %v", err)
	}
	if !strings.Contains(out, "набор life: одобрен alpha/shared") {
		t.Fatalf("вывод успеха: %q", out)
	}
}

// Одобрение инструментов не задето: путь /tools/approve, успех и пустой --all.
func TestApproveToolsUnaffected(t *testing.T) {
	replies := []string{`{"approved":["alpha/echo"]}`, `{"approved":[]}`}
	i := 0
	srv, panel := newFakePanel(t, func() (int, string) {
		body := replies[i]
		i++
		return http.StatusOK, body
	})
	var err error
	out := captureStdout(t, func() {
		err = runApprove([]string{"-panel", srv.URL, "-password", "pw", "alpha/echo"})
	})
	if err != nil {
		t.Fatalf("approve инструмента: %v", err)
	}
	if !strings.Contains(out, "набор main: одобрен alpha/echo") {
		t.Fatalf("вывод успеха инструмента: %q", out)
	}
	var allErr error
	emptyOut := captureStdout(t, func() {
		allErr = runApprove([]string{"-panel", srv.URL, "-password", "pw", "-all"})
	})
	if allErr != nil {
		t.Fatalf("approve --all без изменений: %v", allErr)
	}
	if !strings.Contains(emptyOut, "одобрять нечего") {
		t.Fatalf("вывод пустого --all: %q", emptyOut)
	}
	if len(panel.paths) != 2 || panel.paths[0] != "/api/sets/main/tools/approve" || panel.paths[1] != "/api/sets/main/tools/approve" {
		t.Fatalf("путь инструментов: %+v", panel.paths)
	}
}

// Скиллы одобряются копией клиента с таймаутом 30s (бюджет runApprove), иначе
// 10-секундный дефолт newPanelClient обрывал ожидание reload под замком;
// инструменты идут прежним клиентом без изменений.
func TestApproveClientForKind(t *testing.T) {
	base := &http.Client{Timeout: 10 * time.Second}
	sk := approveClientForKind(base, "skills")
	if sk == base {
		t.Fatal("скиллы получили тот же клиент вместо копии")
	}
	if sk.Timeout != 30*time.Second {
		t.Fatalf("таймаут клиента скиллов = %s, want 30s", sk.Timeout)
	}
	if base.Timeout != 10*time.Second {
		t.Fatalf("исходный клиент изменён: Timeout = %s", base.Timeout)
	}
	if sk.Transport != base.Transport || sk.Jar != base.Jar {
		t.Fatal("копия потеряла Transport/Jar исходного клиента")
	}
	if got := approveClientForKind(base, "tools"); got != base || got.Timeout != 10*time.Second {
		t.Fatalf("инструменты получили другой клиент или таймаут: same=%v timeout=%s", got == base, got.Timeout)
	}
	if got := approveClientForKind(nil, "skills"); got != nil {
		t.Fatalf("nil-клиент не сохранён: %v", got)
	}
}

// Медленный ответ панели (200 мс) проходит для скиллов, хотя у исходного
// клиента таймаут 60 мс: копия для скиллов живёт по бюджету 30s. Инструменты
// с тем же клиентом отбиваются по исходному таймауту, как раньше.
func TestPanelApproveSkillTimeoutSurvivesSlowPanel(t *testing.T) {
	srv, _ := newFakePanel(t, func() (int, string) {
		time.Sleep(200 * time.Millisecond)
		return http.StatusOK, `{"approved":["alpha/shared"]}`
	})
	client := &http.Client{Timeout: 60 * time.Millisecond}
	ctx := context.Background()

	approved, err := panelApprove(ctx, client, srv.URL, panelCreds{}, "life", "skills", map[string]any{"server": "alpha", "skill": "shared"})
	if err != nil {
		t.Fatalf("медленный ответ скилла: %v", err)
	}
	if len(approved) != 1 || approved[0] != "alpha/shared" {
		t.Fatalf("одобрено не то: %+v", approved)
	}
	start := time.Now()
	_, err = panelApprove(ctx, client, srv.URL, panelCreds{}, "life", "tools", map[string]any{"server": "alpha", "tool": "echo"})
	if err == nil {
		t.Fatal("инструменты не отбились по исходному таймауту 60ms")
	}
	if elapsed := time.Since(start); elapsed > 2*time.Second {
		t.Fatalf("ожидание отказа инструментов %s — таймаут клиента не применён", elapsed)
	}
}
