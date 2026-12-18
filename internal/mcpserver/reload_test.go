package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/stats"
)

// reloadCfg is a set config with the given servers, nothing else.
func reloadCfg(servers ...*config.Server) *config.Config {
	return &config.Config{Servers: servers}
}

// sessionOf is the session the entry currently holds, nil before the first call.
func sessionOf(e *entry) *mcp.ClientSession {
	e.conn.mu.Lock()
	defer e.conn.mu.Unlock()
	return e.conn.sess
}

// Новый сервер в конфиге появляется в наборе без соединения: сессия
// поднимается первым вызовом, как при старте.
func TestReloadAddsServerLazily(t *testing.T) {
	var dials int32
	m := testManager(reloadCfg(), &dials, 0)
	defer m.Close()
	cs := clientFor(t, m.Server())

	res := m.Reload(reloadCfg(stdio("beta")))
	if res.Generation != 1 {
		t.Fatalf("generation = %d, want 1", res.Generation)
	}
	if len(res.Applied) != 1 || res.Applied[0] != "added:beta" {
		t.Fatalf("applied = %v", res.Applied)
	}
	if got := atomic.LoadInt32(&dials); got != 0 {
		t.Fatalf("добавление сервера соединилось сразу: %d подключений", got)
	}
	cmds, err := m.commandsOf(context.Background(), "beta")
	if err != nil {
		t.Fatalf("commandsOf: %v", err)
	}
	if len(cmds) == 0 {
		t.Fatal("у добавленного сервера нет инструментов")
	}
	if got := atomic.LoadInt32(&dials); got != 1 {
		t.Fatalf("первый вызов дал %d подключений, want 1", got)
	}
	// list_commands видит добавленный сервер и через MCP-границу.
	if out := listServersOut(t, cs); len(out.Servers) != 1 || out.Servers[0].Name != "beta" {
		t.Fatalf("list_servers после reload: %+v", out.Servers)
	}
}

// Удалённый сервер теряет сессию и кэш инструментов.
func TestReloadRemovesServerClosesSession(t *testing.T) {
	var dials int32
	m := testManager(reloadCfg(stdio("alpha"), stdio("beta")), &dials, 0)
	defer m.Close()
	cs := clientFor(t, m.Server())
	if res := call(t, cs, "invoke_command", echoCall("alpha", "раз", 0)); res.IsError {
		t.Fatalf("вызов до reload: %s", resultText(t, res))
	}
	e := m.find("alpha")
	if e == nil {
		t.Fatal("сервер alpha не найден")
	}
	if _, err := m.commandsOf(context.Background(), "alpha"); err != nil {
		t.Fatalf("commandsOf: %v", err)
	}
	if len(e.cachedTools()) == 0 {
		t.Fatal("кэш инструментов alpha не наполнен")
	}
	sess := sessionOf(e)

	res := m.Reload(reloadCfg(stdio("beta")))
	if len(res.Applied) != 1 || res.Applied[0] != "removed:alpha" {
		t.Fatalf("applied = %v", res.Applied)
	}
	if m.find("alpha") != nil {
		t.Fatal("удалённый сервер остался в наборе")
	}
	m.closing.Wait()
	// Сессия отброшенной записи закрыта горутиной закрытия.
	if e.cachedTools() != nil {
		t.Fatal("кэш инструментов удалённого сервера не сброшен")
	}
	if sess != nil {
		if _, err := sess.CallTool(context.Background(), &mcp.CallToolParams{Name: "echo"}); err == nil {
			t.Fatal("сессия удалённого сервера не закрыта")
		}
	}
	res2 := call(t, cs, "invoke_command", echoCall("alpha", "два", 0))
	if !res2.IsError {
		t.Fatal("вызов удалённого сервера прошёл")
	}
}

// Правка command закрывает сессию: следующий вызов идёт на новом сервере.
func TestReloadChangedCommandResetsSession(t *testing.T) {
	var dials int32
	first := stdio("alpha")
	first.Command = []string{"downstream", "--one"}
	m := testManager(reloadCfg(first), &dials, 0)
	defer m.Close()
	cs := clientFor(t, m.Server())
	if res := call(t, cs, "invoke_command", echoCall("alpha", "раз", 0)); res.IsError {
		t.Fatalf("вызов до reload: %s", resultText(t, res))
	}
	oldEntry := m.find("alpha")
	oldSess := sessionOf(oldEntry)
	if oldSess == nil {
		t.Fatal("сессия до reload не поднята")
	}

	second := stdio("alpha")
	second.Command = []string{"downstream", "--two"}
	res := m.Reload(reloadCfg(second))
	if len(res.Applied) != 1 || res.Applied[0] != "reset:alpha" {
		t.Fatalf("applied = %v", res.Applied)
	}
	if got := atomic.LoadInt32(&dials); got != 1 {
		t.Fatalf("reload сам поднял сессию: %d подключений", got)
	}
	m.closing.Wait()
	// Сессия отброшенной записи закрыта горутиной закрытия.
	if _, err := oldSess.CallTool(context.Background(), &mcp.CallToolParams{Name: "echo"}); err == nil {
		t.Fatal("старая сессия не закрыта")
	}
	fresh := m.find("alpha")
	if fresh == nil || fresh == oldEntry {
		t.Fatal("после правки команды нужна новая запись сервера")
	}
	if got := fresh.server().Command; len(got) != 2 || got[1] != "--two" {
		t.Fatalf("новый command: %v", got)
	}

	if res := call(t, cs, "invoke_command", echoCall("alpha", "два", 0)); res.IsError {
		t.Fatalf("вызов после reload: %s", resultText(t, res))
	}
	if got := atomic.LoadInt32(&dials); got != 2 {
		t.Fatalf("после reload ожидалось 2 подключения, получено %d", got)
	}
}

