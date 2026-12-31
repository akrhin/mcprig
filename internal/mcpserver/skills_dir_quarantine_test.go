package mcpserver

// Карантин и копии для скиллов из skillsDir: до этого пути (каталог читает
// прокси без сессии) у скилла не было ни одобрения, ни копии, и подмена
// SKILL.md на диске молча меняла инструкцию агенту. Тесты без сети: каталог,
// lock и копии — файлы; dial обязан остаться нулевым.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/downstream"
	"github.com/akrhin/mcprig/internal/stats"
	"github.com/akrhin/mcprig/internal/toollock"
)

func dirConfig(dir string) *config.Config {
	return &config.Config{Servers: []*config.Server{diskServer("tool", dir)}}
}

// dirQuarantineManager — менеджер dir-сервера с карантином и копиями: копии
// живут под SetDir, lock рядом с tools.lock.json, dial — ошибка.
func dirQuarantineManager(t *testing.T, cfg *config.Config, setDir string) (*Manager, *bytes.Buffer) {
	t.Helper()
	var logs bytes.Buffer
	m := New(cfg, "test", nil)
	m.logger = slog.New(slog.NewTextHandler(&logs, nil))
	m.SetDir = setDir
	m.LockPath = filepath.Join(setDir, "tools.lock.json")
	m.dial = func(_ context.Context, srv *config.Server) (*mcp.ClientSession, error) {
		return nil, fmt.Errorf("сервер с skillsDir не должен подниматься: %s", srv.Name)
	}
	t.Cleanup(func() { _ = m.Close() })
	return m, &logs
}

func removeSkillCopy(t *testing.T, setDir, server string) {
	t.Helper()
	if err := os.RemoveAll(filepath.Join(setDir, skillCopyDir, server)); err != nil {
		t.Fatalf("снести копии %s: %v", server, err)
	}
}

// (0) Живой скилл из skillsDir помечен origin=live в skills/list и
// skills/get; после изменения манифеста оба отдают одобренную копию с copy.
func TestSkillsDirOriginListGet(t *testing.T) {
	dir := t.TempDir()
	v1 := skillMarkdownString("alpha", "Alpha v1.")
	v2 := skillMarkdownString("alpha", "Alpha v2.")
	writeSkill(t, dir, "alpha", v1, nil)
	setDir := t.TempDir()
	uri := "skill://mcprig/tool/alpha/SKILL.md"

	first, _ := dirQuarantineManager(t, dirConfig(dir), setDir)
	cs := skillsClient(t, first.Server())
	res := listResult(t, cs)
	live := skillByURI(entriesFromSDK(res.Skills), uri)
	if live == nil || live.Origin != skillOriginLive {
		t.Fatalf("live skills/list entry = %+v, want origin %q", live, skillOriginLive)
	}
	if got, err := skillGet(t, cs, uri); err != nil || got.Origin != skillOriginLive {
		t.Fatalf("live skills/get entry = %+v / %v, want origin %q", got, err, skillOriginLive)
	}

	writeSkill(t, dir, "alpha", v2, nil)
	second, _ := dirQuarantineManager(t, dirConfig(dir), setDir)
	cs = skillsClient(t, second.Server())
	res = listResult(t, cs)
	copied := skillByURI(entriesFromSDK(res.Skills), uri)
	if copied == nil || copied.Origin != skillOriginCopy {
		t.Fatalf("skills/list after change = %+v, want origin %q", copied, skillOriginCopy)
	}
	if got, err := skillGet(t, cs, uri); err != nil || got.Origin != skillOriginCopy {
		t.Fatalf("skills/get after change = %+v / %v, want origin %q", got, err, skillOriginCopy)
	}
}

// (1) pending + копия: список отдаёт последнюю одобренную копию с причиной;
// без копии скилл уходит в skipped с сообщением карантина.
func TestSkillsDirQuarantineListServesCopy(t *testing.T) {
	dir := t.TempDir()
	v1 := skillMarkdownString("alpha", "Alpha v1.")
	v2 := skillMarkdownString("alpha", "Alpha v2.")
	writeSkill(t, dir, "alpha", v1, map[string][]byte{"notes.txt": []byte("notes v1\n")})
	setDir := t.TempDir()
	uri := "skill://mcprig/tool/alpha/SKILL.md"

	first, _ := dirQuarantineManager(t, dirConfig(dir), setDir)
	if e := skillByURI(listSkills(t, skillsClient(t, first.Server())), uri); e == nil {
		t.Fatal("первая явка не отдана")
	}
	writeSkill(t, dir, "alpha", v2, map[string][]byte{"notes.txt": []byte("notes v2\n")})

	second, _ := dirQuarantineManager(t, dirConfig(dir), setDir)
	res := listResult(t, skillsClient(t, second.Server()))
	entry := skillByURI(entriesFromSDK(res.Skills), uri)
	if entry == nil || entry.Origin != skillOriginCopy {
		t.Fatalf("pending entry = %+v, want origin copy", entry)
	}
	if got := entry.Frontmatter.Description(); got != "Alpha v1." {
		t.Fatalf("список отдал %q, want v1", got)
	}
	skipped := metaSkills(t, res).Skipped
	if len(skipped) != 1 || skipped[0].URI != "file://alpha/SKILL.md" {
		t.Fatalf("skipped = %+v", skipped)
	}
	if !strings.Contains(skipped[0].Reason, "обновление ждёт одобрения") ||
		!strings.Contains(skipped[0].Reason, "Скилл изменился") {
		t.Fatalf("причина pending = %q", skipped[0].Reason)
	}

	// Без одобренной копии остаётся только причина карантина.
	removeSkillCopy(t, setDir, "tool")
	third, _ := dirQuarantineManager(t, dirConfig(dir), setDir)
	res = listResult(t, skillsClient(t, third.Server()))
	if skillByURI(entriesFromSDK(res.Skills), uri) != nil {
		t.Fatal("скилл без копии попал в список")
	}
	skipped = metaSkills(t, res).Skipped
	if len(skipped) != 1 || !strings.Contains(skipped[0].Reason, "Скилл изменился") ||
		strings.Contains(skipped[0].Reason, "обновление ждёт одобрения") {
		t.Fatalf("причина без копии = %+v", skipped)
	}
}

