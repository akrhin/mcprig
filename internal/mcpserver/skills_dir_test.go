package mcpserver

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	skillsdk "github.com/modelcontextprotocol/go-sdk/extensions/skills"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/downstream"
)

func writeSkill(t *testing.T, dir, name, body string, extra map[string][]byte) {
	t.Helper()
	skillDir := filepath.Join(dir, name)
	if err := os.MkdirAll(skillDir, 0o700); err != nil {
		t.Fatalf("mkdir %s: %v", skillDir, err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, skillFileName), []byte(body), 0o600); err != nil {
		t.Fatalf("write %s: %v", name, err)
	}
	for rel, data := range extra {
		path := filepath.Join(skillDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatalf("mkdir %s: %v", path, err)
		}
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatalf("write %s/%s: %v", name, rel, err)
		}
	}
}

// loadSkillsFromPath opens the directory's parent as an os.Root and reads the
// skill directory through LoadSkillsRoot with the same relative argument a set
// uses. It replaces the removed set-dir wrapper while keeping the open-root
// containment check in tests.
func loadSkillsFromPath(t *testing.T, dir string) ([]SkillSummary, []error) {
	t.Helper()
	root, err := os.OpenRoot(filepath.Dir(dir))
	if err != nil {
		return nil, []error{fmt.Errorf("каталог скиллов %s: %w", dir, err)}
	}
	defer root.Close()
	return LoadSkillsRoot(root, filepath.Base(dir))
}

func TestLoadSkillsRoot(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "skills")
	writeSkill(t, dir, "alpha", skillMarkdownString("alpha", "Alpha."), map[string][]byte{"notes.txt": []byte("notes\n")})
	writeSkill(t, dir, "broken", "---\nname: broken\ndescription: \"Broken\"\n---\n# broken\n", nil)
	if err := os.WriteFile(filepath.Join(dir, "broken", skillFileName), []byte("no frontmatter"), 0o600); err != nil {
		t.Fatal(err)
	}

	got, errs := loadSkillsFromPath(t, dir)
	if len(errs) != 0 {
		t.Fatalf("LoadSkillsRoot errors: %v", errs)
	}
	if len(got) != 2 {
		t.Fatalf("summaries = %+v, want two entries (valid and broken)", got)
	}
	if got[0].Name != "alpha" || got[0].Error != "" || got[0].Resources != 2 || got[0].Size == 0 {
		t.Fatalf("alpha summary = %+v", got[0])
	}
	if got[0].URI != "skill://mcprig/alpha/SKILL.md" {
		t.Fatalf("alpha uri = %q", got[0].URI)
	}
	if got[1].Name != "broken" || !strings.Contains(got[1].Error, "SKILL.md") {
		t.Fatalf("broken summary = %+v, want an inline error", got[1])
	}

	// Пустой каталог — «нет скиллов», а не ошибка.
	empty := filepath.Join(t.TempDir(), "skills")
	if err := os.MkdirAll(empty, 0o700); err != nil {
		t.Fatal(err)
	}
	if list, errs := loadSkillsFromPath(t, empty); len(list) != 0 || len(errs) != 0 {
		t.Fatalf("empty dir = %+v / %v", list, errs)
	}
	// Отсутствующий каталог — тоже «нет скиллов»: runtime и панель уже считают
	// его пустотой, и ошибка здесь рисовала бы красный баннер на ровном месте.
	if list, errs := loadSkillsFromPath(t, filepath.Join(t.TempDir(), "missing")); len(list) != 0 || len(errs) != 0 {
		t.Fatalf("missing dir = %+v / %v", list, errs)
	}
	// Настоящая ошибка (родитель — файл, а не каталог) остаётся ошибкой с
	// путём; сбой структурный, поэтому проверка идёт и под root.
	t.Run("unreadable dir", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("os.Root.FS maps a file parent to fs.ErrNotExist on Windows")
		}
		base := t.TempDir()
		blocker := filepath.Join(base, "blocker")
		if err := os.WriteFile(blocker, []byte("not a directory"), 0o600); err != nil {
			t.Fatal(err)
		}
		root, err := os.OpenRoot(base)
		if err != nil {
			t.Fatal(err)
		}
		defer root.Close()
		_, errs := LoadSkillsRoot(root, "blocker/skills")
		if len(errs) == 0 {
			t.Fatal("path with a file parent must stay an error")
		}
		if !strings.Contains(errs[0].Error(), "blocker/skills") {
			t.Fatalf("ошибка не назвала путь: %v", errs[0])
		}
	})
}

