package mcpserver

// F17: одобренные downstream-скиллы материализуются на диск и переживают
// выключенный апстрим и смену манифеста. Каждый тест держит один инвариант
// доверия: копия пишется только по одобрению, отдаётся только пока совпадает
// с Hash из lock, и не подменяет живой контент без причины.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/extensions/skills"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/downstream"
	"github.com/akrhin/mcprig/internal/toollock"
)

// skillCopySetup — менеджер с каталогом набора и карантином: копии живут под
// SetDir, lock — рядом с tools.lock.json.
func skillCopySetup(t *testing.T, cfg *config.Config, setDir string, upstreams map[string]*skillUpstream) (*Manager, *bytes.Buffer) {
	t.Helper()
	m, logs := skillsTestManager(t, cfg, upstreams)
	m.SetDir = setDir
	m.LockPath = filepath.Join(setDir, "tools.lock.json")
	return m, logs
}

// skillCopyDownManager — новый процесс набора с теми же SetDir и lock, но без
// живого апстрима: ровно то состояние, в котором копия обязана отдаваться.
func skillCopyDownManager(t *testing.T, cfg *config.Config, setDir string) *Manager {
	t.Helper()
	m := New(cfg, "test", nil)
	m.SetDir = setDir
	m.LockPath = filepath.Join(setDir, "tools.lock.json")
	m.dial = func(context.Context, *config.Server) (*mcp.ClientSession, error) {
		return nil, errors.New("upstream down")
	}
	t.Cleanup(func() { _ = m.Close() })
	return m
}

func skillCopyRead(t *testing.T, setDir, server, name, rel string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(setDir, skillCopyDir, server, name, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("copy %s/%s/%s: %v", server, name, rel, err)
	}
	return data
}

func skillCopyMarkerAt(t *testing.T, setDir, server, name string) skillCopyMarker {
	t.Helper()
	marker, ok := readSkillCopyMarker(filepath.Join(setDir, skillCopyDir, server, name+skillCopyMarkerExt))
	if !ok {
		t.Fatalf("marker %s/%s отсутствует", server, name)
	}
	return marker
}

func skillGet(t *testing.T, cs *mcp.ClientSession, uri string) (skillEntry, error) {
	t.Helper()
	res, err := skills.Get(context.Background(), cs, &skills.GetSkillParams{URI: uri})
	if err != nil {
		return skillEntry{}, err
	}
	return entryFromSDK(res.Skill), nil
}

// (1) Первое (авто)одобрение пишет SKILL.md и ресурсы; живой скилл помечен
// origin live, копия в операторский список не попадает.
func TestSkillCopyMaterializedOnApproval(t *testing.T) {
	md := skillMarkdown("alpha", "Alpha.")
	notes := []byte("notes  \n")
	man, files := fakeSkill(t, "skill://west/alpha", map[string][]byte{
		skillFileName: md,
		"notes.txt":   notes,
	})
	cfg := &config.Config{Servers: exposedSkills("west")}
	setDir := t.TempDir()
	m, _ := skillCopySetup(t, cfg, setDir, map[string]*skillUpstream{"west": {
		pages: [][]downstream.SkillManifest{{man}}, files: files,
	}})
	cs := skillsClient(t, m.Server())

	res := listResult(t, cs)
	entry := skillByURI(entriesFromSDK(res.Skills), "skill://mcprig/west/alpha/SKILL.md")
	if entry == nil || entry.Origin != skillOriginLive {
		t.Fatalf("live entry = %+v, want origin %q", entry, skillOriginLive)
	}

	if got := skillCopyRead(t, setDir, "west", "alpha", skillFileName); !bytes.Equal(got, md) {
		t.Fatalf("SKILL.md copy = %q, want %q", got, md)
	}
	if got := skillCopyRead(t, setDir, "west", "alpha", "notes.txt"); !bytes.Equal(got, notes) {
		t.Fatalf("notes.txt copy = %q, want %q", got, notes)
	}
	marker := skillCopyMarkerAt(t, setDir, "west", "alpha")
	lock, err := toollock.ReadSkillsFile(m.skillsLockPath())
	if err != nil {
		t.Fatal(err)
	}
	approved := lock.Skills[toollock.Key("west", "alpha")]
	if marker.Hash != approved.Hash || approved.ApprovedBy != "auto" {
		t.Fatalf("marker hash %q, approved %+v", marker.Hash, approved)
	}

	// Копии не смешиваются с операторским <SetDir>/skills.
	if list, errs := loadSkillsFromPath(t, filepath.Join(setDir, "skills")); len(list) != 0 || len(errs) != 0 {
		t.Fatalf("operator list picked up copies: %+v / %v", list, errs)
	}
}

// (2) Смена манифеста: list/get/read отдают прежнюю одобренную копию, новый
// контент не отдаётся, причина «обновление ждёт одобрения» попадает в skipped.
func TestSkillCopyServesPreviousOnManifestChange(t *testing.T) {
	v1md := skillMarkdown("alpha", "Alpha v1.")
	v1man, v1files := fakeSkill(t, "skill://west/alpha", map[string][]byte{skillFileName: v1md})
	v2md := skillMarkdown("alpha", "Alpha v2.")
	v2man, v2files := fakeSkill(t, "skill://west/alpha", map[string][]byte{skillFileName: v2md})

	cfg := &config.Config{Servers: exposedSkills("west")}
	setDir := t.TempDir()
	m1, _ := skillCopySetup(t, cfg, setDir, map[string]*skillUpstream{"west": {
		pages: [][]downstream.SkillManifest{{v1man}}, files: v1files,
	}})
	listSkills(t, skillsClient(t, m1.Server()))

	m2, _ := skillCopySetup(t, cfg, setDir, map[string]*skillUpstream{"west": {
		pages: [][]downstream.SkillManifest{{v2man}}, files: v2files,
	}})
	cs := skillsClient(t, m2.Server())
	res := listResult(t, cs)

	entry := skillByURI(entriesFromSDK(res.Skills), "skill://mcprig/west/alpha/SKILL.md")
	if entry == nil || entry.Origin != skillOriginCopy || entry.Frontmatter.Description() != "Alpha v1." {
		t.Fatalf("pending change entry = %+v, want the v1 copy", entry)
	}
	found := false
	for _, skip := range metaSkills(t, res).Skipped {
		if strings.Contains(skip.Reason, "обновление ждёт одобрения") {
			found = true
		}
	}
	if !found {
		t.Fatalf("pending change not reported: %+v", metaSkills(t, res).Skipped)
	}

	got, err := skillGet(t, cs, "skill://mcprig/west/alpha/SKILL.md")
	if err != nil || got.Frontmatter.Description() != "Alpha v1." || got.Origin != skillOriginCopy {
		t.Fatalf("get = %+v / %v, want the v1 copy", got, err)
	}
	rr, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{
		URI: "skill://mcprig/west/alpha/SKILL.md",
	})
	if err != nil {
		t.Fatalf("read pending: %v", err)
	}
	if rr.Contents[0].Text != string(v1md) {
		t.Fatalf("pending read served %q, want %q", rr.Contents[0].Text, v1md)
	}
}