// Правка одного сервера не трогает соседа: та же запись, та же сессия, тот же кэш.
func TestReloadKeepsUnchangedSessions(t *testing.T) {
	var dials int32
	alpha := stdio("alpha")
	beta := stdio("beta")
	m := testManager(reloadCfg(alpha, beta), &dials, 0)
	defer m.Close()
	cs := clientFor(t, m.Server())
	if res := call(t, cs, "invoke_command", echoCall("alpha", "раз", 0)); res.IsError {
		t.Fatalf("вызов alpha: %s", resultText(t, res))
	}
	kept := m.find("alpha")
	keptSess := sessionOf(kept)
	keptTools := kept.cachedTools()

	edited := stdio("beta")
	edited.Description = "новое описание"
	res := m.Reload(reloadCfg(alpha, edited))
	if len(res.Applied) != 1 || res.Applied[0] != "updated:beta" {
		t.Fatalf("applied = %v", res.Applied)
	}
	if m.find("alpha") != kept {
		t.Fatal("запись неизменённого сервера подменена")
	}
	if sessionOf(kept) != keptSess {
		t.Fatal("сессия неизменённого сервера пересоздана")
	}
	if len(kept.cachedTools()) != len(keptTools) {
		t.Fatal("кэш инструментов неизменённого сервера сброшен")
	}
	if got := m.find("beta").server().Description; got != "новое описание" {
		t.Fatalf("описание beta: %q", got)
	}
	if got := atomic.LoadInt32(&dials); got != 1 {
		t.Fatalf("reload переподключил кого-то: %d подключений", got)
	}
}

// Битый набор не роняет процесс: прежний конфиг продолжает работать.
func TestReloadRejectsBrokenConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "servers.json")
	body := `{"servers": [{"name": "alpha", "command": ["downstream"], "enabled": true}]}`
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	var dials int32
	m := testManager(cfg, &dials, 0)
	defer m.Close()
	cs := clientFor(t, m.Server())
	if res := call(t, cs, "invoke_command", echoCall("alpha", "раз", 0)); res.IsError {
		t.Fatalf("вызов до reload: %s", resultText(t, res))
	}

	if err := os.WriteFile(path, []byte(`{"servers": [`), 0o600); err != nil {
		t.Fatal(err)
	}
	_, loadErr := config.Load(path)
	if loadErr == nil {
		t.Fatal("битый набор прочитался")
	}
	res := m.ReloadFailed(loadErr)
	if res.Err == "" {
		t.Fatal("ошибка перечитки не попала в результат")
	}
	if res.Generation != 1 {
		t.Fatalf("generation = %d, want 1", res.Generation)
	}
	if len(res.Applied) != 0 {
		t.Fatalf("битый конфиг что-то применил: %v", res.Applied)
	}

	if res := call(t, cs, "invoke_command", echoCall("alpha", "два", 0)); res.IsError {
		t.Fatalf("вызов после неудачной перечитки: %s", resultText(t, res))
	}
	if got := atomic.LoadInt32(&dials); got != 1 {
		t.Fatalf("сессия потеряна на неудачной перечитке: %d подключений", got)
	}
}

// Новый rateLimit и новые permissions применяются на месте, без перезапуска.
func TestReloadAppliesRateLimitAndPermissions(t *testing.T) {
	var dials int32
	alpha := stdio("alpha")
	m := testManager(reloadCfg(alpha), &dials, 0)
	defer m.Close()
	cs := clientFor(t, m.Server())
	if res := call(t, cs, "invoke_command", echoCall("alpha", "раз", 0)); res.IsError {
		t.Fatalf("вызов до reload: %s", resultText(t, res))
	}
	if res := call(t, cs, "invoke_command", map[string]any{
		"server": "alpha", "command_name": "danger-zone", "parameters": map[string]any{},
	}); res.IsError {
		t.Fatalf("danger-zone до reload: %s", resultText(t, res))
	}

	edited := stdio("alpha")
	edited.Permissions = &config.Permissions{Rules: []config.Rule{{Pattern: "danger-*", Action: config.PermissionDeny}}}
	next := reloadCfg(edited)
	next.RateLimit = &config.RateLimit{PerMinute: 60, Burst: 1}
	if res := m.Reload(next); len(res.Applied) != 2 {
		t.Fatalf("applied = %v", res.Applied)
	}

	blocked := call(t, cs, "invoke_command", map[string]any{
		"server": "alpha", "command_name": "danger-zone", "parameters": map[string]any{},
	})
	if !blocked.IsError {
		t.Fatal("новое правило не запретило danger-zone")
	}
	if res := call(t, cs, "invoke_command", echoCall("alpha", "первый", 0)); res.IsError {
		t.Fatalf("первый вызов под лимитом: %s", resultText(t, res))
	}
	over := call(t, cs, "invoke_command", echoCall("alpha", "второй", 0))
	if !over.IsError {
		t.Fatal("новый лимит не отказал")
	}
	if retryOf(t, over) <= 0 {
		t.Fatal("отказ лимита без задержки")
	}
}

// Блок search применяется на месте и называется в applied: иначе панель не
// видит, что новый слой поиска уже в силе.
func TestReloadAppliesSearch(t *testing.T) {
	var dials int32
	m := testManager(reloadCfg(stdio("alpha")), &dials, 0)
	defer m.Close()

	next := reloadCfg(stdio("alpha"))
	next.Search = &config.Search{EmbeddingsEndpoint: "http://127.0.0.1:8787/v1"}
	res := m.Reload(next)
	if len(res.Applied) != 1 || res.Applied[0] != "search" {
		t.Fatalf("applied = %v", res.Applied)
	}
	if got := m.config().Search; got == nil || got.EmbeddingsEndpoint != next.Search.EmbeddingsEndpoint {
		t.Fatalf("search не применён: %+v", got)
	}
	if res := m.Reload(next); len(res.Applied) != 0 {
		t.Fatalf("повторный reload применил: %v", res.Applied)
	}
}

