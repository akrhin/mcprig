package mcpserver

// Карантин дескрипторов: первое появление инструмента одобряется само, смена
// дескриптора у одобренного — стоп до одобрения человеком. Смена версии здесь
// — перезапуск набора: новый процесс видит новый дескриптор, а файл карантина
// переживает перезапуск.

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/toollock"
)

// descriptorUpstream — in-memory апстрим с одним инструментом echo, описание
// которого и есть версия дескриптора; ping не меняется и служит соседом.
func descriptorUpstream(ctx context.Context, version string) (*mcp.ClientSession, error) {
	s := mcp.NewServer(&mcp.Implementation{Name: "downstream", Version: "test"}, nil)
	for _, name := range []string{"echo", "ping"} {
		description := ""
		if name == "echo" {
			description = version
		}
		s.AddTool(&mcp.Tool{
			Name:        name,
			Description: description,
			InputSchema: objectSchema(map[string]any{"text": map[string]any{"type": "string"}}),
		}, func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{
				Text: name + ":" + string(req.Params.Arguments),
			}}}, nil
		})
	}
	st, ct := mcp.NewInMemoryTransports()
	if _, err := s.Connect(context.Background(), st, nil); err != nil {
		return nil, err
	}
	return mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil).Connect(context.Background(), ct, nil)
}

// descriptorManager — менеджер одного сервера alpha с заданной версией
// дескриптора и общим файлом карантина.
func descriptorManager(t *testing.T, version, lockPath string) *Manager {
	t.Helper()
	m := New(&config.Config{Servers: []*config.Server{stdio("alpha")}}, "test", nil)
	m.LockPath = lockPath
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) {
		return descriptorUpstream(ctx, version)
	}
	t.Cleanup(func() { _ = m.Close() })
	return m
}

func lockPath(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "tools.lock.json")
}

// catalog заполняет кэш инструментов и возвращает разобранный ответ. Один
// сервер — ответ плоским списком, как его отдаёт list_commands.
func catalog(t *testing.T, cs *mcp.ClientSession) []commandInfo {
	t.Helper()
	var out []commandInfo
	if err := json.Unmarshal([]byte(resultText(t, call(t, cs, "list_commands", map[string]any{"server": "alpha"}))), &out); err != nil {
		t.Fatalf("list_commands: %v", err)
	}
	return out
}

func invoke(t *testing.T, cs *mcp.ClientSession, tool string) *mcp.CallToolResult {
	t.Helper()
	return call(t, cs, "invoke_command", map[string]any{
		"server": "alpha", "command_name": tool, "parameters": map[string]any{"text": "hi"},
	})
}

// Первое появление инструмента — первое доверие: вызов идёт сразу, а в файле
// остаётся запись auto, чтобы следующее изменение уже требовало человека.
func TestFirstSightIsAutoApproved(t *testing.T) {
	lock := lockPath(t)
	m := descriptorManager(t, "v1", lock)
	cs := clientFor(t, m.Server())
	catalog(t, cs)

	if res := invoke(t, cs, "echo"); res.IsError {
		t.Fatalf("новый инструмент отбит: %s", resultText(t, res))
	}
	entry, ok := toollock.Read(lock).Tools["alpha/echo"]
	if !ok || entry.Hash == "" || entry.ApprovedBy != "auto" {
		t.Fatalf("нет автоодобрения: %+v", entry)
	}
}

