package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"sort"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/stats"
)

// publishSchema pushes the whole-set list_commands weight to the panel's
// recorder. Bytes are the JSON of the same answer list_commands builds from
// the cache, so the number costs no downstream call. A server that has no
// cached tools yet is simply absent, as it would be from a live answer.
func (m *Manager) publishSchema() {
	if m.Stats == nil {
		return
	}
	out := make(map[string][]commandInfo)
	tools := 0
	for _, e := range m.allEntries() {
		srv := e.server()
		cached := e.cachedTools()
		if len(cached) == 0 {
			continue
		}
		cmds := make([]commandInfo, 0, len(cached))
		for _, tool := range cached {
			cmds = append(cmds, commandInfo{Server: srv.Name, Name: tool.Name, Command: tool.Name, Description: tool.Description, Params: requiredNames(tool.InputSchema)})
		}
		out[srv.Name] = cmds
		tools += len(cmds)
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return
	}
	size := int64(len(raw))
	m.Stats.SetSchema(stats.Schema{Bytes: size, Tokens: stats.TokensOf(size), Tools: tools})
}

// ─── list_servers ─────────────────────────────────────────────────────────────

type listServersInput struct {
	Filter string `json:"filter,omitempty"`
	// Server — имя вложенного набора или путь внутри него: с ним список
	// разворачивается в дерево.
	Server string `json:"server,omitempty"`
	// Probe — проверять здоровье детей при развёртывании; по умолчанию да.
	Probe *bool `json:"probe,omitempty"`
	// Depth — на сколько уровней разворачивать вложенные наборы (1..2).
	Depth int `json:"depth,omitempty"`
}

// ─── list_commands ────────────────────────────────────────────────────────────

type listCommandsInput struct {
	Server  string   `json:"server,omitempty"`
	Servers []string `json:"servers,omitempty"`
	Prefix  string   `json:"prefix,omitempty"`
	Refresh bool     `json:"refresh,omitempty"`
	// Deprecated: namesOnly is the old spelling of detail: "names".
	NamesOnly bool   `json:"namesOnly,omitempty"`
	Detail    string `json:"detail,omitempty"` // names|brief|signatures|full; omitted = compact entries without inputSchema
	MaxBytes  int    `json:"maxBytes,omitempty"`
	// Depth: 2 — вернуть и каталоги детей вложенного набора inline.
	Depth int `json:"depth,omitempty"`
}

// listDetailLevels — уровни детализации каталога по возрастанию.
var listDetailLevels = []string{"names", "brief", "signatures", "full"}

func listDetailRank(level string) int {
	return slices.Index(listDetailLevels, level) // -1 для неизвестного
}

// listDetailMax — потолок из MCPRIG_LIST_DETAIL_MAX. Переменная читается на
// каждом вызове, а не кэшируется: стенд меняет её между плечами внутри одного
// процесса. Пустое значение — прежний full.
func listDetailMax() (string, error) {
	raw := strings.TrimSpace(os.Getenv("MCPRIG_LIST_DETAIL_MAX"))
	if raw == "" {
		return "full", nil
	}
	if listDetailRank(raw) < 0 {
		return "", fmt.Errorf("MCPRIG_LIST_DETAIL_MAX должен быть одним из: %s", strings.Join(listDetailLevels, ", "))
	}
	return raw, nil
}

// detailLevel resolves the answer's weight. An explicit detail wins over the
// deprecated namesOnly; neither given is the full catalog. The env ceiling
// caps the answer: an explicit full under a brief ceiling is brief, an explicit
// names stays names.
func (in listCommandsInput) detailLevel() (string, error) {
	var level string
	switch in.Detail {
	case "":
		if in.NamesOnly {
			level = "names"
		} else {
			level = "full"
		}
	case "names", "brief", "signatures", "full":
		level = in.Detail
	default:
		return "", fmt.Errorf("detail должен быть одним из: names, brief, signatures, full")
	}
	ceiling, err := listDetailMax()
	if err != nil {
		return "", err
	}
	if listDetailRank(level) > listDetailRank(ceiling) {
		return ceiling, nil
	}
	return level, nil
}

// refreshNames — серверы, чей кэш обновляется по refresh. Без имён чистить
// нечего: запрос без server/servers ниже всё равно кончается errNoTargets.
func (in listCommandsInput) refreshNames() []string {
	names := make([]string, 0, len(in.Servers)+1)
	if in.Server != "" {
		names = append(names, in.Server)
	}
	return append(names, in.Servers...)
}

// ─── describe_commands ────────────────────────────────────────────────────────

