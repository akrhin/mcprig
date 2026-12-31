package mcpserver

// Вложенный набор — апстрим, который сам является набором mcprig. Его серверы
// адресуются как <набор>/<сервер>: снаружи это один сервер, внутри — дерево.

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/downstream"
	"github.com/akrhin/mcprig/internal/healthconst"
	"github.com/akrhin/mcprig/internal/platform"
	"github.com/akrhin/mcprig/internal/toolout"
)

const (
	// nestedInventoryTTL — сколько живёт снимок серверов вложенного набора:
	// дерево меняется редко, а list_servers не должен спрашивать его каждый раз.
	nestedInventoryTTL = 60 * time.Second
	// nestedErrorTTL короче: сломанный набор может починиться, и ошибка не
	// должна залипать на весь срок снимка.
	nestedErrorTTL = 15 * time.Second
	// nestedInventoryProbeSlack добавляется к healthconst.Timeout, пока идёт
	// probe:true: внешняя накладка на вызов не должна срезать внутреннюю пробу.
	nestedInventoryProbeSlack = 5 * time.Second
	// nestedMaxPathSegments ограничивает путь: каждый хоп срезает сегмент, и
	// цикл A→B→A кончается, а не крутится.
	nestedMaxPathSegments = 4
	// nestedMaxServers и nestedMaxDocs — потолки стоимости обхода одного уровня.
	nestedMaxServers = 8
	nestedMaxDocs    = 2000
)

// nestedInventoryTimeout — чтобы list_servers не ждал чужих проб. Переменная,
// а не константа: тест может сузить бюджет, не ослабляя умолчание.
var nestedInventoryTimeout = 3 * time.Second

// metaToolNames — инструменты самого набора: в индекс вложенного каталога они
// не идут, снаружи уже есть свои (регистрация — manager.go и resources.go).
var metaToolNames = map[string]bool{
	"list_servers":      true,
	"list_commands":     true,
	"search_tools":      true,
	"describe_commands": true,
	"invoke_command":    true,
	"invoke_many":       true,
	"list_resources":    true,
	"read_resource":     true,
	"list_prompts":      true,
	"get_prompt":        true,
}

// nestedServer — строка list_servers вложенного набора в том объёме, который
// нужен внешнему уровню.
type nestedServer struct {
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Type        string   `json:"type,omitempty"`
	Enabled     bool     `json:"enabled"`
	Healthy     *bool    `json:"healthy"`
	Unknown     bool     `json:"unknown,omitempty"`
	State       string   `json:"state"`
	Error       string   `json:"error,omitempty"`
	Tags        []string `json:"tags,omitempty"`
	Hint        string   `json:"hint,omitempty"`
	Kind        string   `json:"kind,omitempty"`
	Chain       []string `json:"chain,omitempty"`
	Parent      string   `json:"parent,omitempty"`
	Depth       int      `json:"depth,omitempty"`
}

// nestedHealth переносит здоровье строки вложенного набора в матрицу внешнего:
// healthy:null — неизвестно/выгружено, а старый набор с unknown:true и
// healthy:true тоже становится healthy:null.
func nestedHealth(s nestedServer) (*bool, string, bool) {
	if s.Unknown || s.Healthy == nil {
		state := s.State
		if state != healthUnloaded {
			state = healthUnknown
		}
		return nil, state, true
	}
	state := s.State
	if state != healthReady && state != healthError {
		if *s.Healthy {
			state = healthReady
		} else {
			state = healthError
		}
	}
	return s.Healthy, state, false
}

// serversView — ответ list_servers, в том числе развёрнутое дерево.
type serversView struct {
	Servers      []serverInfo `json:"servers"`
	Version      string       `json:"version"`
	ApprovalMode string       `json:"approval_mode,omitempty"`
}

// nestedDepth проверяет depth: 0 — не задан (уровень 1), больше двух нельзя.
func nestedDepth(requested int) (int, error) {
	switch {
	case requested == 0:
		return 1, nil
	case requested < 1:
		return 0, errors.New("depth: минимум 1")
	case requested > 2:
		return 0, errors.New("depth: максимум 2")
	}
	return requested, nil
}

// nestedDoc — документ индекса вложенного набора: ребёнок и его инструмент.
type nestedDoc struct {
	Child string
	Tool  *mcp.Tool
}

// errNotSet — по каталогу видно, что апстрим не набор: чужая программа может
// назваться mcprig, но без list_servers и invoke_command она не набор.
var errNotSet = errors.New("не вложенный набор")

// isSet сообщает, что апстрим — набор mcprig. Одного имени мало: чужой сервер
// может назваться mcprig, поэтому у известного каталога требуются meta-tools.
// Неизвестный каталог не диалаем ради проверки — доверяем имени.
func (e *entry) isSet() bool {
	init := e.initializeResult()
	if init == nil || init.ServerInfo == nil || init.ServerInfo.Name != "mcprig" {
		return false
	}
	cached := e.cachedTools()
	if cached == nil {
		return true
	}
	return findTool(cached, "list_servers") != nil && findTool(cached, "invoke_command") != nil
}

// resolveKindError — ошибка resolveServer с готовой причиной локального
// отказа: текст остаётся исходным, а классификатор записи в статистике
// берёт reason, не разбирая строку.
type resolveKindError struct {
	reason string
	err    error
}

func (e *resolveKindError) Error() string { return e.err.Error() }
func (e *resolveKindError) Unwrap() error { return e.err }

// resolveServer разбирает адрес: точное имя выигрывает у пути, иначе первый
// сегмент — вложенный набор, остаток уходит внутрь как его server.
// ctx нужен только для проверки ребёнка по инвентарю; без ответа набора путь
// уходит внутрь, и ошибку назовёт он сам.
func (m *Manager) resolveServer(ctx context.Context, name string) (*entry, string, error) {
	if e := m.find(name); e != nil {
		return e, "", nil
	}
	segs := strings.Split(name, "/")
	if len(segs) < 2 {
		return nil, "", m.unknownServerError(name)
	}
	if len(segs) > nestedMaxPathSegments {
		return nil, "", fmt.Errorf("неизвестный сервер %q: путь длиннее %d сегментов", name, nestedMaxPathSegments)
	}
	for _, seg := range segs {
		if seg == "" {
			return nil, "", fmt.Errorf("неизвестный сервер %q: пустой сегмент пути", name)
		}
	}
	root := m.find(segs[0])
	if root == nil {
		return nil, "", m.unknownServerError(name)
	}
	if srv := root.server(); !usable(srv) {
		return nil, "", &resolveKindError{reason: "server_unavailable", err: serverProblem(srv)}
	}
	if !root.isSet() {
		// Проба статуса идёт мимо dialSession, поэтому initialize мог ещё не
		// сохраниться: читаем каталог, он же решает, набор ли это.
		if _, err := m.serverTools(ctx, root.server().Name); err != nil {
			return nil, "", &resolveKindError{reason: "tool_catalog", err: err}
		}
	}
	if !root.isSet() {
		return nil, "", fmt.Errorf("неизвестный сервер %q: сервер %q не вложенный набор; его инструменты — list_commands {\"server\": %q}", name, segs[0], segs[0])
	}
	// Ребёнка проверяем только по известному инвентарю: старый набор дерева не
	// отдаёт, и путь уйдёт внутрь, где ошибку назовут точнее.
	if inv, err := m.nestedServers(ctx, root, false); err == nil {
		child := segs[1]
		names := make([]string, 0, len(inv))
		found := false
		for _, s := range inv {
			names = append(names, s.Name)
			if s.Name == child {
				found = true
			}
		}
		if !found {
			return nil, "", fmt.Errorf("неизвестный сервер %q: у вложенного набора %q нет сервера %q; его серверы: %s", name, segs[0], child, strings.Join(names, ", "))
		}
	}
	return root, strings.Join(segs[1:], "/"), nil
}

