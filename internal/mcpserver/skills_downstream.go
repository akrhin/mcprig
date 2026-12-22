// Downstream skills: servers that declare the skills extension, or a server
// with a local skillsDir, contribute entries under skill://mcprig/<server>/<name>/...
// A server may configure both: skillsPriority picks the one source that is read
// (extension by default), the other is not scanned or dialed at all. For the
// extension the bytes are served by a resources/read pass-through; for skillsDir
// the proxy reads them from disk, without any session. Admission is the
// operator's expose:["skills"] (or skillsDir) plus the usual
// usable/rate-limit/permission gates. A match under an explicitly secret name
// refuses the read; otherwise a text resource is masked against the server's
// configured values and a binary blob is served byte-for-byte. The manifest's
// digest and size always describe the owner's raw bytes, not the masked answer,
// and the quarantine hashes the manifest, not the bytes served.
package mcpserver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/extensions/skills"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/platform"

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

// skillsPriorityIgnored — один серверный пропуск у сервера с двумя источниками:
// проигравший источник не читается и не поднимается вовсе. Не ConfigError: тот
// выключил бы весь сервер вместе с инструментами, а они обязаны остаться.
const skillsPriorityIgnored = "source ignored by priority"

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
	name := man.Frontmatter.Name()
	if err := ValidateSkillName(name); err != nil {
		return skillEntry{}, err
	}
	if !strings.HasSuffix(man.URI, "/"+name+"/"+skillFileName) {
		return skillEntry{}, fmt.Errorf("uri %q must end with /%s/%s", man.URI, name, skillFileName)
	}
	prefix := skillURIPrefix + server + "/" + name + "/"
	entry := skillEntry{
		URI:         prefix + skillFileName,
		Frontmatter: man.Frontmatter.Clone(),
	}
	dir := strings.TrimSuffix(man.URI, skillFileName)
	for _, r := range man.Resources {
		rel, ok := strings.CutPrefix(r.URI, dir)
		if !ok {
			return skillEntry{}, fmt.Errorf("resource uri %q is outside %s", r.URI, dir)
		}
		entry.Resources = append(entry.Resources, downstream.SkillResourceRef{URI: prefix + rel, Digest: r.Digest, Size: r.Size})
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

// skillsList is the skills/list answer: one URI-ordered page of the own
// snapshot plus every downstream skill under its server's segment. The order
// and cursor are the same as the own-only path; problems travel in _meta on
// every page.
func (m *Manager) skillsList(ctx context.Context, own []skillEntry, cursor string) (*skills.ListSkillsResult, error) {
	res, _, err := m.skillsListObserved(ctx, own, cursor)
	return res, err
}

// skillsListObserved is skillsList plus the snapshot observation the handler
// uses to refresh the downstream signature without walking the trees again.
func (m *Manager) skillsListObserved(ctx context.Context, own []skillEntry, cursor string) (*skills.ListSkillsResult, downstreamObservation, error) {
	ctx, cancel := m.callCtx(ctx)
	defer cancel()
	entries, problems, obs := m.collectDownstreamSkillsObserved(ctx)
	all := append(append(make([]skillEntry, 0, len(own)+len(entries)), own...), entries...)
	page, next, err := paginateSkillEntries(all, cursor, 0)
	if err != nil {
		return nil, obs, err
	}
	res := &skills.ListSkillsResult{
		Cacheable:  mcp.Cacheable{TTLMs: skillTTLMs, CacheScope: skillCacheScope},
		Skills:     skillsToSDK(page),
		NextCursor: next,
	}
	if !problems.empty() {
		res.Meta = mcp.Meta{"skills": problems}
	}
	return res, obs, nil
}

// skillsSource picks the single source a server serves skills from. Only one of
// the two is ever read: with both configured SkillsPriority decides and an empty
// value means the extension.
func skillsSource(srv *config.Server) (dir, ext bool) {
	dir = srv.SkillsDir != ""
	ext = exposes(srv, config.ExposeSkills)
	if dir && ext && srv.SkillsPriority != config.SkillsPriorityDir {
		dir = false
	}
	if dir && ext {
		ext = false
	}
	return dir, ext
}

// downstreamObservation carries what the list already learned about on-disk
// skills trees: their state signatures, so the post-list signature refresh
// does not walk them again. complete is false when a dir source was not
// observed (throttled or canceled), and then the refresh leaves the baseline
// to the next reload.
type downstreamObservation struct {
	dirSigs  map[string]string
	complete bool
}

// collectDownstreamSkills lists every server that exposes skills, one goroutine
// per server bounded by the same limit as collect.
func (m *Manager) collectDownstreamSkills(ctx context.Context) ([]skillEntry, *skillProblems) {
	entries, problems, _ := m.collectDownstreamSkillsObserved(ctx)
	return entries, problems
}

func (m *Manager) collectDownstreamSkillsObserved(ctx context.Context) ([]skillEntry, *skillProblems, downstreamObservation) {
	var (
		mu       sync.Mutex
		entries  []skillEntry
		problems skillProblems
		obs      = downstreamObservation{dirSigs: make(map[string]string), complete: true}
		wg       sync.WaitGroup
	)
	const parallel = 8
	sem := make(chan struct{}, parallel)
	for _, e := range m.allEntries() {
		srv := e.server()
		useDir, useExt := skillsSource(srv)
		if !useDir && !useExt {
			continue
		}
		// Оба источника заданы — проигравший не читается; в skipped ровно одна
		// серверная запись, без разбора по скиллам.
		both := srv.SkillsDir != "" && exposes(srv, config.ExposeSkills)
		wg.Add(1)
		sem <- struct{}{}
		go func(e *entry, srv *config.Server) {
			defer wg.Done()
			defer func() { <-sem }()
			secrets := e.secretList()
			var list downstreamSkillList
			switch {
			case useDir && usable(srv):
				// Каталог читает прокси: ни сессии, ни процесса, ни сети.
				list = m.skillsFromDir(ctx, srv, secrets)
			case useExt && usable(srv):
				list = m.skillsOf(ctx, e)
				if list.reason != "" {
					// Апстрим недоступен: одобренные копии — единственное,
					// что осталось от его скиллов.
					var capped []skillSkip
					list.entries, capped = m.copyEntries(ctx, srv, secrets)
					list.skipped = append(list.skipped, capped...)
				}
			default:
				// Выключенный или сломанный сервер: каталог не читается вовсе,
				// копии остаются, но причину сломанного конфига список называет.
				// Лимит считает и этот путь: копии dir-сервера не обходят
				// серверный rateLimit (путь расширения лимитится в skillsOf).
				refused := false
				if useDir {
					if err := m.throttle(ctx, srv.Name, "skills/list"); err != nil {
						list.reason = scrubReason(err.Error(), secrets)
						refused = true
					}
				}
				if !refused {
					var capped []skillSkip
					list.entries, capped = m.copyEntries(ctx, srv, secrets)
					list.skipped = append(list.skipped, capped...)
				}
				if srv.ConfigError != "" && list.reason == "" {
					list.reason = scrubReason(serverProblem(srv).Error(), secrets)
				}
			}
			if both {
				list.skipped = append(list.skipped, skillSkip{
					Server: srv.Name, Reason: skillsPriorityIgnored,
				})
			}
			mu.Lock()
			defer mu.Unlock()
			if useDir && usable(srv) {
				if list.dirSeen {
					obs.dirSigs[srv.Name] = list.dirSig
				} else {
					obs.complete = false
				}
			}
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
	return entries, &problems, obs
}

// downstreamSkillList is one server's contribution: valid entries plus the
// reasons the rest were left out. suppressed counts skips beyond the report cap.
type downstreamSkillList struct {
	entries    []skillEntry
	skipped    []skillSkip
	undeclared bool
	suppressed int
	reason     string
	// dirSig/dirSeen — отпечаток прочитанного дерева skillsDir (dirStateSig):
	// список уже обошёл каталог, и обновлению подписи не нужен второй обход.
	dirSig  string
	dirSeen bool
}

type dirSkillsKey struct {
	server string
	dir    string
}

// dirSkillLoad is one candidate of a server's skillsDir: a valid manifest plus
// the confined directory behind it, or the reason it is not served. The cache
// keeps these RAW: no permission gate is applied at load time, so one client's
// deny rule cannot poison another client's answer. fp is the lstat fingerprint
// of dir at load time: an unchanged fingerprint lets the next request reuse the
// manifest without reading a byte.
type dirSkillLoad struct {
	man    downstream.SkillManifest
	dir    string
	name   string
	single bool
	fp     string
	err    error
}

// dirSkillsSnapshot is the raw on-disk state of one server's skillsDir. capped
// reports that skill directories beyond skillMaxServerSkills were left
// untouched.
type dirSkillsSnapshot struct {
	loads  []dirSkillLoad
	capped bool
}

// dirSkillsCache keeps the raw load of a server's skillsDir. A read insists the
// bytes match the manifest built here, so a file edited after the list is
// refused until the manifest catches up (P2 adds the lock). The cache is
// process-wide: a set process serves one set, and the resolved directory is part
// of the key, so a retargeted symlink starts from a cold cache; nothing about
// the caller is stored. Admission (the permission gate) runs on every
// list/read/get.
var dirSkillsCache sync.Map

// dirCacheKey resolves the configured directory so a symlink pointing elsewhere
// is a different cache entry. A path that cannot be resolved keeps its literal
// value: the loader reports the real error.
func dirCacheKey(dir string) string {
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		return resolved
	}
	return filepath.Clean(dir)
}

func storeDirSkills(server, dir string, snap dirSkillsSnapshot) {
	dirSkillsCache.Store(dirSkillsKey{server: server, dir: dirCacheKey(dir)}, snap)
}

func cachedDirSkills(server, dir string) (dirSkillsSnapshot, bool) {
	v, ok := dirSkillsCache.Load(dirSkillsKey{server: server, dir: dirCacheKey(dir)})
	if !ok {
		return dirSkillsSnapshot{}, false
	}
	snap, _ := v.(dirSkillsSnapshot)
	return snap, true
}

// resetDirSkillsCache drops every cached skillsDir snapshot. reloadSkills in
// skills.go calls it before rebuilding the merged snapshot, so a set that
// re-points or renames a server cannot inherit an old raw load; the per-request
// fingerprint already keeps stale bytes out in the meantime.
func resetDirSkillsCache() {
	dirSkillsCache.Range(func(key, _ any) bool {
		dirSkillsCache.Delete(key)
		return true
	})
}

// dirSkillsRaw returns the last list's raw load, building it on the first
// request; only skills/list refreshes a cached directory. Admission is the
// caller's job on every request.
func dirSkillsRaw(ctx context.Context, srv *config.Server) (dirSkillsSnapshot, error) {
	if snap, ok := cachedDirSkills(srv.Name, srv.SkillsDir); ok {
		return snap, nil
	}
	loads, capped, err := loadDirSkillsWith(ctx, srv.SkillsDir, srv.SetDir, dirSkillsSnapshot{})
	if err != nil {
		return dirSkillsSnapshot{}, err
	}
	snap := dirSkillsSnapshot{loads: loads, capped: capped}
	storeDirSkills(srv.Name, srv.SkillsDir, snap)
	return snap, nil
}

// refreshDirSkill returns the snapshot with the named skill checked against its
// directory: an unchanged fingerprint keeps the cached manifest, a changed one
// re-reads only that skill, and a disappeared directory drops it. Other skills
// are left alone. Every call first re-checks the configured directory and the
// skill directory against the set's forbidden tree: a symlink can be retargeted
// after Load, and a re-read must not turn an approved copy into a live skill.
func refreshDirSkill(ctx context.Context, srv *config.Server, snap dirSkillsSnapshot, name string) (dirSkillsSnapshot, error) {
	if err := checkForbiddenDir(srv, srv.SkillsDir, false); err != nil {
		return snap, err
	}
	idx := -1
	for i, item := range snap.loads {
		if item.name == name {
			idx = i
			break
		}
	}
	if idx < 0 {
		return snap, nil
	}
	item := snap.loads[idx]
	if err := checkForbiddenDir(srv, item.dir, true); err != nil {
		return snap, err
	}
	if fp, err := dirFingerprint(item.dir); err == nil && fp == item.fp {
		return snap, nil
	}
	item = readDirSkill(ctx, item.dir, item.single)
	// Отменённое перечитывание — не наблюдение: половину скилла не сохраняем
	// и не отдаём, следующий запрос перечитает его заново.
	if err := ctx.Err(); err != nil {
		return snap, err
	}
	loads := append([]dirSkillLoad(nil), snap.loads...)
	loads[idx] = item
	snap.loads = loads
	storeDirSkills(srv.Name, srv.SkillsDir, snap)
	return snap, nil
}

// checkForbiddenDir re-checks one directory against the set's forbidden tree.
// A skill directory (mustBeDir) must stay a real directory: list never treats a
// symlink as a skill, so a cached entry must not re-read one. An empty SetDir
// (a server not loaded from a set) skips the checks.
func checkForbiddenDir(srv *config.Server, dir string, mustBeDir bool) error {
	if srv.SetDir == "" {
		return nil
	}
	var info os.FileInfo
	if mustBeDir {
		var err error
		info, err = os.Lstat(dir)
		if err != nil {
			return err
		}
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return fmt.Errorf("%s: %w", dir, err)
	}
	if msg := config.ForbiddenSkillsDir(resolved, srv.SetDir); msg != "" {
		return errors.New(msg)
	}
	if mustBeDir && !info.IsDir() {
		return fmt.Errorf("skill %q: каталог подменён не-каталогом", filepath.Base(dir))
	}
	return nil
}

// loadDirSkillsWith reads a server's skills directory from disk, without any
// session. Both layouts are supported: the parent of skills (direct
// subdirectories with SKILL.md, name = directory) and a single skill (SKILL.md
// right in the directory, name from the frontmatter). Every skill is read
// through an os.Root confined to its own directory, so a symlink cannot reach a
// neighbour or a parent; the configured directory itself may be a symlink and is
// resolved first, then re-checked against the set's forbidden tree (setDir) on
// every call. At most skillMaxServerSkills skills are read: capped reports
// that more directories were left untouched. Every skill of prev whose lstat
// fingerprint is unchanged is reused, so a list never re-reads an unchanged
// skill.
func loadDirSkillsWith(ctx context.Context, dir, setDir string, prev dirSkillsSnapshot) ([]dirSkillLoad, bool, error) {
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return nil, false, fmt.Errorf("%s: %w", dir, err)
	}
	// Load уже проверил запрещённое дерево, но каталог — обычно симлинк, и его
	// могли перенацелить: перепроверяем цель на каждом чтении, а не доверяем
	// вердикту Load.
	if msg := config.ForbiddenSkillsDir(resolved, setDir); msg != "" {
		return nil, false, errors.New(msg)
	}
	old := make(map[string]dirSkillLoad, len(prev.loads))
	for _, item := range prev.loads {
		old[item.dir] = item
	}
	reuse := func(skillDir string) (dirSkillLoad, bool) {
		item, ok := old[skillDir]
		if !ok || item.fp == "" {
			return dirSkillLoad{}, false
		}
		// Оборванное отменой чтение не переиспользуется: иначе скилл пропал бы
		// из списка до следующей смены каталога.
		if isCancelErr(item.err) {
			return dirSkillLoad{}, false
		}
		fp, err := dirFingerprint(skillDir)
		if err != nil || fp != item.fp {
			return dirSkillLoad{}, false
		}
		return item, true
	}
	// Один скилл: SKILL.md лежит прямо в каталоге, имя каталога произвольно.
	if info, err := os.Stat(filepath.Join(resolved, skillFileName)); err == nil && info.Mode().IsRegular() {
		if item, ok := reuse(resolved); ok {
			if err := ctx.Err(); err != nil {
				return nil, false, err
			}
			return []dirSkillLoad{item}, false, nil
		}
		item := readDirSkill(ctx, resolved, true)
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		return []dirSkillLoad{item}, false, nil
	}
	entries, err := os.ReadDir(resolved)
	if err != nil {
		return nil, false, fmt.Errorf("%s: %w", dir, err)
	}
	out := make([]dirSkillLoad, 0, len(entries))
	loaded := 0
	for _, d := range entries {
		// Симлинк на каталог — не скилл: смотрим только настоящие подкаталоги.
		if !d.IsDir() {
			continue
		}
		if err := ctx.Err(); err != nil {
			return nil, false, err
		}
		name := d.Name()
		skillDir := filepath.Join(resolved, name)
		if _, err := os.Lstat(filepath.Join(skillDir, skillFileName)); err != nil {
			continue
		}
		// Порог проверяется до чтения следующего скилла: иначе гигантский
		// каталог успел бы прочитаться целиком до единственного маркера.
		if loaded >= skillMaxServerSkills {
			return out, true, nil
		}
		if item, ok := reuse(skillDir); ok {
			if item.err == nil {
				loaded++
			}
			out = append(out, item)
			continue
		}
		item := readDirSkill(ctx, skillDir, false)
		if item.err == nil {
			loaded++
		}
		out = append(out, item)
	}
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	return out, false, nil
}

// isCancelErr reports a context error, possibly wrapped: an item read that hit
// the caller's cancellation is never a fact about the directory.
func isCancelErr(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

// readDirSkill reads and validates one candidate directory. Fingerprint first,
// then bytes: a file changed between the two makes the stored fingerprint stale,
// so the next request re-reads instead of trusting the manifest forever.
// A cancelled read clears the fingerprint even when it was taken: the errored
// item must not be reused by an unchanged directory.
func readDirSkill(ctx context.Context, dir string, single bool) dirSkillLoad {
	base := filepath.Base(dir)
	load := dirSkillLoad{dir: dir, name: base, single: single}
	root, err := os.OpenRoot(dir)
	if err != nil {
		load.err = fmt.Errorf("skill %q: %w", base, err)
		return load
	}
	defer root.Close()
	if load.fp, err = skillFingerprint(root); err != nil {
		load.err = fmt.Errorf("skill %q: %w", base, err)
		return load
	}
	entry, err := readSkillRoot(ctx, root, base)
	if err != nil {
		if isCancelErr(err) {
			load.fp = ""
		}
		load.err = fmt.Errorf("skill %q: %w", base, err)
		return load
	}
	name := base
	if single {
		name = entry.Frontmatter.Name()
		entry = renameSkillEntry(entry, name)
		load.name = name
	}
	if err := validateSkillEntry(entry, name); err != nil {
		load.err = fmt.Errorf("skill %q: %w", name, err)
		return load
	}
	load.man = diskManifest(entry, name)
	return load
}

// dirFingerprint hashes the lstat identity of one skill directory.
func dirFingerprint(dir string) (string, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return "", err
	}
	defer root.Close()
	return skillFingerprint(root)
}

// skillFingerprintIdentity is the FileIdentity seam: the real ctime cannot be
// set, so a test pins it for one path and checks the seconds actually participate.
var skillFingerprintIdentity = platform.FileIdentity

// skillFingerprint is the cheap change detector behind the raw cache: sha256
// over the sorted lstat records (relative path, size, mtime, ctime, inode,
// volume, mode) plus the entry count. Lstat never follows a symlink, exactly
// like the confined reader: only an in-directory target's own record can change
// served bytes. The OS-specific identity comes from platform.FileIdentity.
func skillFingerprint(root *os.Root) (string, error) {
	h := sha256.New()
	count := 0
	// WalkDir visits entries in lexical order, so the hash is stable.
	err := fs.WalkDir(root.FS(), ".", func(p string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == "." {
			return nil
		}
		info, err := root.Lstat(p)
		if err != nil {
			return err
		}
		id, err := skillFingerprintIdentity(root, p, info)
		if err != nil {
			return fmt.Errorf("%s: %w", p, err)
		}
		count++
		_, _ = fmt.Fprintf(h, "%s\x00%d\x00%d\x00%d\x00%d\x00%d\x00%d\n",
			p, info.Size(), info.ModTime().UnixNano(),
			id.CtimeNS, id.Inode, id.Volume, uint32(info.Mode()))
		return nil
	})
	if err != nil {
		return "", err
	}
	_, _ = fmt.Fprintf(h, "entries:%d", count)
	return hex.EncodeToString(h.Sum(nil)), nil
}

// readSkillRoot is readSkill for a root confined to the skill directory: paths
// are relative to it, so nothing outside the directory can be reached. Limits
// match readSkill and abort this skill only, before its bytes pile up. A symlink
// is a resource only when it stays inside the same directory; os.Root refuses
// the escaping ones, so they are left out of the manifest.
func readSkillRoot(ctx context.Context, root *os.Root, name string) (skillEntry, error) {
	fsys := root.FS()
	prefix := skillURIPrefix + name + "/"
	entry := skillEntry{URI: prefix + skillFileName, files: map[string][]byte{}}
	total := int64(0)
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			linked, statErr := fs.Stat(fsys, p)
			if statErr != nil || !linked.Mode().IsRegular() {
				return nil //nolint:nilerr // нерегулярный/нестатируемый файл пропускается при обходе
			}
			info = linked
		}
		if len(entry.Resources) >= skillMaxResources {
			return fmt.Errorf("resources count %d is outside 1..%d", len(entry.Resources)+1, skillMaxResources)
		}
		if total+info.Size() > skillMaxTotalSize {
			return fmt.Errorf("resources total %d bytes exceeds %d", total+info.Size(), skillMaxTotalSize)
		}
		data, err := readSkillFile(root, p, total)
		if err != nil {
			return err
		}
		total += int64(len(data))
		entry.files[p] = data
		entry.Resources = append(entry.Resources, downstream.SkillResourceRef{
			URI:    prefix + p,
			Digest: skillDigest(data),
			Size:   len(data),
		})
		return nil
	})
	if err != nil {
		return entry, err
	}
	data, ok := entry.files[skillFileName]
	if !ok {
		return entry, fmt.Errorf("%s is missing", skillFileName)
	}
	fm, err := parseSkillFrontmatter(data)
	if err != nil {
		return entry, err
	}
	entry.Frontmatter = fm
	return entry, nil
}

