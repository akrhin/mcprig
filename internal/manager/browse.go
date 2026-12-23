package manager

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/mcpserver"
	"github.com/akrhin/mcprig/internal/redact"
	"github.com/akrhin/mcprig/internal/registry"
	"github.com/akrhin/mcprig/internal/safelog"
	"github.com/akrhin/mcprig/internal/toollock"
)

const (
	browseTTL = 15 * time.Minute
	browseMax = 8
)

// browseCallLimit — предел одного вызова апстрима; переменная — шов для теста
// зависшего tools/list.
var browseCallLimit = 60 * time.Second

var (
	errBrowseGone        = errors.New("сессия просмотра не найдена или истекла")
	errBrowseLimit       = errors.New("все сессии просмотра заняты — повторите позже")
	errBrowseDenied      = errors.New("вызов запрещён правилами permissions")
	errBrowseQuarantined = errors.New("вызов ждёт одобрения дескриптора")
	// errBrowseQuarantineUnknown — состояние карантина неизвестно: файл
	// одобрений не читается, и отличить одобренный дескриптор от подменённого
	// нельзя. Ручной serve без карантина сюда не попадает.
	errBrowseQuarantineUnknown = errors.New("карантин неизвестен — вызов отклонён")
	// errBrowseNoDescriptor — инструмента нет в каталоге сервера даже после
	// перечитывания: вызывать вслепую нельзя.
	errBrowseNoDescriptor = errors.New("инструмент отсутствует в каталоге сервера — вызов отклонён")
)

// loggingToolName — инструмент, которым сервер принимает уровень логов.
// Наличие инструмента и есть признак: capability logging deprecated (SEP-2577).
const loggingToolName = "logging/setLevel"

// offersLogging reports whether the server still accepts a log level, judged by
// its tool list rather than the deprecated capability.
func offersLogging(tools []browseTool) bool {
	for _, t := range tools {
		if t.Name == loggingToolName {
			return true
		}
	}
	return false
}

type browseTool struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	InputSchema any    `json:"inputSchema,omitempty"`
	// Changed — дескриптор разошёлся с одобренным: инструмент виден, вызов
	// ждёт одобрения (тот же карантин, что у invoke_command).
	Changed bool `json:"changed,omitempty"`
}

type browseResource struct {
	URI         string `json:"uri"`
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
	MIMEType    string `json:"mimeType,omitempty"`
}

type browsePrompt struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

type browseInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type browseView struct {
	ID           string           `json:"id"`
	Server       string           `json:"server"`
	Info         browseInfo       `json:"info"`
	Instructions string           `json:"instructions,omitempty"`
	Capabilities []string         `json:"capabilities"`
	Tools        []browseTool     `json:"tools"`
	Resources    []browseResource `json:"resources"`
	Prompts      []browsePrompt   `json:"prompts"`
	ConnectedAt  string           `json:"connectedAt"`
}

type browseSession struct {
	view *browseView
	sess *mcp.ClientSession
	used time.Time
	// server и perms — из реестра, чтобы callTool применял то же `permissions`,
	// что и invoke_command. Глобального блока у панели нет: он принадлежит
	// набору и сюда не приходит.
	server string
	perms  *config.Permissions
	// tools — дескрипторы как их отдал сервер: по ним сверяется карантин.
	// toolsMu — промах кэша перечитывает каталог и дописывает карту.
	tools   map[string]*mcp.Tool
	toolsMu sync.Mutex
	// secrets — статический инвентарь ручных сессий/тестов; inv — динамический
	// для сессий browse.open (подхватывает обновлённый connector'ом токен).
	secrets []string
	inv     *panelSecretInventory
	// refs — сколько вызовов сейчас держат сессию. close и sweep помечают её
	// closing и закрывают, когда refs снова 0: иначе закрытие прилетает в
	// середину вызова.
	refs    int
	closing bool
}

// secretList отдаёт свежий инвентарь: перед каждой маскировкой токены
// перечитываются из хранилища и объединяются с прошлыми поколениями.
func (s *browseSession) secretList() []string {
	if s.inv != nil {
		return s.inv.secrets()
	}
	return s.secrets
}

