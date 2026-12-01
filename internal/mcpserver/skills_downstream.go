// Downstream skills: servers that declare the skills extension contribute
// entries under skill://mcprig/<server>/<name>/..., and their bytes are served
// by a resources/read pass-through. Admission is the operator's expose:["skills"]
// plus the usual usable/rate-limit/permission gates; bytes are never scrubbed
// or truncated — they are verified against the manifest and refused on mismatch.
package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/downstream"
	"github.com/akrhin/mcprig/internal/safelog"
	"github.com/akrhin/mcprig/internal/toollock"
)

// methodReadResource is the protocol method this package intercepts; the SDK
// keeps its own constant private.
const methodReadResource = "resources/read"

// Aggregate bounds: a downstream server is untrusted input, so the answer is
// capped per server, the refusal report is capped and the whole list is capped.
// Every cut leaves one marker in _meta.skills instead of a silent drop.
const (
	skillMaxServerSkills = 1024
	skillMaxSkipReport   = 64
	skillMaxTotalSkills  = 8192
	skillMaxReasonLen    = 512
	skillMaxURILen       = 256
)

// scrubReason makes downstream text safe to show: server secrets are masked and
// the text is cut, because it came from a server and goes to clients and logs.
func scrubReason(text string, secrets []string) string {
	return clipText(config.ScrubSecrets(text, secrets), skillMaxReasonLen)
}

// scrubURI is the same for a URI that lands in a skipped report.
func scrubURI(uri string, secrets []string) string {
	return clipText(config.ScrubSecrets(uri, secrets), skillMaxURILen)
}

func clipText(s string, max int) string {
	if len(s) <= max {
		return s
	}
	if r := []rune(s); len(r) > max {
		return string(r[:max]) + "…"
	}
	return s
}

// skillURI is a skill://mcprig/... address split by depth. An empty server is an
// own skill (two path segments); downstream ones carry at least three, so a
// downstream server named mcprig cannot shadow the proxy's own skills.
type skillURI struct {
	server string
	name   string
	rel    string
}

