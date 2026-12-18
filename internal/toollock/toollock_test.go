package toollock

// Файл пишут два процесса — прокси набора и панель, — поэтому запись идёт
// через Update под flock: без него поздняя правка затирала чужое одобрение.

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/akrhin/mcprig/internal/atomicfile"
)

func testPath(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "tools.lock.json")
}

// Два одобрения разных инструментов одновременно: обе записи на месте.
func TestUpdateSerialisesParallelApprovals(t *testing.T) {
	path := testPath(t)
	if err := Write(path, File{Tools: map[string]Entry{
		"a/x": {Hash: "old-a", Seen: "new-a", ApprovedAt: "2026-11-15T00:00:00Z", ApprovedBy: "auto"},
		"b/y": {Hash: "old-b", Seen: "new-b", ApprovedAt: "2026-11-15T00:00:00Z", ApprovedBy: "auto"},
	}}); err != nil {
		t.Fatalf("подготовка: %v", err)
	}

	var wg sync.WaitGroup
	for _, key := range []string{"a/x", "b/y"} {
		wg.Add(1)
		go func(key string) {
			defer wg.Done()
			err := Update(path, func(f *File) bool {
				approved, ok := Approve(f.Tools[key], "panel", "2026-11-15T00:00:01Z")
				if !ok {
					return false
				}
				f.Tools[key] = approved
				return true
			})
			if err != nil {
				t.Errorf("одобрение %s: %v", key, err)
			}
		}(key)
	}
	wg.Wait()

	got := Read(path).Tools
	for key, want := range map[string]string{"a/x": "new-a", "b/y": "new-b"} {
		if got[key].Hash != want || got[key].Seen != "" {
			t.Fatalf("%s: одобрение потеряно: %+v", key, got[key])
		}
	}
}