// nestedCall — вызов meta-tool вложенного набора без ретрая: повтор на обрыве
// решает вызывающий, как и у обычного invoke_command.
func (m *Manager) nestedCall(ctx context.Context, e *entry, tool string, args map[string]any, timeoutMs int) (*mcp.CallToolResult, error) {
	callCtx := ctx
	cancel := func() {}
	if timeoutMs > 0 {
		callCtx, cancel = context.WithTimeout(ctx, time.Duration(timeoutMs)*time.Millisecond)
	}
	defer cancel()
	res, err := m.callTool(callCtx, e, &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		return nil, fmt.Errorf("%s/%s: %w", e.server().Name, tool, err)
	}
	return res, nil
}

// nestedRead — вызов read-only meta-tool. На обрыве callTool уже выбросил
// мёртвую сессию, и повтор набирает новую: один пользовательский вызов
// восстанавливает вложенный набор. Боковой эффект так не повторяется —
// nestedInvoke идёт мимо этого помощника.
func (m *Manager) nestedRead(ctx context.Context, e *entry, tool string, args map[string]any, timeoutMs int) (*mcp.CallToolResult, error) {
	res, err := m.nestedCall(ctx, e, tool, args, timeoutMs)
	if err != nil && (errors.Is(err, mcp.ErrConnectionClosed) || errors.Is(err, io.EOF)) {
		return m.nestedCall(ctx, e, tool, args, timeoutMs)
	}
	return res, err
}

// nestedJSON читает JSON из ответа meta-tool. isError — тоже ответ, и его
// текст важнее попытки разобрать его как JSON.
func nestedJSON(res *mcp.CallToolResult, v any) error {
	if res == nil {
		return errors.New("вложенный набор вернул пустой ответ")
	}
	if res.IsError {
		return errors.New(resultMessage(res))
	}
	if err := json.Unmarshal([]byte(resultMessage(res)), v); err != nil {
		return fmt.Errorf("ответ вложенного набора не JSON: %w", err)
	}
	return nil
}

// ─── кэш инвентаря ────────────────────────────────────────────────────────────

// nestedCache отдаёт снимок или ошибку, пока они не протухли.
func (e *entry) nestedCache(now time.Time) ([]nestedServer, string, bool) {
	e.nestedMu.Lock()
	defer e.nestedMu.Unlock()
	if !e.nestedAt.IsZero() && now.Sub(e.nestedAt) < nestedInventoryTTL {
		return e.nested, "", true
	}
	if e.nestedErr != "" && !e.nestedErrAt.IsZero() && now.Sub(e.nestedErrAt) < nestedErrorTTL {
		return nil, e.nestedErr, true
	}
	return nil, "", false
}

func (e *entry) storeNestedServers(list []nestedServer) {
	e.nestedMu.Lock()
	e.nested = list
	e.nestedAt = time.Now()
	e.nestedErr = ""
	e.nestedErrAt = time.Time{}
	e.nestedMu.Unlock()
}

func (e *entry) storeNestedError(text string) {
	e.nestedMu.Lock()
	e.nested = nil
	e.nestedAt = time.Time{}
	e.nestedErr = text
	e.nestedErrAt = time.Now()
	e.nestedMu.Unlock()
}

func (e *entry) clearNestedInventory() {
	e.nestedMu.Lock()
	e.nested = nil
	e.nestedAt = time.Time{}
	e.nestedErr = ""
	e.nestedErrAt = time.Time{}
	e.nestedMu.Unlock()
}

// ─── инвентарь ────────────────────────────────────────────────────────────────

// nestedInventoryBudget — бюджет meta-вызова list_servers в миллисекундах.
// Без probe набор отдаёт инвентарь без проб детей, и короткого бюджета хватает;
// с probe он сам пробует детей, и проба живёт до healthconst.Timeout — короткий
// бюджет дал бы таймаут холодному пути, а не честный ответ.
func nestedInventoryBudget(probe bool) int {
	if probe {
		return int((healthconst.Timeout + nestedInventoryProbeSlack) / time.Millisecond)
	}
	return int(nestedInventoryTimeout / time.Millisecond)
}

// nestedServers — серверы вложенного набора. probe=false берётся из 60-секундного
// кэша и стоит без dial; probe=true спрашивает здоровье детей у самого набора.
// Набор старой версии не знает probe: он не навигируется, и это кэшируется как
// ошибка, чтобы list_servers не повторял вопрос на каждом вызове.
func (m *Manager) nestedServers(ctx context.Context, e *entry, probe bool) ([]nestedServer, error) {
	if !probe {
		if inv, errText, ok := e.nestedCache(time.Now()); ok {
			if errText != "" {
				return nil, errors.New(errText)
			}
			return inv, nil
		}
	}
	if !e.isSet() {
		return nil, fmt.Errorf("%s: не вложенный набор", e.server().Name)
	}
	supports, err := m.nestedProbeSupported(ctx, e)
	if errors.Is(err, errNotSet) {
		// Чужой сервер с именем mcprig: не набор, и в дерево он не идёт.
		return nil, fmt.Errorf("%s: %w", e.server().Name, errNotSet)
	}
	if err != nil {
		if !probe && !callerAborted(ctx, err) {
			e.storeNestedError(err.Error())
		}
		return nil, err
	}
	if !supports {
		err := errors.New("вложенный набор старой версии: обновите его для навигации")
		if !probe && !callerAborted(ctx, err) {
			e.storeNestedError(err.Error())
		}
		return nil, err
	}
	res, err := m.nestedRead(ctx, e, "list_servers", map[string]any{"probe": probe}, nestedInventoryBudget(probe))
	if err != nil {
		if !probe && !callerAborted(ctx, err) {
			e.storeNestedError(err.Error())
		}
		return nil, err
	}
	var out struct {
		Servers []nestedServer `json:"servers"`
	}
	if err := nestedJSON(res, &out); err != nil {
		if !probe && !callerAborted(ctx, err) {
			e.storeNestedError(err.Error())
		}
		return nil, err
	}
	out.Servers = scrubNestedServers(out.Servers, e.secretList())
	if !probe {
		e.storeNestedServers(out.Servers)
	}
	return out.Servers, nil
}