// Поля транспорта, которые нельзя применить на живом процессе, честно
// называются и остаются прежними: прежний адрес продолжает работать.
func TestReloadTransportNeedsRestart(t *testing.T) {
	var dials int32
	m := testManager(&config.Config{
		Servers:   []*config.Server{stdio("alpha")},
		Transport: &config.HTTPTransport{Type: "http", AuthToken: "old-token", Host: "127.0.0.1"},
	}, &dials, 0)
	defer m.Close()

	res := m.Reload(&config.Config{
		Servers:   []*config.Server{stdio("alpha")},
		Transport: &config.HTTPTransport{Type: "http", AuthToken: "old-token", Host: "0.0.0.0"},
	})
	if len(res.RestartNeeded) != 1 || res.RestartNeeded[0] != "host" {
		t.Fatalf("restartNeeded = %v", res.RestartNeeded)
	}
	if got := m.config().Transport.Host; got != "127.0.0.1" {
		t.Fatalf("менеджер принял новый адрес без перезапуска: %q", got)
	}
	if res.Err != "" {
		t.Fatalf("err = %q", res.Err)
	}
}

// toolOutBase — поле живого менеджера (mgr.ToolOutBase собирается при старте):
// перезагрузка его не подменяет и обязана честно назвать restartNeeded.
func TestReloadTransportToolOutBaseNeedsRestart(t *testing.T) {
	var dials int32
	m := testManager(&config.Config{
		Servers: []*config.Server{stdio("alpha")},
		Transport: &config.HTTPTransport{Type: "http", AuthToken: "old-token", Host: "127.0.0.1",
			ToolOutBase: "https://old.example.com", SetID: "main"},
	}, &dials, 0)
	defer m.Close()

	res := m.Reload(&config.Config{
		Servers: []*config.Server{stdio("alpha")},
		Transport: &config.HTTPTransport{Type: "http", AuthToken: "old-token", Host: "127.0.0.1",
			ToolOutBase: "https://new.example.com", SetID: "main"},
	})
	if len(res.RestartNeeded) != 1 || res.RestartNeeded[0] != "toolOutBase" {
		t.Fatalf("restartNeeded = %v", res.RestartNeeded)
	}
	if got := m.config().Transport.ToolOutBase; got != "https://old.example.com" {
		t.Fatalf("менеджер принял новый toolOutBase без перезапуска: %q", got)
	}
	if res.Err != "" {
		t.Fatalf("err = %q", res.Err)
	}
}

// setId решает путь /tool-out/<set>/ на уже построенном слушателе: смена тоже
// требует перезапуска и не должна подменять живое поле.
func TestReloadTransportSetIDNeedsRestart(t *testing.T) {
	var dials int32
	m := testManager(&config.Config{
		Servers: []*config.Server{stdio("alpha")},
		Transport: &config.HTTPTransport{Type: "http", AuthToken: "old-token", Host: "127.0.0.1",
			ToolOutBase: "https://mcp.example.com", SetID: "main"},
	}, &dials, 0)
	defer m.Close()

	res := m.Reload(&config.Config{
		Servers: []*config.Server{stdio("alpha")},
		Transport: &config.HTTPTransport{Type: "http", AuthToken: "old-token", Host: "127.0.0.1",
			ToolOutBase: "https://mcp.example.com", SetID: "other"},
	})
	if len(res.RestartNeeded) != 1 || res.RestartNeeded[0] != "setId" {
		t.Fatalf("restartNeeded = %v", res.RestartNeeded)
	}
	if got := m.config().Transport.SetID; got != "main" {
		t.Fatalf("менеджер принял новый setId без перезапуска: %q", got)
	}
	if res.Err != "" {
		t.Fatalf("err = %q", res.Err)
	}
}

// Смена ключа перезапуска не требует: токены ставит живой слушатель, а
// менеджер обязан принять новое поколение целиком — иначе панель получает
// ложный restartNeeded, а профили ключей откатываются к прежним.
func TestReloadTokenAppliesWithoutRestart(t *testing.T) {
	var dials int32
	m := testManager(&config.Config{
		Servers: []*config.Server{stdio("alpha")},
		Transport: &config.HTTPTransport{Type: "http", AuthToken: "old-token",
			KeyProfiles: map[string]string{"aaaaaa": "reader"}},
		Profiles: map[string]*config.Profile{"reader": {Allow: []string{"alpha"}}},
	}, &dials, 0)
	defer m.Close()

	res := m.Reload(&config.Config{
		Servers: []*config.Server{stdio("alpha")},
		Transport: &config.HTTPTransport{Type: "http", AuthToken: "new-token",
			KeyProfiles: map[string]string{"bbbbbb": "reader"}},
		Profiles: map[string]*config.Profile{"reader": {Allow: []string{"alpha"}}},
	})
	if len(res.RestartNeeded) != 0 {
		t.Fatalf("restartNeeded = %v", res.RestartNeeded)
	}
	if res.Err != "" {
		t.Fatalf("err = %q", res.Err)
	}
	cfg := m.config().Transport
	if cfg.AuthToken != "new-token" {
		t.Fatalf("токен не применён: %q", cfg.AuthToken)
	}
	if cfg.KeyProfiles["bbbbbb"] != "reader" {
		t.Fatalf("профиль нового ключа потерян: %v", cfg.KeyProfiles)
	}
}