// readSkillFile reads one resource of a skill against the remaining total
// budget. The lstat size checked by the walk may be stale — the file can grow
// between stat and read — so the fstat after open and the bounded read are the
// real guard: a file that no longer fits the budget is refused, and the bytes
// counted are the bytes actually read.
func readSkillFile(root *os.Root, p string, total int64) ([]byte, error) {
	f, err := root.Open(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil {
		return nil, err
	} else if total+info.Size() > skillMaxTotalSize {
		return nil, fmt.Errorf("resources total %d bytes exceeds %d", total+info.Size(), skillMaxTotalSize)
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(skillMaxTotalSize)-total+1))
	if err != nil {
		return nil, err
	}
	if total+int64(len(data)) > skillMaxTotalSize {
		return nil, fmt.Errorf("resources total %d bytes exceeds %d", total+int64(len(data)), skillMaxTotalSize)
	}
	return data, nil
}

// readBoundedFile reads one file of a skill or copy with an upper bound from the
// manifest: fstat first, then a bounded read. A file that grew beyond its
// declared size is refused instead of being pulled into memory whole.
func readBoundedFile(root *os.Root, rel string, limit int64) ([]byte, error) {
	f, err := root.Open(rel)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if info, err := f.Stat(); err != nil {
		return nil, err
	} else if info.Size() > limit {
		return nil, fmt.Errorf("файл %s вырос до %d байт, манифест объявляет %d", rel, info.Size(), limit)
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("файл %s вырос сверх манифеста (%d байт)", rel, limit)
	}
	return data, nil
}