// callerAborted сообщает, что вызов оборвал сам вызывающий (отмена или его
// истёкший дедлайн): это не исход вложенного набора, и кэшировать такую
// ошибку на 15 s нельзя. Таймер отвязанного вызова может сработать раньше,
// чем родительский ctx.Err() станет DeadlineExceeded, поэтому смотрим и на
// прошедший дедлайн вызывающего. Собственный таймаут инвентаря
// (nestedInventoryTimeout) без дедлайна вызывающего — ошибка набора и
// кэшируется на 15 s, как обещает контракт.
func callerAborted(ctx context.Context, err error) bool {
	if ctx.Err() != nil {
		return true
	}
	if deadline, ok := ctx.Deadline(); ok && !time.Now().Before(deadline) {
		return true
	}
	return errors.Is(err, context.Canceled)
}

// nestedProbeSupported смотрит объявленную схему list_servers: свойство probe
// есть — набор новый, нет — старый (и лишний ключ он отвергнет strictArgs).
// errNotSet — каталог прочитан и meta-tools в нём нет: это не набор.
func (m *Manager) nestedProbeSupported(ctx context.Context, e *entry) (bool, error) {
	tools, err := m.serverTools(ctx, e.server().Name)
	if err != nil {
		return false, err
	}
	if findTool(tools, "list_servers") == nil || findTool(tools, "invoke_command") == nil {
		return false, errNotSet
	}
	tool := findTool(tools, "list_servers")
	return schemaHasProperty(tool.InputSchema, "probe"), nil
}

func schemaHasProperty(schema any, key string) bool {
	obj := schemaObject(schema)
	if obj == nil {
		return false
	}
	props, ok := obj["properties"].(map[string]any)
	if !ok {
		return false
	}
	_, ok = props[key]
	return ok
}

// nestedSubServers спрашивает детей одного сервера внутри набора: так
// разворачивается дерево глубже первого уровня.
func (m *Manager) nestedSubServers(ctx context.Context, e *entry, rest string, probe bool) ([]nestedServer, error) {
	supports, err := m.nestedProbeSupported(ctx, e)
	if err != nil {
		return nil, err
	}
	if !supports {
		return nil, errors.New("вложенный набор старой версии: обновите его для навигации")
	}
	res, err := m.nestedRead(ctx, e, "list_servers", map[string]any{"server": rest, "probe": probe}, nestedInventoryBudget(probe))
	if err != nil {
		return nil, err
	}
	var out struct {
		Servers []nestedServer `json:"servers"`
	}
	if err := nestedJSON(res, &out); err != nil {
		return nil, err
	}
	return scrubNestedServers(out.Servers, e.secretList()), nil
}

// nestedRows разворачивает дерево на hops уровней от startRest (пусто — сам
// набор). path у строк — внешний, root/…; parent — путь родителя; depth
// начинается с baseDepth. Обход идёт только по новым наборам: имена детей
// внутри уже содержат их путь, поэтому внешний путь — root + "/" + name.
func (m *Manager) nestedRows(ctx context.Context, e *entry, startRest string, probe bool, hops, baseDepth int) ([]serverInfo, error) {
	root := e.server().Name
	parentPath := root
	if startRest != "" {
		parentPath = root + "/" + startRest
	}
	type level struct {
		rest   string
		parent string
		depth  int
	}
	current := []level{{rest: startRest, parent: parentPath, depth: baseDepth}}
	rows := make([]serverInfo, 0, 16)
	var deepErr error
	for hop := 0; hop < hops; hop++ {
		next := make([]level, 0, 4)
		for _, cur := range current {
			var children []nestedServer
			var err error
			if cur.rest == "" {
				children, err = m.nestedServers(ctx, e, probe)
			} else {
				children, err = m.nestedSubServers(ctx, e, cur.rest, probe)
			}
			if err != nil {
				// Первый уровень решает, живой ли путь; глубже — частичный
				// ответ с ошибкой: молча терять ветку нельзя.
				if hop == 0 {
					return nil, err
				}
				if deepErr == nil {
					deepErr = err
				}
				continue
			}
			for _, s := range children {
				if !s.Enabled {
					continue
				}
				name := root + "/" + s.Name
				hint := s.Hint
				if hint == "" && s.Kind == "set" {
					hint = nestedHint(name)
				}
				healthy, state, unknown := nestedHealth(s)
				description := s.Description
				if description == "" {
					description = hint
				}
				rows = append(rows, scrubServerInfo(serverInfo{
					Name:        name,
					Description: description,
					Type:        s.Type,
					Enabled:     s.Enabled,
					Healthy:     healthy,
					Unknown:     unknown,
					State:       state,
					Error:       s.Error,
					Tags:        s.Tags,
					Hint:        hint,
					Kind:        s.Kind,
					Chain:       s.Chain,
					Parent:      cur.parent,
					Depth:       cur.depth,
				}, e.secretList()))
				if s.Kind == "set" {
					next = append(next, level{rest: s.Name, parent: name, depth: cur.depth + 1})
				}
			}
		}
		current = next
		if len(current) == 0 {
			break
		}
	}
	return rows, deepErr
}

func (m *Manager) nestedInfo(ctx context.Context, e *entry) (kind string, chain []string, chainErr string) {
	if !e.isSet() {
		return "", nil, ""
	}
	if !e.conn.live() {
		if inv, errText, ok := e.nestedCache(time.Now()); ok && errText == "" {
			return "set", enabledChain(inv), ""
		}
		return "set", nil, ""
	}
	servers, err := m.nestedServers(ctx, e, false)
	if err != nil {
		if errors.Is(err, errNotSet) {
			return "", nil, ""
		}
		return "set", nil, err.Error()
	}
	return "set", enabledChain(servers), ""
}

func enabledChain(servers []nestedServer) []string {
	chain := make([]string, 0, len(servers))
	for _, s := range servers {
		if s.Enabled {
			chain = append(chain, s.Name)
		}
	}
	return chain
}

// ─── каталог и схемы ──────────────────────────────────────────────────────────