// Перезагрузка во время вызовов: -race ловит гонку настроек, замок не должен
// ни держать сетевой вызов, ни терять сессию под ногами у вызова.
func TestReloadDuringCallsIsRaceFree(t *testing.T) {
	var dials int32
	m := testManager(reloadCfg(stdio("alpha")), &dials, 0)
	defer m.Close()
	cs := clientFor(t, m.Server())

	const workers = 3
	var wg sync.WaitGroup
	var successes, expected, bad, unexpected atomic.Int64
	var mu sync.Mutex
	var failures []string
	note := func(format string, args ...any) {
		unexpected.Add(1)
		mu.Lock()
		if len(failures) < 5 {
			failures = append(failures, fmt.Sprintf(format, args...))
		}
		mu.Unlock()
	}
	stop := make(chan struct{})
	started := make(chan struct{}, workers)
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			check := func(res *mcp.CallToolResult, err error) {
				if err != nil {
					note("CallTool: %v", err)
					return
				}
				if res == nil || (len(res.Content) == 0 && !res.IsError) {
					bad.Add(1)
					note("пустой ответ без ошибки")
					return
				}
				if !res.IsError {
					successes.Add(1)
					return
				}
				// Единственный допустимый отказ — запись, отброшенная сменой
				// command: вызов успел взять её до reload.
				text := ""
				for _, c := range res.Content {
					if tc, ok := c.(*mcp.TextContent); ok {
						text += tc.Text
					}
				}
				if strings.Contains(text, "изменён перезагрузкой") {
					expected.Add(1)
					return
				}
				note("неожиданная ошибка инструмента: %s", text)
			}
			first := true
			for {
				select {
				case <-stop:
					return
				default:
				}
				res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
					Name: "invoke_command", Arguments: echoCall("alpha", "x", 0),
				})
				check(res, err)
				res, err = cs.CallTool(context.Background(), &mcp.CallToolParams{
					Name: "list_commands", Arguments: map[string]any{"server": "alpha"},
				})
				check(res, err)
				if first {
					started <- struct{}{}
					first = false
				}
			}
		}()
	}
	for i := 0; i < workers; i++ {
		<-started
	}
	for i := 0; i < 6; i++ {
		edited := stdio("alpha")
		edited.Tags = []string{fmt.Sprint(i)}
		if i%3 == 2 {
			// Половина попыток закрывает сессию под работающим вызовом.
			edited.Command = []string{"downstream", fmt.Sprint(i)}
		}
		m.Reload(reloadCfg(edited))
	}
	close(stop)
	wg.Wait()
	if n := bad.Load(); n != 0 {
		t.Fatalf("во время перезагрузок %d вызовов вернули пустой ответ без ошибки", n)
	}
	if n := unexpected.Load(); n != 0 {
		mu.Lock()
		detail := strings.Join(failures, "; ")
		mu.Unlock()
		t.Fatalf("во время перезагрузок %d неожиданных ошибок: %s", n, detail)
	}
	if successes.Load() == 0 {
		t.Fatal("во время перезагрузок не было ни одного успешного вызова")
	}
	t.Logf("успешных=%d ожидаемых отказов после смены command=%d", successes.Load(), expected.Load())
	fresh := clientFor(t, m.Server())
	if res := call(t, fresh, "list_commands", map[string]any{"server": "alpha"}); res.IsError {
		t.Fatalf("list_commands после перезагрузок: %s", resultText(t, res))
	}
}

// Перезагрузка, не трогающая rateLimit, не обнуляет его счётчики: иначе
// лимит обходится вызовом reload.
func TestReloadKeepsRateLimitCounters(t *testing.T) {
	var dials int32
	m := testManager(&config.Config{
		Servers:   []*config.Server{stdio("alpha")},
		RateLimit: &config.RateLimit{PerMinute: 60, Burst: 1},
	}, &dials, 0)
	defer m.Close()
	cs := clientFor(t, m.Server())
	if res := call(t, cs, "invoke_command", echoCall("alpha", "первый", 0)); res.IsError {
		t.Fatalf("первый вызов: %s", resultText(t, res))
	}
	if res := m.Reload(&config.Config{
		Servers:   []*config.Server{stdio("alpha")},
		RateLimit: &config.RateLimit{PerMinute: 60, Burst: 1},
	}); len(res.Applied) != 0 {
		t.Fatalf("перезагрузка без правок что-то применила: %v", res.Applied)
	}
	if res := call(t, cs, "invoke_command", echoCall("alpha", "второй", 0)); !res.IsError {
		t.Fatal("перезагрузка обнулила счётчик лимита")
	}
}

// Отброшенная запись не подключается заново по старому конфигу: вызов, который
// нашёл её до перезагрузки, получает отказ, а не второй dial старого процесса.
func TestReloadRetiresDroppedEntry(t *testing.T) {
	var dials int32
	m := testManager(reloadCfg(stdio("alpha")), &dials, 0)
	defer m.Close()
	cs := clientFor(t, m.Server())
	if res := call(t, cs, "invoke_command", echoCall("alpha", "x", 0)); res.IsError {
		t.Fatalf("первый вызов: %s", resultText(t, res))
	}
	stale := m.find("alpha")
	if sessionOf(stale) == nil {
		t.Fatal("первый вызов не поднял сессию")
	}

	edited := stdio("alpha")
	edited.Command = []string{"downstream", "new"}
	if res := m.Reload(reloadCfg(edited)); len(res.Applied) != 1 || res.Applied[0] != "reset:alpha" {
		t.Fatalf("applied = %v", res.Applied)
	}

	if err := stale.conn.stopErr(); !errors.Is(err, errRetired) {
		t.Fatalf("отброшенная запись: %v, want errRetired", err)
	}
	m.closing.Wait()
	if sessionOf(stale) != nil {
		t.Fatal("старая сессия осталась открытой")
	}
	if _, err := m.callTool(context.Background(), stale, &mcp.CallToolParams{Name: "echo"}); !errors.Is(err, errRetired) {
		t.Fatalf("вызов на отброшенной записи: %v, want errRetired", err)
	}
	if got := atomic.LoadInt32(&dials); got != 1 {
		t.Fatalf("отброшенная запись соединилась заново: %d подключений", got)
	}

	// Следующий вызов уходит на новую запись и поднимает новое соединение.
	if res := call(t, cs, "invoke_command", echoCall("alpha", "x", 0)); res.IsError {
		t.Fatalf("вызов после перезагрузки: %s", resultText(t, res))
	}
	if fresh := m.find("alpha"); fresh == stale {
		t.Fatal("запись не подменена")
	}
	if got := atomic.LoadInt32(&dials); got != 2 {
		t.Fatalf("подключений %d, want 2 (новое после перезагрузки)", got)
	}
}