// (2) skills/get pending-скилла отдаёт копию; без копии — ошибка карантина.
func TestSkillsDirQuarantineGetServesCopy(t *testing.T) {
	dir := t.TempDir()
	v1 := skillMarkdownString("alpha", "Alpha v1.")
	v2 := skillMarkdownString("alpha", "Alpha v2.")
	writeSkill(t, dir, "alpha", v1, nil)
	setDir := t.TempDir()
	uri := "skill://mcprig/tool/alpha/SKILL.md"

	first, _ := dirQuarantineManager(t, dirConfig(dir), setDir)
	listSkills(t, skillsClient(t, first.Server()))
	writeSkill(t, dir, "alpha", v2, nil)

	second, _ := dirQuarantineManager(t, dirConfig(dir), setDir)
	entry, err := skillGet(t, skillsClient(t, second.Server()), uri)
	if err != nil {
		t.Fatalf("get pending: %v", err)
	}
	if entry.Origin != skillOriginCopy || entry.Frontmatter.Description() != "Alpha v1." {
		t.Fatalf("get pending = %+v, want copy v1", entry)
	}

	removeSkillCopy(t, setDir, "tool")
	third, _ := dirQuarantineManager(t, dirConfig(dir), setDir)
	if _, err := skillGet(t, skillsClient(t, third.Server()), uri); err == nil ||
		!strings.Contains(err.Error(), "Скилл изменился") {
		t.Fatalf("get без копии = %v", err)
	}
}

// (3) resources/read pending-скилла отдаёт байты копии; испорченная копия
// (размер тот же, digest другой) не читается вовсе.
func TestSkillsDirQuarantineReadServesCopy(t *testing.T) {
	dir := t.TempDir()
	v1 := skillMarkdownString("alpha", "Alpha v1.")
	v2 := skillMarkdownString("alpha", "Alpha v2.")
	writeSkill(t, dir, "alpha", v1, nil)
	setDir := t.TempDir()
	uri := "skill://mcprig/tool/alpha/SKILL.md"

	first, _ := dirQuarantineManager(t, dirConfig(dir), setDir)
	listSkills(t, skillsClient(t, first.Server()))
	writeSkill(t, dir, "alpha", v2, nil)

	second, _ := dirQuarantineManager(t, dirConfig(dir), setDir)
	cs := skillsClient(t, second.Server())
	if got := readText(t, cs, uri); got != v1 {
		t.Fatalf("чтение pending вернуло %d байт, want v1", len(got))
	}

	copyPath := filepath.Join(setDir, skillCopyDir, "tool", "alpha", skillFileName)
	tampered := strings.Replace(v1, "Alpha v1.", "Alpha vX.", 1)
	if len(tampered) != len(v1) {
		t.Fatalf("подмена изменила длину: %d vs %d", len(tampered), len(v1))
	}
	if err := os.WriteFile(copyPath, []byte(tampered), 0o600); err != nil {
		t.Fatal(err)
	}
	// Новый клиент: SDK кеширует ресурс по TTL, старый вернул бы прежний ответ.
	cs = skillsClient(t, second.Server())
	if rr, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: uri}); err == nil ||
		!strings.Contains(err.Error(), "Скилл изменился") {
		t.Fatalf("испорченная копия прочитана: %+v, %v", rr, err)
	}
}

