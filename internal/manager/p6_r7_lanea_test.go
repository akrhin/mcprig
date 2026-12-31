package manager

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/akrhin/mcprig/internal/atomicfile"
	"github.com/akrhin/mcprig/internal/registry"
)

// R7 #1: ошибка durability после rename при отзыве ключа — предупреждение, а не
// повод выйти до доставки/остановки. Живой слушатель обязан отвергнуть
// отозванный ключ, реестр и servers.json — совпасть с ответом.
func TestP6R7RevokeDurabilityWarningStillApplies(t *testing.T) {
	requirePOSIX(t, "живой SIGHUP и команда /bin/true")
	cli := realCLI(t)
	for _, tc := range []struct {
		name    string
		windows bool
		last    bool
	}{
		{name: "two-keys-posix"},
		{name: "two-keys-windows", windows: true},
		{name: "last-key", last: true},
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
			id := e.addSet(t, "durable", "a")

			var revokedID, remaining, revoked string
			expectActive := 1
			if tc.last {
				key := e.m.store.Set(id).Keys[0]
				revokedID, revoked = key.ID, key.Token
				expectActive = 0
			} else {
				second := issueExtraKey(t, e, id)
				revokedID = second
				remaining, revoked = activeKeyTokens(t, e.m.store.Set(id), second)
			}
			w := e.do(t, http.MethodPost, "/api/sets/"+id+"/start", nil)
			status(t, w, http.StatusOK)
			started := decode[RuntimeStatus](t, w)
			if !started.Running || started.Port == 0 {
				t.Fatalf("набор не поднялся: %+v", started)
			}

			restore := registry.SetWriteAtomicForTest(func(path string, body []byte) error {
				if err := atomicfile.WriteNoSync(path, body); err != nil {
					return err
				}
				return &atomicfile.CommittedError{Err: errors.New("fsync каталога: injected")}
			})
			w = e.do(t, http.MethodDelete, "/api/sets/"+id+"/keys/"+revokedID, nil)
			restore()
			p6RequireCodeNoBody(t, w, http.StatusOK)
			got := decode[struct {
				OK              bool   `json:"ok"`
				Stopped         bool   `json:"stopped"`
				ActiveKeys      int    `json:"activeKeys"`
				ReloadError     string `json:"reloadError"`
				DurabilityError string `json:"durabilityError"`
			}](t, w)
			if !got.OK || got.ActiveKeys != expectActive {
				t.Fatalf("ответ отзыва: ok=%v activeKeys=%d, ждали %d", got.OK, got.ActiveKeys, expectActive)
			}
			if !strings.Contains(got.DurabilityError, "durability") ||
				strings.Contains(got.DurabilityError, e.dir) ||
				strings.Contains(got.DurabilityError, revoked) ||
				(remaining != "" && strings.Contains(got.DurabilityError, remaining)) {
				t.Fatalf("durabilityError = %q, ждали предупреждение о durability без путей и ключей", got.DurabilityError)
			}

			cur := e.m.store.Set(id)
			if cur == nil {
				t.Fatal("набор исчез из реестра")
			}
			if tc.last {
				if !got.Stopped || e.m.rt.status(cur).Running {
					t.Fatal("набор работает без активного ключа после durability-предупреждения")
				}
				if active := registry.ActiveTokens(cur.Keys); len(active) != 0 {
					t.Fatalf("активных ключей в реестре = %d, ждали 0", len(active))
				}
				if cur.LastState != "stopped" {
					t.Fatalf("lastState = %q, ждали stopped", cur.LastState)
				}
				return
			}
			if active := registry.ActiveTokens(cur.Keys); len(active) != 1 || active[0] != remaining {
				t.Fatalf("активных ключей в реестре = %d, ждали один оставшийся", len(active))
			}
			if key := keyByID(cur, revokedID); key.ID == "" || key.RevokedAt == "" {
				t.Fatal("отозванный ключ не отмечен в реестре")
			}
			if !serverJSONHas(t, e, id, remaining) || serverJSONHas(t, e, id, revoked) {
				t.Fatal("servers.json не отражает список ключей после durability-предупреждения")
			}
			if tc.windows {
				if !got.Stopped || got.ReloadError == "" {
					t.Fatalf("Windows-ветка: stopped=%v reloadError=%v, ждали остановку", got.Stopped, got.ReloadError != "")
				}
				if e.m.rt.status(cur).Running {
					t.Fatal("набор работает без доставленного списка ключей")
				}
				w = e.do(t, http.MethodPost, "/api/sets/"+id+"/start", nil)
				status(t, w, http.StatusOK)
				started = decode[RuntimeStatus](t, w)
			} else if got.Stopped || got.ReloadError != "" || !e.m.rt.status(cur).Running {
				t.Fatalf("POSIX-ветка: stopped=%v reloadError=%v, ждали работу после reload", got.Stopped, got.ReloadError != "")
			}
			if code := p6R6MCPStatus(t, started.Port, revoked); code != http.StatusUnauthorized {
				t.Fatalf("отозванный ключ на живом слушателе получил %d, ждали 401", code)
			}
			if code := p6R6MCPStatus(t, started.Port, remaining); code != http.StatusOK {
				t.Fatalf("оставшийся ключ на живом слушателе получил %d, ждали 200", code)
			}
		})
	}
}