// Подключение в полёте: reload отменяет его и возвращается, не оставляя старого
// ребёнка; вызов, ждавший подключение, получает errRetired. После перезагрузки
// старый конфиг не даёт ни одного нового dial.
func TestReloadAbortsPendingConnect(t *testing.T) {
	var dials int32
	m := New(reloadCfg(stdio("alpha")), "test", nil)
	defer m.Close()
	started := make(chan struct{})
	aborted := make(chan struct{})
	var once sync.Once
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) {
		if atomic.AddInt32(&dials, 1) > 1 {
			// Повтор после перезагрузки идёт на новую запись и живой транспорт.
			return upstream(ctx)
		}
		once.Do(func() { close(started) })
		<-ctx.Done()
		close(aborted)
		return nil, ctx.Err()
	}
	cs := clientFor(t, m.Server())

	done := make(chan *mcp.CallToolResult, 1)
	go func() { done <- call(t, cs, "invoke_command", echoCall("alpha", "x", 0)) }()
	<-started

	edited := stdio("alpha")
	edited.Command = []string{"downstream", "new"}
	start := time.Now()
	if res := m.Reload(reloadCfg(edited)); len(res.Applied) != 1 {
		t.Fatalf("applied = %v", res.Applied)
	}
	if waited := time.Since(start); waited > time.Second {
		t.Fatalf("reload ждал завершения подключения %s, ждали отмены", waited)
	}
	select {
	case <-aborted:
	case <-time.After(time.Second):
		t.Fatal("reload вернулся, не отменив подключение в полёте")
	}

	res := <-done
	if !strings.Contains(resultText(t, res), "перезагрузкой") {
		t.Fatalf("вызов в полёте: %s", resultText(t, res))
	}
	if got := atomic.LoadInt32(&dials); got != 1 {
		t.Fatalf("подключений %d, want 1: старый конфиг больше не диалует", got)
	}
	if res := call(t, cs, "invoke_command", echoCall("alpha", "x", 0)); res.IsError {
		t.Fatalf("вызов после перезагрузки: %s", resultText(t, res))
	}
	if got := atomic.LoadInt32(&dials); got != 2 {
		t.Fatalf("подключений %d, want 2", got)
	}
}

// Отвергнутая смена адреса не снимает профили: ключ, у которого профиль пропал
// из нового файла, иначе остался бы при прежнем токене без ограничений.
func TestReloadKeepsProfilesWhenTokenRejected(t *testing.T) {
	var dials int32
	m := testManager(&config.Config{
		Servers: []*config.Server{stdio("alpha")},
		Transport: &config.HTTPTransport{
			Type: "http", AuthToken: "old-token", Host: "127.0.0.1",
			KeyProfiles: map[string]string{"fp1": "reader"},
		},
	}, &dials, 0)
	defer m.Close()

	res := m.Reload(&config.Config{
		Servers:   []*config.Server{stdio("alpha")},
		Transport: &config.HTTPTransport{Type: "http", AuthToken: "new-token", Host: "0.0.0.0"},
	})
	if len(res.RestartNeeded) != 1 || res.RestartNeeded[0] != "host" {
		t.Fatalf("restartNeeded = %v", res.RestartNeeded)
	}
	tr := m.config().Transport
	if tr.AuthToken != "old-token" {
		t.Fatalf("токен = %q, want прежний", tr.AuthToken)
	}
	if tr.KeyProfiles["fp1"] != "reader" {
		t.Fatalf("профиль исчез из живого конфига: %v", tr.KeyProfiles)
	}
}

// Блок транспорта, исчезнувший из файла (или появившийся в нём), на месте не
// применяется: слушатель построен при старте, а пустой транспорт снял бы
// профили и открыл набор.
func TestReloadKeepsTransportWhenBlockChangesPresence(t *testing.T) {
	var dials int32
	m := testManager(&config.Config{
		Servers:   []*config.Server{stdio("alpha")},
		Transport: &config.HTTPTransport{Type: "http", AuthToken: "old-token"},
	}, &dials, 0)
	defer m.Close()

	res := m.Reload(&config.Config{Servers: []*config.Server{stdio("alpha")}})
	if len(res.RestartNeeded) != 1 || res.RestartNeeded[0] != "transport" {
		t.Fatalf("удаление блока: restartNeeded = %v", res.RestartNeeded)
	}
	if tr := m.config().Transport; tr == nil || tr.AuthToken != "old-token" {
		t.Fatalf("живой транспорт потерян: %+v", tr)
	}

	// Обратный случай: транспорт появился в файле, у процесса его не было.
	plain := testManager(reloadCfg(stdio("alpha")), &dials, 0)
	defer plain.Close()
	res = plain.Reload(&config.Config{
		Servers:   []*config.Server{stdio("alpha")},
		Transport: &config.HTTPTransport{Type: "http", AuthToken: "new-token"},
	})
	if len(res.RestartNeeded) != 1 || res.RestartNeeded[0] != "transport" {
		t.Fatalf("появление блока: restartNeeded = %v", res.RestartNeeded)
	}
	if tr := plain.config().Transport; tr != nil {
		t.Fatalf("менеджер принял транспорт без перезапуска: %+v", tr)
	}
}

