package manager

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/akrhin/mcprig/internal/toollock"
)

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
	for _, wantSub := range []string{"skills.lock.json", "/api/sets/" + id + "/reload"} {
		if !strings.Contains(resp.ReloadError, wantSub) {
			t.Errorf("reloadError без подсказки %q: %q", wantSub, resp.ReloadError)
		}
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

// approveReloadBudget по умолчанию — reloadBudget+7s (10s): запас на захват
// замка набора и fsync-запись конфигурации, чтобы внутренний reloadBudget не
// срезался внешним таймером; ожидание reload не должно стать нулевым.
func TestApproveReloadBudgetDefault(t *testing.T) {
	if approveReloadBudget != reloadBudget+7*time.Second || approveReloadBudget != 10*time.Second {
		t.Fatalf("approveReloadBudget = %s, want reloadBudget+7s = 10s", approveReloadBudget)
	}
}

// Выбор результата reload: при сработавшем bctx готовый результат из буфера
// done не выбрасывается, пустой буфер даёт got=false без зависания.
func TestSkillReloadSelectDrainsDoneOnCancel(t *testing.T) {
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	want := skillReloadRes{view: setView{ReloadError: "process failed"}}
	for i := 0; i < 100; i++ {
		filled := make(chan skillReloadRes, 1)
		filled <- want
		if got, ok := skillReloadSelect(canceled, filled); !ok || got.view.ReloadError != want.view.ReloadError {
			t.Fatalf("готовый результат при отменённом bctx потерян на попытке %d: %+v ok=%v", i, got, ok)
		}
	}
	empty := make(chan skillReloadRes, 1)
	if got, ok := skillReloadSelect(canceled, empty); ok || got.view.ReloadError != "" || got.err != nil {
		t.Fatalf("пустой done при отменённом bctx: %+v ok=%v", got, ok)
	}
	live, liveCancel := context.WithCancel(context.Background())
	defer liveCancel()
	ready := make(chan skillReloadRes, 1)
	ready <- want
	if got, ok := skillReloadSelect(live, ready); !ok || got.view.ReloadError != want.view.ReloadError {
		t.Fatalf("живой bctx не вернул готовый результат: %+v ok=%v", got, ok)
	}
}

// Форматирование итога approve: готовый успех при истёкшем bctx не теряется,
// сырой context deadline exceeded не попадает в reloadError, а подсказка
// approveReloadHint добавляется строго один раз.
func TestSkillReloadOutcomeFormatting(t *testing.T) {
	deadlineCtx, cancelDeadline := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancelDeadline()
	deadlineErr := deadlineCtx.Err()
	cancelCtx, cancelCanceled := context.WithCancel(context.Background())
	cancelCanceled()
	canceledErr := cancelCtx.Err()
	const setID = "realid"
	for _, tc := range []struct {
		name      string
		res       skillReloadRes
		got       bool
		bctxErr   error
		wantOK    bool
		wantParts []string
		notParts  []string
		noHint    bool
	}{
		{
			name: "deadline got none",
			got:  false, bctxErr: deadlineErr,
			wantParts: []string{"за 10s", "POST /api/sets/" + setID + "/reload"},
		},
		{
			name: "canceled got none",
			got:  false, bctxErr: canceledErr,
			wantParts: []string{"запрос отменён", "POST /api/sets/" + setID + "/reload"},
		},
		{
			name: "success at deadline wins",
			res:  skillReloadRes{view: setView{}},
			got:  true, bctxErr: deadlineErr,
			wantOK: true, noHint: true,
		},
		{
			name: "raw deadline error hidden",
			res:  skillReloadRes{err: serverError("context deadline exceeded")},
			got:  true, bctxErr: deadlineErr,
			wantParts: []string{"за 10s", "бюджет ожидания исчерпан во время перезагрузки", "POST /api/sets/" + setID + "/reload"},
			notParts:  []string{"context deadline exceeded"},
		},
		{
			name: "canceled error text",
			res:  skillReloadRes{err: serverError("context canceled")},
			got:  true, bctxErr: canceledErr,
			wantParts: []string{"запрос отменён", "POST /api/sets/" + setID + "/reload"},
			notParts:  []string{"context canceled"},
		},
		{
			name: "not running skipped live",
			res:  skillReloadRes{err: notRunningError{"live"}},
			got:  true, bctxErr: nil,
			noHint: true,
		},
		{
			name: "ordinary failure with hint",
			res:  skillReloadRes{err: errors.New("сервер отказал")},
			got:  true, bctxErr: nil,
			wantParts: []string{"сервер отказал", "POST /api/sets/" + setID + "/reload"},
		},
		{
			name: "view reload error wins over deadline",
			res:  skillReloadRes{view: setView{ReloadError: "процесс не подтвердил"}},
			got:  true, bctxErr: deadlineErr,
			wantParts: []string{"процесс не подтвердил", "POST /api/sets/" + setID + "/reload"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ok, reason := skillReloadOutcome(tc.res, tc.got, tc.bctxErr, setID)
			if ok != tc.wantOK {
				t.Fatalf("reloaded = %v, want %v (reason %q)", ok, tc.wantOK, reason)
			}
			for _, part := range tc.wantParts {
				if !strings.Contains(reason, part) {
					t.Errorf("reason без %q: %q", part, reason)
				}
			}
			for _, part := range tc.notParts {
				if strings.Contains(reason, part) {
					t.Errorf("reason содержит %q: %q", part, reason)
				}
			}
			hints := strings.Count(reason, "skills.lock.json")
			if tc.noHint {
				if reason != "" {
					t.Errorf("ожидалось пусто без подсказки, got %q", reason)
				}
			} else if hints != 1 {
				t.Errorf("подсказка встречается %d раз, want 1: %q", hints, reason)
			}
		})
	}
}

// Одобрение скилла на живом пути: секрет сервера из причины отказа reload
// маскируется в reloadError и не уходит в ответ панели.
func TestSkillApproveSyncReloadErrorScrubsSecret(t *testing.T) {
	requirePOSIX(t, "живой reload идёт по SIGHUP")
	const secret = "SKILL_APPROVE_RELOAD_SECRET_1234"
	e := newEnv(t, AuthOptions{Off: true})
	e.addServerWithEnv(t, "alpha", map[string]string{"K": secret})
	id := e.addSet(t, "approvescrub", "alpha")
	status(t, e.do(t, http.MethodPost, "/api/sets/"+id+"/start", nil), http.StatusOK)
	writePendingSkill(t, e, id, "alpha", "sk")
	old := reloadUnsupportedReason
	reloadUnsupportedReason = func() string { return "отказ: " + secret }
	t.Cleanup(func() { reloadUnsupportedReason = old })

	w := e.do(t, http.MethodPost, "/api/sets/"+id+"/skills/approve", map[string]any{"server": "alpha", "skill": "sk"})
	status(t, w, http.StatusOK)
	resp := decode[struct {
		ReloadError string `json:"reloadError"`
	}](t, w)
	if !strings.Contains(resp.ReloadError, "***") || strings.Contains(resp.ReloadError, secret) || strings.Contains(w.Body.String(), secret) {
		t.Fatalf("секрет утёк в reloadError: %q", resp.ReloadError)
	}
}

// skipApproveReloadError: остановленный набор/закрытый менеджер — не повод
// для reloadError, а отказ живого процесса и таймаут — повод.
func TestSkipApproveReloadError(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want bool
	}{
		{"not running sentinel", notRunningError{"x"}, true},
		{"not running bare", errSetNotRunning, true},
		{"not running wrapped text", serverError("набор x не запущен — нажмите «Запустить»"), true},
		{"manager closed", errManagerClosed, true},
		{"manager closed wrapped text", serverError(errManagerClosed.Error()), true},
		{"live process failure", serverError("процесс набора завершился во время перезагрузки"), false},
		{"wrapped deadline exceeded text", serverError("context deadline exceeded"), false},
		{"timeout", context.DeadlineExceeded, false},
		{"canceled", context.Canceled, false},
		{"ordinary", errors.New("boom"), false},
	} {
		if got := skipApproveReloadError(tc.err); got != tc.want {
			t.Errorf("%s: skipApproveReloadError = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// Замок набора занят (параллельный старт/остановка): approve не висит, а за
// свой бюджет отвечает 200 с записью в skills.lock.json и reloadError с
// подсказкой; фоновый reload после отмены не применяется.
func TestSkillApproveHeldLockTimeout(t *testing.T) {
	requirePOSIX(t, "живой набор и reload идут по SIGHUP")
	buf, log := phase2BufferLog(t)
	e := newEnvLog(t, AuthOptions{Off: true}, log)
	e.addServer(t, "alpha")
	id := e.addSet(t, "approveheld", "alpha")
	w := e.do(t, http.MethodPost, "/api/sets/"+id+"/start", nil)
	status(t, w, http.StatusOK)
	started := decode[RuntimeStatus](t, w)
	before := getApplied(t, started.Port).Generation
	path := writePendingSkill(t, e, id, "alpha", "sk")

	oldBudget := approveReloadBudget
	approveReloadBudget = 150 * time.Millisecond
	t.Cleanup(func() { approveReloadBudget = oldBudget })

	lock := e.m.rt.setLock(id)
	lock.Lock()
	locked := true
	defer func() {
		if locked {
			lock.Unlock()
		}
	}()
	start := time.Now()
	ch := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		ch <- e.do(t, http.MethodPost, "/api/sets/"+id+"/skills/approve", map[string]any{"server": "alpha", "skill": "sk"})
	}()
	select {
	case w = <-ch:
	case <-time.After(3 * time.Second):
		lock.Unlock()
		locked = false
		// Дождаться завершения горутины после освобождения замка: иначе
		// t.Cleanup (возврат approveReloadBudget, остановка набора) гоняется с ней.
		select {
		case <-ch:
		case <-time.After(time.Second):
		}
		t.Fatal("approve hung on setLock without honoring approveReloadBudget timeout")
	}
	elapsed := time.Since(start)
	status(t, w, http.StatusOK)
	if elapsed > 3*time.Second {
		t.Fatalf("approve под замком ждал %s, want < 3s", elapsed)
	}
	resp := decode[struct {
		Approved    []string `json:"approved"`
		ReloadError string   `json:"reloadError"`
	}](t, w)
	if len(resp.Approved) != 1 || resp.Approved[0] != "alpha/sk" {
		t.Fatalf("одобрено не то: %+v", resp.Approved)
	}
	for _, wantSub := range []string{
		"не подтвердил перезагрузку за 150ms",
		"skills.lock.json",
		"/api/sets/" + id + "/reload",
	} {
		if !strings.Contains(resp.ReloadError, wantSub) {
			t.Errorf("reloadError без %q: %q", wantSub, resp.ReloadError)
		}
	}
	if got := toollock.ReadSkills(path).Skills["alpha/sk"]; got.Seen != "" || got.ApprovedBy != "panel" {
		t.Fatalf("запись одобрения потеряна: %+v", got)
	}
	lock.Unlock()
	locked = false

	// Отменённый по бюджету reload не должен примениться задним числом.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if got := getApplied(t, started.Port).Generation; got != before {
			t.Fatalf("отменённый reload применился после таймаута: generation %d → %d", before, got)
		}
		if strings.Contains(buf.String(), "reload набора не удался") {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !strings.Contains(buf.String(), "reload набора не удался") {
		t.Fatalf("фоновый reload не завершился после освобождения замка: %s", buf.String())
	}
	if got := getApplied(t, started.Port).Generation; got != before {
		t.Fatalf("отменённый reload применился после таймаута: generation %d → %d", before, got)
	}
	if after := e.m.rt.status(e.m.store.Set(id)); !after.Running || after.PID != started.PID {
		t.Fatalf("набор после таймаута approve не жив: %+v", after)
	}
}

// startLocked убирает файлы прошлой перезагрузки; если путь занят непустым
// каталогом, os.Remove падает — старт всё равно проходит, а сбой виден в Warn.
func TestStartLockedRemoveReloadFileLogsWarn(t *testing.T) {
	requirePOSIX(t, "живой набор и reload идут по SIGHUP")
	buf, log := phase2BufferLog(t)
	e := newEnvLog(t, AuthOptions{Off: true}, log)
	e.addServer(t, "a")
	id := e.addSet(t, "startstale", "a")

	statusPath := ReloadStatusPath(e.dir, id)
	if err := os.MkdirAll(statusPath, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(statusPath, "keep"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	w := e.do(t, http.MethodPost, "/api/sets/"+id+"/start", nil)
	status(t, w, http.StatusOK)
	started := decode[RuntimeStatus](t, w)
	if !started.Running || started.PID == 0 {
		t.Fatalf("набор не запущен при занятом reload.status: %+v", started)
	}
	logged := buf.String()
	if !strings.Contains(logged, "level=WARN") || !strings.Contains(logged, "файл reload не удалён") {
		t.Fatalf("нет Warn об ошибке удаления reload.status: %s", logged)
	}
	if !logHasPath(logged, statusPath) {
		t.Fatalf("Warn без пути %s: %s", statusPath, logged)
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