// nestedCommands — вложенный list_commands с detail/refresh.
// Server у каждой строки — rest: внешний уровень сам префиксует путём.
func (m *Manager) nestedCommands(ctx context.Context, e *entry, rest, detail string, refresh bool) ([]commandInfo, error) {
	args := map[string]any{"server": rest, "maxBytes": maxAllowedBytes}
	if detail != "" {
		args["detail"] = detail
	}
	if refresh {
		args["refresh"] = true
		e.clearNestedInventory()
	}
	res, err := m.nestedRead(ctx, e, "list_commands", args, m.callTimeoutMs(0))
	if err != nil {
		return nil, err
	}
	cmds, err := parseNestedCommands(res)
	if err != nil {
		return nil, err
	}
	secrets := e.secretList()
	for i := range cmds {
		cmds[i] = scrubCommandInfo(cmds[i], secrets)
		// scrubCommandInfo аннотации не трогает: заголовок из внутреннего
		// набора мог нести секрет внешнего.
		cmds[i].Annotations = scrubAnnotations(cmds[i].Annotations, secrets)
		cmds[i].Server = rest
		if cmds[i].Command == "" {
			cmds[i].Command = cmds[i].Name
		}
	}
	return cmds, nil
}

// parseNestedCommands понимает все уровни detail: массив имён, подписей или
// записей каталога (с annotations, если внутренний набор их прислал).
func parseNestedCommands(res *mcp.CallToolResult) ([]commandInfo, error) {
	if res == nil {
		return nil, errors.New("вложенный набор вернул пустой ответ")
	}
	if res.IsError {
		return nil, errors.New(resultMessage(res))
	}
	var items []json.RawMessage
	if err := json.Unmarshal([]byte(resultMessage(res)), &items); err != nil {
		return nil, fmt.Errorf("каталог вложенного набора: %w", err)
	}
	out := make([]commandInfo, 0, len(items))
	for _, item := range items {
		var s string
		if err := json.Unmarshal(item, &s); err == nil {
			cmd := commandInfo{Name: s, Command: s}
			if name, params, ok := splitSignature(s); ok {
				cmd.Name, cmd.Command, cmd.Params = name, name, params
			}
			out = append(out, cmd)
			continue
		}
		var c struct {
			Name        string               `json:"name"`
			Command     string               `json:"command"`
			Description string               `json:"description"`
			Annotations *mcp.ToolAnnotations `json:"annotations"`
		}
		if err := json.Unmarshal(item, &c); err != nil {
			return nil, fmt.Errorf("каталог вложенного набора: %w", err)
		}
		if c.Name == "" {
			c.Name = c.Command
		}
		if c.Command == "" {
			c.Command = c.Name
		}
		out = append(out, commandInfo{Name: c.Name, Command: c.Command, Description: c.Description, Annotations: c.Annotations})
	}
	return out, nil
}

// splitSignature разбирает "name(a, b)" уровня signatures в имя и обязательные
// параметры: без них внешний detail: "signatures" потерял бы скобки.
func splitSignature(s string) (string, []string, bool) {
	open := strings.IndexByte(s, '(')
	if open < 0 {
		return s, nil, false
	}
	closeIdx := strings.LastIndexByte(s, ')')
	if closeIdx < open {
		return s, nil, false
	}
	name := strings.TrimSpace(s[:open])
	body := strings.TrimSpace(s[open+1 : closeIdx])
	var params []string
	if body != "" {
		for _, p := range strings.Split(body, ",") {
			if p = strings.TrimSpace(p); p != "" {
				params = append(params, p)
			}
		}
	}
	return name, params, true
}

// nestedDescribe — вложенный describe_commands; Server у схемы — rest.
func (m *Manager) nestedDescribe(ctx context.Context, e *entry, rest string, names []string, refresh bool) ([]commandSchema, []string, error) {
	args := map[string]any{"server": rest, "maxBytes": maxAllowedBytes}
	if len(names) > 0 {
		args["command_names"] = names
	}
	if refresh {
		args["refresh"] = true
	}
	// Внутри вызывающего бюджета описание живёт по его остатку: свой
	// requestTimeout мог бы оказаться длиннее или обнулиться. Без дедлайна
	// снаружи — прежний таймаут запроса.
	timeoutMs := m.callTimeoutMs(0)
	if _, ok := ctx.Deadline(); ok {
		timeoutMs = remainingTimeoutMs(ctx)
	}
	res, err := m.nestedRead(ctx, e, "describe_commands", args, timeoutMs)
	if err != nil {
		return nil, nil, err
	}
	var out struct {
		Commands []struct {
			Name        string `json:"name"`
			Description string `json:"description,omitempty"`
			// Схемы — байты вложенного набора: any превратил бы число больше
			// 2^53 в float64 и округлил его до маскировки.
			InputSchema  json.RawMessage      `json:"inputSchema,omitempty"`
			OutputSchema json.RawMessage      `json:"outputSchema,omitempty"`
			Annotations  *mcp.ToolAnnotations `json:"annotations,omitempty"`
		} `json:"commands"`
		Missing []string `json:"missing"`
	}
	if err := nestedJSON(res, &out); err != nil {
		return nil, nil, err
	}
	schemas := make([]commandSchema, 0, len(out.Commands))
	for _, c := range out.Commands {
		schemas = append(schemas, commandSchema{
			Server:       rest,
			Name:         c.Name,
			Description:  c.Description,
			InputSchema:  c.InputSchema,
			OutputSchema: c.OutputSchema,
			Annotations:  c.Annotations,
		})
	}
	return schemas, out.Missing, nil
}

// nestedTool — дескриптор одного инструмента вложенного набора: его форма и
// annotations, как у локального каталога.
func (m *Manager) nestedTool(ctx context.Context, e *entry, rest, tool string) (*mcp.Tool, error) {
	schemas, _, err := m.nestedDescribe(ctx, e, rest, []string{tool}, false)
	if err != nil {
		return nil, err
	}
	for _, s := range schemas {
		if s.Name != tool {
			continue
		}
		return &mcp.Tool{
			Name:         s.Name,
			Description:  s.Description,
			InputSchema:  s.InputSchema,
			OutputSchema: s.OutputSchema,
			Annotations:  s.Annotations,
		}, nil
	}
	return nil, fmt.Errorf("неизвестный инструмент %q у %s/%s", tool, e.server().Name, rest)
}

// nestedInvoke — вложенный invoke_command: имя инструмента не меняется,
// maxBytes и остаток timeoutMs уходят внутрь.
func (m *Manager) nestedInvoke(ctx context.Context, e *entry, rest, tool string, params json.RawMessage, maxBytes, timeoutMs int) (*mcp.CallToolResult, error) {
	args := map[string]any{"server": rest, "command_name": tool}
	if len(params) > 0 {
		args["parameters"] = params
	}
	if maxBytes > 0 {
		args["maxBytes"] = maxBytes
	}
	if timeoutMs > 0 {
		args["timeoutMs"] = timeoutMs
	}
	return m.nestedCall(ctx, e, "invoke_command", args, timeoutMs)
}

// ─── восстановление ответа, усечённого внутренним набором ───────────────────