// Слоты ключуются именем сервера: запись, подменённая перезагрузкой, делит
// лимит с прежней, а не удваивает его.
func TestSlotsSharedAcrossReset(t *testing.T) {
	var dials int32
	m := testManager(reloadCfg(stdio("alpha")), &dials, 0)
	defer m.Close()
	stale := m.find("alpha")

	edited := stdio("alpha")
	edited.Command = []string{"downstream", "new"}
	m.Reload(reloadCfg(edited))
	fresh := m.find("alpha")
	if fresh == stale {
		t.Fatal("запись не подменена")
	}

	slot := m.slots.get(stale.server().Name)
	for i := 0; i < m.slots.limit; i++ {
		slot <- struct{}{}
	}
	defer func() {
		for i := 0; i < m.slots.limit; i++ {
			<-slot
		}
	}()
	select {
	case m.slots.get(fresh.server().Name) <- struct{}{}:
		t.Fatal("после reset у сервера свой слот: лимит удвоился")
	default:
	}
	if n := len(m.slots.byKey); n != 1 {
		t.Fatalf("карта слотов выросла: %d", n)
	}
}

// Перезагрузка после Close ничего не применяет: иначе она подменила бы записи
// у уже снятого снимка и отброшенные сессии остались бы открытыми.
func TestReloadAfterCloseRefused(t *testing.T) {
	var dials int32
	m := testManager(reloadCfg(stdio("alpha")), &dials, 0)
	before := m.allEntries()
	if err := m.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	res := m.Reload(reloadCfg(stdio("beta")))
	if res.Err == "" || len(res.Applied) != 0 || len(res.RestartNeeded) != 0 {
		t.Fatalf("отказ после Close: %+v", res)
	}
	if m.find("beta") != nil {
		t.Fatal("сервер из отвергнутой перезагрузки попал в набор")
	}
	after := m.allEntries()
	if len(after) != len(before) || after[0] != before[0] {
		t.Fatalf("записи подменены после Close: было %d, стало %d", len(before), len(after))
	}
}

// Откат транспорта снимает и таблицу профилей: отображение ключ→профиль
// осталось прежним, поэтому Applied не должен обещать применённые profiles.
func TestReloadRevertsProfilesWithTransport(t *testing.T) {
	var dials int32
	oldProfiles := map[string]*config.Profile{"reader": {Deny: []string{"danger-zone"}}}
	m := testManager(&config.Config{
		Servers: []*config.Server{stdio("alpha")},
		Transport: &config.HTTPTransport{
			Type: "http", AuthToken: "old-token", Host: "127.0.0.1",
			KeyProfiles: map[string]string{"fp1": "reader"},
		},
		Profiles: oldProfiles,
	}, &dials, 0)
	defer m.Close()

	res := m.Reload(&config.Config{
		Servers:   []*config.Server{stdio("alpha")},
		Transport: &config.HTTPTransport{Type: "http", AuthToken: "new-token", Host: "0.0.0.0"},
		Profiles:  map[string]*config.Profile{"reader": {}},
	})
	if len(res.RestartNeeded) == 0 {
		t.Fatal("restartNeeded пуст: смена адреса без перезапуска не применяется")
	}
	for _, name := range res.Applied {
		if name == "profiles" {
			t.Fatalf("applied = %v: profiles применены при откате транспорта", res.Applied)
		}
	}
	cfg := m.config()
	if !reflect.DeepEqual(cfg.Profiles, oldProfiles) {
		t.Fatalf("таблица профилей применена при откате транспорта: %+v", cfg.Profiles)
	}
	if cfg.Transport.KeyProfiles["fp1"] != "reader" {
		t.Fatalf("отображение ключ→профиль потеряно: %v", cfg.Transport.KeyProfiles)
	}
}

// Отброшенная запись без вызовов в полёте закрывается без окна closeWait и без
// kill посреди работы: сессию гасит горутина закрытия, вызов получает errRetired.
func TestReloadDroppedEntryClosesWhenIdle(t *testing.T) {
	var dials int32
	m := testManager(reloadCfg(stdio("alpha")), &dials, 0)
	defer m.Close()
	stale := m.find("alpha")
	if _, err := stale.conn.session(context.Background(), m.dialFor(stale.server()), connectDeadline(stale.server())); err != nil {
		t.Fatalf("connect: %v", err)
	}
	if sessionOf(stale) == nil {
		t.Fatal("сессия до reload не поднята")
	}

	if res := m.Reload(reloadCfg()); len(res.Applied) != 1 || res.Applied[0] != "removed:alpha" {
		t.Fatalf("applied = %v", res.Applied)
	}
	m.closing.Wait()
	if sessionOf(stale) != nil {
		t.Fatal("старая сессия осталась в conn")
	}
	if _, err := m.callTool(context.Background(), stale, &mcp.CallToolParams{Name: "echo"}); !errors.Is(err, errRetired) {
		t.Fatalf("вызов на отброшенной записи: %v, want errRetired", err)
	}
}