// browser держит открытые MCP-сессии просмотра: не больше 8, TTL 15 минут.
type browser struct {
	mu      sync.Mutex
	items   map[string]*browseSession
	sec     *Secrets
	version string
	// dataDir — где лежат sets/<id>/tools.lock.json. Пустой — карантина нет
	// (ручной serve без набора), как и у invoke_command.
	dataDir string
	// store — наборы, в которых ищется OAuth-хранилище сервера. nil — ручной
	// serve без реестра: токен взять неоткуда, как и у invoke_command.
	store *registry.Store
}

func newBrowser(sec *Secrets, version, dataDir string, store *registry.Store) *browser {
	return &browser{items: map[string]*browseSession{}, sec: sec, version: version, dataDir: dataDir, store: store}
}

func (b *browser) sets() []*registry.Set {
	if b.store == nil {
		return nil
	}
	return b.store.Sets()
}

// randRead и browseConnect — швы для тестов отказа crypto/rand и лимита
// сессий без подъёма восьми дочерних процессов.
var (
	randRead      = rand.Read
	browseConnect = func(ctx context.Context, version string, sec *Secrets, dataDir string, sets []*registry.Set, srv *config.Server) (*mcp.ClientSession, error) {
		return connectorForServer(version, sec, dataDir, sets, srv).Connect(ctx, srv)
	}
)

func newBrowseID() (string, error) {
	b := make([]byte, 8)
	if _, err := randRead(b); err != nil {
		return "", fmt.Errorf("генерация id сессии просмотра: %w", err)
	}
	return hex.EncodeToString(b), nil
}

func (b *browser) open(ctx context.Context, srv registry.Server) (*browseView, error) {
	b.sweep()
	ctx, cancel := context.WithTimeout(ctx, browseCallLimit)
	defer cancel()

	expanded := expandServer(srv, b.sec)
	sets := b.sets()
	inventory := newPanelSecretInventory(expanded, b.dataDir, sets)
	// Тот же отказ, с которым сервер не взял бы набор: Check на сырой записи
	// не видел ни раскрытия, ни sandbox-умолчаний.
	if msg := expanded.ConfigError; msg != "" {
		return nil, errors.New(inventory.scrub(msg))
	}
	// Все восемь сессий заняты вызовами — отказ до Connect: девятый процесс
	// не поднимается ради того, чтобы тут же закрыться. Гонку с освобождением
	// слота по-прежнему закрывает проверка под b.mu после fillView.
	if b.busyLocked() {
		return nil, errBrowseLimit
	}
	session, err := browseConnect(ctx, b.version, b.sec, b.dataDir, sets, expanded)
	if err != nil {
		return nil, errors.New(inventory.scrub(err.Error()))
	}
	id, err := newBrowseID()
	if err != nil {
		closeBrowseSession(&browseSession{sess: session, server: srv.Name})
		return nil, err
	}
	view := &browseView{
		ID:          id,
		Server:      srv.Name,
		Tools:       []browseTool{},
		Resources:   []browseResource{},
		Prompts:     []browsePrompt{},
		ConnectedAt: time.Now().UTC().Format(time.RFC3339),
	}
	if init := session.InitializeResult(); init != nil {
		if init.ServerInfo != nil {
			view.Info = browseInfo{Name: init.ServerInfo.Name, Version: init.ServerInfo.Version}
		}
		view.Instructions = init.Instructions
		if caps := init.Capabilities; caps != nil {
			if caps.Tools != nil {
				view.Capabilities = append(view.Capabilities, "tools")
			}
			if caps.Resources != nil {
				view.Capabilities = append(view.Capabilities, "resources")
			}
			if caps.Prompts != nil {
				view.Capabilities = append(view.Capabilities, "prompts")
			}
		}
	}
	// Логирование решается по факту, а не по capability: сама capability
	// deprecated с протокола 2026-07-28 (SEP-2577), а сервер, у которого
	// logging/setLevel в списке инструментов, работает.
	byName, err := b.fillView(ctx, view, session, inventory.secrets)
	if err != nil {
		closeBrowseSession(&browseSession{view: view, sess: session, server: srv.Name})
		return nil, err
	}
	scrubBrowseView(view, inventory.secrets())

	b.mu.Lock()
	var victim *browseSession
	if len(b.items) >= browseMax {
		victim = b.evictLocked()
		if victim == nil {
			// Все восемь сессий заняты вызовами: девятая вышла бы за лимит,
			// поэтому свежую сессию закрываем, а не вставляем.
			b.mu.Unlock()
			closeBrowseSession(&browseSession{view: view, sess: session, server: srv.Name})
			return nil, errBrowseLimit
		}
	}
	b.items[view.ID] = &browseSession{view: view, sess: session, used: time.Now(), server: srv.Name, perms: srv.Permissions, tools: byName, inv: inventory}
	b.mu.Unlock()
	if victim != nil {
		go closeBrowseSession(victim)
	}
	return view, nil
}

