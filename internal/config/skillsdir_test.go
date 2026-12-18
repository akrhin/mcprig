package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// skillsDir — путь, а не секрет: ${VAR} раскрывается как в env, {file:…} и
// резервные имена отбиваются, а «~» остаётся литералом.
func TestSkillsDirExpandsVar(t *testing.T) {
	base := t.TempDir()
	t.Setenv("MCP_TEST_SKILLS", filepath.ToSlash(base))
	path := write(t, `{"servers":[{"name":"s","command":["x"],
	  "skillsDir":"${MCP_TEST_SKILLS}/designer"}]}`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got, want := cfg.Servers[0].SkillsDir, filepath.ToSlash(filepath.Join(base, "designer")); got != want {
		t.Fatalf("skillsDir = %q, want %q", got, want)
	}
	if cfg.Servers[0].ConfigError != "" {
		t.Fatalf("здоровый сервер помечен: %q", cfg.Servers[0].ConfigError)
	}
}

func TestSkillsDirRefusals(t *testing.T) {
	cases := []struct {
		name string
		dir  string
		want string
	}{
		{"file-ref", "{file:/abs/token}", "не секрет"},
		{"unset-var", "${MCP_TEST_ABSENT_SKILLS}", "не задана"},
		{"reserved", "${MCPRIG_PASSWORD}/skills", "резервный префикс"},
		{"reserved-lower", "${mcprig_password}/skills", "резервный префикс"},
		{"nul", "a\u0000b", "NUL"},
		{"long", strings.Repeat("a", skillsDirMaxLen+1), "длиннее"},
		{"dotdot", "../up", "«..»"},
		{"dotdot-inside", "a/../b", "«..»"},
		{"unclean", "./a", "очищен"},
		{"double-slash", "a//b", "очищен"},
		{"backslash", `a\b`, "обратный слэш"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			quoted, err := json.Marshal(c.dir)
			if err != nil {
				t.Fatal(err)
			}
			body := fmt.Sprintf(`{"servers":[{"name":"s","command":["x"],"skillsDir":%s}]}`, quoted)
			cfg, err := Load(write(t, body))
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			got := cfg.Servers[0].ConfigError
			if !strings.Contains(got, "skillsDir") || !strings.Contains(got, c.want) {
				t.Fatalf("skillsDir %q: ConfigError = %q, want %q", c.dir, got, c.want)
			}
			if len(cfg.Usable()) != 0 {
				t.Errorf("битый skillsDir остался пригодным")
			}
		})
	}
}

// SetSkillsDirProblem — канонические правила set-level пути: относительный,
// не «.», плюс все правила SkillsDirProblem; серверный абсолютный путь цел.
func TestSetSkillsDirProblem(t *testing.T) {
	bad := []struct {
		dir  string
		want string
	}{
		{"/abs", "относительно"},
		{"/abs/skills", "относительно"},
		{".", "«.»"},
		{"a\x00b", "NUL"},
		{strings.Repeat("a", skillsDirMaxLen+1), "длиннее"},
		{`a\b`, "обратный слэш"},
		{"..", "«..»"},
		{"a/../b", "«..»"},
		{"skills-downstream", "запрещённом поддереве"},
		{"skills-downstream/x", "запрещённом поддереве"},
		{"skills.lock.json", "запрещённом поддереве"},
		{"./skills", "очищен"},
		{"skills/", "очищен"},
		{"skills//x", "очищен"},
	}
	for _, c := range bad {
		got := SetSkillsDirProblem(c.dir)
		if got == "" || !strings.Contains(got, c.want) {
			t.Errorf("SetSkillsDirProblem(%q) = %q, want substring %q", c.dir, got, c.want)
		}
	}
	for _, dir := range []string{"", "skills", "own", "own/skills", "a-b_c.1"} {
		if got := SetSkillsDirProblem(dir); got != "" {
			t.Errorf("SetSkillsDirProblem(%q) = %q, want valid", dir, got)
		}
	}
	if got := SkillsDirProblem("/abs/path"); got != "" {
		t.Errorf("серверный SkillsDirProblem отверг абсолютный путь: %q", got)
	}
}