// (3) Апстрим недоступен или выключен: list/get/read отвечают копией.
func TestSkillCopyServesWhenUpstreamDown(t *testing.T) {
	md := skillMarkdown("alpha", "Alpha.")
	notes := []byte("notes\n")
	man, files := fakeSkill(t, "skill://west/alpha", map[string][]byte{
		skillFileName: md,
		"notes.txt":   notes,
	})
	cfg := &config.Config{Servers: exposedSkills("west")}
	setDir := t.TempDir()
	live, _ := skillCopySetup(t, cfg, setDir, map[string]*skillUpstream{"west": {
		pages: [][]downstream.SkillManifest{{man}}, files: files,
	}})
	listSkills(t, skillsClient(t, live.Server()))

	t.Run("down", func(t *testing.T) {
		m := skillCopyDownManager(t, cfg, setDir)
		cs := skillsClient(t, m.Server())
		res := listResult(t, cs)
		entry := skillByURI(entriesFromSDK(res.Skills), "skill://mcprig/west/alpha/SKILL.md")
		if entry == nil || entry.Origin != skillOriginCopy {
			t.Fatalf("list = %+v, want the copy", entry)
		}
		if reason := metaSkills(t, res).Errors["west"]; !strings.Contains(reason, "upstream down") {
			t.Fatalf("upstream failure not reported: %q", reason)
		}
		got, err := skillGet(t, cs, "skill://mcprig/west/alpha/SKILL.md")
		if err != nil || got.Origin != skillOriginCopy {
			t.Fatalf("get = %+v / %v", got, err)
		}
		for uri, want := range map[string][]byte{
			"skill://mcprig/west/alpha/SKILL.md":  md,
			"skill://mcprig/west/alpha/notes.txt": notes,
		} {
			rr, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: uri})
			if err != nil {
				t.Fatalf("read %s: %v", uri, err)
			}
			if !bytes.Equal([]byte(rr.Contents[0].Text), want) {
				t.Fatalf("read %s = %q, want %q", uri, rr.Contents[0].Text, want)
			}
		}
	})

	t.Run("disabled", func(t *testing.T) {
		srv := exposedSkills("west")[0]
		srv.Enabled = false
		m := New(&config.Config{Servers: []*config.Server{srv}}, "test", nil)
		m.SetDir = setDir
		m.LockPath = filepath.Join(setDir, "tools.lock.json")
		t.Cleanup(func() { _ = m.Close() })
		res := listResult(t, skillsClient(t, m.Server()))
		entry := skillByURI(entriesFromSDK(res.Skills), "skill://mcprig/west/alpha/SKILL.md")
		if entry == nil || entry.Origin != skillOriginCopy {
			t.Fatalf("disabled upstream lost its copy: %+v", entry)
		}
	})
}

// (4) Битый lock — отказ: копия не отдаётся, даже если апстрим молчит.
func TestSkillCopyRefusesBrokenLock(t *testing.T) {
	md := skillMarkdown("alpha", "Alpha.")
	man, files := fakeSkill(t, "skill://west/alpha", map[string][]byte{skillFileName: md})
	cfg := &config.Config{Servers: exposedSkills("west")}
	setDir := t.TempDir()
	live, _ := skillCopySetup(t, cfg, setDir, map[string]*skillUpstream{"west": {
		pages: [][]downstream.SkillManifest{{man}}, files: files,
	}})
	listSkills(t, skillsClient(t, live.Server()))
	if err := os.WriteFile(filepath.Join(setDir, "skills.lock.json"), []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}

	m := skillCopyDownManager(t, cfg, setDir)
	cs := skillsClient(t, m.Server())
	for _, entry := range listSkills(t, cs) {
		if entry.Origin == skillOriginCopy {
			t.Fatalf("broken lock served a copy: %+v", entry)
		}
	}
	if _, err := skillGet(t, cs, "skill://mcprig/west/alpha/SKILL.md"); err == nil {
		t.Fatal("broken lock must refuse skills/get")
	}
	if _, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{
		URI: "skill://mcprig/west/alpha/SKILL.md",
	}); err == nil {
		t.Fatal("broken lock must refuse resources/read")
	}
}

// (5) Возврат к одобренному хэшу снимает Seen: скилл снова живой, копия та же.
func TestSkillCopyReturnToApprovedHash(t *testing.T) {
	v1md := skillMarkdown("alpha", "Alpha v1.")
	v1man, v1files := fakeSkill(t, "skill://west/alpha", map[string][]byte{skillFileName: v1md})
	v2md := skillMarkdown("alpha", "Alpha v2.")
	v2man, v2files := fakeSkill(t, "skill://west/alpha", map[string][]byte{skillFileName: v2md})

	cfg := &config.Config{Servers: exposedSkills("west")}
	setDir := t.TempDir()
	for _, up := range []struct {
		man   downstream.SkillManifest
		files map[string][]byte
	}{{v1man, v1files}, {v2man, v2files}} {
		m, _ := skillCopySetup(t, cfg, setDir, map[string]*skillUpstream{"west": {
			pages: [][]downstream.SkillManifest{{up.man}}, files: up.files,
		}})
		listSkills(t, skillsClient(t, m.Server()))
	}
	lock, err := toollock.ReadSkillsFile(filepath.Join(setDir, "skills.lock.json"))
	if err != nil {
		t.Fatal(err)
	}
	if entry := lock.Skills[toollock.Key("west", "alpha")]; entry.Seen == "" {
		t.Fatalf("change was not seen: %+v", entry)
	}

	m, _ := skillCopySetup(t, cfg, setDir, map[string]*skillUpstream{"west": {
		pages: [][]downstream.SkillManifest{{v1man}}, files: v1files,
	}})
	entry := skillByURI(listSkills(t, skillsClient(t, m.Server())),
		"skill://mcprig/west/alpha/SKILL.md")
	if entry == nil || entry.Origin != skillOriginLive || entry.Frontmatter.Description() != "Alpha v1." {
		t.Fatalf("return to approved hash = %+v, want live v1", entry)
	}
	lock, err = toollock.ReadSkillsFile(filepath.Join(setDir, "skills.lock.json"))
	if err != nil {
		t.Fatal(err)
	}
	if entry := lock.Skills[toollock.Key("west", "alpha")]; entry.Seen != "" {
		t.Fatalf("Seen not cleared: %+v", entry)
	}
	if got := skillCopyRead(t, setDir, "west", "alpha", skillFileName); !bytes.Equal(got, v1md) {
		t.Fatalf("copy changed on return: %q", got)
	}
}

// (6) Защита F3 действует и на копиях: явный секрет — отказ, неявное
// значение — маска.
func TestSkillCopySecrets(t *testing.T) {
	const token = "tok-real-secret-987"
	alphaMD := []byte("---\nname: alpha\ndescription: \"Alpha.\"\n---\nbody " + token + "\n")
	betaMD := []byte("---\nname: beta\ndescription: \"Beta.\"\n---\nrun NODE_ENV=production\n")
	alpha, alphaFiles := fakeSkill(t, "skill://west/alpha", map[string][]byte{skillFileName: alphaMD})
	beta, betaFiles := fakeSkill(t, "skill://west/beta", map[string][]byte{skillFileName: betaMD})
	srv := stdio("west")
	srv.Expose = []string{config.ExposeSkills}
	srv.Env = map[string]string{"API_TOKEN": token, "NODE_ENV": "production"}
	cfg := &config.Config{Servers: []*config.Server{srv}}
	setDir := t.TempDir()
	live, _ := skillCopySetup(t, cfg, setDir, map[string]*skillUpstream{"west": {
		pages: [][]downstream.SkillManifest{{alpha, beta}}, files: mergeFiles(alphaFiles, betaFiles),
	}})
	listSkills(t, skillsClient(t, live.Server()))

	m := skillCopyDownManager(t, cfg, setDir)
	cs := skillsClient(t, m.Server())
	if _, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{
		URI: "skill://mcprig/west/alpha/SKILL.md",
	}); err == nil || !strings.Contains(err.Error(), "секрет") {
		t.Fatalf("explicit secret in copy must refuse, got %v", err)
	}
	rr, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{
		URI: "skill://mcprig/west/beta/SKILL.md",
	})
	if err != nil {
		t.Fatalf("benign value read: %v", err)
	}
	// P2-9: NODE_ENV=production — benign-значение и в копии не маскируется:
	// тело отдаётся дословно, без ***, а отказ alpha по токену проверен выше.
	body := rr.Contents[0].Text
	if body != string(betaMD) {
		t.Fatalf("benign copy changed: got %q, want %q", body, betaMD)
	}
	if strings.Contains(body, "***") {
		t.Fatalf("benign value masked in copy: %q", body)
	}
}