// (4) Первая явка одобрена сама; смена — pending; откат версии снимает
// пометку; одобрение и перезапуск отдают новую версию и пишут новую копию.
func TestSkillsDirQuarantineApproveFlow(t *testing.T) {
	dir := t.TempDir()
	v1 := skillMarkdownString("alpha", "Alpha v1.")
	v2 := skillMarkdownString("alpha", "Alpha v2.")
	writeSkill(t, dir, "alpha", v1, nil)
	setDir := t.TempDir()
	uri := "skill://mcprig/tool/alpha/SKILL.md"
	key := toollock.Key("tool", "alpha")

	first, _ := dirQuarantineManager(t, dirConfig(dir), setDir)
	if e := skillByURI(listSkills(t, skillsClient(t, first.Server())), uri); e == nil {
		t.Fatal("первая явка не отдана")
	}

	writeSkill(t, dir, "alpha", v2, nil)
	second, _ := dirQuarantineManager(t, dirConfig(dir), setDir)
	if e := skillByURI(listSkills(t, skillsClient(t, second.Server())), uri); e == nil ||
		e.Origin != skillOriginCopy {
		t.Fatalf("pending не отдан копией: %+v", e)
	}

	// Откат к одобренному: скилл снова живой, пометка снята.
	writeSkill(t, dir, "alpha", v1, nil)
	third, _ := dirQuarantineManager(t, dirConfig(dir), setDir)
	res := listResult(t, skillsClient(t, third.Server()))
	if e := skillByURI(entriesFromSDK(res.Skills), uri); e == nil || e.Origin != skillOriginLive {
		t.Fatalf("откат не отдан живым: %+v", e)
	}
	if problems := metaSkills(t, res); !problems.empty() {
		t.Fatalf("откат оставил пометку: %+v", problems)
	}
	if entry := toollock.ReadSkills(third.skillsLockPath()).Skills[key]; entry.Seen != "" {
		t.Fatalf("пометка о смене не снята: %+v", entry)
	}

	// Снова v2 — pending, одобряем панельным путём.
	writeSkill(t, dir, "alpha", v2, nil)
	fourth, _ := dirQuarantineManager(t, dirConfig(dir), setDir)
	listSkills(t, skillsClient(t, fourth.Server()))
	err := toollock.UpdateSkills(fourth.skillsLockPath(), func(f *toollock.SkillFile) bool {
		approved, ok := toollock.ApproveSkill(f.Skills[key], "panel", "2026-12-01T00:00:00Z")
		if !ok {
			return false
		}
		f.Skills[key] = approved
		return true
	})
	if err != nil {
		t.Fatalf("одобрение: %v", err)
	}

	// Перезапуск набора: новая версия отдаётся и пишется копией.
	fifth, _ := dirQuarantineManager(t, dirConfig(dir), setDir)
	cs := skillsClient(t, fifth.Server())
	res = listResult(t, cs)
	entry := skillByURI(entriesFromSDK(res.Skills), uri)
	if entry == nil || entry.Frontmatter.Description() != "Alpha v2." {
		t.Fatalf("после одобрения список = %+v", entry)
	}
	if got := readText(t, cs, uri); got != v2 {
		t.Fatalf("после одобрения чтение вернуло %d байт, want v2", len(got))
	}
	lock := toollock.ReadSkills(fifth.skillsLockPath()).Skills[key]
	if marker := skillCopyMarkerAt(t, setDir, "tool", "alpha"); marker.Hash != lock.Hash {
		t.Fatalf("marker %q, одобрен %q", marker.Hash, lock.Hash)
	}
}

// (5) Переключение приоритета: одобренный манифест расширения, затем тот же
// ключ из каталога с другим манифестом — pending, отдаётся прежняя копия.
func TestSkillsDirQuarantinePriorityFlip(t *testing.T) {
	v1 := skillMarkdown("alpha", "Alpha v1.")
	man, files := fakeSkill(t, "skill://west/alpha", map[string][]byte{skillFileName: v1})
	setDir := t.TempDir()
	cfg := &config.Config{Servers: exposedSkills("west")}
	m1, _ := skillCopySetup(t, cfg, setDir, map[string]*skillUpstream{"west": {
		pages: [][]downstream.SkillManifest{{man}}, files: files,
	}})
	uri := "skill://mcprig/west/alpha/SKILL.md"
	if e := skillByURI(listSkills(t, skillsClient(t, m1.Server())), uri); e == nil {
		t.Fatal("манифест расширения не одобрен")
	}

	dir := t.TempDir()
	writeSkill(t, dir, "alpha", skillMarkdownString("alpha", "Alpha v2."), nil)
	srv := stdio("west")
	srv.Expose = []string{config.ExposeSkills}
	srv.SkillsDir = dir
	srv.SkillsPriority = config.SkillsPriorityDir
	m2, _ := dirQuarantineManager(t, &config.Config{Servers: []*config.Server{srv}}, setDir)
	cs := skillsClient(t, m2.Server())
	res := listResult(t, cs)
	entry := skillByURI(entriesFromSDK(res.Skills), uri)
	if entry == nil || entry.Origin != skillOriginCopy || entry.Frontmatter.Description() != "Alpha v1." {
		t.Fatalf("после смены источника = %+v, want copy v1", entry)
	}
	skipped := metaSkills(t, res).Skipped
	if len(skipped) != 2 {
		t.Fatalf("skipped = %+v, want priority-ignored и pending", skipped)
	}
	var pending *skillSkip
	for i := range skipped {
		if strings.Contains(skipped[i].Reason, "обновление ждёт одобрения") {
			pending = &skipped[i]
		}
	}
	if pending == nil || pending.URI != "file://alpha/SKILL.md" {
		t.Fatalf("pending skip = %+v", pending)
	}
	if got := readText(t, cs, uri); got != string(v1) {
		t.Fatalf("чтение после смены источника вернуло %d байт, want v1", len(got))
	}
}

// (6) Битый lock — fail-closed для каждого dir-скилла, один лог на проход.
func TestSkillsDirQuarantineBrokenLock(t *testing.T) {
	prev := slog.Default()
	var logs bytes.Buffer
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })

	dir := t.TempDir()
	writeSkill(t, dir, "alpha", skillMarkdownString("alpha", "Alpha."), nil)
	writeSkill(t, dir, "beta", skillMarkdownString("beta", "Beta."), nil)
	setDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(setDir, "skills.lock.json"), []byte("{не json"), 0o600); err != nil {
		t.Fatal(err)
	}
	m, _ := dirQuarantineManager(t, dirConfig(dir), setDir)
	cs := skillsClient(t, m.Server())
	res := listResult(t, cs)
	for _, e := range entriesFromSDK(res.Skills) {
		if strings.HasPrefix(e.URI, "skill://mcprig/tool/") {
			t.Fatalf("битый lock отдал скилл %s", e.URI)
		}
	}
	skipped := metaSkills(t, res).Skipped
	if len(skipped) != 2 {
		t.Fatalf("skipped = %+v, want два отказа", skipped)
	}
	for _, skip := range skipped {
		if !strings.Contains(skip.Reason, "Карантин неизвестен") ||
			!strings.Contains(skip.Reason, "skills.lock.json") {
			t.Fatalf("причина = %q", skip.Reason)
		}
	}
	if n := strings.Count(logs.String(), "skills.lock.json не обновлён"); n != 1 {
		t.Fatalf("логов о битом lock = %d, want 1: %s", n, logs.String())
	}
}