// Одобрили v1, каталог вернул v2 — вызов отбит до одобрения, и текст называет
// команду, которая снимает стоп.
func TestChangedDescriptorBlocksInvoke(t *testing.T) {
	t.Setenv("MCPRIG_SET", "main")
	lock := lockPath(t)
	first := descriptorManager(t, "v1", lock)
	cs := clientFor(t, first.Server())
	catalog(t, cs)
	if res := invoke(t, cs, "echo"); res.IsError {
		t.Fatalf("v1 отбит: %s", resultText(t, res))
	}

	second := descriptorManager(t, "v2", lock)
	cs2 := clientFor(t, second.Server())
	catalog(t, cs2)
	res := invoke(t, cs2, "echo")
	if !res.IsError {
		t.Fatalf("изменившийся инструмент выполнен: %s", resultText(t, res))
	}
	text := resultText(t, res)
	for _, want := range []string{"🚫 Инструмент изменился: alpha/echo", "mcprig approve --set main alpha/echo"} {
		if !strings.Contains(text, want) {
			t.Fatalf("в отказе нет %q: %s", want, text)
		}
	}
	// Сосед не тронут: карантин точечный, а не на сервер целиком.
	if res := invoke(t, cs2, "ping"); res.IsError {
		t.Fatalf("неизменившийся сосед отбит: %s", resultText(t, res))
	}
}

// Одобрение снимает стоп: панель пишет тот же файл, что читает прокси.
func TestApproveAllowsChangedTool(t *testing.T) {
	lock := lockPath(t)
	first := descriptorManager(t, "v1", lock)
	catalog(t, clientFor(t, first.Server()))

	second := descriptorManager(t, "v2", lock)
	cs := clientFor(t, second.Server())
	catalog(t, cs)
	if !invoke(t, cs, "echo").IsError {
		t.Fatal("каталог v2 не попал под карантин")
	}

	state := toollock.Read(lock)
	entry, ok := toollock.Approve(state.Tools["alpha/echo"], "panel", "2026-11-15T00:00:00Z")
	if !ok {
		t.Fatalf("одобрять нечего: %+v", state.Tools["alpha/echo"])
	}
	state.Tools["alpha/echo"] = entry
	if err := toollock.Write(lock, state); err != nil {
		t.Fatalf("запись одобрения: %v", err)
	}

	if res := invoke(t, cs, "echo"); res.IsError {
		t.Fatalf("после одобрения вызов отбит: %s", resultText(t, res))
	}
	if got := toollock.Read(lock).Tools["alpha/echo"]; got.Seen != "" || got.ApprovedBy != "panel" {
		t.Fatalf("одобрение не сохранилось: %+v", got)
	}
}

// Карантин живёт на диске: третий запуск видит его без новых одобрений.
func TestLockFilePersistsAcrossRestart(t *testing.T) {
	lock := lockPath(t)
	catalog(t, clientFor(t, descriptorManager(t, "v1", lock).Server()))

	for i := 0; i < 2; i++ {
		cs := clientFor(t, descriptorManager(t, "v2", lock).Server())
		catalog(t, cs)
		if res := invoke(t, cs, "echo"); !res.IsError {
			t.Fatalf("запуск %d: карантин потерян", i+2)
		}
	}
}

// Один изменившийся инструмент не тянет за собой соседей по пачке.
func TestInvokeManyBlocksQuarantined(t *testing.T) {
	lock := lockPath(t)
	catalog(t, clientFor(t, descriptorManager(t, "v1", lock).Server()))

	cs := clientFor(t, descriptorManager(t, "v2", lock).Server())
	catalog(t, cs)
	res := call(t, cs, "invoke_many", map[string]any{"calls": []any{
		echoCall("alpha", "bad", 0),
		map[string]any{"server": "alpha", "command_name": "ping", "parameters": map[string]any{"text": "ok"}},
	}})
	if res.IsError {
		t.Fatalf("веер упал целиком: %s", resultText(t, res))
	}
	out := manyAnswers(t, res)
	if out[0].OK || !strings.Contains(out[0].Error, "изменился") {
		t.Fatalf("карантин не отбил вызов: %+v", out[0])
	}
	if !out[1].OK {
		t.Fatalf("сосед отбит: %+v", out[1])
	}
}