// nestedRestoreMaxBytes — потолок чтения восстановленного ответа. Паритет с
// потолком кадра/события транспорта go-sdk (DefaultMaxLineLength и
// DefaultMaxEventSize — 16 МиБ): больше внутренний набор всё равно не вернёт.
const nestedRestoreMaxBytes = 16 << 20

// nestedRestoreTimeout ограничивает GET /tool-out, когда у контекста вызова
// нет своего дедлайна.
const nestedRestoreTimeout = 30 * time.Second

// restoreNestedAnswer возвращает полный ответ, если внутренний набор усек его
// своим truncateResult. Внутренний предел (1 МиБ) срабатывает раньше внешнего,
// а его маркер ведёт в выгрузку, недоступную клиенту внешнего набора; поэтому
// хвост забирается здесь, и внешний truncateResult режет ответ один раз —
// уже со своим, доступным клиенту маркером. IsError/Meta сохраняются.
// Structured-ответ с _mcprig_truncated восстанавливается в структуру (Content —
// её компактный JSON); если структуры-маркера нет, но Content несёт текстовый
// маркер (ветка C: большой текст и малый StructuredContent), полный текст
// восстанавливается с сохранением структуры. Без маркера ответ не меняется.
// Восстановление никогда не валит вызов: не вышло — усечённый ответ получает
// честную пометку.
func (m *Manager) restoreNestedAnswer(ctx context.Context, e *entry, res *mcp.CallToolResult) *mcp.CallToolResult {
	if res == nil {
		return res
	}
	if ref, ok := nestedStructuredRef(res); ok {
		full, err := m.readNestedDump(ctx, e, ref)
		if err != nil {
			return annotateNestedCut(res, "", err)
		}
		if rawRes, ok := nestedRawDump(res, full); ok {
			return withoutToolOutMeta(rawRes)
		}
		value, err := decodeNestedStructuredDump(full)
		if err != nil {
			return annotateNestedCut(res, "", err)
		}
		out, err := replaceStructuredResult(res, value)
		if err != nil {
			return annotateNestedCut(res, "", err)
		}
		return out
	}
	var text *mcp.TextContent
	for _, item := range res.Content {
		if t, ok := item.(*mcp.TextContent); ok && nestedCutRef(t.Text) != "" {
			text = t
			break
		}
	}
	if text == nil {
		return res
	}
	ref := nestedCutRef(text.Text)
	full, err := m.readNestedDump(ctx, e, ref)
	if err != nil {
		if res.StructuredContent != nil {
			// Ветка C: структура цела и не является маркером; подменять её
			// текстом нельзя, поэтому пометка дописывается только к Content.
			// Токен внутренней выгрузки в тексте не оставляем; полученные
			// нетекстовые блоки остаются клиенту.
			cp := *res
			note := "полный ответ внутреннего набора недоступен: " + err.Error() +
				"; токен выгрузки убран, путь или маркер могут остаться"
			content := []mcp.Content{&mcp.TextContent{Text: stripNestedSpillToken(text.Text) + "\n[" + note + "]"}}
			content = append(content, nonTextContent(res.Content)...)
			cp.Content = content
			return &cp
		}
		return annotateNestedCut(res, text.Text, err)
	}
	if rawRes, ok := nestedRawTextDump(res, full); ok {
		return withoutToolOutMeta(rawRes)
	}
	cp := *res
	content := []mcp.Content{&mcp.TextContent{Text: full}}
	content = append(content, nonTextContent(res.Content)...)
	cp.Content = content
	return &cp
}

// nestedRawTextDump recognizes a text-fallback cut whose dump holds the full
// raw CallToolResult JSON. The machine-readable raw-dump marker is written by
// spillFullResult independently of which blocks survived on the intermediate
// wire (a large attachment may live only in the dump); ordinary JSON text
// answers carry no marker and stay text answers.
func nestedRawTextDump(_ *mcp.CallToolResult, full string) (*mcp.CallToolResult, bool) {
	if !hasRawResultDumpMarker(full) {
		return nil, false
	}
	dec := json.NewDecoder(strings.NewReader(full))
	dec.UseNumber()
	var dumped mcp.CallToolResult
	if err := dec.Decode(&dumped); err != nil {
		return nil, false
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return nil, false
	}
	if dumped.StructuredContent == nil || len(dumped.Content) == 0 {
		return nil, false
	}
	if len(nonTextContent(dumped.Content)) == 0 {
		return nil, false
	}
	return &dumped, true
}

// hasRawResultDumpMarker reports whether full is a raw CallToolResult dump
// written by spillFullResult. The marker is a top-level member, so ordinary
// JSON text without it is never mistaken for an MCP result.
func hasRawResultDumpMarker(full string) bool {
	dec := json.NewDecoder(strings.NewReader(full))
	var header struct {
		Marker string `json:"_mcprig_raw_result"`
	}
	if err := dec.Decode(&header); err != nil {
		return false
	}
	return header.Marker == rawResultDumpMarkerValue
}

// nestedRawDump recognizes a mixed structural cut whose dump holds the full
// raw CallToolResult JSON instead of the compact structuredContent: the raw
// response is larger than the marker's original_bytes and decodes as a result.
func nestedRawDump(res *mcp.CallToolResult, full string) (*mcp.CallToolResult, bool) {
	root, ok := res.StructuredContent.(map[string]any)
	if !ok {
		return nil, false
	}
	meta, ok := root["_mcprig_truncated"].(map[string]any)
	if !ok {
		return nil, false
	}
	var original int64
	switch n := meta["original_bytes"].(type) {
	case json.Number:
		v, err := n.Int64()
		if err != nil {
			return nil, false
		}
		original = v
	case float64:
		original = int64(n)
	case int:
		original = int64(n)
	case int64:
		original = n
	default:
		return nil, false
	}
	if original <= 0 || int64(len(full)) == original {
		return nil, false
	}
	var dumped mcp.CallToolResult
	if err := json.Unmarshal([]byte(full), &dumped); err != nil {
		return nil, false
	}
	if dumped.StructuredContent == nil || len(dumped.Content) == 0 {
		return nil, false
	}
	return &dumped, true
}

// nestedStructuredRef ищет ссылку нового structured-маркера только в
// StructuredContent._mcprig_truncated.ref. Content для этого не читается:
// text-only ответ с JSON-текстом, где встретился похожий ключ, остаётся
// текстом и восстанавливается лишь по прежнему/сырому маркеру.
func nestedStructuredRef(res *mcp.CallToolResult) (string, bool) {
	if res.StructuredContent == nil {
		return "", false
	}
	return structuredTruncatedRef(res.StructuredContent)
}