// (7) Манифест в кеше отстал от байтов (TOCTOU): чтение отказывает по
// digest/size, байты новой версии не отдаются, копия остаётся прежней.
func TestSkillsDirQuarantineReadRefusesStaleBytes(t *testing.T) {
	dir := t.TempDir()
	v1 := skillMarkdownString("alpha", "Alpha v1.")
	v2 := skillMarkdownString("alpha", "Alpha v2.")
	writeSkill(t, dir, "alpha", v1, nil)
	setDir := t.TempDir()
	uri := "skill://mcprig/tool/alpha/SKILL.md"

	m, _ := dirQuarantineManager(t, dirConfig(dir), setDir)
	cs := skillsClient(t, m.Server())
	listSkills(t, cs) // манифест v1 в кеше и одобрен
	snap, ok := cachedDirSkills("tool", dir)
	if !ok || len(snap.loads) != 1 {
		t.Fatalf("кеш = %+v (ok=%v)", snap.loads, ok)
	}
	stale := snap.loads[0]
	if err := os.WriteFile(filepath.Join(stale.dir, skillFileName), []byte(v2), 0o600); err != nil {
		t.Fatal(err)
	}
	fp, err := dirFingerprint(stale.dir)
	if err != nil {
		t.Fatal(err)
	}
	stale.fp = fp
	storeDirSkills("tool", dir, dirSkillsSnapshot{loads: []dirSkillLoad{stale}})

	if rr, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: uri}); err == nil ||
		!strings.Contains(err.Error(), "digest/size") {
		t.Fatalf("устаревший манифест не отбит: %+v, %v", rr, err)
	}
	if got := string(skillCopyRead(t, setDir, "tool", "alpha", skillFileName)); got != v1 {
		t.Fatalf("копия изменилась без одобрения: %d байт", len(got))
	}
}

// (8) Симлинк наружу не попадает ни в список, ни в копию; симлинк внутрь
// читается как обычный ресурс.
func TestSkillsDirQuarantineSymlinkExcluded(t *testing.T) {
	dir := t.TempDir()
	md := skillMarkdownString("alpha", "Alpha.")
	writeSkill(t, dir, "alpha", md, map[string][]byte{"real.txt": []byte("inside")})
	skillDir := filepath.Join(dir, "alpha")
	outside := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outside, []byte("outside secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	symlinkOrSkip(t, outside, filepath.Join(skillDir, "escape.txt"))
	symlinkOrSkip(t, "real.txt", filepath.Join(skillDir, "link.txt"))
	setDir := t.TempDir()
	m, _ := dirQuarantineManager(t, dirConfig(dir), setDir)
	cs := skillsClient(t, m.Server())

	insideURI := "skill://mcprig/tool/alpha/link.txt"
	escapeURI := "skill://mcprig/tool/alpha/escape.txt"
	res := listResult(t, cs)
	uris := make(map[string]bool)
	for _, e := range entriesFromSDK(res.Skills) {
		uris[e.URI] = true
		for _, r := range e.Resources {
			uris[r.URI] = true
		}
	}
	if !uris[insideURI] {
		t.Fatalf("%s не в списке: %v", insideURI, uris)
	}
	if uris[escapeURI] {
		t.Fatalf("%s попал в список", escapeURI)
	}
	if got := readText(t, cs, insideURI); got != "inside" {
		t.Fatalf("симлинк внутрь прочитан как %q", got)
	}
	if rr, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: escapeURI}); err == nil {
		t.Fatalf("внешний симлинк прочитан: %+v", rr)
	}
	if _, err := os.Lstat(filepath.Join(setDir, skillCopyDir, "tool", "alpha", "escape.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("внешний симлинк попал в копию: %v", err)
	}
}

