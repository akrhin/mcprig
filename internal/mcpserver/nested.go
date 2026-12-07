package mcpserver

// Вложенный набор — апстрим, который сам является набором mcprig. Его серверы
// адресуются как <набор>/<сервер>: снаружи это один сервер, внутри — дерево.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/healthconst"
)

const (
	// nestedInventoryTTL — сколько живёт снимок серверов вложенного набора:
	// дерево меняется редко, а list_servers не должен спрашивать его каждый раз.
	nestedInventoryTTL = 60 * time.Second
	// nestedErrorTTL короче: сломанный набор может починиться, и ошибка не
	// должна залипать на весь срок снимка.
	nestedErrorTTL = 15 * time.Second
	// nestedInventoryTimeout — чтобы list_servers не ждал чужих проб.
	nestedInventoryTimeout = 3 * time.Second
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
	Healthy     bool     `json:"healthy"`
	Unknown     bool     `json:"unknown,omitempty"`
	Error       string   `json:"error,omitempty"`
	Tags        []string `json:"tags,omitempty"`
	Hint        string   `json:"hint,omitempty"`
	Kind        string   `json:"kind,omitempty"`
	Chain       []string `json:"chain,omitempty"`
	Parent      string   `json:"parent,omitempty"`
	Depth       int      `json:"depth,omitempty"`
}

// serversView — ответ list_servers, в том числе развёрнутое дерево.
type serversView struct {
	Servers []serverInfo `json:"servers"`
	Version string       `json:"version"`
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
		return nil, "", serverProblem(srv)
	}
	if !root.isSet() {
		// Проба статуса идёт мимо dialSession, поэтому initialize мог ещё не
		// сохраниться: читаем каталог, он же решает, набор ли это.
		if _, err := m.serverTools(ctx, root.server().Name); err != nil {
			return nil, "", err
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
		if !probe {
			e.storeNestedError(err.Error())
		}
		return nil, err
	}
	if !supports {
		err := errors.New("вложенный набор старой версии: обновите его для навигации")
		if !probe {
			e.storeNestedError(err.Error())
		}
		return nil, err
	}
	res, err := m.nestedRead(ctx, e, "list_servers", map[string]any{"probe": probe}, nestedInventoryBudget(probe))
	if err != nil {
		if !probe {
			e.storeNestedError(err.Error())
		}
		return nil, err
	}
	var out struct {
		Servers []nestedServer `json:"servers"`
	}
	if err := nestedJSON(res, &out); err != nil {
		if !probe {
			e.storeNestedError(err.Error())
		}
		return nil, err
	}
	if !probe {
		e.storeNestedServers(out.Servers)
	}
	return out.Servers, nil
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
	obj, ok := schema.(map[string]any)
	if !ok {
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
	return out.Servers, nil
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
				// Первый уровень решает, живой ли путь; глубже — best-effort.
				if hop == 0 {
					return nil, err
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
				rows = append(rows, serverInfo{
					Name:        name,
					Description: s.Description,
					Type:        s.Type,
					Enabled:     s.Enabled,
					Healthy:     s.Healthy,
					Unknown:     s.Unknown,
					Error:       config.ScrubSecrets(s.Error, e.secrets),
					Tags:        s.Tags,
					Hint:        hint,
					Kind:        s.Kind,
					Chain:       s.Chain,
					Parent:      cur.parent,
					Depth:       cur.depth,
				})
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
	return rows, nil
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

// nestedCommands — вложенный list_commands с теми же prefix/detail/refresh.
// Server у каждой строки — rest: внешний уровень сам префиксует путём.
func (m *Manager) nestedCommands(ctx context.Context, e *entry, rest, prefix, detail string, refresh bool) ([]commandInfo, error) {
	args := map[string]any{"server": rest, "maxBytes": maxAllowedBytes}
	if prefix != "" {
		args["prefix"] = prefix
	}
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
	for i := range cmds {
		cmds[i].Server = rest
		if cmds[i].Command == "" {
			cmds[i].Command = cmds[i].Name
		}
	}
	return cmds, nil
}

// parseNestedCommands понимает все уровни detail: массив имён, подписей или
// записей каталога.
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
			Name        string `json:"name"`
			Command     string `json:"command"`
			Description string `json:"description"`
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
		out = append(out, commandInfo{Name: c.Name, Command: c.Command, Description: c.Description})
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
	res, err := m.nestedRead(ctx, e, "describe_commands", args, m.callTimeoutMs(0))
	if err != nil {
		return nil, nil, err
	}
	var out struct {
		Commands []struct {
			Name         string               `json:"name"`
			Description  string               `json:"description,omitempty"`
			InputSchema  any                  `json:"inputSchema,omitempty"`
			OutputSchema any                  `json:"outputSchema,omitempty"`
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
		"detail":   "full",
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
				Name        string `json:"name"`
				Command     string `json:"command"`
				Description string `json:"description"`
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
			docs = append(docs, nestedDoc{Child: root + "/" + child, Tool: &mcp.Tool{Name: name, Description: c.Description}})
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