// structuredTruncatedRef читает _mcprig_truncated.ref из JSON-значения, но
// только при полной форме нового маркера: объект метаданных содержит
// непустой строковый ref и неотрицательные целые original_bytes,
// returned_items, total_items. Неполная форма — чужой JSON с похожим ключом,
// не маркер.
func structuredTruncatedRef(v any) (string, bool) {
	root, ok := v.(map[string]any)
	if !ok {
		return "", false
	}
	meta, ok := root["_mcprig_truncated"].(map[string]any)
	if !ok {
		return "", false
	}
	ref, ok := meta["ref"].(string)
	if !ok || strings.TrimSpace(ref) == "" {
		return "", false
	}
	for _, k := range []string{"original_bytes", "returned_items", "total_items"} {
		val, exists := meta[k]
		if !exists || !isJSONNumberValue(val) {
			return "", false
		}
	}
	return ref, true
}

// isJSONNumberValue сообщает, что значение счётчика — неотрицательное целое
// число: строки, дроби, отрицательные и нечисловые типы не годятся.
func isJSONNumberValue(v any) bool {
	switch n := v.(type) {
	case json.Number:
		i, err := n.Int64()
		return err == nil && i >= 0
	case float64:
		return n >= 0 && math.Trunc(n) == n && n <= math.MaxInt64
	case float32:
		f := float64(n)
		return f >= 0 && math.Trunc(f) == f && f <= math.MaxInt64
	case int:
		return n >= 0
	case int8:
		return n >= 0
	case int16:
		return n >= 0
	case int32:
		return n >= 0
	case int64:
		return n >= 0
	case uint, uint8, uint16, uint32, uint64:
		return true
	}
	return false
}

// decodeNestedStructuredDump декодирует полный structuredContent дампа с
// UseNumber, чтобы не потерять числа больше 2^53.
func decodeNestedStructuredDump(full string) (any, error) {
	dec := json.NewDecoder(strings.NewReader(full))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, fmt.Errorf("выгрузка не является JSON: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, errors.New("выгрузка содержит лишние данные после JSON")
	}
	return v, nil
}

// replaceStructuredResult собирает восстановленный structured-ответ: тот же
// payload в StructuredContent и его компактный JSON в единственном Content.
func replaceStructuredResult(res *mcp.CallToolResult, value any) (*mcp.CallToolResult, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	content := []mcp.Content{&mcp.TextContent{Text: string(raw)}}
	content = append(content, nonTextContent(res.Content)...)
	return &mcp.CallToolResult{
		IsError:           res.IsError,
		Content:           content,
		StructuredContent: value,
		Meta:              res.Meta,
	}, nil
}

// nestedCutRef достаёт ссылку на полный ответ из внутреннего маркера: только
// структурные позиции — ключ _truncated объекта, последний элемент массива
// или сырой суффикс. Поиск по всему тексту ловил бы маркер в чужом ответе.
func nestedCutRef(text string) string {
	var v any
	if json.Unmarshal([]byte(text), &v) == nil {
		mark := ""
		switch t := v.(type) {
		case map[string]any:
			mark, _ = t["_truncated"].(string)
		case []any:
			if n := len(t); n > 0 {
				mark, _ = t[n-1].(string)
			}
		}
		if !strings.HasPrefix(mark, "ответ усечён: ") {
			return ""
		}
		return refAfterFullAnswer(mark)
	}
	const rawLead = "\n[обрезано: "
	// Сырой срез ответа со structuredContent несёт после маркера вторую
	// строку-пояснение; отрезаем её, иначе скобка маркера не последняя.
	text = strings.TrimSuffix(text, structuredCutNote)
	i := strings.LastIndex(text, rawLead)
	if i < 0 || !strings.HasSuffix(text, "]") {
		return ""
	}
	return refAfterFullAnswer(strings.TrimSuffix(text[i+len(rawLead):], "]"))
}

// refAfterFullAnswer вырезает REF из «…, полный ответ — REF».
func refAfterFullAnswer(s string) string {
	const lead = "полный ответ — "
	i := strings.Index(s, lead)
	if i < 0 {
		return ""
	}
	return strings.TrimSpace(s[i+len(lead):])
}

// readNestedDump читает выгрузку внутреннего набора: локальный файл (stdio)
// или /tool-out этого же набора (HTTP). Локальная ветка — только для stdio:
// HTTP-набор не пишет файлов на этот хост, и его крафченый маркер не должен
// становиться чтением произвольного анонимного дампа. Маркер HTTP-набора
// приходит и абсолютным адресом, и прежним относительным, и с id набора в
// пути (/tool-out/<set>/<dump>): имя выгрузки — последний сегмент, форма
// 16 hex. Хост маркера не доверенный, GET всё равно идёт по адресу из
// конфига (fetchNestedDump).
func (m *Manager) readNestedDump(ctx context.Context, e *entry, ref string) (string, error) {
	if rest, ok := strings.CutPrefix(ref, "/tool-out/"); ok {
		name, token, _ := strings.Cut(rest, "?")
		return m.fetchNestedDump(ctx, e, dumpFromPath(name), dumpToken(token))
	}
	if u, err := url.Parse(ref); err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" {
		rest, ok := strings.CutPrefix(u.Path, "/tool-out/")
		if !ok {
			return "", errors.New("маркер не называет выгрузку набора")
		}
		return m.fetchNestedDump(ctx, e, dumpFromPath(rest), u.Query().Get("t"))
	}
	if e.server().Transport != config.TransportStdio {
		return "", errors.New("маркер называет локальную выгрузку, но внутренний набор не stdio")
	}
	path, query, _ := strings.Cut(ref, "?")
	return readLocalNestedDump(path, dumpToken(query))
}

// dumpFromPath — имя выгрузки из хвоста пути /tool-out/: последний сегмент,
// с id набора впереди (/tool-out/<set>/<dump>) или без него (прежний
// /tool-out/<dump>). До токена маркер называл имя и пояснение через пробел:
// имя — первое поле. Пустой хвост (маркер назвал каталог) отвергнет isDumpName.
func dumpFromPath(rest string) string {
	if i := strings.LastIndexByte(rest, '/'); i >= 0 {
		rest = rest[i+1:]
	}
	if i := strings.IndexByte(rest, ' '); i >= 0 {
		rest = rest[:i]
	}
	return rest
}

// dumpToken достаёт ?t= из query маркера; битый query токена не даёт.
func dumpToken(query string) string {
	if query == "" {
		return ""
	}
	q, err := url.ParseQuery(query)
	if err != nil {
		return ""
	}
	return q.Get("t")
}