// Update без изменений файл не трогает: лишняя запись — лишний шанс затереть
// чужую правку.
func TestUpdateWithoutChangeWritesNothing(t *testing.T) {
	path := testPath(t)
	if err := Write(path, File{Tools: map[string]Entry{
		"a/x": {Hash: "h", ApprovedAt: "2026-11-15T00:00:00Z", ApprovedBy: "auto"},
	}}); err != nil {
		t.Fatalf("подготовка: %v", err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := Update(path, func(*File) bool { return false }); err != nil {
		t.Fatalf("Update: %v", err)
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !after.ModTime().Equal(before.ModTime()) {
		t.Fatal("файл перезаписан без изменений")
	}
}

// Битый файл — ошибка, а не пустые одобрения: иначе Update одобрил бы всё
// заново как новое, и карантин снялся бы сам.
func TestUpdateRefusesCorruptFile(t *testing.T) {
	path := testPath(t)
	const garbage = "{не json"
	if err := os.WriteFile(path, []byte(garbage), 0o600); err != nil {
		t.Fatalf("подготовка: %v", err)
	}
	called := false
	err := Update(path, func(*File) bool {
		called = true
		return true
	})
	if err == nil {
		t.Fatal("битый файл принят за пустой")
	}
	if called {
		t.Fatal("правка вызвана на неразобранном файле")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("файл: %v", err)
	}
	if string(raw) != garbage {
		t.Fatalf("битый файл переписан: %q", raw)
	}
}

// Отсутствующий файл — обычный старт набора: правка применяется и создаёт его.
func TestUpdateCreatesMissingFile(t *testing.T) {
	path := testPath(t)
	err := Update(path, func(f *File) bool {
		f.Tools["a/x"] = Entry{Hash: "h", ApprovedAt: "2026-11-15T00:00:00Z", ApprovedBy: "auto"}
		return true
	})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if _, ok := Read(path).Tools["a/x"]; !ok {
		t.Fatal("запись не создана")
	}
}

func skillsTestPath(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "skills.lock.json")
}

// skillsTestSkill — манифест в том виде, в каком его хэширует карантин:
// name и description продублированы в frontmatter, как их заполняет lockSkill.
func skillsTestSkill(uri, name, desc string, res ...SkillResource) Skill {
	return Skill{
		URI: uri, Name: name, Description: desc,
		Frontmatter: map[string]any{"name": name, "description": desc},
		Resources:   res,
	}
}

func TestSkillsPath(t *testing.T) {
	got := SkillsPath("/data", "main")
	want := filepath.Join("/data", "sets", "main", "skills.lock.json")
	if got != want {
		t.Fatalf("SkillsPath: %q, ждали %q", got, want)
	}
}

func TestPhase2ToollockPathValidation(t *testing.T) {
	for _, id := range []string{"../x", "a/b", ".", "..", ""} {
		if got := Path("/data", id); got != "" {
			t.Fatalf("Path(/data, %q) = %q, ждали пустой путь", id, got)
		}
		if got := SkillsPath("/data", id); got != "" {
			t.Fatalf("SkillsPath(/data, %q) = %q, ждали пустой путь", id, got)
		}
	}
	if got := Path("", "main"); got != "" {
		t.Fatalf("Path с пустым dataDir = %q, ждали пустой путь", got)
	}
}

func TestPhase2ToollockRejectsEmptyPath(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	if err := Update("", func(*File) bool { return true }); err == nil {
		t.Fatal("Update с пустым путём должен вернуть ошибку")
	}
	if err := UpdateSkills("", func(*SkillFile) bool { return true }); err == nil {
		t.Fatal("UpdateSkills с пустым путём должен вернуть ошибку")
	}
	if err := Write("", File{}); err == nil {
		t.Fatal("Write с пустым путём должен вернуть ошибку")
	}
	if _, err := os.Stat(filepath.Join(dir, ".lock")); !os.IsNotExist(err) {
		t.Fatalf("файл .lock в текущем каталоге не должен появиться: %v", err)
	}
}

func TestPhase2ToollockLogsStripControlChars(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX-only: перевод строки в имени файла запрещён Windows")
	}
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })

	// Read: ошибка чтения файла с переводом строки в пути.
	dir := filepath.Join(t.TempDir(), "data\nFAKE")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	Read(dir) // каталог вместо файла: read ... is a directory с путём в err
	logged := buf.String()
	if !strings.Contains(logged, "tools.lock.json не прочитан") ||
		!strings.Contains(logged, "dataFAKE") || strings.Contains(logged, `data\nFAKE`) {
		t.Fatalf("Read: в журнале сырой перевод строки или нет причины: %q", logged)
	}

	// writeDoc: committed-ошибка с переводом строки в тексте.
	buf.Reset()
	prev := writeAtomic
	writeAtomic = func(path string, body []byte) error {
		return &atomicfile.CommittedError{Err: errors.New("injected\nFAKE")}
	}
	t.Cleanup(func() { writeAtomic = prev })
	if err := Write(filepath.Join(t.TempDir(), "tools.lock.json"), File{}); err != nil {
		t.Fatalf("Write: %v", err)
	}
	logged = buf.String()
	if !strings.Contains(logged, "durability не подтверждена") ||
		!strings.Contains(logged, "injectedFAKE") || strings.Contains(logged, `injected\nFAKE`) {
		t.Fatalf("writeDoc: в журнале сырой перевод строки или нет причины: %q", logged)
	}
}

// Порядок ресурсов в манифесте ничего не значит: перестановка не должна
// требовать одобрения.
func TestSkillHashIgnoresResourceOrder(t *testing.T) {
	a := SkillResource{URI: "skill://x/a/SKILL.md", Digest: "d1", Size: 1}
	b := SkillResource{URI: "skill://x/a/notes.md", Digest: "d2", Size: 2}
	one := skillsTestSkill("skill://x/a/SKILL.md", "a", "desc", a, b)
	two := skillsTestSkill("skill://x/a/SKILL.md", "a", "desc", b, a)
	if SkillHash(one) == "" {
		t.Fatal("пустой хэш")
	}
	if SkillHash(one) != SkillHash(two) {
		t.Fatal("перестановка ресурсов изменила хэш")
	}
	// Один URI у двух ресурсов — уже не валидный манифест, но и тут порядок
	// входа не решает: хэш один у обеих перестановок.
	d1 := SkillResource{URI: "skill://x/a/SKILL.md", Digest: "d1", Size: 1}
	d2 := SkillResource{URI: "skill://x/a/SKILL.md", Digest: "d2", Size: 2}
	if SkillHash(skillsTestSkill("skill://x/a/SKILL.md", "a", "desc", d1, d2)) !=
		SkillHash(skillsTestSkill("skill://x/a/SKILL.md", "a", "desc", d2, d1)) {
		t.Fatal("порядок дубликатов URI изменил хэш")
	}
}

