package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/stats"
)

type commandInfo struct {
	Server      string `json:"server"`
	Name        string `json:"name"`
	Command     string `json:"command"` // kept for older callers; same as name
	Description string `json:"description,omitempty"`
	// Changed marks a tool whose descriptor no longer matches the approved
	// hash: it is listed and described, but invoke refuses it until approved.
	Changed bool `json:"changed,omitempty"`
	// Params are the required argument names, in schema order: signatures
	// renders them and full need not repeat the schema.
	Params []string `json:"-"`
	// Annotations travel in every entry form; InputSchema only when full was
	// asked for explicitly and the detail ceiling kept that level.
	Annotations *mcp.ToolAnnotations `json:"annotations"`
	InputSchema any                  `json:"inputSchema,omitempty"`
}

func (m *Manager) listCommands(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var in listCommandsInput
	if err := strictArgs(req, &in, "", "server", "servers", "prefix", "refresh", "namesOnly", "detail", "maxBytes", "depth"); err != nil {
		return errResult(err)
	}
	detail, err := in.detailLevel()
	if err != nil {
		return errResult(err)
	}
	depth, err := nestedDepth(in.Depth)
	if err != nil {
		return errResult(err)
	}
	// No maxBytes in the request — no cap: a catalog used to arrive whole, and
	// a 32 KiB cut of JSON is not JSON at all.
	maxBytes := 0
	if in.MaxBytes != 0 {
		var err error
		if maxBytes, err = resolveMaxBytes(in.MaxBytes); err != nil {
			return errResult(err)
		}
	}
	deferred := m.refreshCatalogs(ctx, in.Refresh, in.refreshNames())
	// inputSchema — только по явному full, который не срезал env-потолок.
	keepSchema := in.Detail == "full" && detail == "full"

	// Профиль читается один раз: у ключа он один на все серверы запроса.
	profileName, profile := callerProfile(ctx, m.config())
	switch {
	case in.Server != "" && len(in.Servers) > 0:
		return errResult(errors.New("укажите server или servers, но не оба"))
	case in.Server != "":
		cmds, chainErrs, err := m.commandsForDetail(ctx, in.Server, detail, in.Refresh, depth, keepSchema)
		if err != nil {
			return errResult(err)
		}
		// Правила permissions — до профиля: каталог не предлагает того, что
		// invoke_command отклонит. Путевые строки проверяются двумя слоями.
		cmds = m.catalogPermissionsPath(profileCommands(profileName, profile, cmds))
		res, err := m.jsonTruncResult(ctx, filterCatalog(cmds, in.Prefix, detail, keepSchema), maxBytes)
		if err == nil && len(chainErrs) > 0 {
			if res.Meta == nil {
				res.Meta = mcp.Meta{}
			}
			res.Meta["chainError"] = chainErrs
		} else if err == nil && depth < 2 {
			// Точный набор: честный каталог его meta-tools плюс адрес детей,
			// чтобы шаг «что внутри» не требовал догадки (design 4.3).
			if e := m.find(in.Server); e != nil && e.isSet() {
				if kind, chain, chainErr := m.nestedInfo(ctx, e); kind == "set" && chainErr == "" {
					if chain == nil {
						chain = []string{}
					}
					if res.Meta == nil {
						res.Meta = mcp.Meta{}
					}
					res.Meta["chain"] = map[string]any{"servers": chain, "address": in.Server + "/<server>"}
				}
			}
		}
		return withRefreshDeferred(res, deferred), err
	case len(in.Servers) > 0:
		// Ответ остальных не теряется из-за одного упавшего: у него в карте
		// {"error": "…"}, ошибку отдаём, только если не ответил никто.
		out := make(map[string]any, len(in.Servers))
		var firstErr error
		chainErrs := map[string]string{}
		var mu sync.Mutex
		failed := 0
		// Один общий бюджет на весь обзор: иначе десять зависших серверов дают
		// десять requestTimeout подряд, и клиент ждёт часы.
		ctx, cancel := m.callCtx(ctx)
		defer cancel()
		// Параллельно: последовательный обход стоил 300 мс на одиннадцати серверах,
		// хотя каждый отвечает за 8–10 мс. Порядок ответа задаёт in.Servers.
		const parallel = 8
		sem := make(chan struct{}, parallel)
		var wg sync.WaitGroup
		for _, name := range in.Servers {
			wg.Add(1)
			sem <- struct{}{}
			go func(name string) {
				defer wg.Done()
				defer func() { <-sem }()
				cmds, childErrs, err := m.commandsForDetail(ctx, name, detail, in.Refresh, depth, keepSchema)
				mu.Lock()
				defer mu.Unlock()
				if err != nil {
					secrets := m.allSecrets()
					firstErrMsg := config.ScrubSecrets(name+": "+err.Error(), secrets)
					out[name] = map[string]string{"error": config.ScrubSecrets(err.Error(), secrets)}
					failed++
					if firstErr == nil {
						firstErr = errors.New(firstErrMsg)
					}
					return
				}
				for child, reason := range childErrs {
					chainErrs[child] = reason
				}
				cmds = m.catalogPermissionsPath(profileCommands(profileName, profile, cmds))
				out[name] = filterCatalog(cmds, in.Prefix, detail, keepSchema)
			}(name)
		}
		wg.Wait()
		if failed == len(in.Servers) {
			return errResult(firstErr)
		}
		res, err := m.jsonTruncResult(ctx, out, maxBytes)
		if err == nil && len(chainErrs) > 0 {
			if res.Meta == nil {
				res.Meta = mcp.Meta{}
			}
			res.Meta["chainError"] = chainErrs
		}
		return withRefreshDeferred(res, deferred), err
	}
	return errResult(fmt.Errorf("%w; например: {\"server\": \"serena\"} или {\"servers\": [\"serena\", \"xerj\"]}",
		errNoTargets))
}

