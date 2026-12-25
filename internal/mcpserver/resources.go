// Resources and prompts of downstream servers, reachable by the MCP client.
// A server contributes them only when its config names them in `expose`:
// without that the client sees tools alone, as before the field existed.
package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

// exposes reports whether the server contributes this kind of surface.
func exposes(srv *config.Server, kind string) bool {
	return slices.Contains(srv.Expose, kind)
}

// notExposed answers a call aimed at a surface this server does not carry, and
// names the servers that do: an agent needs somewhere to go, not a config hint.
func (m *Manager) notExposed(srv *config.Server, kind, what string) error {
	others := make([]string, 0, 5)
	for _, e := range m.allEntries() {
		other := e.server()
		if other.Name == srv.Name || !usable(other) || !exposes(other, kind) {
			continue
		}
		others = append(others, other.Name)
		if len(others) == 5 {
			break
		}
	}
	msg := fmt.Sprintf("%s: сервер не отдаёт %s", srv.Name, what)
	if len(others) > 0 {
		return fmt.Errorf("%s; %s есть у: %s — передайте одно из этих имён в server", msg, what, strings.Join(others, ", "))
	}
	return fmt.Errorf("%s, и больше в наборе их нет — добавьте %q в expose этого сервера", msg, kind)
}

type listResourcesInput struct {
	Server   string `json:"server,omitempty"`
	MaxBytes int    `json:"maxBytes,omitempty"`
}