// list_commands показывает изменившийся инструмент, а не прячет его: клиент
// видит, что инструмент есть и почему он ждёт одобрения.
func TestListShowsChanged(t *testing.T) {
	lock := lockPath(t)
	catalog(t, clientFor(t, descriptorManager(t, "v1", lock).Server()))

	cmds := catalog(t, clientFor(t, descriptorManager(t, "v2", lock).Server()))
	byName := map[string]commandInfo{}
	for _, cmd := range cmds {
		byName[cmd.Name] = cmd
	}
	if !byName["echo"].Changed {
		t.Fatalf("echo без пометки: %+v", byName["echo"])
	}
	if byName["ping"].Changed {
		t.Fatalf("ping помечен зря: %+v", byName["ping"])
	}
}

// twoServerManager — alpha и beta в одном менеджере: refresh одного не должен
// трогать кэш другого.
func twoServerManager(t *testing.T, version, lock string) *Manager {
	t.Helper()
	m := New(&config.Config{Servers: []*config.Server{stdio("alpha"), stdio("beta")}}, "test", nil)
	m.LockPath = lock
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) {
		return descriptorUpstream(ctx, version)
	}
	t.Cleanup(func() { _ = m.Close() })
	return m
}

// refresh одного сервера чистит только его кэш. Раньше он чистил все, и вызов
// соседа шёл мимо карантина: сверять дескриптор было не с чем.
func TestRefreshLeavesOtherServerCache(t *testing.T) {
	lock := lockPath(t)
	catalogBoth := func(m *Manager) {
		t.Helper()
		for _, name := range []string{"alpha", "beta"} {
			if _, err := m.commandsOf(context.Background(), name); err != nil {
				t.Fatalf("каталог %s: %v", name, err)
			}
		}
	}
	catalogBoth(twoServerManager(t, "v1", lock))

	m := twoServerManager(t, "v2", lock)
	cs := clientFor(t, m.Server())
	catalogBoth(m)
	call(t, cs, "list_commands", map[string]any{"server": "alpha", "refresh": true})

	if m.find("beta").cachedTools() == nil {
		t.Fatal("refresh alpha опустошил кэш beta — карантин проверять не по чему")
	}
	// И собственный сервер после refresh по-прежнему под карантином.
	if res := call(t, cs, "invoke_command", map[string]any{
		"server": "alpha", "command_name": "echo", "parameters": map[string]any{"text": "hi"},
	}); !res.IsError {
		t.Fatalf("после refresh изменившийся инструмент выполнен: %s", resultText(t, res))
	}
}

// Пустой кэш каталога не открывает обход: первый же вызов после старта набора
// обязан сверить дескриптор, иначе карантин обходится перезапуском.
func TestQuarantineHoldsWithoutCatalog(t *testing.T) {
	lock := lockPath(t)
	catalog(t, clientFor(t, descriptorManager(t, "v1", lock).Server()))

	// Каталог не запрашивается: кэш пуст, как сразу после старта набора.
	cs := clientFor(t, descriptorManager(t, "v2", lock).Server())
	res := invoke(t, cs, "echo")
	if !res.IsError {
		t.Fatalf("карантин обойдён пустым кэшем: %s", resultText(t, res))
	}
	if text := resultText(t, res); !strings.Contains(text, "изменился: alpha/echo") {
		t.Fatalf("отказ без пометки о смене: %s", text)
	}
}

// Каталог не прочитан (апстрим лежит) — вызов не идёт: сверить дескриптор
// нечем, и «наверное, всё в порядке» здесь недопустимо.
func TestQuarantineFailsClosedWhenCatalogUnavailable(t *testing.T) {
	m := New(&config.Config{Servers: []*config.Server{stdio("alpha")}}, "test", nil)
	m.LockPath = lockPath(t)
	m.dial = func(context.Context, *config.Server) (*mcp.ClientSession, error) {
		return nil, errors.New("апстрим недоступен")
	}
	t.Cleanup(func() { _ = m.Close() })

	res := invoke(t, clientFor(t, m.Server()), "echo")
	if !res.IsError {
		t.Fatalf("вызов пошёл без каталога: %s", resultText(t, res))
	}
	if text := resultText(t, res); !strings.Contains(text, "карантин: каталог") {
		t.Fatalf("отказ не назвал карантин: %s", text)
	}
}