// (9) Пороги действуют и на пути карантина: за skillMaxServerSkills скиллы не
// читаются и не одобряются, скилл сверх ресурсного предела пропускается.
func TestSkillsDirQuarantineCaps(t *testing.T) {
	t.Run("server cap", func(t *testing.T) {
		dir := t.TempDir()
		for i := 0; i < skillMaxServerSkills+2; i++ {
			name := fmt.Sprintf("sk%04d", i)
			writeSkill(t, dir, name, skillMarkdownString(name, "Cap."), nil)
		}
		m := New(dirConfig(dir), "test", nil)
		m.LockPath = filepath.Join(t.TempDir(), "tools.lock.json")
		t.Cleanup(func() { _ = m.Close() })
		// Один ответ: страница и её _meta.skills. own=nil — без встроенных
		// скиллов, чтобы страница была ровно из каталога сервера.
		res, _, err := m.skillsListObserved(context.Background(), nil, "")
		if err != nil {
			t.Fatal(err)
		}
		count := 0
		for _, e := range entriesFromSDK(res.Skills) {
			if !strings.HasPrefix(e.URI, "skill://mcprig/tool/") {
				t.Fatalf("чужой скилл в странице: %s", e.URI)
			}
			count++
		}
		if count != mcp.DefaultPageSize || res.NextCursor == "" {
			t.Fatalf("страница = %d (cursor %q), want %d и продолжение", count, res.NextCursor, mcp.DefaultPageSize)
		}
		skipped := metaSkills(t, res).Skipped
		want := fmt.Sprintf("more than %d skills: rest dropped", skillMaxServerSkills)
		if len(skipped) != 1 || skipped[0].Reason != want {
			t.Fatalf("skipped = %+v, want cap marker", skipped)
		}
		lock := toollock.ReadSkills(m.skillsLockPath()).Skills
		if len(lock) != skillMaxServerSkills {
			t.Fatalf("одобрено %d, want %d", len(lock), skillMaxServerSkills)
		}
		if _, ok := lock[toollock.Key("tool", fmt.Sprintf("sk%04d", skillMaxServerSkills))]; ok {
			t.Fatal("скилл за порогом попал в карантин")
		}
	})

	t.Run("resources cap", func(t *testing.T) {
		dir := t.TempDir()
		extra := make(map[string][]byte, skillMaxResources)
		for i := 0; i < skillMaxResources; i++ {
			extra[fmt.Sprintf("f%03d.txt", i)] = []byte("x")
		}
		writeSkill(t, dir, "big", skillMarkdownString("big", "Big."), extra)
		writeSkill(t, dir, "alpha", skillMarkdownString("alpha", "Alpha."), nil)
		m := New(dirConfig(dir), "test", nil)
		m.LockPath = filepath.Join(t.TempDir(), "tools.lock.json")
		t.Cleanup(func() { _ = m.Close() })
		res := listResult(t, skillsClient(t, m.Server()))
		if e := skillByURI(entriesFromSDK(res.Skills), "skill://mcprig/tool/alpha/SKILL.md"); e == nil {
			t.Fatal("сосед пропал")
		}
		skipped := metaSkills(t, res).Skipped
		if len(skipped) != 1 || !strings.Contains(skipped[0].Reason, "resources count") {
			t.Fatalf("skipped = %+v, want resources count", skipped)
		}
	})
}

// (10) Лимит считается по клиенту и для dir-пути: list, get и read одного
// ключа не делят корзину с другим.
func TestSkillsDirQuarantineThrottlePerClient(t *testing.T) {
	dir := t.TempDir()
	writeSkill(t, dir, "alpha", skillMarkdownString("alpha", "Alpha."), nil)
	cfg := &config.Config{RateLimit: &config.RateLimit{PerMinute: 60, Burst: 1}, Servers: dirConfig(dir).Servers}
	m := New(cfg, "test", nil)
	m.Stats = stats.NewRecorder("test", 0)
	t.Cleanup(func() { _ = m.Close() })
	srv := m.allEntries()[0].server()
	ctxA := stats.WithClientKey(context.Background(), "aaaaaa")
	ctxB := stats.WithClientKey(context.Background(), "bbbbbb")

	if list := m.skillsFromDir(ctxA, srv, srv.Secrets()); list.reason != "" || len(list.entries) != 1 {
		t.Fatalf("list ключа A: %+v", list)
	}
	if list := m.skillsFromDir(ctxA, srv, srv.Secrets()); !strings.Contains(list.reason, "лимит") {
		t.Fatalf("list ключа A повторно: %+v", list)
	}
	if list := m.skillsFromDir(ctxB, srv, srv.Secrets()); list.reason != "" || len(list.entries) != 1 {
		t.Fatalf("ключ B делит корзину с A: %+v", list)
	}

	uri := "skill://mcprig/tool/alpha/SKILL.md"
	ref := skillURI{server: "tool", name: "alpha", rel: skillFileName}
	if _, err := m.downstreamSkillGet(ctxA, ref, uri); err != nil {
		t.Fatalf("get ключа A: %v", err)
	}
	if _, err := m.downstreamSkillGet(ctxA, ref, uri); err == nil || !strings.Contains(err.Error(), "лимит") {
		t.Fatalf("get ключа A повторно: %v", err)
	}
	if _, err := m.downstreamSkillGet(ctxB, ref, uri); err != nil {
		t.Fatalf("ключ B делит корзину с A на get: %v", err)
	}

	req := &mcp.ReadResourceParams{URI: uri}
	if _, err := m.diskSkillRead(ctxA, srv, ref, req, nil, nil); err != nil {
		t.Fatalf("read ключа A: %v", err)
	}
	if _, err := m.diskSkillRead(ctxA, srv, ref, req, nil, nil); err == nil || !strings.Contains(err.Error(), "лимит") {
		t.Fatalf("read ключа A повторно: %v", err)
	}
	if _, err := m.diskSkillRead(ctxB, srv, ref, req, nil, nil); err != nil {
		t.Fatalf("ключ B делит корзину с A на read: %v", err)
	}

	throttled := m.Stats.Snapshot().ThrottledTools
	for _, tool := range []string{"tool/skills/list", "tool/skills/get", "tool/read_resource"} {
		if got := throttled[tool]; got != 1 {
			t.Fatalf("throttledTools[%s] = %d, want 1 (%v)", tool, got, throttled)
		}
	}
}