// (7) Копия с секретом во frontmatter, одобренная до появления гейта, не
// отдаётся: маскировать нельзя (клиент сверяет YAML дословно), поэтому list
// показывает skipped, а get и read отвечают ошибкой без утечки значения.
// Одобренная копия с богатым frontmatter доходит до клиента целиком: list и get
// несут те же поля, resources/read — те же байты, а SDK-проверка SKILL.md
// проходит на отданном манифесте.
func TestSkillCopyRichFrontmatter(t *testing.T) {
	md := []byte("---\nname: alpha\ndescription: \"Rich copy.\"\nlicense: MIT\n" +
		"compatibility: \"Requires git and node 22+\"\n" +
		"metadata:\n  author: example-org\n  version: \"1.0\"\n" +
		"allowed-tools: \"Bash(git:*) Read\"\n---\n# alpha\n")
	want, err := parseSkillFrontmatter(md)
	if err != nil {
		t.Fatalf("frontmatter fixture: %v", err)
	}
	man, files := fakeSkill(t, "skill://west/alpha", map[string][]byte{skillFileName: md})
	cfg := &config.Config{Servers: exposedSkills("west")}
	setDir := t.TempDir()
	writeLegacySkillCopy(t, setDir, man, files)

	m := skillCopyDownManager(t, cfg, setDir)
	cs := skillsClient(t, m.Server())
	const uri = "skill://mcprig/west/alpha/SKILL.md"

	entry := skillByURI(entriesFromSDK(listResult(t, cs).Skills), uri)
	if entry == nil || entry.Origin != skillOriginCopy {
		t.Fatalf("list = %+v, want the copy", entry)
	}
	if !reflect.DeepEqual(entry.Frontmatter, want) {
		t.Fatalf("list frontmatter = %#v, want %#v", entry.Frontmatter, want)
	}
	if entry.Frontmatter["allowed-tools"] != "Bash(git:*) Read" {
		t.Fatalf("allowed-tools = %q", entry.Frontmatter["allowed-tools"])
	}

	got, err := skills.Get(context.Background(), cs, &skills.GetSkillParams{URI: uri})
	if err != nil {
		t.Fatalf("skills/get: %v", err)
	}
	if fm := entryFromSDK(got.Skill).Frontmatter; !reflect.DeepEqual(fm, want) {
		t.Fatalf("get frontmatter = %#v, want %#v", fm, want)
	}
	if err := skills.VerifySkillMD(got.Skill, md); err != nil {
		t.Fatalf("VerifySkillMD: %v", err)
	}

	rr, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: uri})
	if err != nil {
		t.Fatalf("read %s: %v", uri, err)
	}
	if !bytes.Equal([]byte(rr.Contents[0].Text), md) {
		t.Fatalf("read bytes differ:\n%q\nwant\n%q", rr.Contents[0].Text, md)
	}
}

func TestSkillCopyFrontmatterSecretRefused(t *testing.T) {
	const token = "tok-real-secret-987"
	const env = "production"
	leakyMD := []byte("---\nname: alpha\ndescription: Leaks " + token + ".\n---\nAlpha.\n")
	leaky, leakyFiles := fakeSkill(t, "skill://west/alpha", map[string][]byte{skillFileName: leakyMD})
	// Широкое значение без «секретного» имени не отказ: копия отдаётся как есть.
	benignMD := []byte("---\nname: beta\ndescription: Runs under NODE_ENV " + env + ".\nmetadata:\n  env: " + env + "\n---\nBeta.\n")
	benign, benignFiles := fakeSkill(t, "skill://west/beta", map[string][]byte{skillFileName: benignMD})
	srv := stdio("west")
	srv.Expose = []string{config.ExposeSkills}
	srv.Env = map[string]string{"API_TOKEN": token, "NODE_ENV": env}
	cfg := &config.Config{Servers: []*config.Server{srv}}
	setDir := t.TempDir()
	writeLegacySkillCopy(t, setDir, leaky, leakyFiles)
	writeLegacySkillCopy(t, setDir, benign, benignFiles)

	m := skillCopyDownManager(t, cfg, setDir)
	cs := skillsClient(t, m.Server())
	res := listResult(t, cs)
	if skillByURI(entriesFromSDK(allSkills(t, cs)), "skill://mcprig/west/alpha/SKILL.md") != nil {
		t.Fatal("leaky copy served")
	}
	benignURI := "skill://mcprig/west/beta/SKILL.md"
	entry := skillByURI(entriesFromSDK(allSkills(t, cs)), benignURI)
	if entry == nil || entry.Origin != skillOriginCopy {
		t.Fatalf("benign copy = %+v, want origin copy", entry)
	}
	skipped := metaSkills(t, res).Skipped
	if len(skipped) != 1 || !strings.Contains(skipped[0].Reason, "секрет") {
		t.Fatalf("skip = %+v", skipped)
	}
	if strings.Contains(skipped[0].Reason, token) {
		t.Fatalf("secret leaked through the skip: %q", skipped[0].Reason)
	}
	if got, err := skillGet(t, cs, benignURI); err != nil || got.Origin != skillOriginCopy {
		t.Fatalf("benign get = %+v / %v", got, err)
	}
	if _, err := skills.Get(context.Background(), cs, &skills.GetSkillParams{
		URI: "skill://mcprig/west/alpha/SKILL.md",
	}); err == nil || !strings.Contains(err.Error(), "секрет") {
		t.Fatalf("get = %v, want a secret error", err)
	}
	if _, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{
		URI: "skill://mcprig/west/alpha/SKILL.md",
	}); err == nil || !strings.Contains(err.Error(), "секрет") {
		t.Fatalf("read = %v, want a secret error", err)
	}
}

// writeLegacySkillCopy кладёт копию и lock мимо materializeSkill: так выглядит
// одобрение, записанное до появления frontmatter-гейта.
func writeLegacySkillCopy(t *testing.T, setDir string, man downstream.SkillManifest, files map[string][]byte) {
	t.Helper()
	name := man.Frontmatter.Name()
	dir := filepath.Join(setDir, skillCopyDir, "west", name)
	for uri, data := range files {
		rel := strings.TrimPrefix(uri, "skill://west/"+name+"/")
		path := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}
	hash := toollock.SkillHash(lockSkill(man))
	raw, err := json.Marshal(skillCopyMarker{Hash: hash, Manifest: man})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(setDir, skillCopyDir, "west", name+skillCopyMarkerExt), raw, 0o600); err != nil {
		t.Fatalf("write marker: %v", err)
	}
	lockPath := filepath.Join(setDir, "skills.lock.json")
	lock := toollock.ReadSkills(lockPath)
	if lock.Skills == nil {
		lock.Skills = make(map[string]toollock.Entry, 1)
	}
	lock.Skills[toollock.Key("west", name)] = toollock.Entry{Hash: hash, ApprovedBy: "test"}
	if err := toollock.WriteSkills(lockPath, lock); err != nil {
		t.Fatalf("write lock: %v", err)
	}
}

func mergeFiles(a, b map[string][]byte) map[string][]byte {
	out := make(map[string][]byte, len(a)+len(b))
	for k, v := range a {
		out[k] = v
	}
	for k, v := range b {
		out[k] = v
	}
	return out
}

// (8) Скилл, удалённый у живого апстрима, копией не подменяется: список его не
// показывает, и чтение не должно отдавать то, чего нет в каталоге. Сама копия
// остаётся на диске (решение в шапке skills_copy.go).
func TestSkillCopyNotServedWhenUpstreamDropsSkill(t *testing.T) {
	md := skillMarkdown("alpha", "Alpha.")
	man, files := fakeSkill(t, "skill://west/alpha", map[string][]byte{skillFileName: md})
	cfg := &config.Config{Servers: exposedSkills("west")}
	setDir := t.TempDir()
	live, _ := skillCopySetup(t, cfg, setDir, map[string]*skillUpstream{"west": {
		pages: [][]downstream.SkillManifest{{man}}, files: files,
	}})
	listSkills(t, skillsClient(t, live.Server()))

	dropped, _ := skillCopySetup(t, cfg, setDir, map[string]*skillUpstream{"west": {}})
	cs := skillsClient(t, dropped.Server())
	if entry := skillByURI(listSkills(t, cs), "skill://mcprig/west/alpha/SKILL.md"); entry != nil {
		t.Fatalf("dropped skill served from copy: %+v", entry)
	}
	if _, err := skillGet(t, cs, "skill://mcprig/west/alpha/SKILL.md"); err == nil {
		t.Fatal("skills/get must not fall back for a dropped skill")
	}
	if _, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{
		URI: "skill://mcprig/west/alpha/SKILL.md",
	}); err == nil {
		t.Fatal("resources/read must not fall back for a dropped skill")
	}
	if _, err := os.Stat(filepath.Join(setDir, skillCopyDir, "west", "alpha")); err != nil {
		t.Fatalf("copy must stay on disk: %v", err)
	}
}