type describeCommandsInput struct {
	Server       string   `json:"server"`
	CommandNames []string `json:"command_names"`
	Refresh      bool     `json:"refresh,omitempty"`
	MaxBytes     int      `json:"maxBytes,omitempty"`
}

type commandSchema struct {
	// Server — только у схем вложенного набора: внешний путевой адрес.
	Server       string               `json:"server,omitempty"`
	Name         string               `json:"name"`
	Description  string               `json:"description,omitempty"`
	InputSchema  any                  `json:"inputSchema,omitempty"`
	OutputSchema any                  `json:"outputSchema,omitempty"`
	Annotations  *mcp.ToolAnnotations `json:"annotations,omitempty"`
	// Changed — raw descriptor drifted from tools.lock.json (or the lock is
	// unreadable): invoke is blocked by quarantine until a human approves.
	// Nested paths never set it.
	Changed bool `json:"changed,omitempty"`
}

type describeOut struct {
	Commands []commandSchema `json:"commands"`
	Missing  []string        `json:"missing"`
}

func (m *Manager) describeCommands(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	ctx, cancel := m.callCtx(ctx)
	defer cancel()
	var in describeCommandsInput
	if err := strictArgs(req, &in, "", "server", "command_names", "refresh", "maxBytes"); err != nil {
		return errResult(err)
	}
	// Same as list_commands: only an explicit cap cuts the answer.
	maxBytes := 0
	if in.MaxBytes != 0 {
		var err error
		if maxBytes, err = resolveMaxBytes(in.MaxBytes); err != nil {
			return errResult(err)
		}
	}
	if in.Server == "" {
		return errResult(errors.New("server обязателен"))
	}
	e, rest, err := m.resolveServer(ctx, in.Server)
	if err != nil {
		return errResult(err)
	}
	if rest != "" {
		return m.describeNested(ctx, e, rest, in, maxBytes)
	}
	if len(in.CommandNames) == 0 {
		// Пустой список раньше возвращал {"commands":[],"missing":[]} молча —
		// ответ, который читается как «таких схем нет». Отдаём имена с описаниями:
		// агенту, пришедшему без имён, нужен следующий шаг, а не отказ. Листинг
		// сужается тем же профилем и правилами, что именованная ветка: иначе
		// запрещённое имя видно здесь и не видно в каталоге.
		deferred := m.refreshCatalogs(ctx, in.Refresh, []string{in.Server})
		cmds, err := m.commandsOfDetail(ctx, in.Server, false)
		if err != nil {
			return errResult(err)
		}
		profileName, profile := callerProfile(ctx, m.config())
		cmds = m.catalogPermissionsPath(profileCommands(profileName, profile, cmds))
		note := "схемы не запрошены: передайте command_names с именами из commands"
		if len(cmds) > 50 {
			note = fmt.Sprintf("схемы не запрошены: показаны первые 50 из %d — сузьте запросом search_tools или передайте command_names", len(cmds))
			cmds = cmds[:50]
		}
		res, err := m.jsonTruncResult(ctx, map[string]any{
			"server":   in.Server,
			"commands": cmds,
			"note":     note,
		}, maxBytes)
		return withRefreshDeferred(res, deferred), err
	}
	if srv := e.server(); !usable(srv) {
		return errResult(serverProblem(srv))
	}
	deferred := m.refreshCatalogs(ctx, in.Refresh, []string{in.Server})
	var tools []*mcp.Tool
	if cached := e.cachedTools(); cached != nil {
		tools = cached
	} else if err := m.withSession(ctx, e, func(sess *mcp.ClientSession) error {
		var err error
		tools, err = m.toolsOf(ctx, e, sess)
		return err
	}); err != nil {
		return errResult(err)
	}
	// Карантинная пометка — по сырому каталогу, до сужения профилем.
	changed := m.changedTools(in.Server, tools)
	// Схемы сужает тот же профиль, что каталог: скрытое от ключа в
	// list_commands имя не должно возвращаться здесь своей схемой.
	profileName, profile := callerProfile(ctx, m.config())
	tools = profileTools(profileName, profile, in.Server, tools)
	// То же, что в каталоге: запрещённое правилом имя остаётся missing.
	visible := make(map[string]bool, len(tools))
	catalog := make([]commandInfo, 0, len(tools))
	for _, tool := range tools {
		catalog = append(catalog, commandInfo{Server: in.Server, Name: tool.Name})
	}
	for _, cmd := range m.catalogPermissionsPath(catalog) {
		visible[cmd.Name] = true
	}
	byName := make(map[string]*mcp.Tool, len(tools))
	for _, tool := range tools {
		if visible[tool.Name] {
			byName[tool.Name] = tool
		}
	}
	out := describeOut{Commands: make([]commandSchema, 0, len(in.CommandNames)), Missing: []string{}}
	secrets := e.secretList()
	for _, name := range in.CommandNames {
		tool := byName[name]
		if tool == nil {
			// One absent name must not hide the schemas that do exist.
			out.Missing = append(out.Missing, name)
			continue
		}
		out.Commands = append(out.Commands, scrubCommandSchema(commandSchema{
			Name:         tool.Name,
			Description:  tool.Description,
			InputSchema:  tool.InputSchema,
			OutputSchema: tool.OutputSchema,
			Annotations:  tool.Annotations,
			Changed:      changed[tool.Name],
		}, secrets))
	}
	res, err := m.jsonTruncResult(ctx, out, maxBytes)
	return withRefreshDeferred(res, deferred), err
}