// LoadSkillsRoot читает каталог через уже открытый root: вложенный симлинк
// наружу отклоняется тем же os.Root, а обычный каталог даёт те же сводки;
// отсутствующий каталог — пусто, не ошибка.
func TestLoadSkillsRootThroughOpenRoot(t *testing.T) {
	setDir := t.TempDir()
	writeSkill(t, filepath.Join(setDir, "own", "skills"), "alpha",
		skillMarkdownString("alpha", "Alpha."), nil)
	root, err := os.OpenRoot(setDir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()

	got, errs := LoadSkillsRoot(root, "own/skills")
	if len(errs) != 0 || len(got) != 1 || got[0].Name != "alpha" || got[0].Error != "" {
		t.Fatalf("LoadSkillsRoot = %+v / %v", got, errs)
	}
	if list, errs := LoadSkillsRoot(root, "missing/skills"); len(list) != 0 || len(errs) != 0 {
		t.Fatalf("missing = %+v / %v", list, errs)
	}

	outside := t.TempDir()
	writeSkill(t, filepath.Join(outside, "skills"), "escaped",
		skillMarkdownString("escaped", "Outside."), nil)
	linkSet := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(linkSet, "own")); err != nil {
		t.Skipf("симлинки недоступны: %v", err)
	}
	linkRoot, err := os.OpenRoot(linkSet)
	if err != nil {
		t.Fatal(err)
	}
	defer linkRoot.Close()
	list, errs := LoadSkillsRoot(linkRoot, "own/skills")
	if len(errs) == 0 {
		t.Fatalf("симлинк наружу принят: %+v", list)
	}
	for _, s := range list {
		if s.Name == "escaped" && s.Error == "" {
			t.Fatalf("скилл из-за пределов root отдан валидным: %+v", s)
		}
	}
}

func skillMarkdownString(name, desc string) string {
	return "---\nname: " + name + "\ndescription: \"" + desc + "\"\n---\n# " + name + "\n"
}

// Данные из каталога набора заменяют встроенный скилл с тем же именем, новые
// добавляются, порядок — по имени.
func TestSkillsDataDirOverridesEmbedded(t *testing.T) {
	embedded := embeddedSkills()
	var embeddedDesc string
	for _, entry := range embedded {
		if entry.Frontmatter.Name() == "mcprig-usage" {
			embeddedDesc = entry.Frontmatter.Description()
		}
	}
	if embeddedDesc == "" {
		t.Fatalf("встроенного mcprig-usage нет: %+v", embedded)
	}
	dir := t.TempDir()
	writeSkill(t, filepath.Join(dir, "skills"), "mcprig-usage",
		skillMarkdownString("mcprig-usage", "Overridden by the set."), nil)
	writeSkill(t, filepath.Join(dir, "skills"), "zz-new",
		skillMarkdownString("zz-new", "New skill."), nil)

	m := New(&config.Config{}, "test", nil)
	t.Cleanup(func() { _ = m.Close() })
	m.SetDir = dir
	entries := m.mergeSkills(nil)
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Frontmatter.Name())
	}
	if strings.Join(names, ",") != "mcprig-usage,zz-new" {
		t.Fatalf("merged names = %v, want mcprig-usage,zz-new", names)
	}
	if entries[0].Frontmatter.Description() != "Overridden by the set." ||
		entries[0].Frontmatter.Description() == embeddedDesc {
		t.Fatalf("embedded skill did not get overridden: %+v", entries[0])
	}
}