// (12) Выключенный dir-сервер копий не читает с диска, но одобренные копии
// отдаёт — тем же путём, что и сервер расширения.
func TestSkillsDirQuarantineDisabledServesCopy(t *testing.T) {
	dir := t.TempDir()
	v1 := skillMarkdownString("alpha", "Alpha v1.")
	writeSkill(t, dir, "alpha", v1, nil)
	setDir := t.TempDir()
	uri := "skill://mcprig/tool/alpha/SKILL.md"

	first, _ := dirQuarantineManager(t, dirConfig(dir), setDir)
	listSkills(t, skillsClient(t, first.Server()))

	srv := diskServer("tool", dir)
	srv.Enabled = false
	second, _ := dirQuarantineManager(t, &config.Config{Servers: []*config.Server{srv}}, setDir)
	cs := skillsClient(t, second.Server())
	entry := skillByURI(listSkills(t, cs), uri)
	if entry == nil || entry.Origin != skillOriginCopy {
		t.Fatalf("выключенный сервер не отдал копию: %+v", entry)
	}
	if got := readText(t, cs, uri); got != v1 {
		t.Fatalf("чтение копии = %d байт, want v1", len(got))
	}
}

// cancelAfterCtx отменяется детерминированно на N-м вызове Err: Done не
// срабатывает вовсе, поэтому путь обязан спрашивать Err, а не ждать канал.
type cancelAfterCtx struct {
	context.Context
	calls int
	at    int
}

func (c *cancelAfterCtx) Err() error {
	c.calls++
	if c.calls >= c.at {
		return context.Canceled
	}
	return nil
}

// (B1) Отмена посреди обхода не отравляет raw-кеш: оборванный снимок не
// сохраняется, и следующий list с живым контекстом отдаёт скилл без skip.
func TestSkillsDirCancelDoesNotPoisonCache(t *testing.T) {
	resetDirSkillsCache()
	t.Cleanup(resetDirSkillsCache)
	dir := t.TempDir()
	writeSkill(t, dir, "alpha", skillMarkdownString("alpha", "Alpha."), nil)
	m := New(dirConfig(dir), "test", nil)
	t.Cleanup(func() { _ = m.Close() })
	srv := m.allEntries()[0].server()

	poisoned := m.skillsFromDir(&cancelAfterCtx{Context: context.Background(), at: 3}, srv, srv.Secrets())
	if poisoned.reason == "" || len(poisoned.entries) != 0 {
		t.Fatalf("отмена не отбита: %+v", poisoned)
	}
	if snap, ok := cachedDirSkills("tool", dir); ok && len(snap.loads) > 0 {
		t.Fatalf("оборванный снимок сохранён: %+v", snap.loads)
	}
	next := m.skillsFromDir(context.Background(), srv, srv.Secrets())
	if len(next.entries) != 1 || next.entries[0].Frontmatter.Name() != "alpha" {
		t.Fatalf("после отмены список = %+v", next)
	}
	if len(next.skipped) != 0 || next.reason != "" {
		t.Fatalf("после отмены лишние причины: %+v / %q", next.skipped, next.reason)
	}
}

// (B2) resources/read материализует копию без list: один read пишет копию и
// marker, а удалённую копию следующий read восстанавливает с диска.
func TestSkillsDirReadMaterializesCopy(t *testing.T) {
	resetDirSkillsCache()
	t.Cleanup(resetDirSkillsCache)
	dir := t.TempDir()
	md := skillMarkdownString("alpha", "Alpha.")
	writeSkill(t, dir, "alpha", md, map[string][]byte{"notes.txt": []byte("notes\n")})
	setDir := t.TempDir()
	m, _ := dirQuarantineManager(t, dirConfig(dir), setDir)
	cs := skillsClient(t, m.Server())
	uri := "skill://mcprig/tool/alpha/SKILL.md"

	if got := readText(t, cs, uri); got != md {
		t.Fatalf("SKILL.md = %q, want v1", got)
	}
	if got := string(skillCopyRead(t, setDir, "tool", "alpha", skillFileName)); got != md {
		t.Fatalf("копия SKILL.md = %d байт, want v1", len(got))
	}
	if got := string(skillCopyRead(t, setDir, "tool", "alpha", "notes.txt")); got != "notes\n" {
		t.Fatalf("копия notes.txt = %q", got)
	}
	skillCopyMarkerAt(t, setDir, "tool", "alpha")

	// Копию удалили вручную — следующий read обязан её восстановить.
	removeSkillCopy(t, setDir, "tool")
	cs = skillsClient(t, m.Server())
	if got := readText(t, cs, uri); got != md {
		t.Fatalf("повторное чтение = %q, want v1", got)
	}
	lock := toollock.ReadSkills(m.skillsLockPath()).Skills[toollock.Key("tool", "alpha")]
	if _, ok := m.loadCopy("tool", "alpha", lock.Hash); !ok {
		t.Fatal("копия не восстановлена")
	}
	if got := string(skillCopyRead(t, setDir, "tool", "alpha", skillFileName)); got != md {
		t.Fatalf("восстановленная копия = %d байт", len(got))
	}
}