// (9) Оборванная пофайловая запись с совпавшими размерами не залипает:
// следующий allowed-манифест замечает неверный digest и перезаписывает копию,
// иначе list/get отдавали бы её, а read падал бы навсегда.
func TestSkillCopyRepairsCorruptCopy(t *testing.T) {
	md := skillMarkdown("alpha", "Alpha.")
	man, files := fakeSkill(t, "skill://west/alpha", map[string][]byte{
		skillFileName: md,
		"notes.txt":   []byte("notes v1\n"),
	})
	cfg := &config.Config{Servers: exposedSkills("west")}
	setDir := t.TempDir()
	m, _ := skillCopySetup(t, cfg, setDir, map[string]*skillUpstream{"west": {
		pages: [][]downstream.SkillManifest{{man}}, files: files,
	}})
	cs := skillsClient(t, m.Server())
	listSkills(t, cs)

	path := filepath.Join(setDir, skillCopyDir, "west", "alpha", skillFileName)
	good, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	broken := append([]byte(nil), good...)
	broken[len(broken)-2] ^= 0x01
	if len(broken) != len(good) {
		t.Fatal("порча должна сохранять размер")
	}
	if err := os.WriteFile(path, broken, 0o600); err != nil {
		t.Fatal(err)
	}

	// Тот же одобренный манифест: list обязан заметить порчу и перезаписать.
	listSkills(t, cs)
	repaired, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(repaired, good) {
		t.Fatalf("копия не починена: %d байт, ожидали %d исходных", len(repaired), len(good))
	}

	// Без апстрима чтение отдаёт именно починенное тело, а не отказ.
	down := skillCopyDownManager(t, cfg, setDir)
	rr, err := skillsClient(t, down.Server()).ReadResource(context.Background(), &mcp.ReadResourceParams{
		URI: "skill://mcprig/west/alpha/SKILL.md",
	})
	if err != nil {
		t.Fatalf("read repaired copy: %v", err)
	}
	if rr.Contents[0].Text != string(md) {
		t.Fatalf("read repaired copy = %q, want %q", rr.Contents[0].Text, md)
	}
}

// (10) Ошибка апстрима при материализации уходит в лог только после маскировки:
// её текст контролирует владелец и может эхом повторять настроенный секрет.
func TestSkillCopyScrubsUpstreamError(t *testing.T) {
	const token = "upstream-echo-657"
	md := skillMarkdown("alpha", "Alpha.")
	man, files := fakeSkill(t, "skill://west/alpha", map[string][]byte{skillFileName: md})
	srv := stdio("west")
	srv.Expose = []string{config.ExposeSkills}
	srv.Env = map[string]string{"API_TOKEN": token}
	cfg := &config.Config{Servers: []*config.Server{srv}}
	setDir := t.TempDir()
	live, logs := skillCopySetup(t, cfg, setDir, map[string]*skillUpstream{"west": {
		pages:     [][]downstream.SkillManifest{{man}},
		files:     files,
		readErrAt: man.Resources[0].URI,
		readErr:   errors.New("owner read failed: " + token),
	}})
	listSkills(t, skillsClient(t, live.Server()))

	out := logs.String()
	if strings.Contains(out, token) {
		t.Fatalf("ошибка апстрима утекла в лог без маски: %s", out)
	}
	if !strings.Contains(out, "***") {
		t.Fatalf("сбой материализации не залогирован: %s", out)
	}
}

// (7) Сервер ушёл из набора — его namespace копий удаляется.
func TestSkillCopyRemovedWithServer(t *testing.T) {
	md := skillMarkdown("alpha", "Alpha.")
	man, files := fakeSkill(t, "skill://west/alpha", map[string][]byte{skillFileName: md})
	cfg := &config.Config{Servers: exposedSkills("west")}
	setDir := t.TempDir()
	m, _ := skillCopySetup(t, cfg, setDir, map[string]*skillUpstream{"west": {
		pages: [][]downstream.SkillManifest{{man}}, files: files,
	}})
	listSkills(t, skillsClient(t, m.Server()))
	dir := filepath.Join(setDir, skillCopyDir, "west")
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("namespace before removal: %v", err)
	}

	m.Reload(&config.Config{Servers: []*config.Server{}})
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("namespace survived server removal: %v", err)
	}
}