func TestSkillsReloadAddsAndRemoves(t *testing.T) {
	setDir := t.TempDir()
	skills := filepath.Join(setDir, "skills")
	writeSkill(t, skills, "alpha", skillMarkdownString("alpha", "First alpha."),
		map[string][]byte{"notes.txt": []byte("first notes")})

	m := New(&config.Config{}, "test", nil)
	t.Cleanup(func() { _ = m.Close() })
	m.SetDir = setDir
	cs := skillsClient(t, m.Server())

	alphaURI := "skill://mcprig/alpha/SKILL.md"
	notesURI := "skill://mcprig/alpha/notes.txt"
	if !hasSkill(t, cs, alphaURI) {
		t.Fatal("alpha is not served before reload")
	}
	if body := readText(t, cs, notesURI); body != "first notes" {
		t.Fatalf("notes before reload = %q", body)
	}

	// Меняем alpha и добавляем beta: замена ресурса и новая регистрация.
	writeSkill(t, skills, "alpha", skillMarkdownString("alpha", "Second alpha."),
		map[string][]byte{"notes.txt": []byte("second notes")})
	writeSkill(t, skills, "beta", skillMarkdownString("beta", "Beta."), nil)
	if res := m.Reload(&config.Config{}); res.Err != "" {
		t.Fatalf("Reload: %+v", res)
	}
	if !hasSkill(t, cs, "skill://mcprig/beta/SKILL.md") {
		t.Fatal("beta is not served after reload")
	}
	if body := readText(t, cs, notesURI); body != "second notes" {
		t.Fatalf("notes after reload = %q", body)
	}

	// Удаляем alpha: её ресурсы обязаны исчезнуть с сервера.
	if err := os.RemoveAll(filepath.Join(skills, "alpha")); err != nil {
		t.Fatal(err)
	}
	if res := m.Reload(&config.Config{}); res.Err != "" {
		t.Fatalf("Reload: %+v", res)
	}
	if hasSkill(t, cs, alphaURI) {
		t.Fatal("alpha is still listed after removal")
	}
	if _, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: notesURI}); err == nil {
		t.Fatal("removed resource is still readable")
	}

	// Выключенный блок: только встроенные скиллы, ресурсы каталога сняты.
	off := false
	res := m.Reload(&config.Config{Skills: &config.Skills{Enabled: &off}})
	if res.Err != "" {
		t.Fatalf("Reload(off): %+v", res)
	}
	if hasSkill(t, cs, "skill://mcprig/beta/SKILL.md") {
		t.Fatal("data-dir skill is served with skills disabled")
	}
	if _, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: "skill://mcprig/beta/SKILL.md"}); err == nil {
		t.Fatal("data-dir resource is still readable with skills disabled")
	}
	if !hasSkill(t, cs, "skill://mcprig/mcprig-usage/SKILL.md") {
		t.Fatal("embedded skill vanished with data-dir skills disabled")
	}
	if !slices.Contains(res.Applied, "skills") {
		t.Fatalf("Reload не отметил изменение skills в Applied: %v", res.Applied)
	}
}

// Смена набора скиллов на диске должна доходить до клиента уведомлением
// resources/list_changed: клиент opencode без него держит старый каталог.
func TestSkillsReloadNotifiesListChanged(t *testing.T) {
	setDir := t.TempDir()
	skills := filepath.Join(setDir, "skills")
	writeSkill(t, skills, "alpha", skillMarkdownString("alpha", "Alpha."), nil)

	m := New(&config.Config{}, "test", nil)
	t.Cleanup(func() { _ = m.Close() })
	m.SetDir = setDir

	s := m.Server()
	cs, changed := skillsClientNotify(t, s)

	if caps := cs.InitializeResult().Capabilities; caps == nil || caps.Resources == nil || !caps.Resources.ListChanged {
		t.Fatalf("resources.listChanged не объявлен: %+v", caps)
	}

	writeSkill(t, skills, "beta", skillMarkdownString("beta", "Beta."), nil)
	if res := m.Reload(&config.Config{}); res.Err != "" {
		t.Fatalf("Reload: %+v", res)
	}
	select {
	case <-changed:
	case <-time.After(3 * time.Second):
		t.Fatal("клиент не получил notifications/resources/list_changed за 3 с")
	}
}