// closeBrowseSession логирует ошибку закрытия: молчаливый отказ оставлял бы
// соединение или подпроцесс жить после удаления сессии из карты.
func closeBrowseSession(s *browseSession) {
	if s == nil || s.sess == nil {
		return
	}
	if err := s.sess.Close(); err != nil {
		var id string
		if s.view != nil {
			id = s.view.ID
		}
		slog.Warn("browse: ошибка закрытия сессии", "session", safelog.Value(id), "server", safelog.Value(s.server), "err", safelog.Value(err.Error()))
	}
}

// scrubBrowseView маскирует текстовые поля представления: апстрим повторяет
// в описаниях и инструкциях ключи так же охотно, как в ответах вызовов.
func scrubBrowseView(view *browseView, secrets []string) {
	if view == nil || len(secrets) == 0 {
		return
	}
	view.Info.Name = config.ScrubSecrets(view.Info.Name, secrets)
	view.Info.Version = config.ScrubSecrets(view.Info.Version, secrets)
	view.Instructions = config.ScrubSecrets(view.Instructions, secrets)
	for i := range view.Tools {
		t := &view.Tools[i]
		t.Name = config.ScrubSecrets(t.Name, secrets)
		t.Description = config.ScrubSecrets(t.Description, secrets)
		if schema, changed := scrubSchemaValues(t.InputSchema, secrets); changed {
			t.InputSchema = schema
		}
	}
	for i := range view.Resources {
		r := &view.Resources[i]
		r.URI = config.ScrubSecrets(r.URI, secrets)
		r.Name = config.ScrubSecrets(r.Name, secrets)
		r.Description = config.ScrubSecrets(r.Description, secrets)
		r.MIMEType = config.ScrubSecrets(r.MIMEType, secrets)
	}
	for i := range view.Prompts {
		p := &view.Prompts[i]
		p.Name = config.ScrubSecrets(p.Name, secrets)
		p.Description = config.ScrubSecrets(p.Description, secrets)
	}
}

// fillView читает каталог сервера в view и отдаёт дескрипторы по имени для
// карантина. Ошибка листинга — ошибка открытия: пустой ответ панели выглядел
// бы рабочим. Method not found — легальный отказ сервера, такой каталог
// считается пустым; успешный пустой список — норма (сервер без ресурсов).
func (b *browser) fillView(ctx context.Context, view *browseView, session *mcp.ClientSession, secrets func() []string) (map[string]*mcp.Tool, error) {
	// rawTools — те же дескрипторы целиком: карантин считает хэш по пяти
	// полям, и разложенный browseTool их не сохраняет.
	var rawTools []*mcp.Tool
	var errs []error
	if tools, err := session.ListTools(ctx, nil); err != nil {
		if !methodNotFound(err) {
			errs = append(errs, fmt.Errorf("tools/list: %w", err))
		}
	} else {
		rawTools = make([]*mcp.Tool, 0, len(tools.Tools))
		for _, t := range tools.Tools {
			if t == nil {
				continue
			}
			rawTools = append(rawTools, t)
			_, changed := b.quarantine(view.Server, t)
			view.Tools = append(view.Tools, browseTool{Name: t.Name, Description: t.Description, InputSchema: t.InputSchema, Changed: changed})
		}
	}
	byName := make(map[string]*mcp.Tool, len(rawTools))
	for _, t := range rawTools {
		byName[t.Name] = t
	}
	if offersLogging(view.Tools) {
		view.Capabilities = append(view.Capabilities, "logging")
	}
	if resources, err := session.ListResources(ctx, nil); err != nil {
		if !methodNotFound(err) {
			errs = append(errs, fmt.Errorf("resources/list: %w", err))
		}
	} else {
		for _, r := range resources.Resources {
			view.Resources = append(view.Resources, browseResource{URI: r.URI, Name: r.Name, Description: r.Description, MIMEType: r.MIMEType})
		}
	}
	if prompts, err := session.ListPrompts(ctx, nil); err != nil {
		if !methodNotFound(err) {
			errs = append(errs, fmt.Errorf("prompts/list: %w", err))
		}
	} else {
		for _, p := range prompts.Prompts {
			view.Prompts = append(view.Prompts, browsePrompt{Name: p.Name, Description: p.Description})
		}
	}
	if len(errs) > 0 {
		var list []string
		if secrets != nil {
			list = secrets()
		}
		return nil, errors.New(config.ScrubSecrets(errors.Join(errs...).Error(), list))
	}
	return byName, nil
}