// Относительный путь считается от каталога набора, абсолютный остаётся как
// задан, «~» никто не раскрывает.
func TestSkillsDirResolution(t *testing.T) {
	absDir := filepath.ToSlash(filepath.Join(t.TempDir(), "opt", "tool", "skills"))
	quotedAbs, err := json.Marshal(absDir)
	if err != nil {
		t.Fatal(err)
	}
	path := write(t, `{"servers":[
	  {"name":"rel","command":["x"],"skillsDir":"vendor/skills"},
	  {"name":"tilde","command":["x"],"skillsDir":"~/.skills"},
	  {"name":"abs","command":["x"],"skillsDir":`+string(quotedAbs)+`}
	]}`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	setDir := filepath.Dir(path)
	byName := map[string]*Server{}
	for _, srv := range cfg.Servers {
		byName[srv.Name] = srv
	}
	if got := byName["rel"].SkillsDir; got != filepath.Join(setDir, "vendor", "skills") {
		t.Errorf("relative: got %q", got)
	}
	if got := byName["tilde"].SkillsDir; got != filepath.Join(setDir, "~", ".skills") {
		t.Errorf("tilde must stay literal and resolve from the set dir: got %q", got)
	}
	if got := byName["abs"].SkillsDir; got != absDir {
		t.Errorf("absolute changed: got %q", got)
	}
	for _, srv := range cfg.Servers {
		if srv.ConfigError != "" {
			t.Errorf("%s: %q", srv.Name, srv.ConfigError)
		}
	}
}

// Каталог внутри skills-downstream и сам lock-файл запрещены: иначе набор
// одобрял бы свои же копии.
func TestSkillsDirForbiddenSubtree(t *testing.T) {
	configPath := write(t, `{"servers":[
	  {"name":"copies","command":["x"],"skillsDir":"skills-downstream/tool"},
	  {"name":"lock","command":["x"],"skillsDir":"skills.lock.json"},
	  {"name":"outside","command":["x"],"skillsDir":"`+filepath.ToSlash(t.TempDir())+`"}
	]}`)
	cfg, err := Load(configPath)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	byName := map[string]*Server{}
	for _, srv := range cfg.Servers {
		byName[srv.Name] = srv
	}
	if got := byName["copies"].ConfigError; !strings.Contains(got, "skills-downstream") {
		t.Errorf("копии набора не отбиты: %q", got)
	}
	if got := byName["lock"].ConfigError; !strings.Contains(got, "блокировки") {
		t.Errorf("lock-файл не отбит: %q", got)
	}
	if got := byName["outside"].ConfigError; got != "" {
		t.Errorf("посторонний каталог отбит: %q", got)
	}
}

// Сам skills-downstream или lock может быть симлинком: запрет резолвит и их,
// иначе каталог на реальную цель проскочил бы мимо inside/равенства.
func TestSkillsDirForbiddenSymlinkedCandidates(t *testing.T) {
	base := t.TempDir()
	setDir := filepath.Join(base, "sets")
	realDown := filepath.Join(base, "real-downstream")
	realLock := filepath.Join(base, "real-lock.json")
	for _, dir := range []string{setDir, filepath.Join(realDown, "tool")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(realLock, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	symlinkOrSkip(t, realDown, filepath.Join(setDir, "skills-downstream"))
	symlinkOrSkip(t, realLock, filepath.Join(setDir, "skills.lock.json"))
	cases := []struct {
		name string
		dir  string
		want string
	}{
		{"copies-symlinked", filepath.Join(realDown, "tool"), "копии"},
		{"lock-symlinked", realLock, "блокировки"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			quoted, err := json.Marshal(c.dir)
			if err != nil {
				t.Fatal(err)
			}
			cfg := loadSetConfig(t, setDir,
				fmt.Sprintf(`{"servers":[{"name":"s","command":["x"],"skillsDir":%s}]}`, quoted))
			got := cfg.Servers[0].ConfigError
			if !strings.Contains(got, c.want) {
				t.Fatalf("skillsDir %q: ConfigError = %q, want %q", c.dir, got, c.want)
			}
		})
	}
}

// Конфликт skillsDir и expose:["skills"] — не ConfigError: иначе usable
// выключил бы весь сервер вместе с инструментами. Его называет список скиллов.
func TestSkillsDirExposeConflictKeepsServer(t *testing.T) {
	absDir := filepath.ToSlash(filepath.Join(t.TempDir(), "tool", "skills"))
	quotedAbs, err := json.Marshal(absDir)
	if err != nil {
		t.Fatal(err)
	}
	path := write(t, `{"servers":[{"name":"s","command":["x"],
	  "skillsDir":`+string(quotedAbs)+`,"expose":["skills"]}]}`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	srv := cfg.Servers[0]
	if srv.ConfigError != "" {
		t.Fatalf("конфликт стал ConfigError: %q", srv.ConfigError)
	}
	if msg := srv.Check(); msg != "" {
		t.Fatalf("Check отбивает конфликт: %q", msg)
	}
	if len(cfg.Usable()) != 1 {
		t.Fatalf("сервер с конфликтом не пригоден: %v", cfg.Usable())
	}
}

// skillsPriority выбирает источник, когда заданы оба; пустое значение значит
// extension, а неизвестное — ConfigError, как у expose. Check ловит опечатку и
// у сервера, собранного снаружи файла.
func TestSkillsPriority(t *testing.T) {
	cfg, err := Load(write(t, `{"servers":[
	  {"name":"dir","command":["x"],"skillsDir":"/opt/s","expose":["skills"],"skillsPriority":"dir"},
	  {"name":"ext","command":["x"],"skillsDir":"/opt/s","expose":["skills"]},
	  {"name":"bad","command":["x"],"skillsPriority":"bogus"}]}`))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	byName := map[string]*Server{}
	for _, srv := range cfg.Servers {
		byName[srv.Name] = srv
	}
	if got := byName["dir"].SkillsPriority; got != SkillsPriorityDir || byName["dir"].ConfigError != "" {
		t.Fatalf("dir: priority %q, err %q", got, byName["dir"].ConfigError)
	}
	if got := byName["ext"].SkillsPriority; got != "" || byName["ext"].ConfigError != "" {
		t.Fatalf("ext: priority %q, err %q", got, byName["ext"].ConfigError)
	}
	if got := byName["bad"].ConfigError; !strings.Contains(got, "skillsPriority") {
		t.Fatalf("bad: ConfigError = %q", got)
	}
	if len(cfg.Usable()) != 2 {
		t.Fatalf("Usable = %v", cfg.Usable())
	}
	probe := &Server{Name: "probe", Command: []string{"x"}, SkillsPriority: "bogus"}
	if msg := probe.Check(); !strings.Contains(msg, "skillsPriority") {
		t.Fatalf("Check = %q", msg)
	}
}

func loadSetConfig(t *testing.T, setDir, body string) *Config {
	t.Helper()
	if err := os.MkdirAll(setDir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(setDir, "servers.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	return cfg
}

// Симлинк в запрещённое дерево — то же дерево: путь резолвится до проверки.
// Сам каталог набора, его предок, skills-downstream и lock не годятся; сосед и
// симлинк на соседа — годятся, в том числе для ещё не созданного хвоста.
func TestSkillsDirForbiddenResolved(t *testing.T) {
	base := t.TempDir()
	setDir := filepath.Join(base, "sets")
	sibling := filepath.Join(base, "sibling")
	symSibling := filepath.Join(base, "link-sibling")
	for _, dir := range []string{setDir, sibling, filepath.Join(setDir, "skills-downstream")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	symlinkOrSkip(t, filepath.Join(setDir, "skills-downstream"), filepath.Join(setDir, "link-down"))
	symlinkOrSkip(t, sibling, symSibling)
	cases := []struct {
		name string
		dir  string
		want string
	}{
		{"symlink-to-copies", filepath.Join(setDir, "link-down"), "skills-downstream"},
		{"set-itself", setDir, "каталог набора"},
		{"ancestor", base, "предок каталога набора"},
		{"sibling", sibling, ""},
		{"symlinked-sibling", symSibling, ""},
		{"missing-downstream", filepath.Join(setDir, "skills-downstream", "not-created"), "skills-downstream"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			quoted, err := json.Marshal(c.dir)
			if err != nil {
				t.Fatal(err)
			}
			cfg := loadSetConfig(t, setDir,
				fmt.Sprintf(`{"servers":[{"name":"s","command":["x"],"skillsDir":%s}]}`, quoted))
			got := cfg.Servers[0].ConfigError
			if c.want == "" {
				if got != "" {
					t.Fatalf("здоровый skillsDir %q отбит: %q", c.dir, got)
				}
				return
			}
			if !strings.Contains(got, c.want) {
				t.Fatalf("skillsDir %q: ConfigError = %q, want %q", c.dir, got, c.want)
			}
		})
	}
}