// Symlink вместо каталога скиллов не должен выводить чтение за пределы набора:
// os.Root отказывает, и наружу не уходит ни один скилл.
func TestSkillsDirSymlinkEscapeRejected(t *testing.T) {
	outside := t.TempDir()
	writeSkill(t, outside, "alpha", skillMarkdownString("alpha", "Outside."), nil)

	setDir := t.TempDir()
	link := filepath.Join(setDir, "skills")
	symlinkOrSkip(t, outside, link)

	summaries, errs := loadSkillsFromPath(t, link)
	if len(errs) == 0 {
		t.Fatalf("симлинк за пределы набора принят: %+v", summaries)
	}
	for _, s := range summaries {
		if s.Name == "alpha" && s.Error == "" {
			t.Fatalf("скилл из-за пределов набора отдан валидным: %+v", s)
		}
	}

	m := New(&config.Config{}, "test", nil)
	t.Cleanup(func() { _ = m.Close() })
	m.SetDir = setDir
	for _, entry := range m.mergeSkills(nil) {
		if entry.Frontmatter.Name() == "alpha" {
			t.Fatal("mergeSkills прочитал скилл через симлинк за пределы набора")
		}
	}
}

// Reload до Server() не паникует: снимок меняется, регистраций ещё нет, а
// первый Server() строит ресурсы уже из нового снимка — включая сами байты,
// а не только запись в skills/list.
func TestSkillsReloadBeforeServer(t *testing.T) {
	setDir := t.TempDir()
	body := skillMarkdownString("alpha", "Alpha.")
	writeSkill(t, filepath.Join(setDir, "skills"), "alpha", body, nil)

	m := New(&config.Config{}, "test", nil)
	t.Cleanup(func() { _ = m.Close() })
	m.SetDir = setDir
	if res := m.Reload(&config.Config{}); res.Err != "" {
		t.Fatalf("Reload: %+v", res)
	}
	cs := skillsClient(t, m.Server())
	uri := "skill://mcprig/alpha/SKILL.md"
	if !hasSkill(t, cs, uri) {
		t.Fatal("скилл из каталога не зарегистрирован после Reload до Server()")
	}
	lr, err := cs.ListResources(context.Background(), nil)
	if err != nil {
		t.Fatalf("resources/list: %v", err)
	}
	found := false
	for _, r := range lr.Resources {
		if r.URI == uri {
			found = true
		}
	}
	if !found {
		t.Fatalf("ресурса %s нет в resources/list после Server()", uri)
	}
	if got := readText(t, cs, uri); got != body {
		t.Fatalf("SKILL.md после Server() = %q, want %q", got, body)
	}
}