// methodNotFound reports the server's legal refusal: the method is not
// implemented, so its catalog is empty rather than broken.
func methodNotFound(err error) bool {
	var rpcErr *jsonrpc.Error
	return errors.As(err, &rpcErr) && rpcErr.Code == jsonrpc.CodeMethodNotFound
}

// lookup берёт сессию на время вызова: refs++ не даёт close/sweep закрыть её
// посреди работы. Пара к нему — release.
func (b *browser) lookup(id string) (*browseSession, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	s, ok := b.items[id]
	if !ok || s.closing {
		return nil, errBrowseGone
	}
	if s.refs == 0 && time.Since(s.used) > browseTTL {
		delete(b.items, id)
		s.closing = true
		go closeBrowseSession(s)
		return nil, errBrowseGone
	}
	s.used = time.Now()
	s.refs++
	return s, nil
}

// release отпускает сессию; закрывается она здесь, если её уже пометили.
func (b *browser) release(s *browseSession) {
	b.mu.Lock()
	s.refs--
	closeNow := s.closing && s.refs <= 0
	b.mu.Unlock()
	if closeNow {
		closeBrowseSession(s)
	}
}

func (b *browser) get(id string) (*browseView, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	s, ok := b.items[id]
	if !ok || s.closing {
		return nil, errBrowseGone
	}
	if s.refs == 0 && time.Since(s.used) > browseTTL {
		delete(b.items, id)
		s.closing = true
		go closeBrowseSession(s)
		return nil, errBrowseGone
	}
	s.used = time.Now()
	return s.view, nil
}

func (b *browser) close(id string) bool {
	b.mu.Lock()
	s, ok := b.items[id]
	if ok {
		delete(b.items, id)
		s.closing = true
	}
	closeNow := ok && s.refs == 0
	b.mu.Unlock()
	if closeNow {
		go closeBrowseSession(s)
	}
	return ok
}

// deny is the browse gate: the server's own `permissions` rules decide, the
// same way invoke_command decides for the proxy path, and the address is the
// same one that path uses ("resource:<uri>", "prompt:<name>"). The panel has no
// global block on purpose — that block belongs to the set.
func (s *browseSession) deny(address string) error {
	message, denied := config.DenyReason(nil, s.perms, s.server, address)
	if !denied {
		return nil
	}
	if message == "" {
		return errBrowseDenied
	}
	return fmt.Errorf("%w: %s", errBrowseDenied, message)
}

func (b *browser) callTool(ctx context.Context, id, name string, args map[string]any) (any, error) {
	s, err := b.lookup(id)
	if err != nil {
		return nil, err
	}
	defer b.release(s)
	if err := s.deny(name); err != nil {
		return nil, err
	}
	// Карантин — после permissions, до вызова: кнопка browse не должна
	// исполнять то, что invoke_command отказался бы исполнить.
	tool, err := b.toolForCall(ctx, s, name)
	if err != nil {
		return nil, err
	}
	if tool != nil {
		if message, changed := b.quarantine(s.server, tool); changed {
			return nil, fmt.Errorf("%w: %s", errBrowseQuarantined, message)
		}
	}
	ctx, cancel := context.WithTimeout(ctx, browseCallLimit)
	defer cancel()
	res, err := s.sess.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		return nil, s.scrubErr(err)
	}
	return mcpserver.ScrubCallToolResult(res, s.secretList()), nil
}