func parseSkillURI(uri string) (skillURI, bool) {
	rest, ok := strings.CutPrefix(uri, skillURIPrefix)
	if !ok {
		return skillURI{}, false
	}
	parts := strings.Split(rest, "/")
	if len(parts) == 2 && parts[0] != "" && parts[1] != "" {
		return skillURI{name: parts[0], rel: parts[1]}, true
	}
	if len(parts) < 3 {
		return skillURI{}, false
	}
	// Схема и корень уже отсечены: дальше сервер, имя скилла и путь файла.
	// Значение-заглушку («..») отсекает find по реестру серверов.
	server, name := parts[0], parts[1]
	rel := strings.Join(parts[2:], "/")
	if server == "" || strings.ContainsAny(server, `/\`) || name == "" || rel == "" {
		return skillURI{}, false
	}
	return skillURI{server: server, name: name, rel: rel}, true
}

// namespaceSkill rewrites an owner's manifest into the entry mcprig serves: the
// server segment is added to every URI, the frontmatter and the bytes stay
// exactly as declared. Only the metadata gate runs here — bytes are checked on
// every read.
func namespaceSkill(server string, man downstream.SkillManifest) (skillEntry, error) {
	if server == "" || strings.ContainsAny(server, `/\`) {
		return skillEntry{}, fmt.Errorf("server name %q cannot be a URI segment", server)
	}
	name := man.Frontmatter.Name
	if !skillNameRE.MatchString(name) {
		return skillEntry{}, fmt.Errorf("name %q must match %s", name, skillNameRE)
	}
	if !strings.HasSuffix(man.URI, "/"+name+"/"+skillFileName) {
		return skillEntry{}, fmt.Errorf("uri %q must end with /%s/%s", man.URI, name, skillFileName)
	}
	prefix := skillURIPrefix + server + "/" + name + "/"
	entry := skillEntry{
		URI:         prefix + skillFileName,
		Frontmatter: skillFrontmatter{Name: name, Description: man.Frontmatter.Description},
	}
	dir := strings.TrimSuffix(man.URI, skillFileName)
	for _, r := range man.Resources {
		rel, ok := strings.CutPrefix(r.URI, dir)
		if !ok {
			return skillEntry{}, fmt.Errorf("resource uri %q is outside %s", r.URI, dir)
		}
		entry.Resources = append(entry.Resources, skillResource{URI: prefix + rel, Digest: r.Digest, Size: r.Size})
	}
	if err := validateSkillMeta(entry, name); err != nil {
		return skillEntry{}, err
	}
	for _, r := range entry.Resources {
		if r.URI == entry.URI {
			return entry, nil
		}
	}
	return skillEntry{}, fmt.Errorf("%s is missing from resources", skillFileName)
}

// skillProblems is the refusal report of one skills/list. It rides in
// _meta.skills: an error slot inside skills would replace the list for clients
// that do understand the extension, and one broken server must never hide the
// rest.
type skillProblems struct {
	Errors     map[string]string `json:"errors,omitempty"`
	Skipped    []skillSkip       `json:"skipped,omitempty"`
	Undeclared []string          `json:"undeclared,omitempty"`
}

type skillSkip struct {
	Server string `json:"server"`
	URI    string `json:"uri"`
	Reason string `json:"reason"`
}

func (p *skillProblems) addError(server, reason string) {
	if p.Errors == nil {
		p.Errors = make(map[string]string, 2)
	}
	p.Errors[server] = reason
}

func (p *skillProblems) addSkip(server, uri, reason string) {
	p.Skipped = append(p.Skipped, skillSkip{Server: server, URI: uri, Reason: reason})
}

func (p *skillProblems) addUndeclared(server string) {
	p.Undeclared = append(p.Undeclared, server)
}

func (p *skillProblems) empty() bool {
	return len(p.Errors) == 0 && len(p.Skipped) == 0 && len(p.Undeclared) == 0
}

func (p *skillProblems) sort() {
	sort.Slice(p.Skipped, func(i, j int) bool {
		if p.Skipped[i].Server != p.Skipped[j].Server {
			return p.Skipped[i].Server < p.Skipped[j].Server
		}
		return p.Skipped[i].URI < p.Skipped[j].URI
	})
	sort.Strings(p.Undeclared)
}

// skillsList is the skills/list answer: the own snapshot first and unchanged,
// then every downstream skill under its server's segment.
func (m *Manager) skillsList(ctx context.Context, own []skillEntry) *skillsListResult {
	ctx, cancel := m.callCtx(ctx)
	defer cancel()
	entries, problems := m.collectDownstreamSkills(ctx)
	res := &skillsListResult{
		ResultType: "complete",
		Skills:     append(append([]skillEntry{}, own...), entries...),
		TTLMs:      skillTTLMs,
		CacheScope: skillCacheScope,
	}
	if !problems.empty() {
		res.Meta = mcp.Meta{"skills": problems}
	}
	return res
}

// collectDownstreamSkills lists every server that exposes skills, one goroutine
// per server bounded by the same limit as collect.
func (m *Manager) collectDownstreamSkills(ctx context.Context) ([]skillEntry, *skillProblems) {
	var (
		mu       sync.Mutex
		entries  []skillEntry
		problems skillProblems
		wg       sync.WaitGroup
	)
	const parallel = 8
	sem := make(chan struct{}, parallel)
	for _, e := range m.allEntries() {
		srv := e.server()
		if !usable(srv) || !exposes(srv, config.ExposeSkills) {
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(e *entry, srv *config.Server) {
			defer wg.Done()
			defer func() { <-sem }()
			list := m.skillsOf(ctx, e)
			mu.Lock()
			defer mu.Unlock()
			entries = append(entries, list.entries...)
			for _, skip := range list.skipped {
				problems.addSkip(skip.Server, skip.URI, skip.Reason)
			}
			if list.undeclared {
				problems.addUndeclared(srv.Name)
			}
			if list.reason != "" {
				problems.addError(srv.Name, list.reason)
			}
		}(e, srv)
	}
	wg.Wait()
	sort.Slice(entries, func(i, j int) bool { return entries[i].URI < entries[j].URI })
	if len(entries) > skillMaxTotalSkills {
		problems.addSkip("", "", fmt.Sprintf("more than %d skills in the set: rest dropped", skillMaxTotalSkills))
		entries = entries[:skillMaxTotalSkills]
	}
	problems.sort()
	for _, skip := range problems.Skipped {
		m.skillsLogf("skill %s/%s не отдан: %s",
			safelog.Value(skip.Server), safelog.Value(skip.URI), safelog.Value(skip.Reason))
	}
	for _, server := range problems.Undeclared {
		m.skillsLogf("skills: сервер %s не объявляет расширение %s — пропущен",
			safelog.Value(server), skillsExtension)
	}
	for _, server := range m.serverNames() {
		if reason, ok := problems.Errors[server]; ok {
			m.skillsLogf("skills: сервер %s: %s", safelog.Value(server), safelog.Value(reason))
		}
	}
	return entries, &problems
}

// downstreamSkillList is one server's contribution: valid entries plus the
// reasons the rest were left out. suppressed counts skips beyond the report cap.
type downstreamSkillList struct {
	entries    []skillEntry
	skipped    []skillSkip
	undeclared bool
	suppressed int
	reason     string
}

// skillsOf reads one server's skills, page by page. A missing extension ends the
// server as undeclared; an error, a repeated cursor, a malformed entry or a cap
// never takes another server down with it.
func (m *Manager) skillsOf(ctx context.Context, e *entry) downstreamSkillList {
	srv := e.server()
	var out downstreamSkillList
	if err := m.throttle(ctx, srv.Name, "skills/list"); err != nil {
		out.reason = scrubReason(err.Error(), srv.Secrets())
		return out
	}
	secrets := srv.Secrets()
	seen := make(map[string]bool)
	skip := func(uri, reason string) {
		if len(out.skipped) < skillMaxSkipReport {
			out.skipped = append(out.skipped, skillSkip{
				Server: srv.Name, URI: scrubURI(uri, secrets), Reason: scrubReason(reason, secrets),
			})
			return
		}
		out.suppressed++
	}
	capped := false
	var kept []downstream.SkillManifest
	err := m.withSession(ctx, e, func(sess *mcp.ClientSession) error {
		if !skillCapable(sess) {
			out.undeclared = true
			return nil
		}
		params := &downstream.SkillsListParams{}
		visited := make(map[string]bool)
		for page := 0; page < maxPages; page++ {
			if len(out.entries) >= skillMaxServerSkills {
				capped = true
				return nil
			}
			res, err := mcp.CallCustomMethod[*downstream.SkillsListParams, *downstream.SkillsListResult](
				ctx, sess, "skills/list", params)
			if err != nil {
				return fmt.Errorf("скиллы: %w", err)
			}
			for _, man := range res.Skills {
				if len(out.entries) >= skillMaxServerSkills {
					capped = true
					return nil
				}
				name := man.Frontmatter.Name
				entry, err := namespaceSkill(srv.Name, man)
				if err != nil {
					skip(man.URI, err.Error())
					continue
				}
				if seen[name] {
					skip(man.URI, fmt.Sprintf("duplicate skill %q: first one wins", name))
					continue
				}
				if secretInText(man.Frontmatter.Description, secrets) {
					skip(man.URI, "description repeats a server secret")
					continue
				}
				if message, denied := m.gate(ctx, srv.Name, "skill:"+name, srv.Permissions); denied {
					skip(man.URI, message)
					continue
				}
				seen[name] = true
				out.entries = append(out.entries, entry)
				kept = append(kept, man)
			}
			if res.NextCursor == "" || visited[res.NextCursor] {
				return nil
			}
			visited[res.NextCursor] = true
			params.Cursor = res.NextCursor
		}
		return nil
	})
	if err != nil && !out.undeclared {
		// Ошибка обнуляет вклад сервера целиком: половина списка под видом
		// полного хуже отказа с причиной.
		return downstreamSkillList{reason: scrubReason(err.Error(), secrets)}
	}
	// Карантин — после проверок и дедупликации, одним проходом по серверу:
	// отказанный скилл уходит в отчёт, а не в список. kept и entries собраны
	// в одном порядке.
	if len(kept) > 0 {
		verdicts := m.skillQuarantine(srv.Name, kept)
		allowed := out.entries[:0]
		for i, man := range kept {
			if v := verdicts[toollock.Key(srv.Name, man.Frontmatter.Name)]; !v.allowed {
				skip(man.URI, v.reason)
				continue
			}
			allowed = append(allowed, out.entries[i])
		}
		out.entries = allowed
	}
	if capped {
		out.skipped = append(out.skipped, skillSkip{
			Server: srv.Name,
			Reason: fmt.Sprintf("more than %d skills: rest not listed", skillMaxServerSkills),
		})
	}
	if out.suppressed > 0 {
		out.skipped = append(out.skipped, skillSkip{
			Server: srv.Name,
			Reason: fmt.Sprintf("%d skipped entries not reported", out.suppressed),
		})
	}
	return out
}

// downstreamSkillGet resolves a 3+-segment URI through its owner's skills/list
// and answers with the rewritten entry. No cache, no disk: the owner is the
// source of truth, so a changed manifest is seen on the next call.
func (m *Manager) downstreamSkillGet(ctx context.Context, ref skillURI, uri string) (*skillsGetResult, error) {
	if ref.rel != skillFileName {
		return nil, fmt.Errorf("unknown skill %q", uri)
	}
	ctx, cancel := m.callCtx(ctx)
	defer cancel()
	e := m.find(ref.server)
	if e == nil {
		return nil, m.unknownServerError(ref.server)
	}
	srv := e.server()
	secrets := srv.Secrets()
	if !usable(srv) {
		return nil, serverProblem(srv)
	}
	if !exposes(srv, config.ExposeSkills) {
		return nil, m.notExposed(srv, config.ExposeSkills, "скиллы")
	}
	if err := m.throttle(ctx, srv.Name, "skills/get"); err != nil {
		return nil, errors.New(scrubReason(err.Error(), secrets))
	}
	if message, denied := m.gate(ctx, srv.Name, "skill:"+ref.name, srv.Permissions); denied {
		return nil, errors.New(scrubReason(message, secrets))
	}
	var found *skillEntry
	err := m.withSession(ctx, e, func(sess *mcp.ClientSession) error {
		if !skillCapable(sess) {
			return fmt.Errorf("сервер не объявляет расширение %s", skillsExtension)
		}
		man, err := m.downstreamManifest(ctx, sess, srv.Name, ref.name, secrets)
		if err != nil {
			return err
		}
		if man == nil {
			return fmt.Errorf("скилл %q не найден у сервера %s", ref.name, srv.Name)
		}
		// Карантин до выдачи: изменившийся манифест не отдаётся даже на get.
		if v := m.skillQuarantine(srv.Name, []downstream.SkillManifest{*man})[toollock.Key(srv.Name, ref.name)]; !v.allowed {
			return errors.New(v.reason)
		}
		entry, err := namespaceSkill(srv.Name, *man)
		if err != nil {
			return fmt.Errorf("скилл %q не прошёл проверку: %w", ref.name, err)
		}
		if secretInText(man.Frontmatter.Description, secrets) {
			return fmt.Errorf("скилл %q: описание повторяет секрет сервера", ref.name)
		}
		found = &entry
		return nil
	})
	if err != nil {
		return nil, errors.New(scrubReason(err.Error(), secrets))
	}
	if found.URI != uri {
		return nil, fmt.Errorf("unknown skill %q", uri)
	}
	return &skillsGetResult{
		ResultType: "complete",
		Skill:      *found,
		TTLMs:      skillTTLMs,
		CacheScope: skillCacheScope,
	}, nil
}

// downstreamManifest finds one valid skill in the owner's list, following
// cursors. The list keeps the first valid skill of a name, so get/read must
// resolve the same one: manifests that fail the metadata gate or repeat a secret
// are skipped. A cursor that repeats ends the search instead of spinning.
func (m *Manager) downstreamManifest(ctx context.Context, sess *mcp.ClientSession, server, name string, secrets []string) (*downstream.SkillManifest, error) {
	params := &downstream.SkillsListParams{}
	visited := make(map[string]bool)
	for page := 0; page < maxPages; page++ {
		res, err := mcp.CallCustomMethod[*downstream.SkillsListParams, *downstream.SkillsListResult](
			ctx, sess, "skills/list", params)
		if err != nil {
			return nil, fmt.Errorf("скиллы: %w", err)
		}
		for i := range res.Skills {
			man := res.Skills[i]
			if man.Frontmatter.Name != name {
				continue
			}
			if _, err := namespaceSkill(server, man); err != nil {
				continue
			}
			if secretInText(man.Frontmatter.Description, secrets) {
				continue
			}
			return &res.Skills[i], nil
		}
		if res.NextCursor == "" || visited[res.NextCursor] {
			return nil, nil
		}
		visited[res.NextCursor] = true
		params.Cursor = res.NextCursor
	}
	return nil, nil
}

// ownResource reports whether uri belongs to a file of the proxy's own skills.
// Own files may sit in subdirectories, so their URIs can be as deep as a
// downstream one; the registered set decides, and own content wins.
func (m *Manager) ownResource(uri string) bool {
	for _, e := range m.skillSnapshot() {
		for _, r := range e.Resources {
			if r.URI == uri {
				return true
			}
		}
	}
	return false
}

// skillReadMiddleware serves downstream skill files through the protocol method
// resources/read. Own URIs and foreign ones go to the SDK unchanged.
func (m *Manager) skillReadMiddleware(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		if method != methodReadResource {
			return next(ctx, method, req)
		}
		p, _ := req.GetParams().(*mcp.ReadResourceParams)
		if p == nil {
			return next(ctx, method, req)
		}
		if ref, ok := parseSkillURI(p.URI); !ok || ref.server == "" || m.ownResource(p.URI) {
			return next(ctx, method, req)
		}
		return m.readSkillResource(ctx, p)
	}
}

// readSkillResource passes one read through to the owner and then insists the
// bytes are the ones the manifest declared. A mismatch, a foreign resource or a
// secret refuses the read; nothing is masked, cut or rewritten.
func (m *Manager) readSkillResource(ctx context.Context, req *mcp.ReadResourceParams) (*mcp.ReadResourceResult, error) {
	ref, ok := parseSkillURI(req.URI)
	if !ok || ref.server == "" {
		return nil, fmt.Errorf("ресурс %q не принадлежит скиллу", req.URI)
	}
	ctx, cancel := m.callCtx(ctx)
	defer cancel()
	e, err := m.exposedEntry(ctx, ref.server, config.ExposeSkills, "скиллы", "read_resource", "skill:"+ref.name)
	if err != nil {
		return nil, err
	}
	srv := e.server()
	secrets := srv.Secrets()
	var out *mcp.ReadResourceResult
	err = m.withSession(ctx, e, func(sess *mcp.ClientSession) error {
		if !skillCapable(sess) {
			return fmt.Errorf("сервер не объявляет расширение %s", skillsExtension)
		}
		man, err := m.downstreamManifest(ctx, sess, srv.Name, ref.name, secrets)
		if err != nil {
			return err
		}
		if man == nil {
			return fmt.Errorf("скилл %q не найден у сервера %s", ref.name, srv.Name)
		}
		// Карантин до чтения байтов: изменившийся манифест не отдаёт ни файла,
		// ни его digest — ресурс не читается вовсе.
		if v := m.skillQuarantine(srv.Name, []downstream.SkillManifest{*man})[toollock.Key(srv.Name, ref.name)]; !v.allowed {
			return errors.New(v.reason)
		}
		entry, err := namespaceSkill(srv.Name, *man)
		if err != nil {
			return fmt.Errorf("скилл %q не прошёл проверку: %w", ref.name, err)
		}
		idx := -1
		for i := range entry.Resources {
			if entry.Resources[i].URI == req.URI {
				idx = i
				break
			}
		}
		if idx < 0 {
			return fmt.Errorf("ресурс %q вне каталога скилла %s", req.URI, ref.name)
		}
		if secretInText(man.Frontmatter.Description, secrets) {
			return fmt.Errorf("скилл %q: описание повторяет секрет сервера", ref.name)
		}
		orig := man.Resources[idx].URI
		rr, err := sess.ReadResource(ctx, &mcp.ReadResourceParams{URI: orig, Meta: traceMeta(ctx)})
		if err != nil {
			return fmt.Errorf("ресурс %s: %w", orig, err)
		}
		var content *mcp.ResourceContents
		for _, c := range rr.Contents {
			if c.URI == orig {
				content = c
				break
			}
		}
		if content == nil {
			return fmt.Errorf("сервер не вернул содержимое %s", orig)
		}
		if content.Blob != nil && content.Text != "" {
			// Both fields on the wire is ambiguous: digest one and serve the
			// other would be a hole, so the read fails closed.
			return fmt.Errorf("ресурс %s: сервер вернул и text, и blob — отказ", req.URI)
		}
		data := content.Blob
		if data == nil {
			data = []byte(content.Text)
		}
		if skillDigest(data) != entry.Resources[idx].Digest || len(data) != entry.Resources[idx].Size {
			return fmt.Errorf("ресурс %s не совпал с манифестом (digest/size)", req.URI)
		}
		if secretInText(string(data), secrets) {
			return fmt.Errorf("ресурс %s повторяет секрет сервера — отказ", req.URI)
		}
		c := &mcp.ResourceContents{URI: req.URI, MIMEType: content.MIMEType}
		if content.Blob != nil {
			c.Blob = content.Blob
		} else {
			c.Text = content.Text
		}
		// Middleware bypasses Server.readResource and its resolveCacheable, so
		// the cache hint is set here: ttlMs=0/cacheScope="" fails strict clients.
		out = &mcp.ReadResourceResult{
			Cacheable: mcp.Cacheable{TTLMs: skillTTLMs, CacheScope: skillCacheScope},
			Contents:  []*mcp.ResourceContents{c},
		}
		return nil
	})
	if err != nil {
		reason := scrubReason(err.Error(), secrets)
		m.skillsLogf("skill read %s: %s", safelog.Value(req.URI), safelog.Value(reason))
		return nil, errors.New(reason)
	}
	return out, nil
}

// skillCapable reports whether the owner declared the skills extension in its
// initialize result. A server without it contributes nothing.
func skillCapable(sess *mcp.ClientSession) bool {
	init := sess.InitializeResult()
	if init == nil || init.Capabilities == nil {
		return false
	}
	_, ok := init.Capabilities.Extensions[skillsExtension]
	return ok
}

// secretInText is the detector half of ScrubSecrets: a changed text means a
// secret is present. The caller refuses; it never serves the masked text.
func secretInText(text string, secrets []string) bool {
	return text != "" && len(secrets) > 0 && config.ScrubSecrets(text, secrets) != text
}