// Любая часть манифеста, которую человек видит и одобряет, входит в хэш.
func TestSkillHashChangesWithManifest(t *testing.T) {
	baseRes := SkillResource{URI: "skill://x/a/SKILL.md", Digest: "d1", Size: 3}
	base := skillsTestSkill("skill://x/a/SKILL.md", "a", "desc", baseRes)
	cases := map[string]Skill{
		"uri":         skillsTestSkill("skill://x/a2/SKILL.md", "a", "desc", baseRes),
		"name":        skillsTestSkill("skill://x/a/SKILL.md", "b", "desc", baseRes),
		"description": skillsTestSkill("skill://x/a/SKILL.md", "a", "other", baseRes),
		"digest": skillsTestSkill("skill://x/a/SKILL.md", "a", "desc",
			SkillResource{URI: baseRes.URI, Digest: "d2", Size: baseRes.Size}),
		"resource-uri": skillsTestSkill("skill://x/a/SKILL.md", "a", "desc",
			SkillResource{URI: "skill://x/a/other.md", Digest: baseRes.Digest, Size: baseRes.Size}),
		"resource-size": skillsTestSkill("skill://x/a/SKILL.md", "a", "desc",
			SkillResource{URI: baseRes.URI, Digest: baseRes.Digest, Size: baseRes.Size + 1}),
		"resource-added": skillsTestSkill("skill://x/a/SKILL.md", "a", "desc", baseRes,
			SkillResource{URI: "skill://x/a/notes.md", Digest: "d3", Size: 1}),
	}
	for name, s := range cases {
		if SkillHash(s) == SkillHash(base) {
			t.Errorf("%s: хэш не изменился", name)
		}
	}
}

// Канон v2 закрывает весь frontmatter, а не только name/description:
// правка любого поля — новая версия, и одобрение на неё не переносится.
// Старый канон (для миграции) этих полей не видит и остаётся прежним.
func TestSkillHashCoversWholeFrontmatter(t *testing.T) {
	res := SkillResource{URI: "skill://x/a/SKILL.md", Digest: "d1", Size: 3}
	base := Skill{
		URI: "skill://x/a/SKILL.md", Name: "a", Description: "desc",
		Frontmatter: map[string]any{"name": "a", "description": "desc", "license": "MIT"},
		Resources:   []SkillResource{res},
	}
	changed := base
	changed.Frontmatter = map[string]any{"name": "a", "description": "desc", "license": "Apache-2.0"}
	if SkillHash(base) == SkillHash(changed) {
		t.Fatal("правка extra-поля frontmatter не изменила SkillHash")
	}
	if SkillHashV1(base) != SkillHashV1(changed) {
		t.Fatal("SkillHashV1 увидел поле вне своего канона")
	}

	// Порядок ключей frontmatter не решает: map Marshal сортирует ключи.
	reordered := base
	reordered.Frontmatter = map[string]any{"license": "MIT", "description": "desc", "name": "a"}
	if SkillHash(base) != SkillHash(reordered) {
		t.Fatal("порядок ключей frontmatter изменил хэш")
	}
	// Число в разных Go-типах — один хэш: канон проходит через JSON.
	intNum := Skill{URI: base.URI, Frontmatter: map[string]any{"n": int(1)}}
	floatNum := Skill{URI: base.URI, Frontmatter: map[string]any{"n": float64(1)}}
	if SkillHash(intNum) != SkillHash(floatNum) {
		t.Fatal("int и float64 одного числа дали разные хэши")
	}
}