// toolForCall возвращает дескриптор инструмента для карантина. Кэш мог
// разойтись с сервером: список не прочитался при открытии или инструмент
// появился позже. Промах перечитывает каталог один раз — пустой дескриптор не
// должен открывать обход. Без карантина (ручной serve) каталог не нужен.
func (b *browser) toolForCall(ctx context.Context, s *browseSession, name string) (*mcp.Tool, error) {
	s.toolsMu.Lock()
	defer s.toolsMu.Unlock()
	if tool, ok := s.tools[name]; ok {
		return tool, nil
	}
	if b.dataDir == "" {
		return nil, nil
	}
	// Перечитывание каталога — такой же вызов апстрима: без своего предела
	// зависший tools/list держал бы toolsMu до конца контекста запроса.
	callCtx, cancel := context.WithTimeout(ctx, browseCallLimit)
	defer cancel()
	tools, err := s.sess.ListTools(callCtx, nil)
	if err != nil {
		return nil, fmt.Errorf("%w: каталог сервера %q не прочитан: %w", errBrowseQuarantineUnknown, s.server, err)
	}
	if s.tools == nil {
		s.tools = make(map[string]*mcp.Tool, len(tools.Tools))
	}
	for _, tool := range tools.Tools {
		if tool == nil {
			continue
		}
		s.tools[tool.Name] = tool
	}
	if tool, ok := s.tools[name]; ok {
		return tool, nil
	}
	return nil, fmt.Errorf("%w: инструмент %q у сервера %q", errBrowseNoDescriptor, name, s.server)
}

// quarantine — тот же файл одобрений, что читает прокси набора, но наборов
// может быть несколько: сервер принадлежит им всем. Изменённый хоть в одном
// наборе дескриптор останавливает вызов — иначе второй набор был бы лазейкой.
// Неизвестное состояние — отказ, как у прокси: непрочитанный файл не даёт
// отличить одобренный дескриптор от подменённого. Отсутствующий файл — не
// ошибка: у нового набора записей ещё нет.
func (b *browser) quarantine(server string, tool *mcp.Tool) (string, bool) {
	if b.dataDir == "" {
		return "", false
	}
	setsPath := filepath.Join(b.dataDir, "sets")
	var sets []os.DirEntry
	var err error
	// os.Stat раньше ReadDir: на Windows файл вместо каталога даёт
	// ERROR_PATH_NOT_FOUND, который errors.Is(err, fs.ErrNotExist) принял бы
	// за отсутствующий набор и обошёл бы карантин.
	if info, statErr := os.Stat(setsPath); statErr != nil {
		if !errors.Is(statErr, fs.ErrNotExist) {
			err = statErr
		}
	} else if !info.IsDir() {
		err = &os.PathError{Op: "readdir", Path: setsPath, Err: errors.New("not a directory")}
	} else {
		sets, err = os.ReadDir(setsPath)
	}
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		slog.Error("карантин: каталог наборов не прочитан — вызов отклонён", "path", safelog.Value(setsPath), "err", safelog.Value(err.Error()))
		return fmt.Sprintf("%s: каталог наборов не прочитан: %v", errBrowseQuarantineUnknown, err), true
	}
	now := toollock.Hash(tool)
	key := toollock.Key(server, tool.Name)
	for _, dir := range sets {
		if !dir.IsDir() {
			continue
		}
		path := toollock.Path(b.dataDir, dir.Name())
		f, err := toollock.ReadFile(path)
		switch {
		case err != nil && !errors.Is(err, fs.ErrNotExist):
			slog.Error("карантин: файл одобрений не прочитан — вызов отклонён", "path", safelog.Value(path), "err", safelog.Value(err.Error()))
			return fmt.Sprintf("%s: файл одобрений не прочитан: %v", errBrowseQuarantineUnknown, err), true
		case err != nil:
			continue // записей нет — одобрять нечего
		}
		if cur, ok := f.Tools[key]; ok && cur.Hash != now {
			return toollock.Message(server, tool.Name, cur.Hash, now, dir.Name()), true
		}
	}
	return "", false
}

func (b *browser) readResource(ctx context.Context, id, uri string) (any, error) {
	s, err := b.lookup(id)
	if err != nil {
		return nil, err
	}
	defer b.release(s)
	if err := s.deny("resource:" + uri); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, browseCallLimit)
	defer cancel()
	res, err := s.sess.ReadResource(ctx, &mcp.ReadResourceParams{URI: uri})
	if err != nil {
		return nil, s.scrubErr(err)
	}
	return scrubResourceResult(res, s.secretList()), nil
}

func (b *browser) getPrompt(ctx context.Context, id, name string, args map[string]string) (any, error) {
	s, err := b.lookup(id)
	if err != nil {
		return nil, err
	}
	defer b.release(s)
	if err := s.deny("prompt:" + name); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, browseCallLimit)
	defer cancel()
	res, err := s.sess.GetPrompt(ctx, &mcp.GetPromptParams{Name: name, Arguments: args})
	if err != nil {
		return nil, s.scrubErr(err)
	}
	return scrubPromptResult(res, s.secretList()), nil
}