// readLocalNestedDump читает выгрузку stdio-набора. Имя проверяется по форме
// createToolOut, путь — прямой ребёнок доверенного tool-out (своего или
// глобального DefaultStateDir), владелец — по .owner: одна строка "<fp> <token>".
// У stdio ключа нет, поэтому первым полем обязан быть AnonymousOwner, а второе
// поле обязано совпасть с непустым ?t=<token> маркера (constant-time). Пустая
// строка и любой другой отпечаток — отказ: иначе крафченый маркер вытянул бы
// чужой файл.
func readLocalNestedDump(path, token string) (string, error) {
	base := filepath.Base(path)
	if !strings.HasSuffix(base, ".txt") || !isDumpName(strings.TrimSuffix(base, ".txt")) {
		return "", errors.New("маркер не называет выгрузку набора")
	}
	// Путь маркера — прямой ребёнок доверенного tool-out: своего каталога
	// процесса или глобального каталога состояния. Второй нужен панельному
	// деплою: вложенный stdio-процесс не наследует MCPRIG_DATA_DIR и пишет
	// выгрузки в DefaultStateDir/tool-out. Остальное (другой каталог, ..
	// симлинк) отвергается до открытия.
	fileAbs, err := filepath.Abs(path)
	if err != nil {
		return "", errors.New("маркер не называет выгрузку набора")
	}
	var rootAbs string
	for _, candidate := range []string{toolOutDir(), toolout.Dir(platform.DefaultStateDir())} {
		abs, err := filepath.Abs(candidate)
		if err == nil && filepath.Dir(fileAbs) == abs {
			rootAbs = abs
			break
		}
	}
	if rootAbs == "" {
		return "", errors.New("маркер не называет выгрузку набора")
	}
	rootReal, err := toolout.TrustedDir(rootAbs)
	if err != nil {
		return "", errors.New("выгрузка внутреннего набора не найдена")
	}
	root, err := os.OpenRoot(rootReal)
	if err != nil {
		return "", errors.New("выгрузка внутреннего набора не найдена")
	}
	defer func() { _ = root.Close() }()
	fi, err := root.Lstat(base)
	if err != nil || !fi.Mode().IsRegular() {
		return "", errors.New("выгрузка внутреннего набора не найдена")
	}
	owner, err := root.ReadFile(strings.TrimSuffix(base, ".txt") + ".owner")
	if err != nil {
		return "", errors.New("выгрузка внутреннего набора не найдена")
	}
	fields := strings.Fields(string(owner))
	if len(fields) == 0 {
		return "", errors.New("выгрузка внутреннего набора не найдена")
	}
	if subtle.ConstantTimeCompare([]byte(fields[0]), []byte(toolout.AnonymousOwner)) != 1 {
		return "", errors.New("выгрузка принадлежит другому ключу")
	}
	// Токен обязателен всегда и сверяется постоянно-временным сравнением:
	// маркер без ?t= не отключает проверку владельца выгрузки.
	if token == "" || len(fields) < 2 || fields[1] == "" || subtle.ConstantTimeCompare([]byte(token), []byte(fields[1])) != 1 {
		return "", errors.New("токен выгрузки не совпадает")
	}
	f, err := root.Open(base)
	if err != nil {
		return "", errors.New("выгрузка внутреннего набора не найдена")
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, nestedRestoreMaxBytes+1))
	if err != nil {
		return "", fmt.Errorf("чтение выгрузки: %w", err)
	}
	if len(data) > nestedRestoreMaxBytes {
		return "", fmt.Errorf("полный ответ больше %d МиБ", nestedRestoreMaxBytes>>20)
	}
	return string(data), nil
}

// fetchNestedDump забирает /tool-out у HTTP-набора по тому же адресу, что в
// конфиге (host закреплён, кросс-хостовый редирект отклоняется), с заголовками
// сервера: ключ, которым внешний набор ходит в этот набор, тот же, что у
// выгрузки; токен самой выгрузки едет в ?t=. OAuth-токен здесь недоступен —
// тогда честная деградация.
func (m *Manager) fetchNestedDump(ctx context.Context, e *entry, name, token string) (string, error) {
	if !isDumpName(name) {
		return "", errors.New("маркер не называет выгрузку набора")
	}
	srv := e.server()
	if srv.Transport != config.TransportHTTP || srv.URL == "" {
		return "", errors.New("маркер называет /tool-out, но внутренний набор не HTTP")
	}
	u, err := url.Parse(srv.URL)
	if err != nil {
		return "", fmt.Errorf("url внутреннего набора: %w", err)
	}
	redacted := u.Scheme + "://" + u.Host + "/tool-out/" + name
	target := redacted
	if token != "" {
		target += "?t=" + url.QueryEscape(token)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return "", err
	}
	var transport http.RoundTripper
	if len(srv.Headers) > 0 {
		transport = firstHopHeaders{next: http.DefaultTransport, headers: srv.Headers}
	}
	client := &http.Client{
		Timeout:       nestedRestoreTimeout,
		Transport:     transport,
		CheckRedirect: downstream.SameHostRedirect,
	}
	resp, err := client.Do(req)
	if err != nil {
		// url.Error называет полный адрес запроса, включая ?t=: текст уходит
		// клиенту, поэтому query заменяем redacted-адресом без токена. При
		// редиректе url.Error несёт адрес последнего хопа, а не target, —
		// поэтому гасим и само значение токена в обоих видах.
		msg := strings.ReplaceAll(err.Error(), target, redacted)
		if token != "" {
			for _, v := range [2]string{url.QueryEscape(token), token} {
				msg = strings.ReplaceAll(msg, "?t="+v, "")
				msg = strings.ReplaceAll(msg, v, "***")
			}
		}
		return "", fmt.Errorf("GET /tool-out: %s", msg)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("GET /tool-out: %s", resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, nestedRestoreMaxBytes+1))
	if err != nil {
		return "", fmt.Errorf("чтение /tool-out: %w", err)
	}
	if len(data) > nestedRestoreMaxBytes {
		return "", fmt.Errorf("полный ответ больше %d МиБ", nestedRestoreMaxBytes>>20)
	}
	return string(data), nil
}

// firstHopHeaders adds configured server headers to the original request only:
// on redirect hops (r.Response != nil) secrets must not be replayed to another
// path, even on the same host, and the caller's Header stays unmutated.
type firstHopHeaders struct {
	next    http.RoundTripper
	headers map[string]string
}

func (t firstHopHeaders) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Response != nil {
		return t.next.RoundTrip(r)
	}
	clone := r.Clone(r.Context())
	for k, v := range t.headers {
		clone.Header.Set(k, v)
	}
	return t.next.RoundTrip(clone)
}