// v1 → v2 → v1: пометка о смене снимается, когда дескриптор вернулся к
// одобренному. Иначе --all одобрил бы хэш v2 и запер рабочий v1.
func TestSeenClearsWhenDescriptorReverts(t *testing.T) {
	lock := lockPath(t)
	catalog(t, clientFor(t, descriptorManager(t, "v1", lock).Server()))
	catalog(t, clientFor(t, descriptorManager(t, "v2", lock).Server()))
	if entry := toollock.Read(lock).Tools["alpha/echo"]; entry.Seen == "" {
		t.Fatalf("смена v2 не замечена: %+v", entry)
	}

	cs := clientFor(t, descriptorManager(t, "v1", lock).Server())
	catalog(t, cs)
	entry := toollock.Read(lock).Tools["alpha/echo"]
	if entry.Seen != "" {
		t.Fatalf("пометка о смене осталась после отката: %+v", entry)
	}
	if _, ok := toollock.Approve(entry, "panel", "2026-11-15T00:00:00Z"); ok {
		t.Fatal("одобрять нечего: дескриптор совпадает с одобренным")
	}
	if res := invoke(t, cs, "echo"); res.IsError {
		t.Fatalf("рабочий v1 заперт: %s", resultText(t, res))
	}
}

// Файл одобрений не читается (на его месте каталог) — вызов не идёт: состояние
// карантина неизвестно, и тихо разрешать его нельзя.
func TestQuarantineFailsClosedOnUnreadableLock(t *testing.T) {
	lock := filepath.Join(t.TempDir(), "tools.lock.json")
	if err := os.Mkdir(lock, 0o700); err != nil {
		t.Fatalf("каталог вместо файла: %v", err)
	}
	cs := clientFor(t, descriptorManager(t, "v1", lock).Server())
	catalog(t, cs)

	res := invoke(t, cs, "echo")
	if !res.IsError {
		t.Fatalf("вызов прошёл при нечитаемом файле: %s", resultText(t, res))
	}
	if text := resultText(t, res); !strings.Contains(text, "не прочитан") {
		t.Fatalf("отказ не назвал причину: %s", text)
	}
}