// scrubErr маскирует текст ошибки апстрима: он повторяет ключ так же охотно,
// как тело ответа.
func (s *browseSession) scrubErr(err error) error {
	if err == nil {
		return nil
	}
	return errors.New(config.ScrubSecrets(err.Error(), s.secretList()))
}

// scrubResourceResult маскирует все текстовые поля ресурса и его Meta; blob
// не трогаем — это байты, и подмена сломала бы MIME-контракт. Маска общая с
// прокси (internal/redact), чтобы панель и мета-инструменты не разошлись.
func scrubResourceResult(res *mcp.ReadResourceResult, secrets []string) *mcp.ReadResourceResult {
	if res == nil {
		return nil
	}
	out := *res
	if meta, changed := redact.Meta(res.Meta, secrets); changed {
		out.Meta = meta
	}
	out.Contents = make([]*mcp.ResourceContents, len(res.Contents))
	for i, item := range res.Contents {
		if item == nil {
			continue
		}
		cp, _ := redact.ResourceContents(item, secrets)
		out.Contents[i] = cp
	}
	return &out
}

// scrubPromptResult маскирует описание, Meta и все виды Content в сообщениях
// промпта: EmbeddedResource, ResourceLink, Image/Audio и sampling-контент, а
// не только TextContent.
func scrubPromptResult(res *mcp.GetPromptResult, secrets []string) *mcp.GetPromptResult {
	if res == nil {
		return nil
	}
	out := *res
	out.Description = config.ScrubSecrets(res.Description, secrets)
	if meta, changed := redact.Meta(res.Meta, secrets); changed {
		out.Meta = meta
	}
	out.Messages = make([]*mcp.PromptMessage, len(res.Messages))
	for i, item := range res.Messages {
		if item == nil {
			continue
		}
		cp := *item
		cp.Content, _ = redact.Content(item.Content, secrets)
		out.Messages[i] = &cp
	}
	return &out
}

func (b *browser) sweep() {
	b.mu.Lock()
	now := time.Now()
	var closeNow []*browseSession
	for id, s := range b.items {
		if s.refs > 0 || now.Sub(s.used) <= browseTTL {
			continue
		}
		delete(b.items, id)
		s.closing = true
		closeNow = append(closeNow, s)
	}
	b.mu.Unlock()
	for _, s := range closeNow {
		go closeBrowseSession(s)
	}
}

// busyLocked сообщает, что лимит выбран и вытеснить некого: все сессии в
// работе. Вызывается под b.mu.
func (b *browser) busyLocked() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.items) < browseMax {
		return false
	}
	for _, s := range b.items {
		if s.refs == 0 {
			return false
		}
	}
	return true
}

// evictLocked отдаёт самую старую свободную сессию — вызывается под b.mu, а
// закрывает её open уже после разблокировки. Сессии в работе не вытесняются.
func (b *browser) evictLocked() *browseSession {
	var oldest *browseSession
	oldestID := ""
	for id, s := range b.items {
		if s.refs > 0 {
			continue
		}
		if oldest == nil || s.used.Before(oldest.used) {
			oldest, oldestID = s, id
		}
	}
	if oldest == nil {
		return nil
	}
	delete(b.items, oldestID)
	oldest.closing = true
	return oldest
}

// closeAll закрывает сессии без активных вызовов параллельно и не дольше
// дедлайна ctx; false — часть Close не успела (вызывающий пишет Warn).
func (b *browser) closeAll(ctx context.Context) bool {
	b.mu.Lock()
	items := b.items
	b.items = map[string]*browseSession{}
	var closeNow []*browseSession
	for _, s := range items {
		s.closing = true
		if s.refs == 0 {
			closeNow = append(closeNow, s)
		}
	}
	b.mu.Unlock()
	if len(closeNow) == 0 {
		return true
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		var wg sync.WaitGroup
		for _, s := range closeNow {
			wg.Add(1)
			go func(s *browseSession) {
				defer wg.Done()
				closeBrowseSession(s)
			}(s)
		}
		wg.Wait()
	}()
	select {
	case <-done:
		return true
	case <-ctx.Done():
		select {
		case <-done:
			return true
		default:
			return false
		}
	}
}