// Читатели (skills/list, skills/get, resources/read) работают одновременно с
// Reload, который добавляет, удаляет и заменяет скилл: под -race ловится гонка
// снимка и регистраций, сверка digest — битые или чужие байты.
func TestSkillsConcurrentReloadReads(t *testing.T) {
	setDir := t.TempDir()
	skills := filepath.Join(setDir, "skills")
	v1 := skillMarkdownString("alpha", "Alpha one.")
	v2 := skillMarkdownString("alpha", "Alpha two.")
	notesOne := []byte("notes one")
	notesTwo := []byte("notes two")
	betaMD := skillMarkdownString("beta", "Beta.")
	writeSkill(t, skills, "alpha", v1, map[string][]byte{"notes.txt": notesOne})

	m := New(&config.Config{}, "test", nil)
	t.Cleanup(func() { _ = m.Close() })
	m.SetDir = setDir
	cs := skillsClient(t, m.Server())

	alphaPrefix := "skill://mcprig/alpha/"
	allowed := map[string]map[string]bool{}
	allow := func(uri string, data []byte) {
		if allowed[uri] == nil {
			allowed[uri] = map[string]bool{}
		}
		allowed[uri][skillDigest(data)] = true
	}
	allow(alphaPrefix+skillFileName, []byte(v1))
	allow(alphaPrefix+skillFileName, []byte(v2))
	allow(alphaPrefix+"notes.txt", notesOne)
	allow(alphaPrefix+"notes.txt", notesTwo)
	allow("skill://mcprig/beta/"+skillFileName, []byte(betaMD))
	for _, entry := range embeddedSkills() {
		prefix := "skill://" + skillServerID + "/" + entry.Frontmatter.Name() + "/"
		for _, r := range entry.Resources {
			allow(r.URI, entry.files[strings.TrimPrefix(r.URI, prefix)])
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var wg sync.WaitGroup
	readErrs := make(chan error, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(seed int) {
			defer wg.Done()
			for n := 0; ; n++ {
				if ctx.Err() != nil {
					return
				}
				list, err := skillsdk.ListPage(ctx, cs, nil, nil)
				if err != nil {
					if ctx.Err() == nil {
						readErrs <- fmt.Errorf("skills/list: %w", err)
					}
					return
				}
				if len(list.Skills) == 0 {
					readErrs <- fmt.Errorf("skills/list пуст")
					return
				}
				// beta писатель добавляет и убирает — get по ней гонял бы
				// штатное «unknown»; alpha и встроенные живут всегда.
				candidates := make([]skillEntry, 0, len(list.Skills))
				for _, e := range list.Skills {
					if e.Frontmatter.Name() != "beta" {
						candidates = append(candidates, entryFromSDK(e))
					}
				}
				if len(candidates) == 0 {
					readErrs <- fmt.Errorf("skills/list без постоянных скиллов")
					return
				}
				entry := candidates[(seed+n)%len(candidates)]
				if _, err := skillsdk.Get(ctx, cs, &skillsdk.GetSkillParams{URI: entry.URI}); err != nil {
					if ctx.Err() != nil {
						return
					}
					readErrs <- fmt.Errorf("skills/get %s: %w", entry.URI, err)
					return
				}
				rr, err := cs.ReadResource(ctx, &mcp.ReadResourceParams{URI: entry.URI})
				if err != nil {
					if ctx.Err() != nil {
						return
					}
					continue // ресурс могли снять или заменить между list и read
				}
				if len(rr.Contents) != 1 {
					readErrs <- fmt.Errorf("read %s: %d contents", entry.URI, len(rr.Contents))
					return
				}
				c := rr.Contents[0]
				if c.Blob != nil && c.Text != "" {
					readErrs <- fmt.Errorf("read %s: и text, и blob", entry.URI)
					return
				}
				raw := c.Blob
				if raw == nil {
					raw = []byte(c.Text)
				}
				if !allowed[entry.URI][skillDigest(raw)] {
					readErrs <- fmt.Errorf("read %s: байты не из известных версий", entry.URI)
					return
				}
			}
		}(i)
	}

	var writeErr error
	for i := 0; i < 25 && writeErr == nil; i++ {
		body, notes := v1, notesOne
		if i%2 == 1 {
			body, notes = v2, notesTwo
		}
		writeSkill(t, skills, "alpha", body, map[string][]byte{"notes.txt": notes})
		if i%2 == 0 {
			writeSkill(t, skills, "beta", betaMD, nil)
		} else if err := os.RemoveAll(filepath.Join(skills, "beta")); err != nil {
			writeErr = err
			break
		}
		if res := m.Reload(&config.Config{}); res.Err != "" {
			writeErr = fmt.Errorf("Reload: %s", res.Err)
		}
	}
	cancel()
	wg.Wait()
	close(readErrs)
	if writeErr != nil {
		t.Fatal(writeErr)
	}
	for err := range readErrs {
		t.Fatal(err)
	}
}

func hasSkill(t *testing.T, cs *mcp.ClientSession, uri string) bool {
	t.Helper()
	for _, entry := range listSkills(t, cs) {
		if entry.URI == uri {
			return true
		}
	}
	return false
}

func readText(t *testing.T, cs *mcp.ClientSession, uri string) string {
	t.Helper()
	res, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: uri})
	if err != nil {
		t.Fatalf("read %s: %v", uri, err)
	}
	if len(res.Contents) != 1 || res.Contents[0].Blob != nil {
		t.Fatalf("read %s = %+v, want one text content", uri, res.Contents)
	}
	return res.Contents[0].Text
}