// (H3) Битый lock отбивает dir-get и dir-read: живые байты не отдаются,
// копия-запас тоже не читается — причина одна, карантин неизвестен.
func TestSkillsDirBrokenLockDeniesGetAndRead(t *testing.T) {
	resetDirSkillsCache()
	t.Cleanup(resetDirSkillsCache)
	dir := t.TempDir()
	md := skillMarkdownString("alpha", "Alpha.")
	writeSkill(t, dir, "alpha", md, map[string][]byte{"notes.txt": []byte("notes\n")})
	setDir := t.TempDir()
	uri := "skill://mcprig/tool/alpha/SKILL.md"

	first, _ := dirQuarantineManager(t, dirConfig(dir), setDir)
	listSkills(t, skillsClient(t, first.Server()))
	if _, err := os.Stat(filepath.Join(setDir, skillCopyDir, "tool", "alpha", skillFileName)); err != nil {
		t.Fatalf("копия для fallback не создана: %v", err)
	}
	if err := os.WriteFile(filepath.Join(setDir, "skills.lock.json"), []byte("{не json"), 0o600); err != nil {
		t.Fatal(err)
	}

	second, _ := dirQuarantineManager(t, dirConfig(dir), setDir)
	cs := skillsClient(t, second.Server())
	if entry, err := skillGet(t, cs, uri); err == nil || !strings.Contains(err.Error(), "Карантин неизвестен") {
		t.Fatalf("get = %+v, %v", entry, err)
	}
	rr, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: uri})
	if err == nil || rr != nil {
		t.Fatalf("read вернул байты: %+v", rr)
	}
	if !strings.Contains(err.Error(), "Карантин неизвестен") || !strings.Contains(err.Error(), "skills.lock.json") {
		t.Fatalf("read error = %q", err)
	}
}

// (H4) Pending после смены не-SKILL.md ресурса: список отдаёт копию v1,
// notes.txt читается из копии, а ресурс, добавленный только в v2, — отказ.
func TestSkillsDirPendingServesCopyOfChangedResource(t *testing.T) {
	resetDirSkillsCache()
	t.Cleanup(resetDirSkillsCache)
	dir := t.TempDir()
	md := skillMarkdownString("alpha", "Alpha v1.")
	writeSkill(t, dir, "alpha", md, map[string][]byte{"notes.txt": []byte("notes v1\n")})
	setDir := t.TempDir()
	uri := "skill://mcprig/tool/alpha/SKILL.md"
	notesURI := "skill://mcprig/tool/alpha/notes.txt"

	first, _ := dirQuarantineManager(t, dirConfig(dir), setDir)
	listSkills(t, skillsClient(t, first.Server()))

	writeSkill(t, dir, "alpha", md, map[string][]byte{"notes.txt": []byte("notes v2\n")})
	second, _ := dirQuarantineManager(t, dirConfig(dir), setDir)
	cs := skillsClient(t, second.Server())
	entry := skillByURI(listSkills(t, cs), uri)
	if entry == nil || entry.Origin != skillOriginCopy || entry.Frontmatter.Description() != "Alpha v1." {
		t.Fatalf("pending entry = %+v, want копия v1", entry)
	}
	if got := readText(t, cs, notesURI); got != "notes v1\n" {
		t.Fatalf("notes.txt = %q, want байты копии v1", got)
	}

	writeSkill(t, dir, "alpha", md, map[string][]byte{
		"notes.txt": []byte("notes v2\n"),
		"extra.txt": []byte("extra\n"),
	})
	third, _ := dirQuarantineManager(t, dirConfig(dir), setDir)
	cs = skillsClient(t, third.Server())
	extraURI := "skill://mcprig/tool/alpha/extra.txt"
	if rr, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: extraURI}); err == nil || rr != nil {
		t.Fatalf("ресурс, которого нет в копии, прочитан: %+v", rr)
	}
	if entry := skillByURI(listSkills(t, cs), uri); entry == nil || entry.Origin != skillOriginCopy {
		t.Fatalf("копия пропала после добавления ресурса: %+v", entry)
	}
}