// denyWrite отнимает у каталога право записи и отвечает, вышло ли это: под
// root права не мешают, и сбой записи так не смоделировать.
func denyWrite(t *testing.T, dir string) bool {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX-only: chmod каталога не запрещает запись на Windows")
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatalf("запрет записи: %v", err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	probe := filepath.Join(dir, ".write-probe")
	err := os.WriteFile(probe, []byte("x"), 0o600)
	if err == nil {
		_ = os.Remove(probe)
		return false
	}
	return true
}

// Запись файла не удалась — вызов не идёт: одобрение нового инструмента в файл
// не попало, и решать по устаревшему карантину нельзя.
func TestQuarantineFailsClosedOnWriteError(t *testing.T) {
	dir := t.TempDir()
	lock := filepath.Join(dir, "tools.lock.json")
	if err := toollock.Write(lock, toollock.File{Tools: map[string]toollock.Entry{}}); err != nil {
		t.Fatalf("подготовка файла: %v", err)
	}
	if !denyWrite(t, dir) {
		t.Skip("каталог пишется даже без права записи (тесты под root): сбой записи не смоделировать")
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	cs := clientFor(t, descriptorManager(t, "v1", lock).Server())
	catalog(t, cs) // observe не открыл <lock>.lock: запись не состоялась

	res := invoke(t, cs, "echo")
	if !res.IsError {
		t.Fatalf("вызов прошёл при неудавшейся записи: %s", resultText(t, res))
	}
	if text := resultText(t, res); !strings.Contains(text, "не обновлён") {
		t.Fatalf("отказ не назвал причину: %s", text)
	}
}

// Сбой записи — не приговор: следующий обход каталога, когда файл снова
// пишется, снимает запрет без перезапуска процесса. Иначе одна неудачная
// запись запирала бы все вызовы набора до рестарта.
func TestQuarantineRecoversAfterWriteError(t *testing.T) {
	dir := t.TempDir()
	lock := filepath.Join(dir, "tools.lock.json")
	if err := toollock.Write(lock, toollock.File{Tools: map[string]toollock.Entry{}}); err != nil {
		t.Fatalf("подготовка файла: %v", err)
	}
	if !denyWrite(t, dir) {
		t.Skip("каталог пишется даже без права записи (тесты под root): сбой записи не смоделировать")
	}

	cs := clientFor(t, descriptorManager(t, "v1", lock).Server())
	catalog(t, cs)
	if res := invoke(t, cs, "echo"); !res.IsError {
		t.Fatalf("вызов прошёл при неудавшейся записи: %s", resultText(t, res))
	}

	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatalf("возврат записи: %v", err)
	}
	// Новое соединение: обход каталога у уже подключённого клиента кэширован,
	// и второй catalog по тому же клиенту observe не вызовет.
	cs2 := clientFor(t, descriptorManager(t, "v1", lock).Server())
	catalog(t, cs2)
	if res := invoke(t, cs2, "echo"); res.IsError {
		t.Fatalf("запрет не снялся после успешной записи: %s", resultText(t, res))
	}
}

// Битый файл блокировок — отказ, а не повод одобрить всё заново: карантин не
// ручается за дескрипторы, лог называет причину, файл остаётся как был.
func TestQuarantineCorruptLockIsRefusal(t *testing.T) {
	dir := t.TempDir()
	lock := filepath.Join(dir, "tools.lock.json")
	const garbage = "{не json"
	if err := os.WriteFile(lock, []byte(garbage), 0o600); err != nil {
		t.Fatalf("подготовка файла: %v", err)
	}
	var log strings.Builder
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })

	cs := clientFor(t, descriptorManager(t, "v1", lock).Server())
	catalog(t, cs)

	res := invoke(t, cs, "echo")
	if !res.IsError {
		t.Fatalf("вызов прошёл с битым файлом блокировок: %s", resultText(t, res))
	}
	if text := resultText(t, res); !strings.Contains(text, "не прочитан") {
		t.Fatalf("отказ не назвал причину: %s", text)
	}
	if !strings.Contains(log.String(), "tools.lock.json") {
		t.Fatalf("лог молчит о битом файле: %q", log.String())
	}
	raw, err := os.ReadFile(lock)
	if err != nil {
		t.Fatalf("файл: %v", err)
	}
	if string(raw) != garbage {
		t.Fatalf("битый файл переписан: %q", raw)
	}
}