// isDumpName — форма имени createToolOut: 16 hex, без пути. Крафченое имя не
// должно выйти за /tool-out.
func isDumpName(name string) bool {
	if len(name) != 16 {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// annotateNestedCut оставляет усечённый ответ, но убирает ложную подсказку:
// полный ответ недоступен, и вот почему. JSON остаётся валидным — пометка
// уходит в сам маркер, а не строкой после документа. Для structured-ответа с
// _mcprig_truncated пометка добавляется внутрь этого объекта, Content
// пересериализуется в компактный JSON обновлённого StructuredContent.
func annotateNestedCut(res *mcp.CallToolResult, text string, cause error) *mcp.CallToolResult {
	baseNote := "полный ответ внутреннего набора недоступен: " + cause.Error()
	structuredNote := baseNote + "; указатель на выгрузку внутреннего набора убран"
	if out, ok := annotateStructuredCut(res, structuredNote); ok {
		return out
	}
	// В текстовых ветках токен выгрузки убран, но путь и сам маркер могут
	// остаться — обещать «указатель убран» здесь нельзя.
	textNote := baseNote + "; токен выгрузки убран, путь или маркер могут остаться"
	var v any
	if json.Unmarshal([]byte(text), &v) == nil {
		switch t := v.(type) {
		case map[string]any:
			if s, ok := t["_truncated"].(string); ok {
				t["_truncated"] = stripNestedSpillToken(s) + "; " + textNote
				if raw, err := json.Marshal(t); err == nil {
					return replaceResultText(res, string(raw))
				}
			}
		case []any:
			if n := len(t); n > 0 {
				if s, ok := t[n-1].(string); ok {
					t[n-1] = stripNestedSpillToken(s) + "; " + textNote
					if raw, err := json.Marshal(t); err == nil {
						return replaceResultText(res, string(raw))
					}
				}
			}
		}
	}
	return replaceResultText(res, stripNestedSpillToken(text)+"\n["+textNote+"]")
}

// stripNestedSpillToken убирает ВСЕ вхождения ?t=<token> из текстового
// маркера внутреннего набора в ветке недоступного restore: токен чужой
// выгрузки незачем отдавать клиенту внешнего набора (сам маркер и путь не
// трогаем — их читает человек). Тексты без ?t= не меняются.
func stripNestedSpillToken(s string) string {
	const marker = "?t="
	for {
		i := strings.Index(s, marker)
		if i < 0 {
			return s
		}
		j := i + len(marker)
		for j < len(s) {
			c := s[j]
			if c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == ']' || c == '"' || c == ')' || c == ',' {
				break
			}
			j++
		}
		s = s[:i] + s[j:]
	}
}

// annotateStructuredCut добавляет note в _mcprig_truncated structured-ответа,
// сохраняя остальные поля и исходные ключи. Указатели внутренней выгрузки
// (ref, local_path) из копии маркера удаляются: клиенту внешнего набора они
// недоступны и раскрывали бы внутренний токен/путь. Работает только когда
// StructuredContent — map с _mcprig_truncated map: text-only ответ и
// structured не-map не превращаются в map из текста.
func annotateStructuredCut(res *mcp.CallToolResult, note string) (*mcp.CallToolResult, bool) {
	rootSrc, ok := res.StructuredContent.(map[string]any)
	if !ok {
		return nil, false
	}
	metaSrc, ok := rootSrc["_mcprig_truncated"].(map[string]any)
	if !ok {
		return nil, false
	}
	root := cloneShallowMap(rootSrc)
	meta := cloneShallowMap(metaSrc)
	delete(meta, "local_path")
	delete(meta, "ref")
	meta["note"] = note
	root["_mcprig_truncated"] = meta
	raw, err := json.Marshal(root)
	if err != nil {
		return nil, false
	}
	content := []mcp.Content{&mcp.TextContent{Text: string(raw)}}
	content = append(content, nonTextContent(res.Content)...)
	return &mcp.CallToolResult{
		IsError:           res.IsError,
		Content:           content,
		StructuredContent: root,
		Meta:              res.Meta,
	}, true
}

func cloneShallowMap(m map[string]any) map[string]any {
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

// replaceResultText подменяет текстовый блок, сохраняя IsError, Meta и
// уже доставленные нетекстовые блоки ответа.
func replaceResultText(res *mcp.CallToolResult, text string) *mcp.CallToolResult {
	content := []mcp.Content{&mcp.TextContent{Text: text}}
	content = append(content, nonTextContent(res.Content)...)
	return &mcp.CallToolResult{
		IsError: res.IsError,
		Content: content,
		Meta:    res.Meta,
	}
}

// nestedCatalog — каталог вложенного набора одним вызовом list_commands:
// документы индекса без meta-tools самого набора. Один упавший ребёнок не
// прячет остальных: его ошибка уходит в поиск отдельной строкой.
func (m *Manager) nestedCatalog(ctx context.Context, e *entry) ([]nestedDoc, []searchServerErr, error) {
	servers, err := m.nestedServers(ctx, e, false)
	if err != nil {
		return nil, nil, err
	}
	names := make([]string, 0, nestedMaxServers)
	for _, s := range servers {
		if !s.Enabled {
			continue
		}
		if len(names) == nestedMaxServers {
			break
		}
		names = append(names, s.Name)
	}
	if len(names) == 0 {
		return nil, nil, nil
	}
	res, err := m.nestedRead(ctx, e, "list_commands", map[string]any{
		"servers":  names,
		"maxBytes": maxAllowedBytes,
	}, m.callTimeoutMs(0))
	if err != nil {
		return nil, nil, err
	}
	if res == nil || res.IsError {
		if res == nil {
			return nil, nil, errors.New("вложенный набор вернул пустой ответ")
		}
		return nil, nil, errors.New(resultMessage(res))
	}
	var byServer map[string]json.RawMessage
	if err := json.Unmarshal([]byte(resultMessage(res)), &byServer); err != nil {
		return nil, nil, fmt.Errorf("каталог вложенного набора: %w", err)
	}
	root := e.server().Name
	docs := make([]nestedDoc, 0, 32)
	var errs []searchServerErr
	for _, child := range names {
		raw, ok := byServer[child]
		if !ok {
			continue
		}
		var items []json.RawMessage
		if err := json.Unmarshal(raw, &items); err != nil {
			// {"error": "…"}: ребёнок не ответил, остальные индексируются.
			errs = append(errs, searchServerErr{Server: root + "/" + child, Error: childErrReason(raw)})
			continue
		}
		for _, item := range items {
			var c struct {
				Name        string               `json:"name"`
				Command     string               `json:"command"`
				Description string               `json:"description"`
				Annotations *mcp.ToolAnnotations `json:"annotations"`
			}
			if err := json.Unmarshal(item, &c); err != nil {
				continue
			}
			name := c.Name
			if name == "" {
				name = c.Command
			}
			if name == "" || metaToolNames[name] {
				continue
			}
			docs = append(docs, nestedDoc{Child: root + "/" + child, Tool: &mcp.Tool{Name: name, Description: c.Description, Annotations: c.Annotations}})
			if len(docs) >= nestedMaxDocs {
				return docs, errs, nil
			}
		}
	}
	return docs, errs, nil
}

// childErrReason достаёт причину отказа ребёнка из {"error": "…"}; сырой
// текст — запасной вариант, если поля нет.
func childErrReason(raw json.RawMessage) string {
	var e struct {
		Error string `json:"error"`
	}
	if err := json.Unmarshal(raw, &e); err == nil && e.Error != "" {
		return e.Error
	}
	return strings.TrimSpace(string(raw))
}
