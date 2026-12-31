package manager

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/akrhin/mcprig/internal/registry"
	"github.com/akrhin/mcprig/internal/toollock"
)

// p6R6MCPStatus проверяет, принимает ли живой набор bearer-ключ: 401 для
// отозванного, 200 для действующего. Тело и токен не печатаются.
func p6R6MCPStatus(t *testing.T, port int, token string) int {
	t.Helper()
	payload := `{"jsonrpc":"2.0","id":1,"method":"tools/list","params":{}}`
	req, err := http.NewRequest(http.MethodPost, fmt.Sprintf("http://127.0.0.1:%d/mcp", port), strings.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("запрос к набору: %v", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	return resp.StatusCode
}

// R6 #1: отзыв ключа и решение о доставке сериализуются со START под замком
// набора. START приостановлен между сборкой конфига и публикацией процесса:
// отзыв одного из двух ключей не завершается успехом без доставки, а после
// публикации старый ключ отвергается живым слушателем, оставшийся работает.
func TestP6R6KeyRevokeSerializedWithStart(t *testing.T) {
	requirePOSIX(t, "живой SIGHUP и команда /bin/true")
	cli := realCLI(t)
	for _, tc := range []struct {
		name    string
		windows bool
	}{
		{"posix-reload", false},
		{"windows-reload-unsupported", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.windows {
				prev := reloadUnsupportedReason
				reloadUnsupportedReason = func() string {
					return "перезагрузка без перезапуска не поддерживается на Windows — перезапустите набор"
				}
				t.Cleanup(func() { reloadUnsupportedReason = prev })
			}
			e := newEnvCLI(t, cli)
			e.addServer(t, "a")
			id := e.addSet(t, "racekey", "a")
			secondID := issueExtraKey(t, e, id)
			remaining, revoked := activeKeyTokens(t, e.m.store.Set(id), secondID)

			entered := make(chan struct{})
			release := make(chan struct{})
			var enteredOnce, releaseOnce sync.Once
			releaseStart := func() { releaseOnce.Do(func() { close(release) }) }
			t.Cleanup(releaseStart)
			prevHook := startBeforePublishHook
			startBeforePublishHook = func(hookID string) {
				if hookID == id {
					enteredOnce.Do(func() { close(entered) })
					<-release
				}
			}
			t.Cleanup(func() { startBeforePublishHook = prevHook })

			startDone := make(chan *httptest.ResponseRecorder, 1)
			go func() {
				startDone <- p6ServeHTTP(e, http.MethodPost, "/api/sets/"+id+"/start", "")
			}()
			select {
			case <-entered:
			case <-time.After(5 * time.Second):
				releaseStart()
				t.Fatal("START не дошёл до шва между конфигом и публикацией процесса")
			}

			revokeDone := make(chan *httptest.ResponseRecorder, 1)
			go func() {
				revokeDone <- p6ServeHTTP(e, http.MethodDelete, "/api/sets/"+id+"/keys/"+secondID, "")
			}()
			// Исправный отзыв ждёт замок набора, пока START не опубликует процесс
			// (или прочитает реестр после отзыва); успешный ответ до release
			// означает старый список ключей в поднятом процессе.
			select {
			case early := <-revokeDone:
				releaseStart()
				<-startDone
				t.Fatalf("отзыв завершился до публикации процесса START (код %d)", early.Code)
			case <-time.After(150 * time.Millisecond):
			}
			releaseStart()

			var startResp *httptest.ResponseRecorder
			select {
			case startResp = <-startDone:
			case <-time.After(10 * time.Second):
				t.Fatal("START завис после release")
			}
			p6RequireCodeNoBody(t, startResp, http.StatusOK)
			started := decode[RuntimeStatus](t, startResp)
			if !started.Running || started.Port == 0 {
				t.Fatalf("набор не поднялся: %+v", started)
			}
			var revokeResp *httptest.ResponseRecorder
			select {
			case revokeResp = <-revokeDone:
			case <-time.After(10 * time.Second):
				t.Fatal("отзыв завис после release START")
			}
			p6RequireCodeNoBody(t, revokeResp, http.StatusOK)
			got := decode[struct {
				Stopped     bool   `json:"stopped"`
				ActiveKeys  int    `json:"activeKeys"`
				ReloadError string `json:"reloadError"`
			}](t, revokeResp)
			if got.ActiveKeys != 1 {
				t.Fatalf("activeKeys = %d, ожидался 1", got.ActiveKeys)
			}

			// Реестр и servers.json не содержат отозванный ключ.
			current := e.m.store.Set(id)
			if current == nil {
				t.Fatal("набор исчез из реестра")
			}
			if active := registry.ActiveTokens(current.Keys); len(active) != 1 || active[0] != remaining {
				t.Fatalf("активных ключей в реестре = %d, ожидался один оставшийся", len(active))
			}
			if revokedKey := keyByID(current, secondID); revokedKey.ID == "" || revokedKey.RevokedAt == "" {
				t.Fatal("отозванный ключ не отмечен в реестре")
			}
			if !serverJSONHas(t, e, id, remaining) || serverJSONHas(t, e, id, revoked) {
				t.Fatal("servers.json не отражает новый список ключей")
			}

			if tc.windows {
				if !got.Stopped || got.ReloadError == "" {
					t.Fatalf("Windows-ветка: stopped=%v reloadError=%v, ждали остановку и причину", got.Stopped, got.ReloadError != "")
				}
				if e.m.rt.status(current).Running {
					t.Fatal("набор работает без доставленного списка ключей")
				}
				// Поднимаем набор с оставшимся ключом и проверяем живой слушатель.
				w := e.do(t, http.MethodPost, "/api/sets/"+id+"/start", nil)
				status(t, w, http.StatusOK)
				restarted := decode[RuntimeStatus](t, w)
				if !restarted.Running || restarted.Port == 0 {
					t.Fatalf("набор не поднялся после остановки: %+v", restarted)
				}
				started = restarted
			} else {
				if got.Stopped || got.ReloadError != "" {
					t.Fatalf("POSIX-ветка: stopped=%v reloadError=%v, ждали работу после reload", got.Stopped, got.ReloadError != "")
				}
				if !e.m.rt.status(current).Running {
					t.Fatal("набор остановлен, хотя список ключей доставлен")
				}
			}

			if code := p6R6MCPStatus(t, started.Port, revoked); code != http.StatusUnauthorized {
				t.Fatalf("отозванный ключ на живом слушателе получил %d, ожидался 401", code)
			}
			if code := p6R6MCPStatus(t, started.Port, remaining); code != http.StatusOK {
				t.Fatalf("оставшийся ключ на живом слушателе получил %d, ожидался 200", code)
			}
		})
	}
}

// R6 #5: CREATE проверяет запрос и конфликты до необратимой очистки каталога:
// невалидный запрос не трогает остатки, успешный пересоздание их убирает.
func TestP6R6CreateValidatesBeforeCleanup(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "a")
	takenID := e.addSet(t, "taken", "a")
	taken := e.m.store.Set(takenID)
	if taken == nil {
		t.Fatal("занятый набор не создан")
	}
	leftDir := filepath.Join(e.dir, "sets", "left")
	if err := os.MkdirAll(leftDir, 0o700); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(leftDir, "oauth.json")
	markerBody := []byte(`{"token":"leftover"}`)
	if err := os.WriteFile(marker, markerBody, 0o600); err != nil {
		t.Fatal(err)
	}
	assertLeftover := func() {
		t.Helper()
		got, err := os.ReadFile(marker)
		if err != nil {
			t.Fatalf("невалидный CREATE тронул остатки набора: %v", err)
		}
		if string(got) != string(markerBody) {
			t.Fatalf("невалидный CREATE изменил остатки набора: %q", got)
		}
		if e.m.store.Set("left") != nil {
			t.Fatal("невалидный CREATE опубликовал набор")
		}
	}

	w := e.do(t, http.MethodPost, "/api/sets", map[string]any{"name": "left", "servers": []string{"missing"}})
	status(t, w, http.StatusBadRequest)
	assertLeftover()

	w = e.do(t, http.MethodPost, "/api/sets", map[string]any{"name": "left", "servers": []string{"a"}, "port": taken.Port})
	status(t, w, http.StatusConflict)
	assertLeftover()

	w = e.do(t, http.MethodPost, "/api/sets", map[string]any{"name": "left", "servers": []string{"a", "a"}})
	status(t, w, http.StatusBadRequest)
	assertLeftover()

	w = e.do(t, http.MethodPost, "/api/sets", map[string]any{"name": "left", "servers": []string{"a"}})
	p6RequireCodeNoBody(t, w, http.StatusCreated)
	createdID, createdToken := p6DecodeCreated(t, w)
	if createdID != "left" || createdToken == "" {
		t.Fatal("успешный CREATE не выдал id/ключ")
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("успешный CREATE не очистил старый каталог: %v", err)
	}
	if e.m.store.Set("left") == nil {
		t.Fatal("успешный CREATE не опубликовал набор")
	}
}

