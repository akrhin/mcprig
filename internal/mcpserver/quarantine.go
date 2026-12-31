package mcpserver

// Карантин дескрипторов. Первое появление инструмента прокси доверяет сам
// (иначе карантин требовал бы одобрения на каждом новом сервере и его бы
// отключали), а вот смена дескриптора у уже одобренного инструмента значит,
// что подменили реализацию или обновили версию, — такой вызов ждёт человека.

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/toollock"
)

// lockCache — последнее удачное чтение tools.lock.json: карантин сверяет
// дескриптор на каждый вызов, а файл меняется редко. Ключ — mtime и size;
// ошибки не кэшируются, иначе нечитаемый файл подменялся бы старыми
// одобрениями вместо отказа.
type lockCache struct {
	valid bool
	mod   time.Time
	size  int64
	file  toollock.File
}

// warnMissingLock — пропавший файл выключает карантин: дескрипторы одобряются
// заново как первые. Это не повод молчать, иначе удаление файла становится
// молчаливым сбросом доверия.
func (m *Manager) warnMissingLock(server string, tools int) {
	if _, err := os.Stat(m.LockPath); errors.Is(err, fs.ErrNotExist) {
		slog.Warn("карантин: tools.lock.json отсутствует — дескрипторы сервера приняты как новые",
			"path", m.LockPath, "server", server, "tools", tools)
	}
}

// observe записывает дескрипторы, которых в файле ещё нет, и запоминает хэш
// изменившихся. Хэш изменившегося не становится одобренным: иначе карантин
// снимался бы сам при первом же list_commands.
func (m *Manager) observe(ctx context.Context, e *entry, tools []*mcp.Tool) error {
	if m.LockPath == "" || len(tools) == 0 {
		return nil
	}
	name := e.server().Name
	m.warnMissingLock(name, len(tools))
	live := make(map[string]bool, len(tools))
	for _, t := range tools {
		live[t.Name] = true
	}
	now := time.Now().UTC().Format(time.RFC3339)
	// Ошибка записи не рушит каталог, но и не проходит молча: пока файл не
	// записан, карантин не знает, что одобрено, и вызовы не идут (quarantine).
	// Запись пытается каждый следующий обход каталога: восстановленный файл
	// снимает запрет без перезапуска. m.lockMu не держим на время ожидания
	// чужого замка: иначе занятый файл останавливает чтение карантина у всех
	// вызовов; итог фиксируется под m.lockMu после UpdateContext.
	err := toollock.UpdateContext(ctx, m.LockPath, func(f *toollock.File) bool {
		dirty := false
		for _, t := range tools {
			key := toollock.Key(name, t.Name)
			hash := toollock.Hash(t)
			cur, seen := f.Tools[key]
			switch {
			case !seen:
				f.Tools[key] = toollock.Entry{Hash: hash, ApprovedAt: now, ApprovedBy: "auto"}
				dirty = true
			case cur.Hash == hash && cur.Seen != "":
				// Дескриптор вернулся к одобренному (человек откатил версию
				// сервера): пометка о смене снимается, иначе --all одобрил бы
				// хэш, которого больше нет, и запер рабочий инструмент.
				cur.Seen, cur.Stale = "", false
				f.Tools[key] = cur
				dirty = true
			case cur.Hash != hash && cur.Seen != hash:
				cur.Seen, cur.Stale = hash, false
				f.Tools[key] = cur
				dirty = true
			case cur.Stale:
				// Инструмент вернулся без изменений: запись снова живая.
				cur.Stale = false
				f.Tools[key] = cur
				dirty = true
			}
		}
		// Запись живёт парой server×tool, и панель показывает только живые
		// пары: ушедший из каталога инструмент помечается stale, но не
		// удаляется. Удаление снимало бы одобрение человека и ожидание
		// проверки, а вернувшийся со сменённым дескриптором инструмент
		// одобрялся бы сам — обход карантина двумя list_changed.
		// Составные ключи вложенных наборов (server/rest/tool) принадлежат
		// внутренним слоям и не трогаются.
		for key, cur := range f.Tools {
			server, tool := toollock.Split(key)
			if server != name || strings.Contains(tool, "/") || live[tool] || cur.Stale {
				continue
			}
			cur.Stale = true
			f.Tools[key] = cur
			dirty = true
		}
		return dirty
	})
	if err != nil && ctxAborted(ctx, err) {
		// Отмена или дедлайн вызывающего — не поломка файла: общий lockErr не
		// портим (другие вызовы не должны пострадать), а текущий вызов
		// получает ошибку и без обязательной записи не продолжается.
		slog.Warn("карантин: ожидание tools.lock.json прервано", "path", m.LockPath, "server", name, "err", err)
		return err
	}
	m.lockMu.Lock()
	if err != nil {
		// Битый файл и несостоявшаяся запись равно значат «одобрений нет»:
		// карантин не может ручаться ни за один дескриптор.
		slog.Error("карантин: tools.lock.json не обновлён — вызовы отклоняются", "path", m.LockPath, "server", name, "err", err)
	}
	m.lockErr = err
	// Своя же запись могла изменить файл: кэш обязан увидеть её на первом
	// вызове, не дожидаясь смены mtime.
	m.lockCache = lockCache{}
	m.lockMu.Unlock()
	return nil
}