// (H5) Запрет скилла действует и на путь копий: клиент с deny видит скилл
// ни живым, ни копией при pending и у выключенного/сломанного сервера;
// разрешённый клиент копию получает.
func TestSkillsDirDenyBlocksCopyFallback(t *testing.T) {
	resetDirSkillsCache()
	t.Cleanup(resetDirSkillsCache)
	dir := t.TempDir()
	v1 := skillMarkdownString("alpha", "Alpha v1.")
	writeSkill(t, dir, "alpha", v1, nil)
	setDir := t.TempDir()
	uri := "skill://mcprig/tool/alpha/SKILL.md"

	base, _ := dirQuarantineManager(t, dirConfig(dir), setDir)
	listSkills(t, skillsClient(t, base.Server()))
	writeSkill(t, dir, "alpha", skillMarkdownString("alpha", "Alpha v2."), nil)

	deny := &config.Permissions{Rules: []config.Rule{{
		Server: "tool", Pattern: "skill:alpha", Action: config.PermissionDeny, Message: "скилл запрещён",
	}}}
	deniedCfg := dirConfig(dir)
	deniedCfg.Permissions = deny
	denied, _ := dirQuarantineManager(t, deniedCfg, setDir)
	cs := skillsClient(t, denied.Server())
	res := listResult(t, cs)
	if entry := skillByURI(entriesFromSDK(res.Skills), uri); entry != nil {
		t.Fatalf("deny: скилл в списке: %+v", entry)
	}
	if _, err := skillGet(t, cs, uri); err == nil || !strings.Contains(err.Error(), "скилл запрещён") {
		t.Fatalf("deny get = %v", err)
	}
	if rr, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: uri}); err == nil || rr != nil ||
		!strings.Contains(err.Error(), "скилл запрещён") {
		t.Fatalf("deny read = %+v, %v", rr, err)
	}

	for _, broken := range []struct {
		name string
		mut  func(*config.Server)
	}{
		{"disabled", func(s *config.Server) { s.Enabled = false }},
		{"config error", func(s *config.Server) { s.ConfigError = "битая конфигурация" }},
	} {
		cfg := dirConfig(dir)
		cfg.Permissions = deny
		broken.mut(cfg.Servers[0])
		m, _ := dirQuarantineManager(t, cfg, setDir)
		cs := skillsClient(t, m.Server())
		if entry := skillByURI(listSkills(t, cs), uri); entry != nil {
			t.Fatalf("%s: deny отдал копию в списке: %+v", broken.name, entry)
		}
		if _, err := skillGet(t, cs, uri); err == nil || !strings.Contains(err.Error(), "скилл запрещён") {
			t.Fatalf("%s: deny get = %v", broken.name, err)
		}
		if rr, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: uri}); err == nil || rr != nil {
			t.Fatalf("%s: deny read вернул байты: %+v", broken.name, rr)
		}
	}

	allowed, _ := dirQuarantineManager(t, dirConfig(dir), setDir)
	cs = skillsClient(t, allowed.Server())
	res = listResult(t, cs)
	if entry := skillByURI(entriesFromSDK(res.Skills), uri); entry == nil || entry.Origin != skillOriginCopy {
		t.Fatalf("разрешённый клиент не получил копию: %+v", entry)
	}
	if got := readText(t, cs, uri); got != v1 {
		t.Fatalf("разрешённый клиент прочитал %d байт, want v1", len(got))
	}
}

// (M6) Выключенный и сломанный dir-сервер лимитируются на клиента: первый
// вызов отдаёт копии, второй того же клиента — отказ «лимит» без копий,
// другой клиент по-прежнему получает копию. ConfigError не теряется, когда
// лимит не сработал.
func TestSkillsDirThrottleDisabledAndConfigError(t *testing.T) {
	resetDirSkillsCache()
	t.Cleanup(resetDirSkillsCache)
	dir := t.TempDir()
	writeSkill(t, dir, "alpha", skillMarkdownString("alpha", "Alpha."), nil)
	setDir := t.TempDir()
	base, _ := dirQuarantineManager(t, dirConfig(dir), setDir)
	listSkills(t, skillsClient(t, base.Server()))

	rateCfg := func(srv *config.Server) *config.Config {
		return &config.Config{
			RateLimit: &config.RateLimit{PerMinute: 60, Burst: 1},
			Servers:   []*config.Server{srv},
		}
	}
	throttled := func(t *testing.T, cfg *config.Config) *Manager {
		m, _ := dirQuarantineManager(t, cfg, setDir)
		m.Stats = stats.NewRecorder("test", 0)
		return m
	}
	ctxA := stats.WithClientKey(context.Background(), "aaaaaa")
	ctxB := stats.WithClientKey(context.Background(), "bbbbbb")

	srv := diskServer("tool", dir)
	srv.Enabled = false
	m := throttled(t, rateCfg(srv))
	entries, problems, _ := m.collectDownstreamSkillsObserved(ctxA)
	if len(entries) != 1 || entries[0].Origin != skillOriginCopy {
		t.Fatalf("первый вызов клиента A = %+v", entries)
	}
	if problems.Errors["tool"] != "" {
		t.Fatalf("первый вызов клиента A оставил ошибку: %+v", problems.Errors)
	}
	entries, problems, _ = m.collectDownstreamSkillsObserved(ctxA)
	if len(entries) != 0 || !strings.Contains(problems.Errors["tool"], "лимит") {
		t.Fatalf("второй вызов клиента A = %+v / %q", entries, problems.Errors["tool"])
	}
	if entries, _, _ := m.collectDownstreamSkillsObserved(ctxB); len(entries) != 1 || entries[0].Origin != skillOriginCopy {
		t.Fatalf("клиент B не получил копию: %+v", entries)
	}

	// ConfigError без лимита называется, а не тонет в пустой причине.
	broken := diskServer("tool", dir)
	broken.ConfigError = "битая конфигурация"
	plain, _ := dirQuarantineManager(t, &config.Config{Servers: []*config.Server{broken}}, setDir)
	entries, problems, _ = plain.collectDownstreamSkillsObserved(ctxA)
	if len(entries) != 1 || entries[0].Origin != skillOriginCopy {
		t.Fatalf("ConfigError без лимита потерял копию: %+v", entries)
	}
	if !strings.Contains(problems.Errors["tool"], "битая конфигурация") {
		t.Fatalf("ConfigError не назван: %q", problems.Errors["tool"])
	}

	// Лимит сработал раньше ConfigError: второй вызов — причина лимита.
	m2 := throttled(t, rateCfg(broken))
	if entries, _, _ := m2.collectDownstreamSkillsObserved(ctxA); len(entries) != 1 {
		t.Fatalf("ConfigError+лимит: первый вызов = %+v", entries)
	}
	if entries, problems, _ = m2.collectDownstreamSkillsObserved(ctxA); len(entries) != 0 ||
		!strings.Contains(problems.Errors["tool"], "лимит") {
		t.Fatalf("ConfigError+лимит: второй вызов = %+v / %q", entries, problems.Errors["tool"])
	}
}