// R6 #3: один дедлайн reloadBudget покрывает ожидание замка набора, запись с
// pruneLock и ack. Сначала замок набора занят половину бюджета, затем запись
// упирается в межпроцессный toollock: запрос завершается в пределах бюджета
// committed-исходом и не шлёт SIGHUP при исчерпанном остатке.
func TestP6R6ReloadBudgetCoversWholeOperation(t *testing.T) {
	requirePOSIX(t, "SIGHUP не доставляется на Windows")
	const budget = 1000 * time.Millisecond
	const tolerance = 250 * time.Millisecond
	shortenReloadBudget(t, budget)
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "a")
	id := e.addSet(t, "budget", "a")
	status(t, e.do(t, http.MethodPost, "/api/sets/"+id+"/start", nil), http.StatusOK)
	// Отличающееся значение, которого нет в servers.json после START: после
	// committed-ответа именно оно доказывает, что reload успел записать файл.
	if _, err := e.m.store.UpdateSet(id, json.RawMessage(`{"idle_timeout":"42s"}`)); err != nil {
		t.Fatalf("подготовка idle_timeout: %v", err)
	}

	releaseTool := holdToolLock(t, toollock.Path(e.dir, id))
	released := false
	defer func() {
		if !released {
			releaseTool()
		}
	}()
	signalled := make(chan struct{}, 1)
	oldHook := reloadPhaseHook
	reloadPhaseHook = func(phase, setID string) {
		if setID == id && phase == reloadPhaseAfterSignal {
			select {
			case signalled <- struct{}{}:
			default:
			}
		}
	}
	t.Cleanup(func() { reloadPhaseHook = oldHook })

	entered := make(chan struct{}, 1)
	oldBefore := setReloadBeforeLockHook
	setReloadBeforeLockHook = func(hookID string) {
		if hookID == id {
			select {
			case entered <- struct{}{}:
			default:
			}
		}
	}
	t.Cleanup(func() { setReloadBeforeLockHook = oldBefore })

	l := e.m.rt.setLock(id)
	l.Lock()
	locked := true
	defer func() {
		if locked {
			l.Unlock()
		}
	}()
	done := make(chan *httptest.ResponseRecorder, 1)
	started := time.Now()
	go func() {
		done <- p6ServeHTTP(e, http.MethodPost, "/api/sets/"+id+"/reload", "")
	}()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("reload не дошёл до шва перед замком набора")
	}
	// Держим замок набора, чтобы первая часть операции съела большую часть бюджета.
	time.Sleep(600 * time.Millisecond)
	l.Unlock()
	locked = false

	var w *httptest.ResponseRecorder
	select {
	case w = <-done:
	case <-time.After(5 * time.Second):
		releaseTool()
		released = true
		t.Fatal("reload завис дольше бюджета при последовательной конкуренции")
	}
	elapsed := time.Since(started)
	releaseTool()
	released = true
	if elapsed > budget+tolerance {
		t.Fatalf("reload занял %s при бюджете %s (ожидался один общий дедлайн)", elapsed, budget)
	}
	status(t, w, http.StatusOK)
	got := decode[struct {
		Reloaded      bool     `json:"reloaded"`
		RestartNeeded []string `json:"restartNeeded"`
		Error         string   `json:"error"`
		Reason        string   `json:"reason"`
	}](t, w)
	if got.Reloaded {
		t.Fatalf("reloaded=true после исчерпания бюджета: %s", w.Body.String())
	}
	if len(got.RestartNeeded) != 1 || got.RestartNeeded[0] != "process" {
		t.Fatalf("restartNeeded = %v, ждали [process]", got.RestartNeeded)
	}
	if !strings.Contains(got.Error, "конфигурация набора записана, но перезагрузка не применена") ||
		!strings.Contains(got.Error, "бюджет перезагрузки исчерпан") {
		t.Fatalf("error = %q, ждали честный committed-исход об исчерпании бюджета", got.Error)
	}
	select {
	case <-signalled:
		t.Fatal("SIGHUP отправлен при исчерпанном остатке reloadBudget")
	default:
	}
	serverCfg, err := os.ReadFile(filepath.Join(e.dir, "sets", id, "servers.json"))
	if err != nil {
		t.Fatalf("servers.json не записан до исчерпания бюджета: %v", err)
	}
	if !strings.Contains(string(serverCfg), `"idle_timeout": "42s"`) {
		t.Fatalf("servers.json не содержит новое сохранённое значение после committed-ответа: %s", serverCfg)
	}
	if _, err := os.Stat(ReloadRequestPath(e.dir, id)); !os.IsNotExist(err) {
		t.Fatalf("reload.request записан при исчерпанном бюджете: %v", err)
	}
	if set := e.m.store.Set(id); set == nil || !e.m.rt.status(set).Running {
		t.Fatal("набор не остался работать после committed-исхода")
	}
}