// Карантин не читает tools.lock.json на каждый вызов: повтор с теми же mtime и
// size отвечает по кэшу, изменение файла его перечитывает, а сбой чтения —
// отказ, а не проигрывание старых одобрений.
func TestQuarantineCachesLockByMtimeSize(t *testing.T) {
	m := New(&config.Config{}, "test", nil)
	defer m.Close()
	m.LockPath = filepath.Join(t.TempDir(), "tools.lock.json")
	tool := &mcp.Tool{Name: "echo", InputSchema: objectSchema(map[string]any{
		"text": map[string]any{"type": "string"},
	})}
	approved := toollock.Hash(tool)

	reads := 0
	old := readLockFile
	readLockFile = func(path string) (toollock.File, error) {
		reads++
		return old(path)
	}
	t.Cleanup(func() { readLockFile = old })

	write := func(hash string) {
		t.Helper()
		if err := toollock.Write(m.LockPath, toollock.File{Tools: map[string]toollock.Entry{
			"alpha/echo": {Hash: hash, ApprovedAt: "2026-12-08T00:00:00Z", ApprovedBy: "test"},
		}}); err != nil {
			t.Fatalf("запись файла: %v", err)
		}
	}

	write(approved)
	if msg, blocked := m.quarantine("alpha", tool); blocked {
		t.Fatalf("одобренный инструмент отбит: %s", msg)
	}
	if reads != 1 {
		t.Fatalf("первое чтение: %d, want 1", reads)
	}
	if msg, blocked := m.quarantine("alpha", tool); blocked {
		t.Fatalf("повтор из кэша отбит: %s", msg)
	}
	if reads != 1 {
		t.Fatalf("повторный вызов перечитал файл: %d чтений, want 1 (кэш)", reads)
	}

	// Файл стал нечитаемым, mtime/size те же: старый кэш не отдаётся.
	t.Run("unreadable lock file", func(t *testing.T) {
		requirePOSIX(t, "chmod 000 не запрещает чтение файла на Windows")
		if err := os.Chmod(m.LockPath, 0o000); err != nil {
			t.Fatalf("снятие прав на чтение: %v", err)
		}
		if fh, err := os.Open(m.LockPath); err == nil {
			// root читает файл без прав: сбой чтения так не смоделировать.
			_ = fh.Close()
			if err := os.Chmod(m.LockPath, 0o600); err != nil {
				t.Fatalf("возврат прав: %v", err)
			}
		} else {
			if msg, blocked := m.quarantine("alpha", tool); !blocked || !strings.Contains(msg, "не прочитан") {
				t.Fatalf("нечитаемый файл не отбит: blocked=%v, msg=%q", blocked, msg)
			}
			if err := os.Chmod(m.LockPath, 0o600); err != nil {
				t.Fatalf("возврат прав: %v", err)
			}
			if msg, blocked := m.quarantine("alpha", tool); blocked {
				t.Fatalf("после возврата прав карантин не снялся: %s", msg)
			}
		}
	})

	// Тот же размер, другой mtime: кэш обязан перечитать файл.
	before := reads
	info, err := os.Stat(m.LockPath)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	later := info.ModTime().Add(time.Hour)
	if err := os.Chtimes(m.LockPath, later, later); err != nil {
		t.Fatalf("chtimes: %v", err)
	}
	if _, blocked := m.quarantine("alpha", tool); blocked {
		t.Fatal("файл с новым mtime отбит, хотя содержимое одобрено")
	}
	if reads != before+1 {
		t.Fatalf("смена mtime не перечитала файл: %d чтений, want %d", reads, before+1)
	}

	// Изменённый дескриптор в файле виден после перечитывания.
	write(strings.Repeat("0", len(approved)))
	if msg, blocked := m.quarantine("alpha", tool); !blocked {
		t.Fatalf("смена файла не инвалидировала кэш: %s", msg)
	}

	// Битый файл: чтение не удалось — отказ, старые одобрения не отдаются.
	if err := os.WriteFile(m.LockPath, []byte("{не json"), 0o600); err != nil {
		t.Fatalf("битый файл: %v", err)
	}
	msg, blocked := m.quarantine("alpha", tool)
	if !blocked || !strings.Contains(msg, "не прочитан") {
		t.Fatalf("битый файл: blocked=%v, msg=%q", blocked, msg)
	}

	// Ошибка чтения не закэширована: починенный файл снова одобряет.
	write(approved)
	if msg, blocked := m.quarantine("alpha", tool); blocked {
		t.Fatalf("после починки файла карантин не снялся: %s", msg)
	}
}