// Файл старого формата (без version и hashVersion) читается как есть, а
// новым кодом пишется уже с version: SkillLockVersion.
func TestSkillFileLegacyJSONReadAndVersionedWrite(t *testing.T) {
	path := skillsTestPath(t)
	const legacy = `{"skills":{"a/x":{"hash":"h1","approvedAt":"2026-11-01T00:00:00Z","approvedBy":"auto"}}}`
	if err := os.WriteFile(path, []byte(legacy), 0o600); err != nil {
		t.Fatalf("подготовка: %v", err)
	}
	f, err := ReadSkillsFile(path)
	if err != nil {
		t.Fatalf("старый файл не прочитан: %v", err)
	}
	if f.Version != 0 || f.Skills["a/x"].Hash != "h1" || f.Skills["a/x"].HashVersion != 0 {
		t.Fatalf("старый файл разобран не как раньше: %+v", f)
	}
	if err := WriteSkills(path, f); err != nil {
		t.Fatalf("запись: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("файл: %v", err)
	}
	var got struct {
		Version int `json:"version"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("разбор записанного файла: %v", err)
	}
	if got.Version != SkillLockVersion {
		t.Fatalf("version = %d, ждали %d: %s", got.Version, SkillLockVersion, raw)
	}
	if f, err := ReadSkillsFile(path); err != nil || f.Skills["a/x"].Hash != "h1" {
		t.Fatalf("запись потеряла старое одобрение: %+v, %v", f, err)
	}
}

// Одобрение скилла помечает запись текущим каноном; у инструментов та же
// операция версию не трогает.
func TestApproveSkillSetsHashVersion(t *testing.T) {
	e := Entry{Hash: "old", Seen: "new", ApprovedBy: "auto"}
	got, ok := ApproveSkill(e, "panel", "2026-12-10T00:00:00Z")
	if !ok || got.Hash != "new" || got.Seen != "" || got.HashVersion != SkillLockVersion {
		t.Fatalf("ApproveSkill: %+v, ok=%v", got, ok)
	}
	if tool, ok := Approve(e, "panel", "2026-12-10T00:00:00Z"); !ok || tool.HashVersion != 0 {
		t.Fatalf("Approve инструмента тронул HashVersion: %+v, ok=%v", tool, ok)
	}
	if _, ok := ApproveSkill(Entry{Hash: "same"}, "panel", "2026-12-10T00:00:00Z"); ok {
		t.Fatal("ApproveSkill одобрил неизменившуюся запись")
	}
}

// Файла ещё нет, два одобрения идут одновременно: обе записи на месте —
// UpdateSkills сериализует чтение-правку-запись через flock и создаёт файл.
func TestUpdateSkillsCreatesAndSerialisesParallelApprovals(t *testing.T) {
	path := skillsTestPath(t)
	var wg sync.WaitGroup
	for _, key := range []string{"a/x", "b/y"} {
		wg.Add(1)
		go func(key string) {
			defer wg.Done()
			err := UpdateSkills(path, func(f *SkillFile) bool {
				if _, ok := f.Skills[key]; ok {
					return false
				}
				f.Skills[key] = Entry{Hash: "h-" + key, ApprovedAt: "2026-11-15T00:00:00Z", ApprovedBy: "auto"}
				return true
			})
			if err != nil {
				t.Errorf("одобрение %s: %v", key, err)
			}
		}(key)
	}
	wg.Wait()
	got := ReadSkills(path).Skills
	for _, key := range []string{"a/x", "b/y"} {
		if got[key].Hash != "h-"+key {
			t.Fatalf("%s: одобрение потеряно: %+v", key, got[key])
		}
	}
}

// Битый skills.lock.json — ошибка, а не пустые одобрения, и не затирается.
func TestUpdateSkillsRefusesCorruptFile(t *testing.T) {
	path := skillsTestPath(t)
	const garbage = "{не json"
	if err := os.WriteFile(path, []byte(garbage), 0o600); err != nil {
		t.Fatalf("подготовка: %v", err)
	}
	called := false
	err := UpdateSkills(path, func(*SkillFile) bool {
		called = true
		return true
	})
	if err == nil {
		t.Fatal("битый файл принят за пустой")
	}
	if called {
		t.Fatal("правка вызвана на неразобранном файле")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("файл: %v", err)
	}
	if string(raw) != garbage {
		t.Fatalf("битый файл переписан: %q", raw)
	}
}