func TestSkillsBinaryResourceIsBlob(t *testing.T) {
	raw := []byte{0xff, 0xfe, 0x00, 'a', 0x80}
	// Настоящая сигнатура PNG: клиент opencode выбирает ветку по наличию
	// text, а формат берёт из mimeType.
	png := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01")
	fsys := fstest.MapFS{
		"skills/alpha/" + skillFileName: {Data: []byte(skillMarkdownString("alpha", "Binary."))},
		"skills/alpha/blob.bin":         {Data: raw},
		"skills/alpha/logo.png":         {Data: png},
	}
	entries, errs := loadSkills(fsys, "skills")
	if len(errs) != 0 {
		t.Fatalf("loadSkills: %v", errs)
	}
	manifests := make(map[string]downstream.SkillResourceRef)
	for _, res := range entries[0].Resources {
		manifests[res.URI] = res
	}
	s := mcp.NewServer(&mcp.Implementation{Name: "mcprig", Version: "test"}, nil)
	addSkillsToServer(s, entries)
	cs := skillsClient(t, s)

	read := func(uri string) *mcp.ResourceContents {
		t.Helper()
		res, err := cs.ReadResource(context.Background(), &mcp.ReadResourceParams{URI: uri})
		if err != nil {
			t.Fatalf("read %s: %v", uri, err)
		}
		if len(res.Contents) != 1 {
			t.Fatalf("%s contents = %d", uri, len(res.Contents))
		}
		return res.Contents[0]
	}

	content := read("skill://mcprig/alpha/blob.bin")
	if !bytes.Equal(content.Blob, raw) {
		t.Fatalf("blob = %v, want raw bytes %v", content.Blob, raw)
	}
	if content.Text != "" {
		t.Fatalf("binary resource has text: %q", content.Text)
	}

	// PNG: Blob без Text, MIME по расширению, digest — по декодированным байтам.
	content = read("skill://mcprig/alpha/logo.png")
	if content.Text != "" {
		t.Fatalf("png answers with text: %q", content.Text)
	}
	if !bytes.Equal(content.Blob, png) {
		t.Fatalf("png blob = %v, want %v", content.Blob, png)
	}
	if content.MIMEType != "image/png" {
		t.Fatalf("png mimeType = %q, want image/png", content.MIMEType)
	}
	manifest := manifests["skill://mcprig/alpha/logo.png"]
	if manifest.Size != len(content.Blob) || manifest.Digest != skillDigest(content.Blob) {
		t.Fatalf("png manifest = %+v does not match decoded bytes", manifest)
	}
	if content.Blob != nil && content.Text != "" {
		t.Fatal("contents carries both text and blob")
	}
}

func TestSkillsInvalidUTF8SkillMDRejected(t *testing.T) {
	body := append([]byte("---\nname: alpha\ndescription: \"Alpha.\"\n---\n# alpha\n"), 0xff)
	e := newSkillEntry(t, "alpha", map[string][]byte{skillFileName: body})
	err := validateSkillEntry(e, "alpha")
	if err == nil || !strings.Contains(err.Error(), "UTF-8") {
		t.Fatalf("невалидный UTF-8 в SKILL.md принят: %v", err)
	}

	fsys := fstest.MapFS{"skills/alpha/" + skillFileName: {Data: body}}
	entries, errs := loadSkills(fsys, "skills")
	if len(entries) != 0 || len(errs) != 1 || !strings.Contains(errs[0].Error(), "UTF-8") {
		t.Fatalf("загрузчик: entries=%d errs=%v", len(entries), errs)
	}
}