// R7 #5: очистка старого каталога при CREATE идёт вне Store.mu: пока она
// приостановлена швом, чтение реестра и reload другого набора B не ждут, а
// очистка после release завершается и публикует набор A.
func TestP6R7CreateCleanupDoesNotHoldRegistryLock(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "a")
	if id := e.addSet(t, "b", "a"); id != "b" {
		t.Fatal("набор b не создан")
	}
	leftDir := filepath.Join(e.dir, "sets", "a")
	if err := os.MkdirAll(leftDir, 0o700); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(leftDir, "oauth.json")
	if err := os.WriteFile(marker, []byte(`{"token":"leftover"}`), 0o600); err != nil {
		t.Fatal(err)
	}

	entered := make(chan struct{})
	release := make(chan struct{})
	var enteredOnce, releaseOnce sync.Once
	releaseCleanup := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(releaseCleanup)
	prevHook := setDirCleanupHook
	setDirCleanupHook = func(id string) {
		if id == "a" {
			enteredOnce.Do(func() { close(entered) })
			<-release
		}
	}
	t.Cleanup(func() { setDirCleanupHook = prevHook })

	createDone := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		createDone <- e.do(t, http.MethodPost, "/api/sets", map[string]any{"name": "a", "servers": []string{"a"}})
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("CREATE не дошёл до шва очистки каталога")
	}

	readDone := make(chan *registry.Set, 1)
	go func() { readDone <- e.m.store.Set("b") }()
	select {
	case got := <-readDone:
		if got == nil || got.ID != "b" {
			t.Fatalf("чтение реестра под паузой очистки вернуло %+v", got)
		}
	case <-time.After(1 * time.Second):
		releaseCleanup()
		t.Fatal("чтение реестра заблокировано очисткой каталога")
	}
	listDone := make(chan *httptest.ResponseRecorder, 1)
	go func() { listDone <- e.do(t, http.MethodGet, "/api/sets", nil) }()
	select {
	case w := <-listDone:
		status(t, w, http.StatusOK)
	case <-time.After(1 * time.Second):
		releaseCleanup()
		t.Fatal("GET /api/sets заблокирован очисткой каталога")
	}
	reloadDone := make(chan *httptest.ResponseRecorder, 1)
	reloadStarted := time.Now()
	go func() { reloadDone <- e.do(t, http.MethodPost, "/api/sets/b/reload", nil) }()
	var reloadResp *httptest.ResponseRecorder
	select {
	case reloadResp = <-reloadDone:
	case <-time.After(1 * time.Second):
		releaseCleanup()
		t.Fatal("reload набора b ждёт очистку каталога A")
	}
	if elapsed := time.Since(reloadStarted); elapsed > 1*time.Second {
		releaseCleanup()
		t.Fatalf("reload набора b занял %s, очистка A его задержала", elapsed)
	}
	status(t, reloadResp, http.StatusOK)

	releaseCleanup()
	var createResp *httptest.ResponseRecorder
	select {
	case createResp = <-createDone:
	case <-time.After(5 * time.Second):
		t.Fatal("CREATE не завершился после release очистки")
	}
	p6RequireCodeNoBody(t, createResp, http.StatusCreated)
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatalf("остатки старого каталога не очищены после release: %v", err)
	}
	if e.m.store.Set("a") == nil {
		t.Fatal("набор a не опубликован после очистки")
	}
}

// R7 #5: apiSetReload ограничивает дедлайном не только set-lock, но и чтение
// реестра: медленная запись другого набора под Store.mu не держит reload
// дольше reloadBudget.
func TestP6R7ReloadLookupBoundedByStoreLock(t *testing.T) {
	const budget = 250 * time.Millisecond
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "a")
	id := e.addSet(t, "lookup", "a")
	shortenReloadBudget(t, budget)

	entered := make(chan struct{})
	release := make(chan struct{})
	var enteredOnce, releaseOnce sync.Once
	releaseWrite := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(releaseWrite)
	restore := registry.SetWriteAtomicForTest(func(path string, body []byte) error {
		if err := atomicfile.WriteNoSync(path, body); err != nil {
			return err
		}
		select {
		case <-release:
		default:
			enteredOnce.Do(func() { close(entered) })
			<-release
		}
		return nil
	})
	t.Cleanup(restore)

	updateDone := make(chan error, 1)
	go func() {
		updateDone <- e.m.store.SetKeyNote(id, e.m.store.Set(id).Keys[0].ID, "slow")
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		releaseWrite()
		t.Fatal("запись реестра не дошла до удерживаемого Store.mu шва")
	}
	started := time.Now()
	reloadDone := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		reloadDone <- e.do(t, http.MethodPost, "/api/sets/"+id+"/reload", nil)
	}()
	var w *httptest.ResponseRecorder
	select {
	case w = <-reloadDone:
	case <-time.After(budget + 600*time.Millisecond):
		releaseWrite()
		if err := <-updateDone; err != nil {
			t.Fatalf("reload завис на чтении реестра дольше reloadBudget; фоновая запись реестра: %v", err)
		}
		t.Fatal("reload завис на чтении реестра дольше reloadBudget")
	}
	elapsed := time.Since(started)
	releaseWrite()
	if err := <-updateDone; err != nil {
		t.Fatalf("фоновая запись реестра под Store.mu: %v", err)
	}
	if elapsed > budget+600*time.Millisecond {
		t.Fatalf("reload ждал чтение реестра %s при бюджете %s", elapsed, budget)
	}
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("reload под удерживаемым Store.mu = %d, ждали 500 по дедлайну: %s", w.Code, w.Body.String())
	}
}