func (m *Manager) commandsOf(ctx context.Context, name string) ([]commandInfo, error) {
	return m.commandsOfDetail(ctx, name, false)
}

// commandsOfDetail reads the catalog; InputSchema is filled only when the
// caller asked for schemas explicitly.
func (m *Manager) commandsOfDetail(ctx context.Context, name string, keepSchema bool) ([]commandInfo, error) {
	ctx, cancel := m.callCtx(ctx)
	defer cancel()
	tools, err := m.serverTools(ctx, name)
	if err != nil {
		return nil, err
	}
	var secrets []string
	if e := m.find(name); e != nil {
		secrets = e.secretList()
	}
	return m.commandListWithSchema(name, tools, secrets, keepSchema), nil
}

// commandsForDetail — каталог одного адреса: обычного сервера или пути внутри
// вложенного набора. depth 2 у набора добавляет каталоги его детей inline,
// server у них путевой; собственные meta-tools набора остаются первыми.
func (m *Manager) commandsForDetail(ctx context.Context, name, detail string, refresh bool, depth int, keepSchema bool) ([]commandInfo, map[string]string, error) {
	e, rest, err := m.resolveServer(ctx, name)
	if err != nil {
		return nil, nil, err
	}
	if rest != "" {
		cmds, err := m.nestedCommands(ctx, e, rest, nestedDetail(detail), refresh)
		if err != nil {
			return nil, nil, err
		}
		for i := range cmds {
			cmds[i].Server = name
		}
		return cmds, nil, nil
	}
	cmds, err := m.commandsOfDetail(ctx, name, keepSchema)
	if err != nil {
		return nil, nil, err
	}
	if depth < 2 || !e.isSet() {
		return cmds, nil, nil
	}
	children, err := m.nestedServers(ctx, e, false)
	if err != nil {
		return nil, nil, err
	}
	var chainErrs map[string]string
	added := 0
	for _, child := range children {
		if !child.Enabled {
			continue
		}
		if added == nestedMaxServers {
			break
		}
		added++
		sub, err := m.nestedCommands(ctx, e, child.Name, nestedDetail(detail), refresh)
		if err != nil {
			if chainErrs == nil {
				chainErrs = map[string]string{}
			}
			full := name + "/" + child.Name
			chainErrs[full] = config.ScrubSecrets(err.Error(), e.secretList())
			continue
		}
		full := name + "/" + child.Name
		for i := range sub {
			sub[i].Server = full
		}
		cmds = append(cmds, sub...)
	}
	return cmds, chainErrs, nil
}

// ─── shared helpers ───────────────────────────────────────────────────────────

// labelOf names the harness behind a call. The auth key fingerprint is never
// dropped: a stateless HTTP caller sends _meta clientInfo on every request and
// has no initialize handshake, so without this the key prefix would vanish.
// The label is "key:<fp>/<clientInfo>", or the transport label when the caller
// names itself nowhere, and only a caller with neither is "unknown".
func labelOf(ctx context.Context, req *mcp.CallToolRequest) string {
	label := stats.ClientFrom(ctx, "")
	who := clientInfoOf(req)
	if fp, ok := strings.CutPrefix(label, "key:"); ok {
		if who == "" {
			return label
		}
		// transport label carries "key:<fp>" or "key:<fp>/<user-agent>".
		fp, _, _ = strings.Cut(fp, "/")
		return "key:" + fp + "/" + who
	}
	if who != "" {
		return who
	}
	// ClientFrom уже подставляет "unknown" вместо пустой метки.
	return label
}

// clientInfoOf reads name/version from _meta first, then from the initialize
// handshake (req.ClientInfo does both). No version — the bare name.
func clientInfoOf(req *mcp.CallToolRequest) string {
	if req == nil {
		return ""
	}
	info := req.ClientInfo()
	if info == nil || info.Name == "" {
		return ""
	}
	if info.Version != "" {
		return info.Name + "/" + info.Version
	}
	return info.Name
}