// Своя запись observe инвалидирует кэш, даже когда файл сохранил размер и
// mtime: без этого следующая проверка читала бы прежнее содержимое.
func TestObserveInvalidatesLockCacheSameMtimeSize(t *testing.T) {
	m := New(&config.Config{}, "test", nil)
	defer m.Close()
	m.LockPath = filepath.Join(t.TempDir(), "tools.lock.json")
	tool := &mcp.Tool{Name: "echo", InputSchema: objectSchema(map[string]any{
		"text": map[string]any{"type": "string"},
	})}
	approved := toollock.Hash(tool)

	reads := 0
	old := readLockFile
	readLockFile = func(path string) (toollock.File, error) {
		reads++
		return old(path)
	}
	t.Cleanup(func() { readLockFile = old })

	// Две версии одного размера: меняются только 64-символьные хэши.
	write := func(hash, seen string) {
		t.Helper()
		if err := toollock.Write(m.LockPath, toollock.File{Tools: map[string]toollock.Entry{
			"alpha/echo": {Hash: hash, Seen: seen, ApprovedAt: "2026-12-08T00:00:00Z", ApprovedBy: "test"},
		}}); err != nil {
			t.Fatalf("запись файла: %v", err)
		}
	}
	other := strings.Repeat("c", len(approved))
	write(approved, strings.Repeat("b", len(approved)))
	info, err := os.Stat(m.LockPath)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if msg, blocked := m.quarantine("alpha", tool); blocked {
		t.Fatalf("одобренный инструмент отбит: %s", msg)
	}
	if reads != 1 {
		t.Fatalf("первое чтение: %d, want 1", reads)
	}

	// Другое содержимое, тот же размер; mtime возвращён к исходному.
	write(other, approved)
	if err := os.Chtimes(m.LockPath, info.ModTime(), info.ModTime()); err != nil {
		t.Fatalf("chtimes: %v", err)
	}
	after, err := os.Stat(m.LockPath)
	if err != nil {
		t.Fatalf("stat после записи: %v", err)
	}
	if after.Size() != info.Size() || !after.ModTime().Equal(info.ModTime()) {
		t.Fatalf("ключ кэша изменился: size %d→%d, mtime %s→%s", info.Size(), after.Size(), info.ModTime(), after.ModTime())
	}
	// Ключ совпадает: без записи observe карантин ответил бы из кэша.
	if msg, blocked := m.quarantine("alpha", tool); blocked {
		t.Fatalf("кэш не совпал по mtime/size: %s", msg)
	}
	if reads != 1 {
		t.Fatalf("кэш перечитал файл до observe: %d", reads)
	}

	// observe с этим инструментом файл не меняет (Seen уже равен его хэшу),
	// но обязан сбросить кэш: следующая проверка увидит other и откажет.
	m.observe(newEntry(&config.Server{Name: "alpha"}), []*mcp.Tool{tool})
	if msg, blocked := m.quarantine("alpha", tool); !blocked {
		t.Fatalf("observe не инвалидировал кэш, вызов прошёл: %s", msg)
	}
	if reads != 2 {
		t.Fatalf("observe не инвалидировал кэш: %d чтений, want 2", reads)
	}
}

// Битый tools.lock.json не прячет ожидание: все инструменты каталога помечены
// изменившимися, иначе оператор видит «одобрять нечего» при уже отбитых вызовах.
func TestListCommandsCorruptLockMarksAllChanged(t *testing.T) {
	lock := lockPath(t)
	if err := os.WriteFile(lock, []byte("{не json"), 0o600); err != nil {
		t.Fatalf("подготовка файла: %v", err)
	}
	var log strings.Builder
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })

	cs := clientFor(t, descriptorManager(t, "v1", lock).Server())
	cmds := catalog(t, cs)
	if len(cmds) != 2 {
		t.Fatalf("каталог: %+v", cmds)
	}
	for _, cmd := range cmds {
		if !cmd.Changed {
			t.Fatalf("инструмент %s не помечен при битом локе: %+v", cmd.Name, cmd)
		}
	}
	if !strings.Contains(log.String(), "все инструменты помечены") {
		t.Fatalf("лог молчит о fail-closed пометке: %q", log.String())
	}
}