// (11) Marker — единственное доказательство одобрения: подмена манифеста,
// hash или байтов копии делает её нечитаемой (fail-closed), целая копия
// читается.
func TestSkillCopyMarkerTamperRefused(t *testing.T) {
	dir := t.TempDir()
	md := skillMarkdownString("alpha", "Alpha.")
	writeSkill(t, dir, "alpha", md, map[string][]byte{"notes.txt": []byte("notes\n")})
	setDir := t.TempDir()
	m, _ := dirQuarantineManager(t, dirConfig(dir), setDir)
	listSkills(t, skillsClient(t, m.Server()))
	key := toollock.Key("tool", "alpha")
	lock := toollock.ReadSkills(m.skillsLockPath()).Skills[key]
	if lock.Hash == "" {
		t.Fatal("копия не одобрена")
	}
	if _, ok := m.loadCopy("tool", "alpha", lock.Hash); !ok {
		t.Fatal("целая копия не читается")
	}
	markerPath := filepath.Join(setDir, skillCopyDir, "tool", "alpha"+skillCopyMarkerExt)
	base, err := os.ReadFile(markerPath)
	if err != nil {
		t.Fatal(err)
	}
	rewrite := func(t *testing.T, mut func(*skillCopyMarker)) {
		t.Helper()
		var mk skillCopyMarker
		if err := json.Unmarshal(base, &mk); err != nil {
			t.Fatal(err)
		}
		mut(&mk)
		raw, err := json.Marshal(mk)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(markerPath, raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	restore := func(t *testing.T) {
		t.Helper()
		if err := os.WriteFile(markerPath, base, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// Подмена поля манифеста: marker.Hash описывает уже не тот манифест.
	rewrite(t, func(mk *skillCopyMarker) { mk.Manifest.Frontmatter["description"] = "Tampered." })
	if _, ok := m.loadCopy("tool", "alpha", lock.Hash); ok {
		t.Fatal("подменённый манифест отдан как копия")
	}
	restore(t)
	if _, ok := m.loadCopy("tool", "alpha", lock.Hash); !ok {
		t.Fatal("восстановленная копия не читается")
	}

	// Чужой hash в marker: одобрение не то.
	rewrite(t, func(mk *skillCopyMarker) { mk.Hash = strings.Repeat("0", 64) })
	if _, ok := m.loadCopy("tool", "alpha", lock.Hash); ok {
		t.Fatal("marker с чужим hash отдан")
	}
	restore(t)

	// Ресурс входит в канонический SkillHash (URI/frontmatter/resources):
	// подмена размера ломает сверку. Прочие поля frontmatter закрывает и
	// v2-хэш, и FullHash старых маркеров — отдельный тест ниже.
	rewrite(t, func(mk *skillCopyMarker) { mk.Manifest.Resources[0].Size++ })
	if _, ok := m.loadCopy("tool", "alpha", lock.Hash); ok {
		t.Fatal("manifest с чужим размером ресурса отдан")
	}
	restore(t)

	// Подмена байтов копии при целом marker: digest не сходится.
	copyPath := filepath.Join(setDir, skillCopyDir, "tool", "alpha", skillFileName)
	tampered := strings.Replace(md, "Alpha.", "Alpha!", 1)
	if len(tampered) != len(md) {
		t.Fatalf("подмена изменила длину: %d vs %d", len(tampered), len(md))
	}
	if err := os.WriteFile(copyPath, []byte(tampered), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.loadCopy("tool", "alpha", lock.Hash); ok {
		t.Fatal("подменённые байты отданы как копия")
	}
	if err := os.WriteFile(copyPath, []byte(md), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.loadCopy("tool", "alpha", lock.Hash); !ok {
		t.Fatal("восстановленная копия не читается")
	}
}

// FullHash маркера по-прежнему пишется, но новый Hash (канон v2) сам
// закрывает весь frontmatter: подмена licence меняет и Hash, а маркер без
// FullHash с целым манифестом читается. FullHash нужен старым маркерам,
// чей Hash посчитан прежним каноном name/description.
func TestSkillCopyFullHashCoversFrontmatter(t *testing.T) {
	dir := t.TempDir()
	writeSkill(t, dir, "alpha", skillMarkdownString("alpha", "Alpha."),
		map[string][]byte{"notes.txt": []byte("notes\n")})
	setDir := t.TempDir()
	m, _ := dirQuarantineManager(t, dirConfig(dir), setDir)
	listSkills(t, skillsClient(t, m.Server()))
	key := toollock.Key("tool", "alpha")
	lock := toollock.ReadSkills(m.skillsLockPath()).Skills[key]
	if lock.Hash == "" {
		t.Fatal("копия не одобрена")
	}
	markerPath := filepath.Join(setDir, skillCopyDir, "tool", "alpha"+skillCopyMarkerExt)
	base, err := os.ReadFile(markerPath)
	if err != nil {
		t.Fatal(err)
	}
	var marker skillCopyMarker
	if err := json.Unmarshal(base, &marker); err != nil {
		t.Fatal(err)
	}
	if marker.FullHash == "" {
		t.Fatal("писатель не записал fullHash")
	}
	if want := skillFrontmatterHash(marker.Manifest.Frontmatter); marker.FullHash != want {
		t.Fatalf("fullHash %q, want %q", marker.FullHash, want)
	}
	rewrite := func(t *testing.T, mk skillCopyMarker) {
		t.Helper()
		raw, err := json.Marshal(mk)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(markerPath, raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { _ = os.WriteFile(markerPath, base, 0o600) })

	// Не-sealed поле frontmatter меняется — канон v2 видит его в Hash, и
	// маркер перестаёт описывать одобренный манифест.
	marker.Manifest.Frontmatter["license"] = "tampered-license"
	if got := toollock.SkillHash(lockSkill(marker.Manifest)); got == marker.Hash {
		t.Fatalf("подмена license не изменила Hash: %q", got)
	}
	rewrite(t, marker)
	if _, ok := m.loadCopy("tool", "alpha", lock.Hash); ok {
		t.Fatal("подменённый frontmatter отдан как копией")
	}

	// Целый манифест без FullHash читается: Hash v2 покрывает его целиком.
	marker = skillCopyMarker{}
	if err := json.Unmarshal(base, &marker); err != nil {
		t.Fatal(err)
	}
	marker.FullHash = ""
	rewrite(t, marker)
	if _, ok := m.loadCopy("tool", "alpha", lock.Hash); !ok {
		t.Fatal("маркер без fullHash перестал читаться при целом манифесте")
	}

	// Маркер прежней версии: Hash — v1-хэш манифеста; совпадение манифеста
	// проверяется по v2-хэшу, FullHash закрывает v1-невидимые поля.
	marker.Hash = toollock.SkillHashV1(lockSkill(marker.Manifest))
	marker.FullHash = skillFrontmatterHash(marker.Manifest.Frontmatter)
	rewrite(t, marker)
	if _, ok := m.loadCopy("tool", "alpha", lock.Hash); !ok {
		t.Fatal("старый маркер с FullHash перестал читаться")
	}
	marker.FullHash = ""
	rewrite(t, marker)
	if _, ok := m.loadCopy("tool", "alpha", lock.Hash); ok {
		t.Fatal("старый маркер без FullHash принят против v2-одобрения")
	}
}

// (12b) Запись lock, ещё не мигрированная после апгрейда (v1-хэш), не теряет
// копию офлайн-сервера: loadCopy принимает маркер с FullHash (старый канон)
// и маркер без FullHash (до появления гейта), если он несёт тот же v1-хэш.
func TestSkillCopyLegacyLockServesCopy(t *testing.T) {
	dir := t.TempDir()
	writeSkill(t, dir, "alpha", skillMarkdownString("alpha", "Alpha."),
		map[string][]byte{"notes.txt": []byte("notes\n")})
	setDir := t.TempDir()
	m, _ := dirQuarantineManager(t, dirConfig(dir), setDir)
	listSkills(t, skillsClient(t, m.Server()))
	key := toollock.Key("tool", "alpha")
	lock := toollock.ReadSkills(m.skillsLockPath()).Skills[key]
	markerPath := filepath.Join(setDir, skillCopyDir, "tool", "alpha"+skillCopyMarkerExt)
	base, err := os.ReadFile(markerPath)
	if err != nil {
		t.Fatal(err)
	}
	var marker skillCopyMarker
	if err := json.Unmarshal(base, &marker); err != nil {
		t.Fatal(err)
	}
	v1 := toollock.SkillHashV1(lockSkill(marker.Manifest))
	// Lock до миграции: запись v1-канона, сервер после апгрейда не появлялся.
	if err := toollock.UpdateSkills(m.skillsLockPath(), func(f *toollock.SkillFile) bool {
		f.Skills[key] = toollock.Entry{Hash: v1, ApprovedBy: "test"}
		return true
	}); err != nil {
		t.Fatalf("подготовка lock: %v", err)
	}
	rewrite := func(t *testing.T, mk skillCopyMarker) {
		t.Helper()
		raw, err := json.Marshal(mk)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(markerPath, raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() { _ = os.WriteFile(markerPath, base, 0o600) })

	// (a) Маркер старого канона с FullHash.
	marker.Hash = v1
	marker.FullHash = skillFrontmatterHash(marker.Manifest.Frontmatter)
	rewrite(t, marker)
	if _, ok := m.loadCopy("tool", "alpha", v1); !ok {
		t.Fatal("копия с FullHash не отдана при v1-записи lock")
	}

	// (b) Маркер до появления FullHash (0.9.4) — прежняя семантика.
	marker.FullHash = ""
	rewrite(t, marker)
	if _, ok := m.loadCopy("tool", "alpha", v1); !ok {
		t.Fatal("копия без FullHash не отдана при v1-записи lock")
	}

	// Чужой (уже v2) хэш одобрения этой копией не подтверждается.
	if _, ok := m.loadCopy("tool", "alpha", lock.Hash); ok {
		t.Fatal("v1-маркер принят против v2-хэша одобрения")
	}
}

// (13) materializeSkillFromDir: байты с диска сверяются с манифестом, marker
// пишется последним, каталог 0700; повторный вызов ничего не переписывает;
// prune сносит только ушедшие серверы.
func TestMaterializeSkillFromDir(t *testing.T) {
	dir := t.TempDir()
	md := skillMarkdownString("alpha", "Alpha.")
	writeSkill(t, dir, "alpha", md, map[string][]byte{"notes.txt": []byte("notes\n")})
	setDir := t.TempDir()
	m, _ := dirQuarantineManager(t, dirConfig(dir), setDir)
	loads, _, err := loadDirSkillsWith(context.Background(), dir, setDir, dirSkillsSnapshot{})
	if err != nil || len(loads) != 1 {
		t.Fatalf("loads = %+v, %v", loads, err)
	}
	item := loads[0]
	if err := m.materializeSkillFromDir(context.Background(), "tool", item.man, item.dir, nil); err != nil {
		t.Fatalf("materialize: %v", err)
	}
	if got := string(skillCopyRead(t, setDir, "tool", "alpha", skillFileName)); got != md {
		t.Fatalf("SKILL.md копии = %d байт", len(got))
	}
	if got := string(skillCopyRead(t, setDir, "tool", "alpha", "notes.txt")); got != "notes\n" {
		t.Fatalf("notes.txt = %q", got)
	}
	marker := skillCopyMarkerAt(t, setDir, "tool", "alpha")
	if marker.Hash != toollock.SkillHash(lockSkill(item.man)) {
		t.Fatalf("marker hash = %q", marker.Hash)
	}
	t.Run("copy permissions", func(t *testing.T) {
		requireFilePerm(t)
		info, err := os.Stat(filepath.Join(setDir, skillCopyDir, "tool", "alpha"))
		if err != nil {
			t.Fatal(err)
		}
		if perm := info.Mode().Perm(); perm != 0o700 {
			t.Fatalf("каталог копии %o, want 0700", perm)
		}
		fileInfo, err := os.Stat(filepath.Join(setDir, skillCopyDir, "tool", "alpha", skillFileName))
		if err != nil {
			t.Fatal(err)
		}
		if perm := fileInfo.Mode().Perm(); perm != 0o600 {
			t.Fatalf("файл копии %o, want 0600", perm)
		}
	})

	// Идемпотентность: тот же манифест не переписывает уже одобренную копию,
	// даже если диск успел измениться.
	if err := os.WriteFile(filepath.Join(item.dir, skillFileName), []byte(skillMarkdownString("alpha", "Alpha v2.")), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := m.materializeSkillFromDir(context.Background(), "tool", item.man, item.dir, nil); err != nil {
		t.Fatalf("повтор: %v", err)
	}
	if got := string(skillCopyRead(t, setDir, "tool", "alpha", skillFileName)); got != md {
		t.Fatalf("идемпотентность нарушена: %d байт", len(got))
	}

	// Байты не сошлись с манифестом: не записано ничего, marker отсутствует.
	writeSkill(t, dir, "beta", skillMarkdownString("beta", "Beta."), map[string][]byte{"notes.txt": []byte("b\n")})
	loads, _, err = loadDirSkillsWith(context.Background(), dir, setDir, dirSkillsSnapshot{})
	if err != nil {
		t.Fatal(err)
	}
	var beta dirSkillLoad
	for _, load := range loads {
		if load.name == "beta" {
			beta = load
		}
	}
	for i := range beta.man.Resources {
		if strings.HasSuffix(beta.man.Resources[i].URI, "/"+skillFileName) {
			beta.man.Resources[i].Digest = "sha256:" + strings.Repeat("0", 64)
		}
	}
	if err := m.materializeSkillFromDir(context.Background(), "tool", beta.man, beta.dir, nil); err == nil ||
		!strings.Contains(err.Error(), "digest/size") {
		t.Fatalf("несовпавшие байты приняты: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(setDir, skillCopyDir, "tool", "beta")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("частичная запись до проверки байтов: %v", err)
	}

	// Ресурс пропал с диска после манифеста: чтение падает, marker не пишется.
	writeSkill(t, dir, "gamma", skillMarkdownString("gamma", "Gamma."), map[string][]byte{"notes.txt": []byte("g\n")})
	loads, _, err = loadDirSkillsWith(context.Background(), dir, setDir, dirSkillsSnapshot{})
	if err != nil {
		t.Fatal(err)
	}
	var gamma dirSkillLoad
	for _, load := range loads {
		if load.name == "gamma" {
			gamma = load
		}
	}
	if err := os.Remove(filepath.Join(gamma.dir, "notes.txt")); err != nil {
		t.Fatal(err)
	}
	if err := m.materializeSkillFromDir(context.Background(), "tool", gamma.man, gamma.dir, nil); err == nil {
		t.Fatal("пропавший ресурс не отбит")
	}
	if _, err := os.Lstat(filepath.Join(setDir, skillCopyDir, "tool", "gamma"+skillCopyMarkerExt)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("marker записан до чтения всех байтов: %v", err)
	}

	// Общий бюджет копий: занятое плюс новое больше предела — отказ без записи.
	filler, err := os.Create(filepath.Join(setDir, skillCopyDir, "filler.bin"))
	if err != nil {
		t.Fatal(err)
	}
	if err := filler.Truncate(skillCopyMaxTotalBytes); err != nil {
		t.Fatal(err)
	}
	if err := filler.Close(); err != nil {
		t.Fatal(err)
	}
	writeSkill(t, dir, "delta", skillMarkdownString("delta", "Delta."), nil)
	loads, _, err = loadDirSkillsWith(context.Background(), dir, setDir, dirSkillsSnapshot{})
	if err != nil {
		t.Fatal(err)
	}
	var delta dirSkillLoad
	for _, load := range loads {
		if load.name == "delta" {
			delta = load
		}
	}
	if err := m.materializeSkillFromDir(context.Background(), "tool", delta.man, delta.dir, nil); err == nil ||
		!strings.Contains(err.Error(), "предел") {
		t.Fatalf("бюджет копий не отбит: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(setDir, skillCopyDir, "tool", "delta")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("запись при исчерпанном бюджете: %v", err)
	}

	// prune: namespace сервера, которого больше нет в наборе, сносится.
	other := filepath.Join(setDir, skillCopyDir, "other", "x")
	if err := os.MkdirAll(other, 0o700); err != nil {
		t.Fatal(err)
	}
	m.pruneSkillCopies()
	if _, err := os.Lstat(filepath.Join(setDir, skillCopyDir, "other")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("копии ушедшего сервера остались: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(setDir, skillCopyDir, "tool")); err != nil {
		t.Fatalf("копии живого сервера снесены: %v", err)
	}
}

// copyDirBytes — сумма размеров файлов каталога копии (не считая marker).
func copyDirBytes(t *testing.T, dir string) int64 {
	t.Helper()
	var total int64
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("read %s: %v", dir, err)
	}
	for _, e := range entries {
		if e.IsDir() {
			t.Fatalf("вложенный каталог в копии: %s", e.Name())
		}
		info, err := e.Info()
		if err != nil {
			t.Fatal(err)
		}
		total += info.Size()
	}
	return total
}

// approveSkill approves the currently seen hash through the panel path.
func approveSkill(t *testing.T, m *Manager, key string) toollock.Entry {
	t.Helper()
	err := toollock.UpdateSkills(m.skillsLockPath(), func(f *toollock.SkillFile) bool {
		approved, ok := toollock.ApproveSkill(f.Skills[key], "panel", "2026-12-01T00:00:00Z")
		if !ok {
			return false
		}
		f.Skills[key] = approved
		return true
	})
	if err != nil {
		t.Fatalf("одобрение %s: %v", key, err)
	}
	return toollock.ReadSkills(m.skillsLockPath()).Skills[key]
}

// (M7) Бюджет копий не считает заменяемую копию дважды: обновление у предела
// проходит, а слишком большая новая копия отбивается — живой скилл отдаётся,
// прежняя копия цела.
func TestSkillCopyBudgetExcludesReplacedCopy(t *testing.T) {
	resetDirSkillsCache()
	t.Cleanup(resetDirSkillsCache)
	oldCap := skillCopyMaxTotalBytes
	t.Cleanup(func() { skillCopyMaxTotalBytes = oldCap })

	dir := t.TempDir()
	v1md := skillMarkdownString("alpha", "Alpha v1.")
	writeSkill(t, dir, "alpha", v1md, map[string][]byte{"notes.txt": []byte("notes v1\n")})
	setDir := t.TempDir()
	uri := "skill://mcprig/tool/alpha/SKILL.md"
	key := toollock.Key("tool", "alpha")

	first, _ := dirQuarantineManager(t, dirConfig(dir), setDir)
	listSkills(t, skillsClient(t, first.Server()))
	copyDir := filepath.Join(setDir, skillCopyDir, "tool", "alpha")
	v1Size := copyDirBytes(t, copyDir)
	markerInfo, err := os.Stat(filepath.Join(setDir, skillCopyDir, "tool", "alpha"+skillCopyMarkerExt))
	if err != nil {
		t.Fatal(err)
	}
	v1Hash := skillCopyMarkerAt(t, setDir, "tool", "alpha").Hash

	// v2 той же длины: incoming == v1Size. Заполнитель и старый marker
	// оставляют замене ровно её собственный размер — старая копия не должна
	// считаться второй раз.
	writeSkill(t, dir, "alpha", skillMarkdownString("alpha", "Alpha v2."),
		map[string][]byte{"notes.txt": []byte("notes v2\n")})
	second, _ := dirQuarantineManager(t, dirConfig(dir), setDir)
	listSkills(t, skillsClient(t, second.Server()))
	approved := approveSkill(t, second, key)
	filler := int64(1024)
	if err := os.WriteFile(filepath.Join(setDir, skillCopyDir, "filler.bin"), make([]byte, filler), 0o600); err != nil {
		t.Fatal(err)
	}
	skillCopyMaxTotalBytes = v1Size + filler + markerInfo.Size()

	third, _ := dirQuarantineManager(t, dirConfig(dir), setDir)
	res := listResult(t, skillsClient(t, third.Server()))
	entry := skillByURI(entriesFromSDK(res.Skills), uri)
	if entry == nil || entry.Frontmatter.Description() != "Alpha v2." {
		t.Fatalf("обновление у предела не отдано живым: %+v", entry)
	}
	if marker := skillCopyMarkerAt(t, setDir, "tool", "alpha"); marker.Hash != approved.Hash {
		t.Fatalf("marker %q, одобрен %q: замена у предела не прошла", marker.Hash, approved.Hash)
	}

	// v3 с новым ресурсом не влезает: живой манифест отдаётся, копия v2 цела.
	writeSkill(t, dir, "alpha", skillMarkdownString("alpha", "Alpha v3."), map[string][]byte{
		"notes.txt": []byte("notes v3\n"),
		"extra.txt": bytes.Repeat([]byte("x"), 2048),
	})
	fourth, _ := dirQuarantineManager(t, dirConfig(dir), setDir)
	listSkills(t, skillsClient(t, fourth.Server()))
	approved = approveSkill(t, fourth, key)
	fifth, logs := dirQuarantineManager(t, dirConfig(dir), setDir)
	res = listResult(t, skillsClient(t, fifth.Server()))
	entry = skillByURI(entriesFromSDK(res.Skills), uri)
	if entry == nil || entry.Frontmatter.Description() != "Alpha v3." {
		t.Fatalf("скилл за бюджетом не отдан живым: %+v", entry)
	}
	if !strings.Contains(logs.String(), "предел") {
		t.Fatalf("отказ бюджета не залогирован: %s", logs.String())
	}
	marker := skillCopyMarkerAt(t, setDir, "tool", "alpha")
	if marker.Hash == approved.Hash {
		t.Fatal("копия v3 записана вопреки бюджету")
	}
	v2hash := marker.Hash
	if _, ok := fifth.loadCopy("tool", "alpha", v2hash); !ok {
		t.Fatal("прежняя копия перестала читаться")
	}
	if got := string(skillCopyRead(t, setDir, "tool", "alpha", skillFileName)); got != skillMarkdownString("alpha", "Alpha v2.") {
		t.Fatalf("байты прежней копии = %d, want v2", len(got))
	}
	if v1Hash == v2hash {
		t.Fatal("копия не обновилась на v2")
	}
}

// (M8) Чтение ресурса ограничено объявленным размером: файл, выросший после
// манифеста, отбивается до чтения целиком.
func TestSkillCopyReadBoundedByManifestSize(t *testing.T) {
	resetDirSkillsCache()
	t.Cleanup(resetDirSkillsCache)
	dir := t.TempDir()
	writeSkill(t, dir, "alpha", skillMarkdownString("alpha", "Alpha."), map[string][]byte{"notes.txt": []byte("notes\n")})
	setDir := t.TempDir()
	m, _ := dirQuarantineManager(t, dirConfig(dir), setDir)
	listSkills(t, skillsClient(t, m.Server()))

	snap, ok := cachedDirSkills("tool", dir)
	if !ok || len(snap.loads) != 1 {
		t.Fatalf("кеш = %+v (ok=%v)", snap.loads, ok)
	}
	stale := snap.loads[0]
	if err := os.WriteFile(filepath.Join(stale.dir, "notes.txt"), bytes.Repeat([]byte("x"), 4096), 0o600); err != nil {
		t.Fatal(err)
	}
	fp, err := dirFingerprint(stale.dir)
	if err != nil {
		t.Fatal(err)
	}
	stale.fp = fp
	storeDirSkills("tool", dir, dirSkillsSnapshot{loads: []dirSkillLoad{stale}})

	cs := skillsClient(t, m.Server())
	rr, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{
		URI: "skill://mcprig/tool/alpha/notes.txt",
	})
	if err == nil || rr != nil {
		t.Fatalf("выросший файл прочитан: %+v", rr)
	}
	if !strings.Contains(err.Error(), "вырос") {
		t.Fatalf("ошибка не от ограниченного чтения: %v", err)
	}
}

// (M9) Ошибка записи посреди копии возвращает прежнюю копию: marker и байты
// остаются от прошлой одобренной версии и читаются, живой скилл не страдает.
func TestSkillCopyWriteFailureRestoresPrevious(t *testing.T) {
	resetDirSkillsCache()
	t.Cleanup(resetDirSkillsCache)
	dir := t.TempDir()
	v1md := skillMarkdownString("alpha", "Alpha v1.")
	writeSkill(t, dir, "alpha", v1md, map[string][]byte{"notes.txt": []byte("notes v1\n")})
	setDir := t.TempDir()
	uri := "skill://mcprig/tool/alpha/SKILL.md"
	key := toollock.Key("tool", "alpha")

	first, _ := dirQuarantineManager(t, dirConfig(dir), setDir)
	listSkills(t, skillsClient(t, first.Server()))
	v1Hash := skillCopyMarkerAt(t, setDir, "tool", "alpha").Hash

	writeSkill(t, dir, "alpha", skillMarkdownString("alpha", "Alpha v2."),
		map[string][]byte{"notes.txt": []byte("notes v2\n")})
	second, _ := dirQuarantineManager(t, dirConfig(dir), setDir)
	listSkills(t, skillsClient(t, second.Server()))
	approveSkill(t, second, key)

	// Вторая запись (notes.txt после SKILL.md) падает: копия обязана вернуться
	// к v1, а не остаться с новым SKILL.md под старым marker.
	oldWrite := skillCopyWrite
	t.Cleanup(func() { skillCopyWrite = oldWrite })
	calls := 0
	skillCopyWrite = func(path string, data []byte) error {
		calls++
		if calls == 2 {
			return errors.New("диск кончился")
		}
		return oldWrite(path, data)
	}
	third, logs := dirQuarantineManager(t, dirConfig(dir), setDir)
	res := listResult(t, skillsClient(t, third.Server()))

	entry := skillByURI(entriesFromSDK(res.Skills), uri)
	if entry == nil || entry.Frontmatter.Description() != "Alpha v2." {
		t.Fatalf("живой скилл пропал после ошибки копии: %+v", entry)
	}
	if !strings.Contains(logs.String(), "копия не обновлена") || !strings.Contains(logs.String(), "диск кончился") {
		t.Fatalf("ошибка записи не залогирована: %s", logs.String())
	}
	if marker := skillCopyMarkerAt(t, setDir, "tool", "alpha"); marker.Hash != v1Hash {
		t.Fatalf("marker %q, want прежний %q", marker.Hash, v1Hash)
	}
	if _, ok := third.loadCopy("tool", "alpha", v1Hash); !ok {
		t.Fatal("прежняя копия перестала читаться после отката")
	}
	if got := string(skillCopyRead(t, setDir, "tool", "alpha", skillFileName)); got != v1md {
		t.Fatalf("SKILL.md после отката = %d байт, want v1", len(got))
	}
	if got := string(skillCopyRead(t, setDir, "tool", "alpha", "notes.txt")); got != "notes v1\n" {
		t.Fatalf("notes.txt после отката = %q", got)
	}
}

// (M10) Оборванная запись dir-копии не оставляет сирот: файл, которого не было
// в прежней копии, удаляется вместе с откатом, marker и байты — прежние. Сбой
// инжектится на записи marker — после того как новый extra.txt уже лёг на
// диск; иначе ветка удаления сирот не выполняется и тест вакуумный.
func TestSkillCopyDirWriteFailureRemovesOrphans(t *testing.T) {
	resetDirSkillsCache()
	t.Cleanup(resetDirSkillsCache)
	dir := t.TempDir()
	v1md := skillMarkdownString("alpha", "Alpha v1.")
	writeSkill(t, dir, "alpha", v1md, map[string][]byte{"notes.txt": []byte("notes v1\n")})
	setDir := t.TempDir()
	key := toollock.Key("tool", "alpha")

	first, _ := dirQuarantineManager(t, dirConfig(dir), setDir)
	listSkills(t, skillsClient(t, first.Server()))
	v1Hash := skillCopyMarkerAt(t, setDir, "tool", "alpha").Hash

	writeSkill(t, dir, "alpha", skillMarkdownString("alpha", "Alpha v2."), map[string][]byte{
		"notes.txt": []byte("notes v2\n"),
		"extra.txt": []byte("extra\n"),
	})
	second, _ := dirQuarantineManager(t, dirConfig(dir), setDir)
	listSkills(t, skillsClient(t, second.Server()))
	approveSkill(t, second, key)

	oldWrite := skillCopyWrite
	t.Cleanup(func() { skillCopyWrite = oldWrite })
	sawExtra := false
	skillCopyWrite = func(path string, data []byte) error {
		if filepath.Base(path) == "alpha"+skillCopyMarkerExt {
			return errors.New("диск кончился")
		}
		if filepath.Base(path) == "extra.txt" {
			sawExtra = true
		}
		return oldWrite(path, data)
	}
	third, logs := dirQuarantineManager(t, dirConfig(dir), setDir)
	res := listResult(t, skillsClient(t, third.Server()))

	if !sawExtra {
		t.Fatal("extra.txt не записан до сбоя marker: ветка удаления сирот не проверена")
	}
	if entry := skillByURI(entriesFromSDK(res.Skills), "skill://mcprig/tool/alpha/SKILL.md"); entry == nil ||
		entry.Frontmatter.Description() != "Alpha v2." {
		t.Fatalf("живой скилл пропал после ошибки копии: %+v", entry)
	}
	if !strings.Contains(logs.String(), "копия не обновлена") || !strings.Contains(logs.String(), "диск кончился") {
		t.Fatalf("ошибка записи не залогирована: %s", logs.String())
	}
	orphan := filepath.Join(setDir, skillCopyDir, "tool", "alpha", "extra.txt")
	if _, err := os.Stat(orphan); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("файл оборванной копии extra.txt остался: %v", err)
	}
	if marker := skillCopyMarkerAt(t, setDir, "tool", "alpha"); marker.Hash != v1Hash {
		t.Fatalf("marker %q, want прежний %q", marker.Hash, v1Hash)
	}
	if _, ok := third.loadCopy("tool", "alpha", v1Hash); !ok {
		t.Fatal("прежняя копия перестала читаться после отката")
	}
	if got := string(skillCopyRead(t, setDir, "tool", "alpha", skillFileName)); got != v1md {
		t.Fatalf("SKILL.md после отката = %d байт, want v1", len(got))
	}
	if got := string(skillCopyRead(t, setDir, "tool", "alpha", "notes.txt")); got != "notes v1\n" {
		t.Fatalf("notes.txt после отката = %q", got)
	}
}

// (M11) Extension-писатель симметричен dir-писателю: ошибка посреди записи
// возвращает прежнюю одобренную копию, а marker остаётся от неё.
func TestSkillCopyExtensionWriteFailureRestoresPrevious(t *testing.T) {
	v1md := skillMarkdown("alpha", "Alpha v1.")
	v1man, v1files := fakeSkill(t, "skill://west/alpha", map[string][]byte{
		skillFileName: v1md,
		"notes.txt":   []byte("notes v1\n"),
	})
	v2md := skillMarkdown("alpha", "Alpha v2.")
	v2man, v2files := fakeSkill(t, "skill://west/alpha", map[string][]byte{
		skillFileName: v2md,
		"notes.txt":   []byte("notes v2\n"),
	})
	cfg := &config.Config{Servers: exposedSkills("west")}
	setDir := t.TempDir()
	key := toollock.Key("west", "alpha")

	m1, _ := skillCopySetup(t, cfg, setDir, map[string]*skillUpstream{"west": {
		pages: [][]downstream.SkillManifest{{v1man}}, files: v1files,
	}})
	listSkills(t, skillsClient(t, m1.Server()))
	marker := skillCopyMarkerAt(t, setDir, "west", "alpha")
	if marker.FullHash == "" {
		t.Fatal("extension-писатель не записал fullHash")
	}
	v1Hash := marker.Hash

	m2, _ := skillCopySetup(t, cfg, setDir, map[string]*skillUpstream{"west": {
		pages: [][]downstream.SkillManifest{{v2man}}, files: v2files,
	}})
	listSkills(t, skillsClient(t, m2.Server()))
	approveSkill(t, m2, key)

	oldWrite := skillCopyWrite
	t.Cleanup(func() { skillCopyWrite = oldWrite })
	skillCopyWrite = func(path string, data []byte) error {
		if filepath.Base(path) == "notes.txt" {
			return errors.New("диск кончился")
		}
		return oldWrite(path, data)
	}
	m3, logs := skillCopySetup(t, cfg, setDir, map[string]*skillUpstream{"west": {
		pages: [][]downstream.SkillManifest{{v2man}}, files: v2files,
	}})
	res := listResult(t, skillsClient(t, m3.Server()))

	if entry := skillByURI(entriesFromSDK(res.Skills), "skill://mcprig/west/alpha/SKILL.md"); entry == nil ||
		entry.Frontmatter.Description() != "Alpha v2." {
		t.Fatalf("живой скилл пропал после ошибки копии: %+v", entry)
	}
	if !strings.Contains(logs.String(), "копия не записана") || !strings.Contains(logs.String(), "диск кончился") {
		t.Fatalf("ошибка записи не залогирована: %s", logs.String())
	}
	if marker := skillCopyMarkerAt(t, setDir, "west", "alpha"); marker.Hash != v1Hash {
		t.Fatalf("marker %q, want прежний %q", marker.Hash, v1Hash)
	}
	if _, ok := m3.loadCopy("west", "alpha", v1Hash); !ok {
		t.Fatal("прежняя копия перестала читаться после отката")
	}
	if got := skillCopyRead(t, setDir, "west", "alpha", skillFileName); !bytes.Equal(got, v1md) {
		t.Fatalf("SKILL.md после отката = %d байт, want v1", len(got))
	}
	if got := string(skillCopyRead(t, setDir, "west", "alpha", "notes.txt")); got != "notes v1\n" {
		t.Fatalf("notes.txt после отката = %q", got)
	}
}

// (M12) Extension-писатель тоже не оставляет сирот: сбой записи marker после
// успешной записи нового extra.txt возвращает прежнюю копию, а нового файла
// под прежним marker не остаётся.
func TestSkillCopyExtensionMarkerFailureRemovesOrphans(t *testing.T) {
	v1md := skillMarkdown("alpha", "Alpha v1.")
	v1man, v1files := fakeSkill(t, "skill://west/alpha", map[string][]byte{
		skillFileName: v1md,
		"notes.txt":   []byte("notes v1\n"),
	})
	v2man, v2files := fakeSkill(t, "skill://west/alpha", map[string][]byte{
		skillFileName: skillMarkdown("alpha", "Alpha v2."),
		"notes.txt":   []byte("notes v2\n"),
		"extra.txt":   []byte("extra\n"),
	})
	cfg := &config.Config{Servers: exposedSkills("west")}
	setDir := t.TempDir()
	key := toollock.Key("west", "alpha")

	m1, _ := skillCopySetup(t, cfg, setDir, map[string]*skillUpstream{"west": {
		pages: [][]downstream.SkillManifest{{v1man}}, files: v1files,
	}})
	listSkills(t, skillsClient(t, m1.Server()))
	v1Hash := skillCopyMarkerAt(t, setDir, "west", "alpha").Hash

	m2, _ := skillCopySetup(t, cfg, setDir, map[string]*skillUpstream{"west": {
		pages: [][]downstream.SkillManifest{{v2man}}, files: v2files,
	}})
	listSkills(t, skillsClient(t, m2.Server()))
	approveSkill(t, m2, key)

	oldWrite := skillCopyWrite
	t.Cleanup(func() { skillCopyWrite = oldWrite })
	sawExtra := false
	skillCopyWrite = func(path string, data []byte) error {
		if filepath.Base(path) == "alpha"+skillCopyMarkerExt {
			return errors.New("диск кончился")
		}
		if filepath.Base(path) == "extra.txt" {
			sawExtra = true
		}
		return oldWrite(path, data)
	}
	m3, logs := skillCopySetup(t, cfg, setDir, map[string]*skillUpstream{"west": {
		pages: [][]downstream.SkillManifest{{v2man}}, files: v2files,
	}})
	res := listResult(t, skillsClient(t, m3.Server()))

	if !sawExtra {
		t.Fatal("extra.txt не записан до сбоя marker: ветка удаления сирот не проверена")
	}
	if entry := skillByURI(entriesFromSDK(res.Skills), "skill://mcprig/west/alpha/SKILL.md"); entry == nil ||
		entry.Frontmatter.Description() != "Alpha v2." {
		t.Fatalf("живой скилл пропал после ошибки копии: %+v", entry)
	}
	if !strings.Contains(logs.String(), "marker копии не записан") || !strings.Contains(logs.String(), "диск кончился") {
		t.Fatalf("ошибка записи marker не залогирована: %s", logs.String())
	}
	orphan := filepath.Join(setDir, skillCopyDir, "west", "alpha", "extra.txt")
	if _, err := os.Stat(orphan); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("файл оборванной копии extra.txt остался: %v", err)
	}
	if marker := skillCopyMarkerAt(t, setDir, "west", "alpha"); marker.Hash != v1Hash {
		t.Fatalf("marker %q, want прежний %q", marker.Hash, v1Hash)
	}
	if _, ok := m3.loadCopy("west", "alpha", v1Hash); !ok {
		t.Fatal("прежняя копия перестала читаться после отката")
	}
	if got := skillCopyRead(t, setDir, "west", "alpha", skillFileName); !bytes.Equal(got, v1md) {
		t.Fatalf("SKILL.md после отката = %d байт, want v1", len(got))
	}
	if got := string(skillCopyRead(t, setDir, "west", "alpha", "notes.txt")); got != "notes v1\n" {
		t.Fatalf("notes.txt после отката = %q", got)
	}
}