// identityOf buckets rate limits. Only the key fingerprint identifies a caller:
// it arrives on the context from the transport (stats.WithClientKey), so neither
// the _meta clientInfo nor the User-Agent label — both self-declared — can mint
// fresh quotas or merge two keys into one bucket. An open set sends no key, so
// its caller is bucketed by address, the one thing it cannot claim: behind a
// proxy that address is the proxy's — a coarse divider, not a defence. stdio has
// no address at all and gets one bucket per process.
func identityOf(ctx context.Context) string {
	if fp := stats.ClientKey(ctx); fp != "" {
		return "key:" + fp
	}
	if addr := stats.ClientAddr(ctx); addr != "" {
		return "addr:" + addr
	}
	return "stdin"
}

// unknownServerError answers a name no server of the set has. An agent that
// passed the proxy itself or a "set/server" path gets told so, and every answer
// carries the real names plus one call it can send next: the bare refusal cost
// another round-trip every time.
func (m *Manager) unknownServerError(name string) error {
	names := m.serverNames()
	msg := fmt.Sprintf("неизвестный сервер %q", name)
	proxy := isProxyName(name)
	// Путь с корнем-прокси — тоже адрес прокси: он не сервер набора.
	if root, _, found := strings.Cut(name, "/"); !proxy && found && isProxyName(root) {
		proxy = true
	}
	if proxy {
		msg += ": это сам прокси, а не сервер — прокси не сервер, его инструменты (search_tools, list_commands) вызываются без server"
	}
	if len(names) == 0 {
		return errors.New(config.ScrubSecrets(msg+"; в наборе нет серверов", m.allSecrets()))
	}
	total, sample := len(names), names[0]
	const listed = 20
	if total <= listed {
		msg += fmt.Sprintf("; серверы набора (%d): %s", total, strings.Join(names, ", "))
	} else {
		msg += fmt.Sprintf("; серверы набора (%d): %s, … (показаны первые %d из %d)",
			total, strings.Join(names[:listed], ", "), listed, total)
	}
	msg += suggestLine(name, names)
	msg += fmt.Sprintf("; например: list_commands {\"server\": %q}", sample)
	return errors.New(config.ScrubSecrets(msg, m.allSecrets()))
}

// filterCatalog narrows the catalog and keeps inputSchema only when full was
// asked for explicitly and the env ceiling kept that level; annotations stay
// in every entry form.
func filterCatalog(cmds []commandInfo, prefix, detail string, keepSchema bool) any {
	out := filterCommands(cmds, prefix, detail)
	if !keepSchema {
		if list, ok := out.([]commandInfo); ok {
			for i := range list {
				list[i].InputSchema = nil
			}
		}
	}
	return out
}

// nestedDetail keeps the inner catalog compact for an outer full request: the
// outer parser drops schema and annotations anyway, and asking the inner set
// for full would ship their bytes only to throw them away.
func nestedDetail(detail string) string {
	if detail == "full" {
		return ""
	}
	return detail
}

func jsonResult(v any) (*mcp.CallToolResult, error) {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return errResult(err)
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: string(data)}}}, nil
}

// jsonTruncResult is jsonResult under maxBytes when the caller asked for a cap:
// a cut JSON catalog is not valid JSON, so an absent or zero maxBytes means no
// cap at all, exactly as the tool behaved before the parameter existed.
func (m *Manager) jsonTruncResult(ctx context.Context, v any, maxBytes int) (*mcp.CallToolResult, error) {
	res, err := jsonResult(v)
	if err != nil || maxBytes <= 0 {
		return res, err
	}
	return m.truncateResult(ctx, res, maxBytes)
}

// resultMessage берёт текст ошибки из ответа инструмента.
func resultMessage(res *mcp.CallToolResult) string {
	for _, c := range res.Content {
		if t, ok := c.(*mcp.TextContent); ok && t.Text != "" {
			return t.Text
		}
	}
	return "сервер вернул ошибку без текста — смотрите лог набора"
}

func errResult(err error) (*mcp.CallToolResult, error) {
	return &mcp.CallToolResult{
		IsError: true,
		Content: []mcp.Content{&mcp.TextContent{Text: err.Error()}},
	}, nil
}

// withTimeoutMeta tells the caller which limit this call ran under: an answer
// is compared against its own timeoutMs, and a per-call value makes the set
// default a wrong guess. Zero — no limit was applied, nothing to report.
func withTimeoutMeta(res *mcp.CallToolResult, timeoutMs int) *mcp.CallToolResult {
	if res == nil || timeoutMs <= 0 {
		return res
	}
	if res.Meta == nil {
		res.Meta = mcp.Meta{}
	}
	res.Meta["timeoutMs"] = timeoutMs
	return res
}