// Отключение клиента после старта инструмента не обрывает вызов: инструмент
// доходит до своего конца, ответ возвращается, а исход пишется в jsonl-журнал,
// хотя клиента уже нет.
func TestStartedCallSurvivesDisconnect(t *testing.T) {
	started := make(chan struct{})
	cancelled := make(chan struct{}, 1)
	release := make(chan struct{})
	var ran atomic.Int32
	var once sync.Once
	slow := func(ctx context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		ran.Add(1)
		once.Do(func() { close(started) })
		select {
		case <-release:
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "готово"}}}, nil
		case <-ctx.Done():
			cancelled <- struct{}{}
			return nil, ctx.Err()
		}
	}

	dir := t.TempDir()
	hist, err := stats.OpenHistory(dir, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("OpenHistory: %v", err)
	}
	defer hist.Close()
	rec := stats.NewRecorder("test", 0)
	rec.SetHistory(hist)

	m := New(reloadCfg(stdio("alpha")), "test", nil)
	m.Stats = rec
	defer m.Close()
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) {
		srv := mcp.NewServer(&mcp.Implementation{Name: "downstream", Version: "test"}, nil)
		srv.AddTool(&mcp.Tool{Name: "slow", InputSchema: objectSchema(map[string]any{})}, slow)
		st, ct := mcp.NewInMemoryTransports()
		if _, err := srv.Connect(context.Background(), st, nil); err != nil {
			return nil, err
		}
		return mcp.NewClient(&mcp.Implementation{Name: "mcprig", Version: "test"}, nil).Connect(ctx, ct, nil)
	}

	e := m.find("alpha")
	ctx, cancel := context.WithCancel(context.Background())
	type outcome struct {
		res *mcp.CallToolResult
		err error
	}
	done := make(chan outcome, 1)
	go func() {
		res, err := m.callWithRetry(ctx, "test-client", e, "slow", nil)
		done <- outcome{res, err}
	}()
	<-started

	cancel()
	select {
	case <-cancelled:
		t.Fatal("отключение клиента отменило начатый вызов")
	case <-time.After(200 * time.Millisecond):
	}
	if got := ran.Load(); got != 1 {
		t.Fatalf("инструмент запускался %d раз, want 1", got)
	}

	close(release)
	select {
	case got := <-done:
		if got.err != nil {
			t.Fatalf("вызов вернул ошибку: %v", got.err)
		}
		if text := resultText(t, got.res); text != "готово" {
			t.Fatalf("ответ = %q, want готово", text)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("вызов не завершился после отключения клиента")
	}
	if got := ran.Load(); got != 1 {
		t.Fatalf("инструмент запускался %d раз, want 1", got)
	}

	if err := hist.Close(); err != nil {
		t.Fatalf("Close history: %v", err)
	}
	lines := rawHistory(t, dir)
	if len(lines) != 1 {
		t.Fatalf("записей в журнале %d, want 1: %+v", len(lines), lines)
	}
	if lines[0].Server != "alpha" || lines[0].Tool != "slow" || lines[0].Failed {
		t.Fatalf("запись журнала = %+v", lines[0])
	}
}

// Начатый вызов, оборвавшийся на транспорте без ответа, всё равно попадает в
// журнал: клиент мог уйти, а исход обязан остаться. Несостоявшийся dial и
// протокольный отказ счётчиков не заводят.
func TestStartedCallFailureIsJournaled(t *testing.T) {
	started := make(chan struct{})
	var once sync.Once
	slow := func(ctx context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		once.Do(func() { close(started) })
		<-ctx.Done()
		return nil, ctx.Err()
	}

	dir := t.TempDir()
	hist, err := stats.OpenHistory(dir, slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("OpenHistory: %v", err)
	}
	defer hist.Close()
	rec := stats.NewRecorder("test", 0)
	rec.SetHistory(hist)

	m := New(reloadCfg(stdio("alpha")), "test", nil)
	m.Stats = rec
	defer m.Close()
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) {
		srv := mcp.NewServer(&mcp.Implementation{Name: "downstream", Version: "test"}, nil)
		srv.AddTool(&mcp.Tool{Name: "slow", InputSchema: objectSchema(map[string]any{})}, slow)
		st, ct := mcp.NewInMemoryTransports()
		if _, err := srv.Connect(context.Background(), st, nil); err != nil {
			return nil, err
		}
		return mcp.NewClient(&mcp.Implementation{Name: "mcprig", Version: "test"}, nil).Connect(ctx, ct, nil)
	}

	e := m.find("alpha")
	// Клиент уходит, а вызов уже начат: он живёт до собственного дедлайна и
	// обрывается на нём, без ответа. Исход обязан попасть в журнал.
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := m.callWithRetry(ctx, "test-client", e, "slow", nil)
		done <- err
	}()
	<-started
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("ошибка = %v, want context.DeadlineExceeded", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("вызов не дошёл до своего дедлайна")
	}

	if err := hist.Close(); err != nil {
		t.Fatalf("Close history: %v", err)
	}
	lines := rawHistory(t, dir)
	if len(lines) != 1 {
		t.Fatalf("записей в журнале %d, want 1: %+v", len(lines), lines)
	}
	if !lines[0].Failed || lines[0].Tool != "slow" {
		t.Fatalf("запись журнала = %+v", lines[0])
	}
}

// Отключение клиента до старта инструмента отменяет вызов: несостоявшееся
// подключение — это ещё не начатая работа.
func TestClientDisconnectBeforeStartCancels(t *testing.T) {
	m := New(reloadCfg(stdio("alpha")), "test", nil)
	defer m.Close()
	dialing := make(chan struct{})
	var dials int32
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) {
		atomic.AddInt32(&dials, 1)
		close(dialing)
		<-ctx.Done()
		return nil, ctx.Err()
	}
	e := m.find("alpha")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := m.callTool(ctx, e, &mcp.CallToolParams{Name: "slow"})
		done <- err
	}()
	<-dialing
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("ошибка = %v, want context.Canceled", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("вызов не отменился до старта")
	}
	if sessionOf(e) != nil {
		t.Fatal("до старта инструмента сессия не должна появиться")
	}
	if got := atomic.LoadInt32(&dials); got != 1 {
		t.Fatalf("подключений %d, want 1", got)
	}
}