// diskSkillByName resolves one skill from a raw disk snapshot with the same
// client-independent admission the list applies: namespacing and the frontmatter
// secret gate. A matching entry refused for a secret is reported as that
// refusal; another namesake can still be the servable one. The permission gate
// is the caller's job, on every request.
func diskSkillByName(srv *config.Server, snap dirSkillsSnapshot, name string, explicit []string) (skillEntry, downstream.SkillManifest, string, error) {
	secretField := ""
	for _, item := range snap.loads {
		if item.err != nil || item.man.Frontmatter.Name() != name {
			continue
		}
		entry, err := namespaceSkill(srv.Name, item.man)
		if err != nil {
			continue
		}
		if field, secret := frontmatterSecret(item.man.Frontmatter, explicit); secret {
			secretField = field
			continue
		}
		entry.Origin = skillOriginLive
		return entry, item.man, item.dir, nil
	}
	if secretField != "" {
		return skillEntry{}, downstream.SkillManifest{}, "", fmt.Errorf("скилл %q: %s", name, frontmatterSecretReason(secretField))
	}
	return skillEntry{}, downstream.SkillManifest{}, "", fmt.Errorf("скилл %q не найден у сервера %s", name, srv.Name)
}

// renameSkillEntry rewrites a single-layout entry to its frontmatter name: the
// directory name is arbitrary there, but every served URI carries the name.
func renameSkillEntry(entry skillEntry, name string) skillEntry {
	oldPrefix := strings.TrimSuffix(entry.URI, skillFileName)
	prefix := skillURIPrefix + name + "/"
	entry.URI = prefix + skillFileName
	for i := range entry.Resources {
		entry.Resources[i].URI = prefix + strings.TrimPrefix(entry.Resources[i].URI, oldPrefix)
	}
	return entry
}

