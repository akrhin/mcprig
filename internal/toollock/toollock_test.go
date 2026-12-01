package toollock

// Файл пишут два процесса — прокси набора и панель, — поэтому запись идёт
// через Update под flock: без него поздняя правка затирала чужое одобрение.

import (
	"os"
	"path/filepath"
	"sync"
	"testing"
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

// skillsTestSkill — манифест в том виде, в каком его хэширует карантин.
func skillsTestSkill(uri, name, desc string, res ...SkillResource) Skill {
	return Skill{URI: uri, Name: name, Description: desc, Resources: res}
}

func TestSkillsPath(t *testing.T) {
	got := SkillsPath("/data", "main")
	want := filepath.Join("/data", "sets", "main", "skills.lock.json")
	if got != want {
		t.Fatalf("SkillsPath: %q, ждали %q", got, want)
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