// describeNested — describe_commands по пути внутри вложенного набора. Форма
// без имён остаётся листингом, с именами — схемами; server везде путевой, а
// внешний профиль и правила сужают ответ так же, как у обычного сервера.
func (m *Manager) describeNested(ctx context.Context, e *entry, rest string, in describeCommandsInput, maxBytes int) (*mcp.CallToolResult, error) {
	full := e.server().Name + "/" + rest
	profileName, profile := callerProfile(ctx, m.config())
	if len(in.CommandNames) == 0 {
		cmds, err := m.nestedCommands(ctx, e, rest, nestedDetail("full"), in.Refresh)
		if err != nil {
			return errResult(err)
		}
		for i := range cmds {
			cmds[i].Server = full
		}
		cmds = m.catalogPermissionsPath(profileCommands(profileName, profile, cmds))
		note := "схемы не запрошены: передайте command_names с именами из commands"
		if len(cmds) > 50 {
			note = fmt.Sprintf("схемы не запрошены: показаны первые 50 из %d — сузьте запросом search_tools или передайте command_names", len(cmds))
			cmds = cmds[:50]
		}
		return m.jsonTruncResult(ctx, map[string]any{
			"server":   full,
			"commands": cmds,
			"note":     note,
		}, maxBytes)
	}
	schemas, nestedMissing, err := m.nestedDescribe(ctx, e, rest, in.CommandNames, in.Refresh)
	if err != nil {
		return errResult(err)
	}
	byName := make(map[string]commandSchema, len(schemas))
	for _, s := range schemas {
		s.Server = full
		byName[s.Name] = s
	}
	cmds := make([]commandInfo, 0, len(in.CommandNames))
	for _, name := range in.CommandNames {
		cmds = append(cmds, commandInfo{Server: full, Name: name})
	}
	visible := make(map[string]bool, len(cmds))
	for _, cmd := range m.catalogPermissionsPath(profileCommands(profileName, profile, cmds)) {
		visible[cmd.Name] = true
	}
	out := describeOut{Commands: make([]commandSchema, 0, len(in.CommandNames)), Missing: []string{}}
	missing := make(map[string]bool, len(in.CommandNames))
	for _, name := range in.CommandNames {
		if !visible[name] {
			out.Missing = append(out.Missing, name)
			missing[name] = true
			continue
		}
		s, ok := byName[name]
		if !ok {
			out.Missing = append(out.Missing, name)
			missing[name] = true
			continue
		}
		out.Commands = append(out.Commands, scrubCommandSchema(s, e.secretList()))
	}
	for _, name := range nestedMissing {
		if !missing[name] {
			out.Missing = append(out.Missing, name)
			missing[name] = true
		}
	}
	return m.jsonTruncResult(ctx, out, maxBytes)
}

// ─── invoke_command ───────────────────────────────────────────────────────────

type invokeCommandInput struct {
	Server      string          `json:"server"`
	CommandName string          `json:"command_name"`
	Command     string          `json:"command"` // синоним command_name: list_commands называет это поле command
	Parameters  json.RawMessage `json:"parameters"`
	MaxBytes    int             `json:"maxBytes,omitempty"`
	// TimeoutMs — свой предел этого вызова; 0 — requestTimeout набора.
	TimeoutMs int `json:"timeoutMs,omitempty"`
}

// minMaxBytes — минимальный положительный лимит: ниже него маркер усечения
// съедает весь ответ и полезных байт не остаётся.
const minMaxBytes = 256