// Пропавший tools.lock.json не восстанавливается молча: дескрипторы
// одобряются как новые, и в лог уходит предупреждение.
func TestMissingLockWarnsAboutResetTrust(t *testing.T) {
	lock := lockPath(t)
	var log strings.Builder
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })

	cs := clientFor(t, descriptorManager(t, "v1", lock).Server())
	catalog(t, cs)
	if !strings.Contains(log.String(), "tools.lock.json отсутствует") {
		t.Fatalf("пропажа лока прошла молча: %q", log.String())
	}
	if entry := toollock.Read(lock).Tools["alpha/echo"]; entry.ApprovedBy != "auto" || entry.Hash == "" {
		t.Fatalf("файл не пересоздан как первое появление: %+v", entry)
	}
}

// Ушедший из каталога инструмент помечается stale, но запись остаётся:
// удаление снимало бы одобрение человека и ожидание проверки, а вернувшийся
// со сменённым дескриптором инструмент одобрялся бы сам. Счёт панели при этом
// идёт по живым парам. Составные ключи вложенных наборов и записи чужих
// серверов не трогаются.
func TestObserveMarksStaleAndKeepsTrust(t *testing.T) {
	lock := lockPath(t)
	m := descriptorManager(t, "v1", lock)
	e := newEntry(&config.Server{Name: "alpha"})
	tool := func(name, desc string) *mcp.Tool {
		return &mcp.Tool{Name: name, Description: desc, InputSchema: objectSchema(map[string]any{})}
	}
	const at = "2026-12-01T00:00:00Z"
	approved := tool("gone", "v1")
	if err := toollock.Write(lock, toollock.File{Tools: map[string]toollock.Entry{
		"alpha/gone":        {Hash: toollock.Hash(approved), ApprovedAt: at, ApprovedBy: "panel"},
		"alpha/pending":     {Hash: "old", Seen: "new", ApprovedAt: at, ApprovedBy: "auto"},
		"alpha/auto":        {Hash: "auto", ApprovedAt: at, ApprovedBy: "auto"},
		"alpha/serena/find": {Hash: "nested", ApprovedAt: at, ApprovedBy: "auto"},
		"beta/echo":         {Hash: "other", ApprovedAt: at, ApprovedBy: "auto"},
	}}); err != nil {
		t.Fatalf("подготовка лока: %v", err)
	}

	m.observe(e, []*mcp.Tool{tool("echo", "v1")})
	tools := toollock.Read(lock).Tools
	for _, key := range []string{"alpha/gone", "alpha/pending", "alpha/auto"} {
		if !tools[key].Stale {
			t.Fatalf("%s не помечен stale: %+v", key, tools[key])
		}
	}
	if tools["alpha/gone"].ApprovedBy != "panel" || tools["alpha/pending"].Seen != "new" {
		t.Fatalf("stale снял доверие: %+v", tools)
	}
	for _, key := range []string{"alpha/serena/find", "beta/echo", "alpha/echo"} {
		if tools[key].Stale {
			t.Fatalf("живая запись %s помечена stale: %+v", key, tools[key])
		}
	}

	// Инструмент вернулся с изменённым дескриптором: запись снова живая,
	// смена ждёт человека.
	changed := tool("gone", "v2")
	m.observe(e, []*mcp.Tool{changed})
	cur := toollock.Read(lock).Tools["alpha/gone"]
	if cur.Stale || cur.Hash != toollock.Hash(approved) || cur.Seen != toollock.Hash(changed) {
		t.Fatalf("возврат со сменой: %+v", cur)
	}
	if msg, blocked := m.quarantine("alpha", changed); !blocked {
		t.Fatalf("смена после возврата прошла без одобрения: %s", msg)
	}
}