// diskManifest wraps a validated entry as the owner manifest namespaceSkill
// expects: a synthetic file:// URI whose directory already carries the name.
func diskManifest(entry skillEntry, name string) downstream.SkillManifest {
	dir := "file://" + name + "/"
	man := downstream.SkillManifest{
		URI:         dir + skillFileName,
		Frontmatter: entry.Frontmatter.Clone(),
	}
	prefix := strings.TrimSuffix(entry.URI, skillFileName)
	for _, r := range entry.Resources {
		man.Resources = append(man.Resources, downstream.SkillResourceRef{
			URI: dir + strings.TrimPrefix(r.URI, prefix), Digest: r.Digest, Size: r.Size,
		})
	}
	return man
}

// skillsFromDir lists one server's skillsDir. No session, dial or network: the
// bytes come from disk, admission runs here on every request over the raw
// cached load, a broken skill is reported and its neighbours are still served,
// and a missing or unreadable directory is the server's error.
func (m *Manager) skillsFromDir(ctx context.Context, srv *config.Server, secrets []string) downstreamSkillList {
	var out downstreamSkillList
	explicit := srv.ExplicitSecrets()
	if err := m.throttle(ctx, srv.Name, "skills/list"); err != nil {
		out.reason = scrubReason(err.Error(), secrets)
		return out
	}
	// Список — точка обновления манифестов: каталог обходится заново, но у
	// скилла с неизменным отпечатком байты не перечитываются. Снимок хранится
	// сырым, без гейта, — допуск считается заново на каждый запрос.
	prev, _ := cachedDirSkills(srv.Name, srv.SkillsDir)
	loads, capped, err := loadDirSkillsWith(ctx, srv.SkillsDir, srv.SetDir, prev)
	if err != nil {
		out.reason = scrubReason(err.Error(), secrets)
		if !isCancelErr(err) {
			out.dirSig = dirStateSig(nil, false, err)
			out.dirSeen = true
		}
		return out
	}
	// Отмена после обхода — не снимок каталога: половина списка не должна
	// попасть ни в ответ, ни в кеш.
	if err := ctx.Err(); err != nil {
		out.reason = scrubReason(err.Error(), secrets)
		return out
	}
	out.dirSig = dirStateSig(loads, capped, nil)
	out.dirSeen = true
	snap := dirSkillsSnapshot{loads: loads, capped: capped}
	storeDirSkills(srv.Name, srv.SkillsDir, snap)
	skip := func(uri, reason string) {
		if len(out.skipped) < skillMaxSkipReport {
			out.skipped = append(out.skipped, skillSkip{
				Server: srv.Name, URI: scrubURI(uri, secrets), Reason: scrubReason(reason, secrets),
			})
			return
		}
		out.suppressed++
	}
	seen := make(map[string]bool)
	// kept и dirs собраны в том же порядке, что entries: вердикт карантина и
	// материализация идут по ним.
	var kept []downstream.SkillManifest
	var dirs []string
	for _, item := range snap.loads {
		if err := ctx.Err(); err != nil {
			// Отмена не должна оставить половину списка под видом полного.
			return downstreamSkillList{reason: scrubReason(err.Error(), secrets)}
		}
		if item.err != nil {
			skip("", item.err.Error())
			continue
		}
		entry, err := namespaceSkill(srv.Name, item.man)
		if err != nil {
			skip(item.man.URI, err.Error())
			continue
		}
		name := entry.Frontmatter.Name()
		if seen[name] {
			skip(item.man.URI, fmt.Sprintf("duplicate skill %q: first one wins", name))
			continue
		}
		if field, secret := frontmatterSecret(item.man.Frontmatter, explicit); secret {
			skip(item.man.URI, frontmatterSecretReason(field))
			continue
		}
		if message, denied := m.gate(ctx, srv.Name, "skill:"+name, srv.Permissions); denied {
			skip(item.man.URI, message)
			continue
		}
		seen[name] = true
		entry.Origin = skillOriginLive
		out.entries = append(out.entries, entry)
		kept = append(kept, item.man)
		dirs = append(dirs, item.dir)
	}
	// Карантин — после проверок и дедупликации, одним проходом по серверу:
	// отказанный скилл уходит в отчёт, а не в список.
	if len(kept) > 0 {
		verdicts := m.skillQuarantine(srv.Name, kept)
		allowed := out.entries[:0]
		for i, man := range kept {
			v := verdicts[toollock.Key(srv.Name, man.Frontmatter.Name())]
			if v.allowed {
				allowed = append(allowed, out.entries[i])
				if err := m.materializeSkillFromDir(ctx, srv.Name, man, dirs[i], secrets); err != nil {
					m.logSkillCopyUpdateError(srv.Name, man.Frontmatter.Name(), err, secrets)
				}
				continue
			}
			// Смена манифеста: новый контент не отдаётся, но последняя
			// одобренная копия остаётся агенту доступной.
			copy, reason, ok := m.approvedCopy(srv.Name, man.Frontmatter.Name(), explicit)
			if ok {
				allowed = append(allowed, copy)
				skip(man.URI, "обновление ждёт одобрения; "+v.reason)
				continue
			}
			if reason != "" {
				skip(man.URI, reason)
				continue
			}
			skip(man.URI, v.reason)
		}
		out.entries = allowed
	}
	if snap.capped {
		out.skipped = append(out.skipped, skillSkip{
			Server: srv.Name,
			Reason: fmt.Sprintf("more than %d skills: rest dropped", skillMaxServerSkills),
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

// skillsOf reads one server's skills, page by page. A missing extension ends the
// server as undeclared; an error, a repeated cursor, a malformed entry or a cap
// never takes another server down with it.
func (m *Manager) skillsOf(ctx context.Context, e *entry) downstreamSkillList {
	srv := e.server()
	var out downstreamSkillList
	if err := m.throttle(ctx, srv.Name, "skills/list"); err != nil {
		out.reason = scrubReason(err.Error(), e.secretList())
		return out
	}
	explicit := srv.ExplicitSecrets()
	skip := func(uri, reason string) {
		if len(out.skipped) < skillMaxSkipReport {
			secrets := e.secretList()
			out.skipped = append(out.skipped, skillSkip{
				Server: srv.Name, URI: scrubURI(uri, secrets), Reason: scrubReason(reason, secrets),
			})
			return
		}
		out.suppressed++
	}
	capped := false
	pageLimited := false
	err := m.withSession(ctx, e, func(sess *mcp.ClientSession) error {
		// withSession repeats the closure after a reconnect: start each attempt
		// from clean state, or the first attempt's entries/skips/seen leak in.
		out = downstreamSkillList{}
		capped = false
		pageLimited = false
		seen := make(map[string]bool)
		var kept []downstream.SkillManifest
		if !skillCapable(sess) {
			out.undeclared = true
			return nil
		}
		cursor := ""
		visited := make(map[string]bool)
		finished := false
	pages:
		for page := 0; page < maxPages; page++ {
			if len(out.entries) >= skillMaxServerSkills {
				capped = true
				break
			}
			skillsPage, nextCursor, err := downstream.ListSkillsPage(ctx, sess, cursor)
			if err != nil {
				return fmt.Errorf("скиллы: %w", err)
			}
			for _, man := range skillsPage {
				if len(out.entries) >= skillMaxServerSkills {
					capped = true
					break pages
				}
				name := man.Frontmatter.Name()
				entry, err := namespaceSkill(srv.Name, man)
				if err != nil {
					skip(man.URI, err.Error())
					continue
				}
				if seen[name] {
					skip(man.URI, fmt.Sprintf("duplicate skill %q: first one wins", name))
					continue
				}
				if field, secret := frontmatterSecret(man.Frontmatter, explicit); secret {
					skip(man.URI, frontmatterSecretReason(field))
					continue
				}
				if message, denied := m.gate(ctx, srv.Name, "skill:"+name, srv.Permissions); denied {
					skip(man.URI, message)
					continue
				}
				seen[name] = true
				entry.Origin = skillOriginLive
				out.entries = append(out.entries, entry)
				kept = append(kept, man)
			}
			if nextCursor == "" || visited[nextCursor] {
				finished = true
				break
			}
			visited[nextCursor] = true
			cursor = nextCursor
		}
		if !finished && !capped {
			pageLimited = true
		}
		// Карантин — после проверок и дедупликации, одним проходом по серверу:
		// отказанный скилл уходит в отчёт, а не в список. kept и entries собраны
		// в одном порядке. Вердикт в этой же сессии: одобренное сразу пишется
		// копией, без второго dial.
		if len(kept) > 0 {
			verdicts := m.skillQuarantine(srv.Name, kept)
			allowed := out.entries[:0]
			for i, man := range kept {
				v := verdicts[toollock.Key(srv.Name, man.Frontmatter.Name())]
				if v.allowed {
					allowed = append(allowed, out.entries[i])
					m.materializeSkill(ctx, sess, srv.Name, man, e.secretList)
					continue
				}
				// Смена манифеста: новый контент не отдаётся, но последняя
				// одобренная копия остаётся агенту доступной.
				copy, reason, ok := m.approvedCopy(srv.Name, man.Frontmatter.Name(), explicit)
				if ok {
					allowed = append(allowed, copy)
					skip(man.URI, "обновление ждёт одобрения; "+v.reason)
					continue
				}
				if reason != "" {
					skip(man.URI, reason)
					continue
				}
				skip(man.URI, v.reason)
			}
			out.entries = allowed
		}
		return nil
	})
	if err != nil && !out.undeclared {
		// Ошибка обнуляет вклад сервера целиком: половина списка под видом
		// полного хуже отказа с причиной.
		return downstreamSkillList{reason: scrubReason(err.Error(), e.secretList())}
	}
	if capped {
		out.skipped = append(out.skipped, skillSkip{
			Server: srv.Name,
			Reason: fmt.Sprintf("more than %d skills: rest not listed", skillMaxServerSkills),
		})
	}
	if pageLimited {
		out.skipped = append(out.skipped, skillSkip{
			Server: srv.Name,
			Reason: fmt.Sprintf("more than %d pages skills/list: rest not listed", maxPages),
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

// downstreamSkillGet resolves a 3+-segment URI through its owner. A live owner
// answers from skills/list (no cache, no disk: the owner is the source of truth,
// so a changed manifest is seen on the next call); a server with a skillsDir
// answers from the same namespaced manifest skills/list serves, built from disk
// without any session. Both paths apply the same permission gate on every call.
func (m *Manager) downstreamSkillGet(ctx context.Context, ref skillURI, uri string) (*skills.GetSkillResult, error) {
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
	explicit := srv.ExplicitSecrets()
	useDir, useExt := skillsSource(srv)
	if !useDir && !useExt {
		return nil, m.notExposed(srv, config.ExposeSkills, "скиллы")
	}
	if message, denied := m.gate(ctx, srv.Name, "skill:"+ref.name, srv.Permissions); denied {
		return nil, errors.New(scrubReason(message, e.secretList()))
	}
	// Каталог отдаёт только пригодный сервер: выключенный не сканируется, а
	// уходит в общий путь копий ниже, как сервер с расширением.
	if useDir && usable(srv) {
		if err := m.throttle(ctx, srv.Name, "skills/get"); err != nil {
			return nil, errors.New(scrubReason(err.Error(), e.secretList()))
		}
		snap, err := dirSkillsRaw(ctx, srv)
		if err != nil {
			return nil, errors.New(scrubReason(err.Error(), e.secretList()))
		}
		if snap, err = refreshDirSkill(ctx, srv, snap, ref.name); err != nil {
			return nil, errors.New(scrubReason(err.Error(), e.secretList()))
		}
		entry, man, dir, err := diskSkillByName(srv, snap, ref.name, explicit)
		if err != nil {
			return nil, errors.New(scrubReason(err.Error(), e.secretList()))
		}
		// Карантин до выдачи: изменившийся манифест не отдаётся даже на get,
		// но последняя одобренная копия остаётся.
		if v := m.skillQuarantine(srv.Name, []downstream.SkillManifest{man})[toollock.Key(srv.Name, ref.name)]; !v.allowed {
			copy, reason, ok := m.approvedCopy(srv.Name, ref.name, explicit)
			if ok {
				return &skills.GetSkillResult{
					Cacheable: mcp.Cacheable{TTLMs: skillTTLMs, CacheScope: skillCacheScope},
					Skill:     skillToSDK(copy),
				}, nil
			}
			if reason != "" {
				return nil, errors.New(scrubReason(reason, e.secretList()))
			}
			return nil, errors.New(scrubReason(v.reason, e.secretList()))
		}
		if err := m.materializeSkillFromDir(ctx, srv.Name, man, dir, e.secretList()); err != nil {
			m.logSkillCopyUpdateError(srv.Name, ref.name, err, e.secretList())
		}
		return &skills.GetSkillResult{
			Cacheable: mcp.Cacheable{TTLMs: skillTTLMs, CacheScope: skillCacheScope},
			Skill:     skillToSDK(entry),
		}, nil
	}
	var (
		found   *skillEntry
		liveErr error
	)
	if useExt && usable(srv) {
		liveErr = m.liveSkillGet(ctx, e, ref, explicit, &found)
		if liveErr == nil {
			if found.URI != uri {
				return nil, fmt.Errorf("unknown skill %q", uri)
			}
			return &skills.GetSkillResult{
				Cacheable: mcp.Cacheable{TTLMs: skillTTLMs, CacheScope: skillCacheScope},
				Skill:     skillToSDK(*found),
			}, nil
		}
	} else {
		liveErr = serverProblem(srv)
	}
	// Апстрим пропал или манифест ждёт одобрения: отдаём последнюю
	// одобренную копию, если она есть. Скилл, которого у живого сервера уже
	// нет, копией не подменяется.
	if !errors.Is(liveErr, errSkillNotUpstream) {
		entry, reason, ok := m.approvedCopy(ref.server, ref.name, explicit)
		if ok {
			return &skills.GetSkillResult{
				Cacheable: mcp.Cacheable{TTLMs: skillTTLMs, CacheScope: skillCacheScope},
				Skill:     skillToSDK(entry),
			}, nil
		}
		if reason != "" {
			return nil, errors.New(scrubReason(reason, e.secretList()))
		}
	}
	return nil, errors.New(scrubReason(liveErr.Error(), e.secretList()))
}

// liveSkillGet resolves the manifest through the owner's session and approves
// it. Одобренная версия сразу пишется копией в этой же сессии.
func (m *Manager) liveSkillGet(ctx context.Context, e *entry, ref skillURI, explicit []string, found **skillEntry) error {
	srv := e.server()
	if err := m.throttle(ctx, srv.Name, "skills/get"); err != nil {
		return err
	}
	return m.withSession(ctx, e, func(sess *mcp.ClientSession) error {
		if !skillCapable(sess) {
			return fmt.Errorf("сервер не объявляет расширение %s: %w", skillsExtension, errSkillNotUpstream)
		}
		man, err := m.downstreamManifest(ctx, sess, srv.Name, ref.name, explicit)
		if err != nil {
			return err
		}
		if man == nil {
			return fmt.Errorf("скилл %q не найден у сервера %s: %w", ref.name, srv.Name, errSkillNotUpstream)
		}
		// Карантин до выдачи: изменившийся манифест не отдаётся даже на get.
		if v := m.skillQuarantine(srv.Name, []downstream.SkillManifest{*man})[toollock.Key(srv.Name, ref.name)]; !v.allowed {
			return errors.New(v.reason)
		}
		entry, err := namespaceSkill(srv.Name, *man)
		if err != nil {
			return fmt.Errorf("скилл %q не прошёл проверку: %w", ref.name, err)
		}
		if field, secret := frontmatterSecret(man.Frontmatter, explicit); secret {
			return fmt.Errorf("скилл %q: %s", ref.name, frontmatterSecretReason(field))
		}
		entry.Origin = skillOriginLive
		*found = &entry
		m.materializeSkill(ctx, sess, srv.Name, *man, e.secretList)
		return nil
	})
}

// downstreamManifest finds one valid skill in the owner's list, following
// cursors. The list keeps the first valid skill of a name, so get/read must
// resolve the same one: manifests that fail the metadata gate or repeat a server
// secret in the frontmatter are skipped. When nothing servable is left but a
// namesake repeats a secret, get reports that refusal instead of "not found".
// A cursor that repeats ends the search instead of spinning.
func (m *Manager) downstreamManifest(ctx context.Context, sess *mcp.ClientSession, server, name string, explicit []string) (*downstream.SkillManifest, error) {
	cursor := ""
	visited := make(map[string]bool)
	secretField := ""
	finish := func() (*downstream.SkillManifest, error) {
		if secretField != "" {
			return nil, fmt.Errorf("скилл %q: %s", name, frontmatterSecretReason(secretField))
		}
		return nil, nil
	}
	for page := 0; page < maxPages; page++ {
		mans, nextCursor, err := downstream.ListSkillsPage(ctx, sess, cursor)
		if err != nil {
			return nil, fmt.Errorf("скиллы: %w", err)
		}
		for i := range mans {
			man := mans[i]
			if man.Frontmatter.Name() != name {
				continue
			}
			if _, err := namespaceSkill(server, man); err != nil {
				continue
			}
			if field, secret := frontmatterSecret(man.Frontmatter, explicit); secret {
				secretField = field
				continue
			}
			return &man, nil
		}
		if nextCursor == "" || visited[nextCursor] {
			return finish()
		}
		visited[nextCursor] = true
		cursor = nextCursor
	}
	if secretField != "" {
		return finish()
	}
	return nil, fmt.Errorf("скиллы %s: больше %d страниц skills/list — манифест %q не найден, список неполон", server, maxPages, name)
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
// bytes are the ones the manifest declared. A mismatch, a foreign resource or an
// explicit secret refuses the read. Digest and size describe the owner's raw
// bytes; the served text is masked against configured values, while a binary blob
// is not rewritten, so a client must verify the manifest against the owner rather
// than re-hashing the masked answer.
func (m *Manager) readSkillResource(ctx context.Context, req *mcp.ReadResourceParams) (*mcp.ReadResourceResult, error) {
	ref, ok := parseSkillURI(req.URI)
	if !ok || ref.server == "" {
		return nil, fmt.Errorf("ресурс %q не принадлежит скиллу", req.URI)
	}
	ctx, cancel := m.callCtx(ctx)
	defer cancel()
	e := m.find(ref.server)
	if e == nil {
		return nil, m.unknownServerError(ref.server)
	}
	srv := e.server()
	explicit := srv.ExplicitSecrets()
	useDir, useExt := skillsSource(srv)
	if !useDir && !useExt {
		return nil, m.notExposed(srv, config.ExposeSkills, "скиллы")
	}
	if message, denied := m.gate(ctx, srv.Name, "skill:"+ref.name, srv.Permissions); denied {
		reason := scrubReason(message, e.secretList())
		m.skillsLogf("skill read %s: %s", safelog.Value(req.URI), safelog.Value(reason))
		return nil, errors.New(reason)
	}
	// Выключенный сервер каталог не сканирует: ниже — общий путь копий, как у
	// сервера с расширением.
	if useDir && usable(srv) {
		return m.diskSkillRead(ctx, srv, ref, req, e.secretList(), explicit)
	}
	var liveErr error
	if useExt && usable(srv) {
		out, err := m.liveSkillRead(ctx, e, ref, req, explicit)
		if err == nil {
			return out, nil
		}
		liveErr = err
	} else {
		liveErr = serverProblem(srv)
	}
	// Апстрим пропал или манифест ждёт одобрения: отдаём одобренную копию.
	// Скилл, которого у живого сервера уже нет, копией не подменяется: список
	// его тоже не покажет.
	if errors.Is(liveErr, errSkillNotUpstream) {
		reason := scrubReason(liveErr.Error(), e.secretList())
		m.skillsLogf("skill read %s: %s", safelog.Value(req.URI), safelog.Value(reason))
		return nil, errors.New(reason)
	}
	copyRes, copyErr := m.readSkillCopy(ref, req.URI, e.secretList(), explicit)
	if copyErr == nil {
		return copyRes, nil
	}
	reason := ""
	if !errors.Is(copyErr, errSkillCopyMissing) {
		reason = scrubReason(copyErr.Error(), e.secretList())
	} else {
		reason = scrubReason(liveErr.Error(), e.secretList())
	}
	m.skillsLogf("skill read %s: %s", safelog.Value(req.URI), safelog.Value(reason))
	return nil, errors.New(reason)
}

// diskSkillRead serves one file from a server's skillsDir. It never opens a
// session: the manifest is the one skills/list serves (built and cached from
// disk now if there was no list), the bytes are re-read and must match its
// digest and size, and secrets are handled exactly like the live path. The read
// goes through a root confined to the skill's own directory, so a symlink cannot
// reach a neighbour or a parent.
func (m *Manager) diskSkillRead(ctx context.Context, srv *config.Server, ref skillURI, req *mcp.ReadResourceParams, secrets, explicit []string) (*mcp.ReadResourceResult, error) {
	fail := func(err error) (*mcp.ReadResourceResult, error) {
		reason := scrubReason(err.Error(), secrets)
		m.skillsLogf("skill read %s: %s", safelog.Value(req.URI), safelog.Value(reason))
		return nil, errors.New(reason)
	}
	if err := m.throttle(ctx, srv.Name, "read_resource"); err != nil {
		return fail(err)
	}
	snap, err := dirSkillsRaw(ctx, srv)
	if err != nil {
		return fail(err)
	}
	if snap, err = refreshDirSkill(ctx, srv, snap, ref.name); err != nil {
		return fail(err)
	}
	entry, man, dir, err := diskSkillByName(srv, snap, ref.name, explicit)
	if err != nil {
		return fail(err)
	}
	// Изменившийся манифест не отдаёт ни файла, ни его digest: последняя
	// одобренная копия — единственный допустимый ответ.
	if v := m.skillQuarantine(srv.Name, []downstream.SkillManifest{man})[toollock.Key(srv.Name, ref.name)]; !v.allowed {
		res, copyErr := m.readSkillCopy(ref, req.URI, secrets, explicit)
		if copyErr == nil {
			return res, nil
		}
		// Копии нет, она не сошлась или lock не прочитан — причина карантина
		// точнее частной ошибки копии: живых байтов в любом случае нет.
		if !errors.Is(copyErr, errSkillCopyMissing) && !errors.Is(copyErr, errSkillLockUnreadable) {
			return fail(copyErr)
		}
		return fail(errors.New(v.reason))
	}
	idx := -1
	for i := range entry.Resources {
		if entry.Resources[i].URI == req.URI {
			idx = i
			break
		}
	}
	if idx < 0 {
		return fail(fmt.Errorf("ресурс %q вне каталога скилла %s", req.URI, ref.name))
	}
	res := entry.Resources[idx]
	rel := strings.TrimPrefix(req.URI, strings.TrimSuffix(entry.URI, skillFileName))
	if err := ValidateSkillRelPath(rel); err != nil {
		return fail(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return fail(err)
	}
	defer root.Close()
	data, err := readBoundedFile(root, filepath.FromSlash(rel), int64(res.Size))
	if err != nil {
		return fail(fmt.Errorf("ресурс %s: %w", req.URI, err))
	}
	if skillDigest(data) != res.Digest || len(data) != res.Size {
		return fail(fmt.Errorf("ресурс %s не совпал с манифестом (digest/size)", req.URI))
	}
	// Текст маскируется, бинарь не трогаем: любое настроенное значение в нём —
	// отказ, иначе байты ушли бы клиенту целиком.
	c := &mcp.ResourceContents{URI: req.URI, MIMEType: skillMIME(rel, data)}
	switch {
	case utf8.Valid(data):
		if secretInText(string(data), explicit) {
			return fail(fmt.Errorf("ресурс %s повторяет секрет сервера — отказ", req.URI))
		}
		c.Text = config.ScrubSecrets(string(data), secrets)
	case secretInText(string(data), secrets):
		return fail(fmt.Errorf("ресурс %s повторяет секрет сервера — отказ", req.URI))
	default:
		c.Blob = data
	}
	// Успешное чтение — повод материализовать копию, если её нет или она
	// устарела: как у живого пути, ошибка копии не отменяет ответ.
	if err := m.materializeSkillFromDir(ctx, srv.Name, man, dir, secrets); err != nil {
		m.logSkillCopyUpdateError(srv.Name, ref.name, err, secrets)
	}
	return &mcp.ReadResourceResult{
		Cacheable: mcp.Cacheable{TTLMs: skillTTLMs, CacheScope: skillCacheScope},
		Contents:  []*mcp.ResourceContents{c},
	}, nil
}

// liveSkillRead читает байты у владельца и проверяет их по манифесту. Успешное
// чтение — повод материализовать копию, если её нет или она устарела.
func (m *Manager) liveSkillRead(ctx context.Context, e *entry, ref skillURI, req *mcp.ReadResourceParams, explicit []string) (*mcp.ReadResourceResult, error) {
	srv := e.server()
	if err := m.throttle(ctx, srv.Name, "read_resource"); err != nil {
		return nil, err
	}
	var out *mcp.ReadResourceResult
	err := m.withSession(ctx, e, func(sess *mcp.ClientSession) error {
		if !skillCapable(sess) {
			return fmt.Errorf("сервер не объявляет расширение %s: %w", skillsExtension, errSkillNotUpstream)
		}
		man, err := m.downstreamManifest(ctx, sess, srv.Name, ref.name, explicit)
		if err != nil {
			return err
		}
		if man == nil {
			return fmt.Errorf("скилл %q не найден у сервера %s: %w", ref.name, srv.Name, errSkillNotUpstream)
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
		if field, secret := frontmatterSecret(man.Frontmatter, explicit); secret {
			return fmt.Errorf("скилл %q: %s", ref.name, frontmatterSecretReason(field))
		}
		orig := man.Resources[idx].URI
		content, data, err := readOwnerResource(ctx, sess, orig)
		if err != nil {
			return err
		}
		if skillDigest(data) != entry.Resources[idx].Digest || len(data) != entry.Resources[idx].Size {
			return fmt.Errorf("ресурс %s не совпал с манифестом (digest/size)", req.URI)
		}
		// Бинарь не маскируется: любое настроенное значение, в том числе токен под
		// неявным именем, — отказ, иначе байты ушли бы клиенту целиком. Текст
		// маскируется ниже, поэтому ему отказ только за явный секрет.
		secrets := e.secretList()
		if content.Blob != nil {
			if secretInText(string(content.Blob), secrets) {
				return fmt.Errorf("ресурс %s повторяет секрет сервера — отказ", req.URI)
			}
		} else if secretInText(content.Text, explicit) {
			return fmt.Errorf("ресурс %s повторяет секрет сервера — отказ", req.URI)
		}
		c := &mcp.ResourceContents{URI: req.URI, MIMEType: content.MIMEType}
		// Digest/size манифеста описывают сырые байты владельца; текст ниже может
		// быть замаскирован, но чистый бинарный blob не трогаем: байтовая замена
		// портит файл.
		if content.Blob != nil {
			c.Blob = content.Blob
		} else {
			c.Text = config.ScrubSecrets(content.Text, secrets)
		}
		// Middleware bypasses Server.readResource and its resolveCacheable, so
		// the cache hint is set here: ttlMs=0/cacheScope="" fails strict clients.
		out = &mcp.ReadResourceResult{
			Cacheable: mcp.Cacheable{TTLMs: skillTTLMs, CacheScope: skillCacheScope},
			Contents:  []*mcp.ResourceContents{c},
		}
		m.materializeSkill(ctx, sess, srv.Name, *man, e.secretList)
		return nil
	})
	if err != nil {
		return nil, err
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

// secretInText is the detector half of ScrubSecrets: a changed text means one of
// the given values is present. An explicit match refuses a skill; a benign
// configured value is masked in text, while a binary blob is refused by the wide
// list instead — it cannot be masked without corrupting the file.
func secretInText(text string, secrets []string) bool {
	return text != "" && len(secrets) > 0 && config.ScrubSecrets(text, secrets) != text
}

// frontmatterSecret reports whether any string in the frontmatter (keys
// included) repeats a server secret and returns the top-level field name. The
// frontmatter cannot be masked: the client compares it with the YAML in SKILL.md
// key-for-key, so a masked value would fail the skill; serving it raw would
// leak. The skill is refused instead.
//
// The predicate is ExplicitSecrets, not the wide Secrets: a refusal is right only
// for a value whose name promises a secret (TOKEN/KEY/SECRET/...). A wide match
// on a harmless env or header (NODE_ENV=production, Accept: application/json)
// would cost the whole skill, and the frontmatter cannot fall back to masking
// the way a text resource does.
func frontmatterSecret(fm map[string]any, explicit []string) (string, bool) {
	keys := make([]string, 0, len(fm))
	for key := range fm {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if secretInText(key, explicit) || valueSecret(fm[key], explicit) {
			return key, true
		}
	}
	return "", false
}

// valueSecret walks the JSON-shaped value of one frontmatter field. Map keys are
// checked too: a secret used as a metadata key would otherwise travel out as
// part of the wire manifest.
func valueSecret(value any, explicit []string) bool {
	switch value := value.(type) {
	case string:
		return secretInText(value, explicit)
	case map[string]any:
		for key, item := range value {
			if secretInText(key, explicit) || valueSecret(item, explicit) {
				return true
			}
		}
	case []any:
		for _, item := range value {
			if valueSecret(item, explicit) {
				return true
			}
		}
	}
	return false
}

// frontmatterSecretReason is the one refusal text for list, get and copies.
func frontmatterSecretReason(field string) string {
	return fmt.Sprintf("frontmatter повторяет секрет сервера (поле %q)", field)
}