func TestSkillsLimitsBoundary(t *testing.T) {
	files := func(n int) map[string][]byte {
		out := map[string][]byte{skillFileName: []byte(skillMarkdownString("alpha", "Limit."))}
		for i := 0; i < n; i++ {
			out[fmtFileName(i)] = []byte{}
		}
		return out
	}
	if err := validateSkillEntry(newSkillEntry(t, "alpha", files(skillMaxResources-1)), "alpha"); err != nil {
		t.Fatalf("exactly %d resources rejected: %v", skillMaxResources, err)
	}
	err := validateSkillEntry(newSkillEntry(t, "alpha", files(skillMaxResources)), "alpha")
	if err == nil || !strings.Contains(err.Error(), "resources count") {
		t.Fatalf("513 resources accepted: %v", err)
	}

	// Тот же предел обязан срабатывать в readSkill до чтения файлов.
	fsys := func(n int) fstest.MapFS {
		out := fstest.MapFS{
			"skills/alpha/" + skillFileName: {Data: []byte(skillMarkdownString("alpha", "Limit."))},
		}
		for i := 0; i < n; i++ {
			out["skills/alpha/"+fmtFileName(i)] = &fstest.MapFile{}
		}
		return out
	}
	if _, errs := loadSkills(fsys(skillMaxResources-1), "skills"); len(errs) != 0 {
		t.Fatalf("readSkill: exactly %d resources rejected: %v", skillMaxResources, errs)
	}
	if _, errs := loadSkills(fsys(skillMaxResources), "skills"); len(errs) == 0 ||
		!strings.Contains(errs[0].Error(), "resources count") {
		t.Fatalf("readSkill: 513 resources accepted: %v", errs)
	}

	// Описание считается в рунах: 1024 многобайтных руны проходят, 1025 — нет.
	// SKILL.md строится из того же значения, поэтому frontmatter совпадает.
	desc := strings.Repeat("я", skillMaxDescLen)
	if err := validateSkillEntry(newSkillEntry(t, "alpha", map[string][]byte{
		skillFileName: []byte(skillMarkdownString("alpha", desc)),
	}), "alpha"); err != nil {
		t.Fatalf("description of exactly %d runes rejected: %v", skillMaxDescLen, err)
	}
	err = validateSkillEntry(newSkillEntry(t, "alpha", map[string][]byte{
		skillFileName: []byte(skillMarkdownString("alpha", desc+"я")),
	}), "alpha")
	if err == nil || !strings.Contains(err.Error(), "description length") {
		t.Fatalf("%d-rune description accepted: %v", skillMaxDescLen+1, err)
	}

	// Суммарный размер: ровно лимит проходит, лишний байт — нет. Не-SKILL.md
	// validate не перечитывает, поэтому добиваем сумму синтетическим ресурсом.
	md := []byte(skillMarkdownString("alpha", "Limit."))
	entry := newSkillEntry(t, "alpha", map[string][]byte{skillFileName: md})
	entry.Resources = append(entry.Resources, downstream.SkillResourceRef{
		URI:    "skill://mcprig/alpha/filler.bin",
		Digest: "sha256:" + strings.Repeat("0", 64),
		Size:   skillMaxTotalSize - len(md),
	})
	if err := validateSkillEntry(entry, "alpha"); err != nil {
		t.Fatalf("total of exactly %d bytes rejected: %v", skillMaxTotalSize, err)
	}
	entry.Resources[len(entry.Resources)-1].Size++
	err = validateSkillEntry(entry, "alpha")
	if err == nil || !strings.Contains(err.Error(), "total") {
		t.Fatalf("total over %d bytes accepted: %v", skillMaxTotalSize, err)
	}
}