// ctxAborted сообщает, что ошибка ожидания замка пришла от отмены, дедлайна
// контекста вызывающего или локального потолка ожидания (он тоже возвращает
// context.DeadlineExceeded), а не от поломки файла.
func ctxAborted(ctx context.Context, err error) bool {
	return ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

// observeNested approves a nested tool's first appearance in the outer lock,
// keyed root + "<rest>/<tool>" and hashed under that qualified name: without it
// the outer level never records nested descriptors, and a changed one would
// pass until the inner set noticed. Returns the descriptor named for the lock.
func (m *Manager) observeNested(ctx context.Context, e *entry, rest string, tool *mcp.Tool) (*mcp.Tool, error) {
	qualified := *tool
	qualified.Name = rest + "/" + tool.Name
	if m.LockPath == "" {
		return &qualified, nil
	}
	root := e.server().Name
	m.warnMissingLock(root, 1)
	key := toollock.Key(root, qualified.Name)
	hash := toollock.Hash(&qualified)
	now := time.Now().UTC().Format(time.RFC3339)
	err := toollock.UpdateContext(ctx, m.LockPath, func(f *toollock.File) bool {
		cur, seen := f.Tools[key]
		switch {
		case !seen:
			f.Tools[key] = toollock.Entry{Hash: hash, ApprovedAt: now, ApprovedBy: "auto"}
			return true
		case cur.Hash == hash && cur.Seen != "":
			// Дескриптор вернулся к одобренному: пометка о смене снимается.
			cur.Seen = ""
			f.Tools[key] = cur
			return true
		case cur.Hash != hash && cur.Seen != hash:
			cur.Seen = hash
			f.Tools[key] = cur
			return true
		}
		return false
	})
	if err != nil && ctxAborted(ctx, err) {
		slog.Warn("карантин: ожидание tools.lock.json прервано", "path", m.LockPath, "server", root, "tool", qualified.Name, "err", err)
		return nil, err
	}
	m.lockMu.Lock()
	if err != nil {
		// Та же сделка, что у observe: без записи карантин не ручается ни за
		// что, и вызов fail-closed отклоняется.
		slog.Error("карантин: tools.lock.json не обновлён — вложенный вызов отклонён", "path", m.LockPath, "server", root, "tool", qualified.Name, "err", err)
	}
	m.lockErr = err
	m.lockCache = lockCache{}
	m.lockMu.Unlock()
	return &qualified, nil
}

// lockFile returns the approved-descriptor record, re-reading the file only
// when its mtime or size changed. The file is opened on every call, so one that
// became unreadable is a refusal even when its mtime and size did not change;
// a failed read drops the cached copy instead of replaying old approvals.
func (m *Manager) lockFile() (toollock.File, error) {
	m.lockMu.Lock()
	defer m.lockMu.Unlock()
	fh, err := os.Open(m.LockPath)
	if err != nil {
		m.lockCache = lockCache{}
		return toollock.File{}, err
	}
	info, statErr := fh.Stat()
	_ = fh.Close()
	if statErr != nil {
		m.lockCache = lockCache{}
		return toollock.File{}, statErr
	}
	if !info.Mode().IsRegular() {
		// Каталог на месте файла ReadFile тоже не разберёт; проверяем до кэша,
		// чтобы mtime/size каталога не совпали с записью случайно.
		m.lockCache = lockCache{}
		return toollock.File{}, fmt.Errorf("tools.lock.json не обычный файл: %s", info.Mode())
	}
	if m.lockCache.valid && info.ModTime().Equal(m.lockCache.mod) && info.Size() == m.lockCache.size {
		return m.lockCache.file, nil
	}
	f, err := readLockFile(m.LockPath)
	if err != nil {
		m.lockCache = lockCache{}
		return f, err
	}
	m.lockCache = lockCache{valid: true, mod: info.ModTime(), size: info.Size(), file: f}
	return f, nil
}

// readLockFile — toollock.ReadFile через переменную: тест считает чтения и
// доказывает, что повторный вызов карантина обходится кэшем.
var readLockFile = toollock.ReadFile

// quarantine refuses a call whose tool descriptor no longer matches the
// approved hash. The descriptor comes from the server catalog; see toolForCall.
//
// Неизвестное состояние — отказ: файл, который не читается или не записался,
// не даёт отличить одобренный дескриптор от подменённого, а «наверное, всё в
// порядке» здесь означает обход карантина. Отсутствующий файл — не ошибка: у
// нового набора ещё нет записей, и первое появление одобряется само.
func (m *Manager) quarantine(serverName string, tool *mcp.Tool) (string, bool) {
	if m.LockPath == "" {
		return "", false
	}
	m.lockMu.Lock()
	writeErr := m.lockErr
	m.lockMu.Unlock()
	// Файл перечитывается только при смене mtime/size: вызов идёт в сеть за
	// десятки миллисекунд, и разбор записи на каждый вызов — лишняя работа.
	f, err := m.lockFile()
	switch {
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		slog.Error("карантин: tools.lock.json не прочитан — вызов отклонён", "path", m.LockPath, "err", err)
		msg := lockFailureMessage(serverName, tool.Name, "файл одобрений не прочитан", err)
		return config.ScrubSecrets(msg, m.allSecrets()), true
	case writeErr != nil:
		// Причина уже в логе (observe); повтор на каждый вызов только засорил бы его.
		msg := lockFailureMessage(serverName, tool.Name, "файл одобрений не обновлён", writeErr)
		return config.ScrubSecrets(msg, m.allSecrets()), true
	}
	approved, ok := f.Tools[toollock.Key(serverName, tool.Name)]
	if !ok {
		return "", false
	}
	now := toollock.Hash(tool)
	if approved.Hash == now {
		return "", false
	}
	msg := quarantineMessage(serverName, tool.Name, approved.Hash, now)
	return config.ScrubSecrets(msg, m.allSecrets()), true
}

// toolForCall — дескриптор инструмента для проверки карантина и имена, которые
// апстрим не знает. Кэш каталога пустеет штатно (старт набора, refresh,
// notifications/tools/list_changed, обрыв сессии), поэтому при включённом
// карантине каталог читается здесь же, до вызова: пустой кэш не открывает
// обход. Каталог не прочитан — отказ: вслепую вызов не идёт.
func (m *Manager) toolForCall(ctx context.Context, e *entry, srv *config.Server, name string) (*mcp.Tool, error) {
	cached := e.cachedTools()
	if cached == nil && m.LockPath != "" {
		if err := m.withSession(ctx, e, func(sess *mcp.ClientSession) error {
			var err error
			cached, err = m.toolsOf(ctx, e, sess)
			return err
		}); err != nil {
			return nil, fmt.Errorf("карантин: каталог сервера %q не прочитан: %w", srv.Name,
				scrubErr{text: config.ScrubSecrets(err.Error(), e.secretList()), err: err})
		}
	}
	// Без карантина (ручной serve/stdio) пустой кэш — по-прежнему «проверять
	// не по чему»: каталог ради одного имени не поднимаем.
	if cached == nil {
		return nil, nil
	}
	tool := findTool(cached, name)
	if tool == nil {
		msg := fmt.Sprintf("неизвестный инструмент %q у сервера %q", name, srv.Name)
		if s := suggestToolNames(name, cached); len(s) > 0 {
			quoted := make([]string, len(s))
			for i, n := range s {
				quoted[i] = strconv.Quote(n)
			}
			msg += "; возможно, вы имели в виду: " + strings.Join(quoted, ", ")
		}
		return nil, errors.New(config.ScrubSecrets(msg, e.secretList()))
	}
	return tool, nil
}

// changedTools names the cached tools whose descriptor differs from the
// approved hash; list_commands marks them instead of hiding them.
func (m *Manager) changedTools(serverName string, tools []*mcp.Tool) map[string]bool {
	if m.LockPath == "" {
		return nil
	}
	lock, err := m.lockFile()
	if err != nil {
		// Битый или нечитаемый файл — не «одобрять нечего», а «одобрений
		// неизвестно сколько»: помечаем изменившимися все инструменты, иначе
		// оператор видит пустой список там, где вызовы уже отбиты. Отсутствие
		// файла — обычный старт набора, помечать нечего.
		if !errors.Is(err, fs.ErrNotExist) {
			slog.Warn("карантин: tools.lock.json не прочитан — все инструменты помечены изменившимися",
				"path", m.LockPath, "server", serverName, "err", err)
			out := make(map[string]bool, len(tools))
			for _, tool := range tools {
				out[tool.Name] = true
			}
			return out
		}
		return nil
	}
	out := make(map[string]bool, len(tools))
	for _, tool := range tools {
		if cur, ok := lock.Tools[toollock.Key(serverName, tool.Name)]; ok && cur.Hash != toollock.Hash(tool) {
			out[tool.Name] = true
		}
	}
	return out
}

// commandListWithSchema — one catalog entry per tool, with the quarantine mark.
// InputSchema is filled (and scrubbed) only when the caller asked for schemas
// explicitly; annotations always travel.
func (m *Manager) commandListWithSchema(serverName string, tools []*mcp.Tool, secrets []string, keepSchema bool) []commandInfo {
	changed := m.changedTools(serverName, tools)
	out := make([]commandInfo, 0, len(tools))
	for _, tool := range tools {
		cmd := commandInfo{
			Server:      serverName,
			Name:        tool.Name,
			Command:     tool.Name,
			Description: tool.Description,
			Changed:     changed[tool.Name],
			Params:      requiredNames(tool.InputSchema),
			Annotations: scrubAnnotations(tool.Annotations, secrets),
		}
		if keepSchema {
			cmd.InputSchema = scrubSchema(tool.InputSchema, secrets)
		}
		out = append(out, scrubCommandInfo(cmd, secrets))
	}
	return out
}

// quarantineResult keeps the invoke_command shape: the caller sees isError,
// both hashes and the request to have an operator or the host owner approve
// the descriptor (no shell command for the agent).
func quarantineResult(message string) *mcp.CallToolResult {
	return &mcp.CallToolResult{
		IsError: true,
		Content: []mcp.Content{&mcp.TextContent{Text: message}},
		Meta:    mcp.Meta{"lazyMcpPolicy": "quarantine"},
	}
}

// nameEscaper keeps the ordinary server/tool look while a newline or carriage
// return inside a name cannot start its own line in a refusal message.
var nameEscaper = strings.NewReplacer("\r", "\\r", "\n", "\\n")

// q-quar-text: the agent gets no shell command to run — approval belongs to
// the operator in the panel (or the host owner).
func quarantineMessage(server, tool, approved, now string) string {
	return fmt.Sprintf("🚫 Инструмент изменился и заблокирован карантином: %s/%s (одобрен %s, сейчас %s). Требуется одобрение оператором в панели управления или владельцем хоста — агенту не следует одобрять схему самостоятельно через shell.",
		nameEscaper.Replace(server), nameEscaper.Replace(tool), toollock.Short(approved), toollock.Short(now))
}

// lockFailureMessage — отказ при неведомом состоянии карантина: он называет
// причину, чтобы человек мог починить файл, а не искать её в логе прокси.
func lockFailureMessage(server, tool, what string, err error) string {
	return fmt.Sprintf("🚫 Карантин неизвестен: %s (%v) — вызов %s/%s отклонён",
		what, err, nameEscaper.Replace(server), nameEscaper.Replace(tool))
}