// resolveMaxBytes validates the optional cap and applies the default.
func resolveMaxBytes(requested int) (int, error) {
	if requested < 0 {
		return 0, errors.New("maxBytes: не может быть отрицательным")
	}
	if requested > maxAllowedBytes {
		return 0, fmt.Errorf("maxBytes: допустимо не больше %d байт", maxAllowedBytes)
	}
	if requested == 0 {
		return defaultMaxBytes, nil
	}
	if requested < minMaxBytes {
		return 0, fmt.Errorf("maxBytes: минимум %d байт; 0 = по умолчанию (каталоги — без лимита)", minMaxBytes)
	}
	return requested, nil
}

const (
	// minCallTimeoutMs и maxCallTimeoutMs — границы per-call timeoutMs: короче
	// секунды отрезает нормальный ответ, а за десять минут зависший вызов
	// дешевле снять руками.
	minCallTimeoutMs = 1000
	maxCallTimeoutMs = 600000
)

// checkTimeoutMs validates the optional per-call timeout: 0 — не задан, и
// действует requestTimeout набора.
func checkTimeoutMs(requested int) error {
	if requested == 0 {
		return nil
	}
	if requested < minCallTimeoutMs || requested > maxCallTimeoutMs {
		return fmt.Errorf("timeoutMs: допустимо от %d до %d мс", minCallTimeoutMs, maxCallTimeoutMs)
	}
	return nil
}

// parametersOf decodes the wrapper's parameters: absent, null and an empty
// string all mean {}.
func parametersOf(raw json.RawMessage) (any, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" || trimmed == `""` {
		return map[string]any{}, nil
	}
	if !strings.HasPrefix(trimmed, "{") {
		return nil, errors.New("parameters: ожидался объект")
	}
	return raw, nil
}

func objectSchema(props map[string]any, required ...string) map[string]any {
	s := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

// typeErrorText turns a decode type error into one line with the key and the
// expected and actual kinds; scope prefixes the subject, like "calls[0]: ".
func typeErrorText(err error, scope string) (string, bool) {
	var ute *json.UnmarshalTypeError
	if !errors.As(err, &ute) {
		return "", false
	}
	name := scope + "аргументы"
	if ute.Field != "" {
		name = scope + "ключ " + ute.Field
	}
	return fmt.Sprintf("%s: ожидался тип «%s», получен тип «%s»", name, typeKind(ute.Type), valueKind(ute.Value)), true
}

// strictArgs rejects unknown top-level keys before decoding into v. The hint,
// when set, tells the caller where those keys belong instead.
func strictArgs(req *mcp.CallToolRequest, v any, hint string, allowed ...string) error {
	if req == nil || req.Params == nil || len(req.Params.Arguments) == 0 {
		return nil
	}
	extra, err := extraKeys(req.Params.Arguments, allowed...)
	if err != nil {
		if text, ok := typeErrorText(err, ""); ok {
			return errors.New(text)
		}
		return fmt.Errorf("аргументы: %w", err)
	}
	if len(extra) > 0 {
		message := "лишние ключи: " + strings.Join(extra, ", ") + " — допустимые: " + strings.Join(allowed, ", ")
		if hint != "" {
			message += "; " + hint
		}
		return errors.New(message)
	}
	if err := json.Unmarshal(req.Params.Arguments, v); err != nil {
		if text, ok := typeErrorText(err, ""); ok {
			return errors.New(text)
		}
		return fmt.Errorf("аргументы: %w", err)
	}
	return nil
}

// typeKind/valueKind translate json.UnmarshalTypeError into the words a caller
// can act on instead of leaking Go struct and type names.
var kindWords = map[reflect.Kind]string{
	reflect.String: "строка",
	reflect.Bool:   "логическое",
	reflect.Slice:  "массив",
	reflect.Map:    "объект",
	reflect.Struct: "объект",
}

var valueWords = map[string]string{
	"string": "строка",
	"bool":   "логическое",
	"array":  "массив",
	"object": "объект",
	"number": "число",
}

func typeKind(t reflect.Type) string {
	k := t.Kind()
	if k >= reflect.Int && k <= reflect.Uintptr {
		return "целое число"
	}
	if word, ok := kindWords[k]; ok {
		return word
	}
	return t.String()
}

func valueKind(v string) string {
	if word, ok := valueWords[v]; ok {
		return word
	}
	return v
}

// extraKeys lists sorted top-level keys of a JSON object that are not allowed.
func extraKeys(raw json.RawMessage, allowed ...string) ([]string, error) {
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(raw, &keys); err != nil {
		return nil, err
	}
	var extra []string
	for key := range keys {
		if !slices.Contains(allowed, key) {
			extra = append(extra, key)
		}
	}
	sort.Strings(extra)
	return extra, nil
}