func fmtFileName(i int) string {
	return "f" + strconv.Itoa(i) + ".txt"
}

func TestSkillDirPathRejectsEscape(t *testing.T) {
	base := t.TempDir()
	bad := []string{
		".", "..", "../x", "/abs", `a\b`, "./skills", "a/../b", "skills/", "skills//x",
		"a\x00b", strings.Repeat("a", 4097),
		"skills-downstream", "skills-downstream/x",
		"skills.lock.json", "skills.lock.json/x",
	}
	for _, dir := range bad {
		if _, err := skillDirPath(base, dir); err == nil {
			t.Errorf("skillDirPath(%q) accepted an escaping path", dir)
		} else if !strings.Contains(err.Error(), "skills.dir") {
			t.Errorf("skillDirPath(%q): ошибка без skills.dir: %v", dir, err)
		}
	}
	if got, err := skillDirPath(base, ""); err != nil || got != filepath.Join(base, "skills") {
		t.Fatalf("default = %q, %v", got, err)
	}
	if got, err := skillDirPath(base, "custom/dir"); err != nil || got != filepath.Join(base, "custom", "dir") {
		t.Fatalf("nested dir = %q, %v", got, err)
	}
	if got, err := skillDirPath(base, "own/skills"); err != nil || got != filepath.Join(base, "own", "skills") {
		t.Fatalf("own/skills = %q, %v", got, err)
	}
}

// mergeSkills goes through skillDirPath: an absolute or forbidden set dir must
// not load skills from the set's skills tree.
func TestMergeSkillsRejectsAbsoluteAndSharedDirRules(t *testing.T) {
	setDir := t.TempDir()
	writeSkill(t, filepath.Join(setDir, "skills"), "alpha", skillMarkdownString("alpha", "Alpha."), nil)
	writeSkill(t, filepath.Join(setDir, "skills-downstream", "x"), "alpha", skillMarkdownString("alpha", "Alpha."), nil)
	abs := t.TempDir()
	writeSkill(t, abs, "alpha", skillMarkdownString("alpha", "Alpha."), nil)

	m := New(&config.Config{}, "test", nil)
	t.Cleanup(func() { _ = m.Close() })
	m.SetDir = setDir

	embedded := len(embeddedSkills())
	bad := []string{
		abs, ".", "../x", "a/../b", "./skills", "skills/", `a\b`,
		"skills-downstream/x", "skills-downstream", "skills.lock.json/x", "skills.lock.json",
		"a\x00b", strings.Repeat("a", 4097),
	}
	for _, dir := range bad {
		if entries := m.mergeSkills(&config.Skills{Dir: dir}); len(entries) != embedded {
			t.Errorf("mergeSkills(dir=%q) loaded %d entries, want only %d embedded", dir, len(entries), embedded)
		}
	}
	if entries := m.mergeSkills(nil); len(entries) <= embedded {
		t.Fatalf("mergeSkills(nil) loaded %d entries, want default skills dir", len(entries))
	}
	writeSkill(t, filepath.Join(setDir, "own", "skills"), "beta", skillMarkdownString("beta", "Beta."), nil)
	if entries := m.mergeSkills(&config.Skills{Dir: "own/skills"}); len(entries) != embedded+1 {
		t.Fatalf("mergeSkills(own/skills) loaded %d entries, want %d", len(entries), embedded+1)
	}
}

func TestSkillsTraversalDot(t *testing.T) {
	e := newSkillEntry(t, "alpha", map[string][]byte{
		skillFileName: []byte(skillMarkdownString("alpha", "Traversal.")),
	})
	e.Resources[0].URI = "skill://mcprig/alpha/."
	if err := validateSkillEntry(e, "alpha"); err == nil || !strings.Contains(err.Error(), "outside") {
		t.Fatalf("resource uri %q accepted: %v", e.Resources[0].URI, err)
	}
}