// Перезагрузка не обрывает начатый вызов: он доходит до своего конца, а сессия
// отброшенной записи закрывается после него. Сам Reload начатый вызов не ждёт.
func TestReloadWithStartedCallClosesAfterIt(t *testing.T) {
	started := make(chan struct{})
	cancelled := make(chan struct{}, 1)
	release := make(chan struct{})
	var once sync.Once
	slow := func(ctx context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		once.Do(func() { close(started) })
		select {
		case <-release:
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "готово"}}}, nil
		case <-ctx.Done():
			cancelled <- struct{}{}
			return nil, ctx.Err()
		}
	}
	m := New(reloadCfg(stdio("alpha")), "test", nil)
	defer m.Close()
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) {
		srv := mcp.NewServer(&mcp.Implementation{Name: "downstream", Version: "test"}, nil)
		srv.AddTool(&mcp.Tool{Name: "slow", InputSchema: objectSchema(map[string]any{})}, slow)
		st, ct := mcp.NewInMemoryTransports()
		if _, err := srv.Connect(context.Background(), st, nil); err != nil {
			return nil, err
		}
		return mcp.NewClient(&mcp.Implementation{Name: "mcprig", Version: "test"}, nil).Connect(ctx, ct, nil)
	}
	e := m.find("alpha")
	type outcome struct {
		res *mcp.CallToolResult
		err error
	}
	done := make(chan outcome, 1)
	go func() {
		res, err := m.callTool(context.Background(), e, &mcp.CallToolParams{Name: "slow"})
		done <- outcome{res, err}
	}()
	<-started

	begin := time.Now()
	if res := m.Reload(reloadCfg()); len(res.Applied) != 1 || res.Applied[0] != "removed:alpha" {
		t.Fatalf("applied = %v", res.Applied)
	}
	if waited := time.Since(begin); waited > time.Second {
		t.Fatalf("Reload ждал начатый вызов %s", waited)
	}
	select {
	case <-cancelled:
		t.Fatal("Reload оборвал начатый вызов")
	case <-time.After(200 * time.Millisecond):
	}
	if sessionOf(e) == nil {
		t.Fatal("сессия закрыта посреди начатого вызова")
	}

	close(release)
	select {
	case got := <-done:
		if got.err != nil {
			t.Fatalf("вызов вернул ошибку: %v", got.err)
		}
		if text := resultText(t, got.res); text != "готово" {
			t.Fatalf("ответ = %q", text)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("вызов не завершился после перезагрузки")
	}
	waitSessionGone(t, e)
	if _, err := m.callTool(context.Background(), e, &mcp.CallToolParams{Name: "slow"}); !errors.Is(err, errRetired) {
		t.Fatalf("вызов на отброшенной записи: %v, want errRetired", err)
	}
}

// Один отключившийся вызывающий не рвёт подключение, которое ждёт другой;
// уходит последний — попытка отменяется сразу, не дожидаясь дедлайна.
func TestConnectCanceledWhenLastWaiterLeaves(t *testing.T) {
	entered := make(chan struct{})
	aborted := make(chan struct{})
	var once sync.Once
	m := New(reloadCfg(stdio("alpha")), "test", nil)
	defer m.Close()
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) {
		once.Do(func() { close(entered) })
		<-ctx.Done()
		close(aborted)
		return nil, ctx.Err()
	}
	e := m.find("alpha")
	waiters := func(want int) {
		t.Helper()
		deadline := time.Now().Add(time.Second)
		for {
			e.conn.mu.Lock()
			got := 0
			if a := e.conn.try; a != nil {
				got = a.waiters
			}
			e.conn.mu.Unlock()
			if got == want {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("ожидающих подключение %d, want %d", got, want)
			}
			time.Sleep(time.Millisecond)
		}
	}

	ctx1, cancel1 := context.WithCancel(context.Background())
	first := make(chan error, 1)
	go func() {
		_, err := m.callTool(ctx1, e, &mcp.CallToolParams{Name: "echo"})
		first <- err
	}()
	<-entered

	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	second := make(chan error, 1)
	go func() {
		_, err := m.callTool(ctx2, e, &mcp.CallToolParams{Name: "echo"})
		second <- err
	}()
	waiters(2)

	cancel1()
	if err := <-first; !errors.Is(err, context.Canceled) {
		t.Fatalf("первый вызывающий: %v, want context.Canceled", err)
	}
	waiters(1)
	select {
	case <-aborted:
		t.Fatal("обрыв одного вызывающего отменил общее подключение")
	default:
	}

	cancel2()
	if err := <-second; !errors.Is(err, context.Canceled) {
		t.Fatalf("второй вызывающий: %v, want context.Canceled", err)
	}
	select {
	case <-aborted:
	case <-time.After(time.Second):
		t.Fatal("последний вызывающий не отменил подключение")
	}
}

// waitSessionGone ждёт, пока закроется сессия отброшенной записи: её гасит
// горутина закрытия, а не сам Reload.
func waitSessionGone(t *testing.T, e *entry) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for sessionOf(e) != nil {
		if time.Now().After(deadline) {
			t.Fatal("сессия отброшенной записи не закрылась после вызова")
		}
		time.Sleep(time.Millisecond)
	}
}

// historyLine — строка raw-YYYY-MM-DD.jsonl, которую проверяет тест.
type historyLine struct {
	Server string `json:"server"`
	Tool   string `json:"tool"`
	Failed bool   `json:"failed"`
	Err    string `json:"err"`
}

// rawHistory читает все строки jsonl-журнала набора.
func rawHistory(t *testing.T, dir string) []historyLine {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join(dir, "raw-*.jsonl"))
	if err != nil {
		t.Fatalf("glob journal: %v", err)
	}
	var out []historyLine
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read journal: %v", err)
		}
		for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
			if line == "" {
				continue
			}
			var l historyLine
			if err := json.Unmarshal([]byte(line), &l); err != nil {
				t.Fatalf("jsonl: %v (%q)", err, line)
			}
			out = append(out, l)
		}
	}
	return out
}