type resourceInfo struct {
	Server      string `json:"server"`
	URI         string `json:"uri"`
	Name        string `json:"name"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
	MIMEType    string `json:"mimeType,omitempty"`
	Size        int64  `json:"size,omitempty"`
}

type readResourceInput struct {
	Server   string `json:"server"`
	URI      string `json:"uri"`
	MaxBytes int    `json:"maxBytes,omitempty"`
}

type listPromptsInput struct {
	Server   string `json:"server,omitempty"`
	MaxBytes int    `json:"maxBytes,omitempty"`
}

type promptInfo struct {
	Server      string         `json:"server"`
	Name        string         `json:"name"`
	Title       string         `json:"title,omitempty"`
	Description string         `json:"description,omitempty"`
	Arguments   []promptArgOut `json:"arguments,omitempty"`
}

type promptArgOut struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Required    bool   `json:"required,omitempty"`
}

type getPromptInput struct {
	Server    string            `json:"server"`
	Name      string            `json:"name"`
	Arguments map[string]string `json:"arguments,omitempty"`
	MaxBytes  int               `json:"maxBytes,omitempty"`
}

// addResourceTools registers the four meta-tools. Kept beside the handlers so
// the tool list of the proxy stays readable in one place.
func (m *Manager) addResourceTools(s *mcp.Server) {
	s.AddTool(&mcp.Tool{
		Name:        "list_resources",
		Title:       "List resources",
		Annotations: toolAnnotations("List resources", true),
		Description: "Read-only resource listing (expose: resources); no pagination.\n" +
			"Omit server: exposing servers aggregate into an object keyed by name, entries {server, uri, name, description, mimeType, size}; failed servers are {\"error\":\"...\"} and all-failed adds _errors (not isError); with no exposing servers the answer is {\"resources\": []}.\n" +
			"Exact server name (no nested paths) returns a flat array; unknown/disabled/non-exposing/failing isError=true; non-exposing errors name up to 5 servers.\n" +
			"uri+server feed read_resource; policy resource:<uri> hides entries it would refuse; rate limits: isError=true with server, {\"error\":\"...\"} entry without.\n" +
			"maxBytes caps the whole JSON answer; plain-text JSON over the cap is cut at a UTF-8/word boundary and ends with a raw-cut marker naming the kept and full sizes (not valid JSON); marker names a file path or /tool-out URL with the full answer.\n" +
			"Use read_resource to read; list_prompts/list_commands otherwise.",
		InputSchema: objectSchema(map[string]any{
			"server": map[string]any{"type": "string", "description": "Optional: exact server name from list_servers; nested paths are not accepted"},
			"maxBytes": map[string]any{
				"type":        "integer",
				"description": "Optional: byte cap on the answer (max 1048576); 0 or absent means no cap; negative or over-limit rejects the call",
			},
		}),
	}, m.recordMeta("list_resources", m.listResources))
	s.AddTool(&mcp.Tool{
		Name:        "read_resource",
		Title:       "Read resource",
		Annotations: toolAnnotations("Read resource", true),
		Description: "Read-only resource read: server+uri from list_resources, or uri only for skills.\n" +
			"Skill URIs: skill://mcprig/<name>/SKILL.md (own; no server/expose/policy) or skill://mcprig/<server>/<name>/SKILL.md (nested; needs expose skills or skillsDir and policy skill:<name>).\n" +
			"Returns contents[] JSON {uri, mimeType, text|blob}: downstream resources scrubbed, nested skill text masked (not blob), own skills as stored.\n" +
			"Errors: unknown/non-exposing/failing server (exact, no paths), unknown skill URI, upstream failure/rate limit -> isError=true; policy resource:<uri> block -> isError=true, _meta.lazyMcpPolicy=blocked; policy skill:<name> denial ordinary isError.\n" +
			"maxBytes defaults 32768 (max 1048576); plain-text JSON over the cap is cut at a UTF-8/word boundary and ends with a raw-cut marker naming the kept and full sizes (not valid JSON); marker: file path or /tool-out URL with the full answer.\n" +
			"Use list_resources for server+uri, get_prompt for prompts, invoke_command for tools.",
		InputSchema: objectSchema(map[string]any{
			"server": map[string]any{"type": "string", "description": "Exact server name from list_servers; required with uri for downstream resources, omitted for skill://mcprig/... URIs"},
			"uri":    map[string]any{"type": "string", "description": "Resource uri from list_resources, or a skill URI skill://mcprig/<name>/SKILL.md or skill://mcprig/<server>/<name>/SKILL.md"},
			"maxBytes": map[string]any{
				"type":        "integer",
				"description": "Optional: byte cap (default 32768, max 1048576); 0 uses default; negative or over-limit rejects the call",
			},
		}, "uri"),
	}, m.recordMeta("read_resource", m.readResource))
	s.AddTool(&mcp.Tool{
		Name:        "list_prompts",
		Title:       "List prompts",
		Annotations: toolAnnotations("List prompts", true),
		Description: "Read-only prompt listing (expose: prompts); no pagination.\n" +
			"Omit server: exposing servers aggregate into an object keyed by name, entries {server, name, title, description, arguments:[{name, description, required}]}; failed servers are {\"error\":\"...\"} and all-failed adds _errors (not isError); with no exposing servers the answer is {\"prompts\": []}.\n" +
			"Exact server name (no nested paths) returns an array; unknown/disabled/non-exposing/failing isError=true; non-exposing errors name up to 5 servers.\n" +
			"Name+arguments feed get_prompt; policy prompt:<name> hides entries it would refuse; rate limits: isError=true with server, {\"error\":\"...\"} entry without.\n" +
			"maxBytes caps the whole JSON answer; plain-text JSON over the cap is cut at a UTF-8/word boundary and ends with a raw-cut marker naming the kept and full sizes (not valid JSON); marker names a file path or /tool-out URL with the full answer.\n" +
			"Use get_prompt to render; list_resources/list_commands otherwise.",
		InputSchema: objectSchema(map[string]any{
			"server": map[string]any{"type": "string", "description": "Optional: exact server name from list_servers; nested paths are not accepted"},
			"maxBytes": map[string]any{
				"type":        "integer",
				"description": "Optional: byte cap on the answer (max 1048576); 0 or absent means no cap; negative or over-limit rejects the call",
			},
		}),
	}, m.recordMeta("list_prompts", m.listPrompts))
	s.AddTool(&mcp.Tool{
		Name:        "get_prompt",
		Title:       "Get prompt",
		Annotations: toolAnnotations("Get prompt", true),
		Description: "Render one downstream prompt; upstream GetPromptResult returns as JSON {description, messages:[{role, content}]} unchanged.\n" +
			"Inputs: server and name are exact names (no nested paths) and must expose prompts; arguments is an optional flat string-to-string map for declared args; credentials/OAuth live in mcprig config.\n" +
			"Errors: empty server/name, unknown/non-exposing server, upstream failure and per-server rate limits return isError=true with the error text; policy prompt:<name> block returns isError=true with _meta.lazyMcpPolicy=blocked.\n" +
			"maxBytes defaults 32768 (max 1048576); plain-text JSON over the cap is cut at a UTF-8/word boundary and ends with a raw-cut marker naming the kept and full sizes (not valid JSON); marker names a file path or /tool-out URL with the full answer.\n" +
			"Use list_prompts for names/arguments; list_resources/read_resource for resources, invoke_command for tools; read-only.",
		InputSchema: objectSchema(map[string]any{
			"server": map[string]any{"type": "string", "description": "Exact server name from list_servers and list_prompts (nested paths rejected); must expose prompts"},
			"name":   map[string]any{"type": "string", "description": "Required prompt name from list_prompts"},
			"arguments": map[string]any{
				"type":                 "object",
				"description":          "Optional flat string-to-string map of prompt argument values by name (name -> value) for the prompt's declared arguments",
				"additionalProperties": map[string]any{"type": "string"},
			},
			"maxBytes": map[string]any{
				"type":        "integer",
				"description": "Optional: byte cap on the answer (default 32768, max 1048576); 0 uses default 32768, negative or over-limit errors. A cut answer names a file path (or /tool-out URL over HTTP) with the full answer",
			},
		}, "server", "name"),
	}, m.recordMeta("get_prompt", m.getPrompt))
}

func (m *Manager) listResources(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var in listResourcesInput
	if err := strictArgs(req, &in, "", "server", "maxBytes"); err != nil {
		return errResult(err)
	}
	maxBytes := 0
	// 0 — поле не задано, ответ не режется; отрицательное значение — ошибка,
	// а не «без потолка» (resolveMaxBytes её и называет).
	if in.MaxBytes != 0 {
		var err error
		if maxBytes, err = resolveMaxBytes(in.MaxBytes); err != nil {
			return errResult(err)
		}
	}
	ctx, cancel := m.callCtx(ctx)
	defer cancel()
	if in.Server != "" {
		e := m.find(in.Server)
		if e == nil {
			return errResult(m.unknownServerError(in.Server))
		}
		if srv := e.server(); !usable(srv) {
			return errResult(serverProblem(srv))
		} else if !exposes(srv, config.ExposeResources) {
			return errResult(m.notExposed(srv, config.ExposeResources, "ресурсы"))
		} else if err := m.throttle(ctx, srv.Name, "list_resources"); err != nil {
			return errResult(err)
		}
		items, err := m.resourcesOf(ctx, e)
		if err != nil {
			return errResult(err)
		}
		return m.jsonTruncResult(ctx, items, maxBytes)
	}
	names := make([]string, 0, len(m.allEntries()))
	for _, e := range m.allEntries() {
		if srv := e.server(); usable(srv) && exposes(srv, config.ExposeResources) {
			names = append(names, srv.Name)
		}
	}
	if len(names) == 0 {
		// Пустой агрегат остаётся объектом с ключом resources: клиент читает
		// массив по ключу, а не пустую карту.
		return m.jsonTruncResult(ctx, map[string]any{"resources": []resourceInfo{}}, maxBytes)
	}
	return m.jsonTruncResult(ctx, collect(m, ctx, names, func(ctx context.Context, e *entry) ([]resourceInfo, error) {
		if err := m.throttle(ctx, e.server().Name, "list_resources"); err != nil {
			return nil, err
		}
		return m.resourcesOf(ctx, e)
	}), maxBytes)
}

func (m *Manager) readResource(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var in readResourceInput
	if err := strictArgs(req, &in, "", "server", "uri", "maxBytes"); err != nil {
		return errResult(err)
	}
	maxBytes, err := resolveMaxBytes(in.MaxBytes)
	if err != nil {
		return errResult(err)
	}
	if in.Server == "" || in.URI == "" {
		switch {
		case in.Server == "" && in.URI == "":
			return errResult(errors.New("server и uri обязательны: скилл прокси читается по uri skill://mcprig/<имя>/SKILL.md, скилл вложенного набора — skill://mcprig/<server>/<имя>/SKILL.md, downstream-ресурс — по server и uri из list_resources"))
		case in.URI == "":
			return errResult(errors.New("uri обязателен: передайте uri ресурса, например test://open/one"))
		}
		// server пуст, uri есть.
		if strings.HasPrefix(in.URI, skillURIPrefix) {
			// skill://mcprig/... принадлежит самому прокси: байты уже в
			// снапшоте скиллов либо достаются у владельца вложенного набора,
			// downstream-сервер и expose не при чём.
			if ref, ok := parseSkillURI(in.URI); ok && ref.server != "" && !m.ownResource(in.URI) {
				out, err := m.readSkillResource(ctx, &mcp.ReadResourceParams{URI: in.URI, Meta: traceMeta(ctx)})
				if err != nil {
					return errResult(err)
				}
				res, err := jsonResult(out.Contents)
				if err != nil {
					return res, err
				}
				return m.truncateResult(ctx, res, maxBytes)
			}
			return m.readOwnSkillResource(ctx, in.URI, maxBytes)
		}
		return errResult(errors.New("server обязателен для downstream-ресурса: передайте server и uri из list_resources; скилл прокси читается по uri skill://mcprig/<имя>/SKILL.md, вложенный — skill://mcprig/<server>/<имя>/SKILL.md"))
	}
	ctx, cancel := m.callCtx(ctx)
	defer cancel()
	e, err := m.exposedEntry(ctx, in.Server, config.ExposeResources, "ресурсы", "read_resource", "resource:"+in.URI)
	if err != nil {
		return resOrErr(err)
	}
	var contents []*mcp.ResourceContents
	err = m.withSession(ctx, e, func(sess *mcp.ClientSession) error {
		res, err := sess.ReadResource(ctx, &mcp.ReadResourceParams{URI: in.URI, Meta: traceMeta(ctx)})
		if err != nil {
			// Имя сервера ставит withSession: второй префикс дал бы "fx: fx:".
			return fmt.Errorf("ресурс %s: %w", in.URI, err)
		}
		contents = res.Contents
		return nil
	})
	if err != nil {
		return errResult(err)
	}
	// contents[] уходят как есть: клиент получает uri, mimeType, text или blob
	// в том виде, в каком их отдал upstream.
	res, err := jsonResult(contents)
	if err != nil {
		return res, err
	}
	return m.truncateResult(ctx, scrubSecrets(res, e.secretList()), maxBytes)
}

// readOwnSkillResource serves a skill://mcprig/... resource from the live skill
// snapshot: the skills extension owns those bytes, so no downstream server,
// expose entry or permission gate is involved.
func (m *Manager) readOwnSkillResource(ctx context.Context, uri string, maxBytes int) (*mcp.CallToolResult, error) {
	ref, ok := skillResources(m.skillSnapshot())[uri]
	if !ok {
		return errResult(fmt.Errorf("ресурс %s не зарегистрирован среди скиллов прокси", uri))
	}
	res, err := jsonResult([]*mcp.ResourceContents{skillContent(uri, ref)})
	if err != nil {
		return res, err
	}
	return m.truncateResult(ctx, res, maxBytes)
}

func (m *Manager) listPrompts(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var in listPromptsInput
	if err := strictArgs(req, &in, "", "server", "maxBytes"); err != nil {
		return errResult(err)
	}
	maxBytes := 0
	// 0 — поле не задано, ответ не режется; отрицательное значение — ошибка.
	if in.MaxBytes != 0 {
		var err error
		if maxBytes, err = resolveMaxBytes(in.MaxBytes); err != nil {
			return errResult(err)
		}
	}
	ctx, cancel := m.callCtx(ctx)
	defer cancel()
	if in.Server != "" {
		e := m.find(in.Server)
		if e == nil {
			return errResult(m.unknownServerError(in.Server))
		}
		if srv := e.server(); !usable(srv) {
			return errResult(serverProblem(srv))
		} else if !exposes(srv, config.ExposePrompts) {
			return errResult(m.notExposed(srv, config.ExposePrompts, "промпты"))
		} else if err := m.throttle(ctx, srv.Name, "list_prompts"); err != nil {
			return errResult(err)
		}
		items, err := m.promptsOf(ctx, e)
		if err != nil {
			return errResult(err)
		}
		return m.jsonTruncResult(ctx, items, maxBytes)
	}
	names := make([]string, 0, len(m.allEntries()))
	for _, e := range m.allEntries() {
		if srv := e.server(); usable(srv) && exposes(srv, config.ExposePrompts) {
			names = append(names, srv.Name)
		}
	}
	if len(names) == 0 {
		// Та же форма, что у list_resources: ключ prompts всегда с массивом.
		return m.jsonTruncResult(ctx, map[string]any{"prompts": []promptInfo{}}, maxBytes)
	}
	return m.jsonTruncResult(ctx, collect(m, ctx, names, func(ctx context.Context, e *entry) ([]promptInfo, error) {
		if err := m.throttle(ctx, e.server().Name, "list_prompts"); err != nil {
			return nil, err
		}
		return m.promptsOf(ctx, e)
	}), maxBytes)
}

func (m *Manager) getPrompt(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
	var in getPromptInput
	if err := strictArgs(req, &in, "", "server", "name", "arguments", "maxBytes"); err != nil {
		return errResult(err)
	}
	if in.Server == "" || in.Name == "" {
		return errResult(errors.New("server и name обязательны"))
	}
	maxBytes, err := resolveMaxBytes(in.MaxBytes)
	if err != nil {
		return errResult(err)
	}
	ctx, cancel := m.callCtx(ctx)
	defer cancel()
	e, err := m.exposedEntry(ctx, in.Server, config.ExposePrompts, "промпты", "get_prompt", "prompt:"+in.Name)
	if err != nil {
		return resOrErr(err)
	}
	var out *mcp.GetPromptResult
	err = m.withSession(ctx, e, func(sess *mcp.ClientSession) error {
		var err error
		out, err = sess.GetPrompt(ctx, &mcp.GetPromptParams{Name: in.Name, Arguments: in.Arguments, Meta: traceMeta(ctx)})
		if err != nil {
			return fmt.Errorf("промпт %s: %w", in.Name, err)
		}
		return nil
	})
	if err != nil {
		return errResult(err)
	}
	res, err := jsonResult(out)
	if err != nil {
		return res, err
	}
	return m.truncateResult(ctx, scrubSecrets(res, e.secretList()), maxBytes)
}

// exposedEntry does what invoke_command does before a session: find, usable,
// expose, throttle and the permission gate. Throttle counts the meta-tool (one
// bucket per server, not per URI — a filesystem server has thousands of URIs);
// the permission "command" is the addressed name ("resource:<uri>",
// "prompt:<name>"), so the ordinary rule vocabulary needs no new kind.
func (m *Manager) exposedEntry(ctx context.Context, serverName, kind, what, target, addressed string) (*entry, error) {
	e := m.find(serverName)
	if e == nil {
		return nil, m.unknownServerError(serverName)
	}
	srv := e.server()
	if !usable(srv) {
		return nil, serverProblem(srv)
	}
	if !exposes(srv, kind) {
		return nil, m.notExposed(srv, kind, what)
	}
	if err := m.throttle(ctx, srv.Name, target); err != nil {
		return nil, err
	}
	if message, denied := m.gate(ctx, srv.Name, addressed, srv.Permissions); denied {
		return nil, blockedError{blockedResult(srv.Name, addressed, message)}
	}
	return e, nil
}

// blockedError carries a ready policy answer through the error path, so the
// gate's "🚫 Blocked by mcprig policy" shape is what a denied call returns.
type blockedError struct{ res *mcp.CallToolResult }

func (b blockedError) Error() string { return resultMessage(b.res) }

func resOrErr(err error) (*mcp.CallToolResult, error) {
	var blocked blockedError
	if errors.As(err, &blocked) {
		return blocked.res, nil
	}
	return errResult(err)
}

// targetAllowed applies to a listed item the policy read_resource and get_prompt
// apply to the read: an address the caller may not reach is not shown. The URI
// and the name come from the listing itself, so filtering by the addressed name
// works here the same way it does on the read.
func (m *Manager) targetAllowed(ctx context.Context, e *entry, addressed string) bool {
	srv := e.server()
	_, denied := m.gate(ctx, srv.Name, addressed, srv.Permissions)
	return !denied
}

// resourcesOf reads one server's resource list, following cursors like toolsOf.
func (m *Manager) resourcesOf(ctx context.Context, e *entry) ([]resourceInfo, error) {
	out := []resourceInfo{}
	name := e.server().Name
	err := m.withSession(ctx, e, func(sess *mcp.ClientSession) error {
		// withSession repeats the closure after a reconnect: start each attempt
		// from an empty slice or the first attempt's pages stay duplicated.
		out = []resourceInfo{}
		params := &mcp.ListResourcesParams{}
		for page := 0; page < maxPages; page++ {
			res, err := sess.ListResources(ctx, params)
			if err != nil {
				return fmt.Errorf("ресурсы: %w", err)
			}
			for _, r := range res.Resources {
				// Тот же гейт, что у read_resource: инвентарь не выдаёт
				// имён, которые чтением не пройдут.
				if !m.targetAllowed(ctx, e, "resource:"+r.URI) {
					continue
				}
				out = append(out, scrubResourceInfo(resourceInfo{
					Server: name, URI: r.URI, Name: r.Name, Title: r.Title,
					Description: r.Description, MIMEType: r.MIMEType, Size: r.Size,
				}, e.secretList()))
			}
			if res.NextCursor == "" {
				return nil
			}
			params.Cursor = res.NextCursor
		}
		return fmt.Errorf("ресурсы: больше %d страниц resources/list — список неполон", maxPages)
	})
	return out, err
}

// promptsOf reads one server's prompt list.
func (m *Manager) promptsOf(ctx context.Context, e *entry) ([]promptInfo, error) {
	out := []promptInfo{}
	name := e.server().Name
	err := m.withSession(ctx, e, func(sess *mcp.ClientSession) error {
		out = []promptInfo{}
		params := &mcp.ListPromptsParams{}
		for page := 0; page < maxPages; page++ {
			res, err := sess.ListPrompts(ctx, params)
			if err != nil {
				return fmt.Errorf("промпты: %w", err)
			}
			for _, p := range res.Prompts {
				// Промпт, который get_prompt отвергнет, в списке не появляется.
				if !m.targetAllowed(ctx, e, "prompt:"+p.Name) {
					continue
				}
				info := promptInfo{Server: name, Name: p.Name, Title: p.Title, Description: p.Description}
				for _, a := range p.Arguments {
					info.Arguments = append(info.Arguments, promptArgOut{Name: a.Name, Description: a.Description, Required: a.Required})
				}
				out = append(out, scrubPromptInfo(info, e.secretList()))
			}
			if res.NextCursor == "" {
				return nil
			}
			params.Cursor = res.NextCursor
		}
		return fmt.Errorf("промпты: больше %d страниц prompts/list — список неполон", maxPages)
	})
	return out, err
}

// collect lists every named server in parallel and keys the answer by server, as
// list_commands does: one failing server keeps its error, not the whole answer.
func collect[T any](m *Manager, ctx context.Context, names []string, list func(context.Context, *entry) ([]T, error)) map[string]any {
	out := make(map[string]any, len(names))
	var mu sync.Mutex
	var firstErr error
	failed := 0
	const parallel = 8
	sem := make(chan struct{}, parallel)
	var wg sync.WaitGroup
	for _, name := range names {
		wg.Add(1)
		sem <- struct{}{}
		go func(name string) {
			defer wg.Done()
			defer func() { <-sem }()
			var items []T
			var err error
			if e := m.find(name); e != nil {
				items, err = list(ctx, e)
			} else {
				err = m.unknownServerError(name)
			}
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				errMsg := config.ScrubSecrets(err.Error(), m.allSecrets())
				out[name] = map[string]string{"error": errMsg}
				failed++
				if firstErr == nil {
					firstErr = errors.New(errMsg)
				}
				return
			}
			out[name] = items
		}(name)
	}
	wg.Wait()
	if failed > 0 && failed == len(names) {
		// Ключ с подчёркиванием: «error» — законное имя сервера, и его отказ
		// не должен затирать сводку.
		out["_errors"] = config.ScrubSecrets(firstErr.Error(), m.allSecrets())
	}
	return out
}
