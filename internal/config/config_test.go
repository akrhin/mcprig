package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func write(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "servers.json")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadNormalizes(t *testing.T) {
	path := write(t, `{
	  "servers": [
	    {"name": "remote", "url": "https://example.test/mcp"},
	    {"name": "array", "command": ["npx", "-y", "pkg"]},
	    {"name": "legacy", "command": "uvx", "args": ["srv"]},
	    {"name": "off", "url": "https://x/mcp", "enabled": false}
	  ],
	  "transport": {"type": "http", "port": 9100, "authToken": "t"},
	  "requestTimeout": 120000
	}`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(cfg.Servers) != 4 {
		t.Fatalf("servers: want 4, got %d", len(cfg.Servers))
	}
	byName := map[string]*Server{}
	for _, s := range cfg.Servers {
		byName[s.Name] = s
	}
	if got := byName["remote"].Transport; got != TransportHTTP {
		t.Errorf("remote transport: want http (from url), got %q", got)
	}
	if got := byName["array"].Transport; got != TransportStdio {
		t.Errorf("array transport: want stdio (from command), got %q", got)
	}
	if got := byName["legacy"].Command; len(got) != 2 || got[0] != "uvx" || got[1] != "srv" {
		t.Errorf("legacy command: want [uvx srv], got %v", got)
	}
	if !byName["remote"].Enabled {
		t.Error("enabled must default to true")
	}
	if byName["off"].Enabled {
		t.Error("enabled:false must be kept")
	}
	if cfg.Transport.Port != 9100 || cfg.RequestTimeout != 120000 {
		t.Errorf("transport/requestTimeout not read: %+v %d", cfg.Transport, cfg.RequestTimeout)
	}
	if usable := cfg.Usable(); len(usable) != 3 {
		t.Errorf("Usable: want 3 (one disabled), got %d", len(usable))
	}
}

// transport.toolOutBase — внешний адрес набора, который панель кладёт в
// конфиг: по нему набор строит абсолютный маркер /tool-out.
func TestLoadTransportToolOutBase(t *testing.T) {
	path := write(t, `{
	  "servers": [],
	  "transport": {"type": "http", "port": 9100, "authToken": "t", "toolOutBase": "http://192.0.2.10:9220"}
	}`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got := cfg.Transport.ToolOutBase; got != "http://192.0.2.10:9220" {
		t.Fatalf("toolOutBase = %q", got)
	}
}

func TestLoadTransportToolOutBaseRejectsUnsafe(t *testing.T) {
	cases := []struct {
		name   string
		raw    string
		secret []string
	}{
		{"userinfo", "https://leakuser:S3cr3tPass@panel.example", []string{"leakuser", "S3cr3tPass", "panel.example"}},
		{"query", "https://panel.example?token=topsecret", []string{"topsecret", "panel.example", "token="}},
		{"fragment", "https://panel.example/#fragsecret", []string{"fragsecret", "panel.example", "#"}},
		{"bad scheme", "ftp://panel.example", []string{"ftp://", "panel.example"}},
		{"empty query", "https://panel.example/?", []string{"panel.example", "?"}},
		{"unparseable", "http://[::1", []string{"[::1", "http://"}},
		{"unparseable with secret", "http://leakuser:parseSecret@[::1", []string{"parseSecret", "leakuser", "[::1"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := write(t, `{"servers":[],"transport":{"type":"http","port":9100,"authToken":"t","toolOutBase":`+strconv.Quote(tc.raw)+`}}`)
			_, err := Load(path)
			if err == nil || !strings.Contains(err.Error(), "transport.toolOutBase") {
				t.Fatalf("Load(%q) = %v, want transport.toolOutBase error", tc.name, err)
			}
			msg := err.Error()
			if strings.Contains(msg, tc.raw) {
				t.Fatalf("error echoed raw value: %q", msg)
			}
			for _, sec := range tc.secret {
				if strings.Contains(msg, sec) {
					t.Fatalf("error leaked %q: %q", sec, msg)
				}
			}
			for _, want := range []string{"transport.toolOutBase"} {
				if !strings.Contains(msg, want) {
					t.Fatalf("error lacks %q: %q", want, msg)
				}
			}
		})
	}
	for _, raw := range []string{"http://192.0.2.10:9220", "https://panel.example:8443/base"} {
		path := write(t, `{"servers":[],"transport":{"type":"http","port":9100,"authToken":"t","toolOutBase":`+strconv.Quote(raw)+`}}`)
		if _, err := Load(path); err != nil {
			t.Fatalf("valid toolOutBase %q rejected: %v", raw, err)
		}
	}
}

func TestSoftFail(t *testing.T) {
	path := write(t, `{
	  "servers": [
	    {"name": "bad-env", "command": ["x"], "env": {"A": 1}},
	    {"name": "no-cmd", "transport": "stdio"},
	    {"name": "no-url", "transport": "http"},
	    {"name": "weird", "transport": "grpc", "url": "https://x"},
	    {"name": "cwd-http", "url": "https://x", "cwd": "/tmp"},
	    {"name": "dup", "command": ["x"]},
	    {"name": "dup", "command": ["y"]}
	  ]
	}`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("soft failures must not fail the load: %v", err)
	}
	for i, s := range cfg.Servers {
		want := s.Name != "dup" || i == 6
		if want && s.ConfigError == "" {
			t.Errorf("%s (index %d): want a config error, got none", s.Name, i)
		}
	}
	if cfg.Servers[5].ConfigError != "" || cfg.Servers[6].ConfigError == "" {
		t.Error("duplicate name: only the second occurrence must carry a config error")
	}
	// Только первая запись "dup" валидна — остальные сломаны тем или иным способом.
	if len(cfg.Usable()) != 1 {
		t.Errorf("Usable: want 1 healthy, got %d", len(cfg.Usable()))
	}
}

func TestPermissions(t *testing.T) {
	path := write(t, `{
	  "permissions": {
	    "default": "allow",
	    "rules": [{"server": "a*", "pattern": "write*", "action": "deny", "message": "read only"}]
	  },
	  "servers": [
	    {"name": "a", "command": ["x"], "permissions": {
	      "default": "deny",
	      "rules": [{"pattern": "read*", "action": "allow"}]
	    }},
	    {"name": "bad-default", "command": ["x"], "permissions": {"default": "maybe"}},
	    {"name": "empty-pattern", "command": ["x"], "permissions": {"rules": [{"pattern": "", "action": "allow"}]}},
	    {"name": "server-in-server", "command": ["x"], "permissions": {"rules": [{"server": "a", "pattern": "x", "action": "deny"}]}},
	    {"name": "plain", "command": ["x"]}
	  ]
	}`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Permissions == nil || cfg.Permissions.Default != PermissionAllow || len(cfg.Permissions.Rules) != 1 {
		t.Fatalf("global permissions not read: %+v", cfg.Permissions)
	}
	if got := cfg.Permissions.Rules[0]; got.Server != "a*" || got.Pattern != "write*" || got.Action != PermissionDeny || got.Message != "read only" {
		t.Errorf("global rule: %+v", got)
	}
	byName := map[string]*Server{}
	for _, s := range cfg.Servers {
		byName[s.Name] = s
	}
	a := byName["a"].Permissions
	if a == nil || a.Default != PermissionDeny || len(a.Rules) != 1 || a.Rules[0].Pattern != "read*" {
		t.Errorf("server permissions not read: %+v", a)
	}
	for _, name := range []string{"bad-default", "empty-pattern", "server-in-server"} {
		if byName[name].ConfigError == "" {
			t.Errorf("%s: want a config error for a broken permissions block", name)
		}
		if byName[name].Permissions != nil {
			t.Errorf("%s: broken block must be dropped", name)
		}
	}
	if byName["plain"].Permissions != nil || byName["plain"].ConfigError != "" {
		t.Error("a server without permissions must stay untouched")
	}
}

// A broken global block must fail the load: dropping it would turn a typo in
// "deny" into allow-all.
func TestBrokenGlobalPermissionsFailsLoad(t *testing.T) {
	cases := []struct {
		name    string
		block   string
		wantErr string
	}{
		{"bad action", `{"default": "deny", "rules": [{"pattern": "*", "action": "denny"}]}`, "action"},
		{"bad default", `{"default": "maybe"}`, "default"},
		{"empty pattern", `{"rules": [{"pattern": "", "action": "allow"}]}`, "pattern"},
		{"unknown key", `{"defaults": "deny"}`, "defaults"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := write(t, `{"permissions": `+tc.block+`, "servers": [{"name": "a", "command": ["x"]}]}`)
			cfg, err := Load(path)
			if err == nil {
				t.Fatal("a broken global permissions block must fail the load")
			}
			if cfg != nil {
				t.Errorf("want no config on failure, got %+v", cfg)
			}
			if !strings.Contains(err.Error(), "permissions") || !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("error must name the field %q: %v", tc.wantErr, err)
			}
			if _, err := Load(path); err == nil {
				t.Error("a reload must fail the same way")
			}
		})
	}
}

// An absent or null block is the documented default: everything is allowed.
func TestGlobalPermissionsAbsentOrNullIsDefaultAllow(t *testing.T) {
	for _, body := range []string{
		`{"servers": [{"name": "a", "command": ["x"]}]}`,
		`{"permissions": null, "servers": [{"name": "a", "command": ["x"]}]}`,
	} {
		cfg, err := Load(write(t, body))
		if err != nil {
			t.Fatalf("Load(%s): %v", body, err)
		}
		if cfg.Permissions != nil {
			t.Errorf("permissions must stay nil without a block: %+v", cfg.Permissions)
		}
		if _, denied := DenyReason(cfg.Permissions, nil, "a", "x"); denied {
			t.Errorf("an absent block must allow everything")
		}
	}
}

// A valid global block with default deny must still deny: fail-closed on a
// typo must not disable the normal path.
func TestGlobalPermissionsDefaultDeny(t *testing.T) {
	cfg, err := Load(write(t, `{"permissions": {"default": "deny"}, "servers": [{"name": "a", "command": ["x"]}]}`))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if _, denied := DenyReason(cfg.Permissions, nil, "a", "read_file"); !denied {
		t.Fatal("default deny must deny a call")
	}
}

func TestIdentifiableFailsLoad(t *testing.T) {
	path := write(t, `{"servers": [{"nameless": true}]}`)
	if _, err := Load(path); err == nil {
		t.Fatal("a server without a name must fail the load")
	}
	path = write(t, `{"servers": [{"name": "ok", "command": ["x"], "command2": 1}`)
	if _, err := Load(path); err == nil {
		t.Fatal("broken JSON must fail the load")
	}
}

// enabled:false must be serialized: a partial update rebuilds the entry from
// the marshalled form, and a dropped field would silently flip the server on.
func TestEnabledFalseIsMarshalled(t *testing.T) {
	body, err := json.Marshal(&Server{Name: "off", Enabled: false})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `"enabled":false`) {
		t.Fatalf("enabled:false потеряно при сериализации: %s", body)
	}
}

// A string command is the executable name, not an argv line: arguments come
// only from `args`, like the TS reference.
func TestStringCommandStaysWhole(t *testing.T) {
	path := write(t, `{"servers":[
	  {"name":"str","command":"npx -y pkg"},
	  {"name":"str-args","command":"npx","args":["-y","pkg"]}
	]}`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	byName := map[string]*Server{}
	for _, s := range cfg.Servers {
		byName[s.Name] = s
	}
	if got := byName["str"].Command; len(got) != 1 || got[0] != "npx -y pkg" {
		t.Errorf("command строкой: want [\"npx -y pkg\"], got %v", got)
	}
	if got := byName["str-args"].Command; len(got) != 3 || got[2] != "pkg" {
		t.Errorf("command + args: want [npx -y pkg], got %v", got)
	}
}

// `${VAR}` and `{file:/abs}` are expanded at load, in env, headers and the
// transport token — otherwise a child process receives the literal reference.
func TestExpandSecrets(t *testing.T) {
	secret := filepath.ToSlash(filepath.Join(t.TempDir(), "token"))
	if err := os.WriteFile(secret, []byte("s3cret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MCP_TEST_TOKEN", "from-env")
	path := write(t, fmt.Sprintf(`{
	  "servers": [{"name":"s","command":["x"],
	    "env":{"TOKEN":"${MCP_TEST_TOKEN}","FILE":"{file:%s}","LITERAL":"a$b"},
	    "headers":{"Authorization":"Bearer ${MCP_TEST_TOKEN}"}}],
	  "transport":{"type":"http","port":9100,"authToken":"${MCP_TEST_TOKEN}"}
	}`, secret))
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Servers[0].ConfigError != "" {
		t.Fatalf("неожиданная ошибка: %s", cfg.Servers[0].ConfigError)
	}
	env := cfg.Servers[0].Env
	if env["TOKEN"] != "from-env" {
		t.Errorf("env.TOKEN: got %q", env["TOKEN"])
	}
	if env["FILE"] != "s3cret" {
		t.Errorf("env.FILE: хвостовой перевод строки не обрезан, got %q", env["FILE"])
	}
	if env["LITERAL"] != "a$b" {
		t.Errorf("строка без фигурных скобок изменена: %q", env["LITERAL"])
	}
	if got := cfg.Servers[0].Headers["Authorization"]; got != "Bearer from-env" {
		t.Errorf("headers.Authorization: got %q", got)
	}
	if got := cfg.Transport.AuthToken; got != "from-env" {
		t.Errorf("transport.authToken: got %q", got)
	}
}

// A broken reference is a soft ConfigError of that server, like any other
// validation defect.
func TestExpandSecretsSoftFail(t *testing.T) {
	path := write(t, `{"servers":[
	  {"name":"missing","command":["x"],"env":{"TOKEN":"${MCP_TEST_ABSENT_VAR}"}},
	  {"name":"relative","command":["x"],"env":{"TOKEN":"{file:rel/token}"}}
	]}`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("broken references must not fail the load: %v", err)
	}
	if got := cfg.Servers[0].ConfigError; !strings.Contains(got, "env.TOKEN") ||
		!strings.Contains(got, "MCP_TEST_ABSENT_VAR") {
		t.Errorf("незаданная переменная: got %q", got)
	}
	if got := cfg.Servers[1].ConfigError; !strings.Contains(got, "нужен абсолютный путь") {
		t.Errorf("относительный путь: got %q", got)
	}
	if len(cfg.Usable()) != 0 {
		t.Errorf("сломанные записи не должны быть пригодны: %d", len(cfg.Usable()))
	}
}

// Битый сервер не валит набор: он остаётся с ConfigError, остальные живы.
func TestBrokenServerIsSoftFail(t *testing.T) {
	path := write(t, `{"servers":[
	  {"name":"ok","command":["x"]},
	  {"name":"bad","command":["y"],"args":1}
	]}`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("битый сервер не должен валить загрузку: %v", err)
	}
	if len(cfg.Servers) != 2 {
		t.Fatalf("серверов: want 2, got %d", len(cfg.Servers))
	}
	if cfg.Servers[0].ConfigError != "" {
		t.Errorf("здоровый сервер помечен: %q", cfg.Servers[0].ConfigError)
	}
	if got := cfg.Servers[1].ConfigError; !strings.Contains(got, "сервер #2") {
		t.Errorf("битый сервер без пометки: %q", got)
	}
	if n := len(cfg.Usable()); n != 1 {
		t.Errorf("пригодных серверов: want 1, got %d", n)
	}
}

// Битый сервер с именем занимает это имя: здоровый тёзка помечается дублем,
// иначе поиск по имени молча вернул бы битую запись.
func TestBrokenServerKeepsNameReserved(t *testing.T) {
	path := write(t, `{"servers":[
	  {"name":"a","command":5},
	  {"name":"a","command":["x"]}
	]}`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(cfg.Servers) != 2 {
		t.Fatalf("серверов: want 2, got %d", len(cfg.Servers))
	}
	if got := cfg.Servers[0].ConfigError; !strings.Contains(got, "command") {
		t.Errorf("битый сервер: %q", got)
	}
	if got := cfg.Servers[1].ConfigError; !strings.Contains(got, "имя уже занято другим сервером") {
		t.Errorf("здоровый тёзка не помечен дублем: %q", got)
	}
	if n := len(cfg.Usable()); n != 0 {
		t.Errorf("пригодных серверов: want 0, got %d", n)
	}
}

// Резервный ${VAR} в transport.authToken не раскрывается: токен ушёл бы
// заголовком нижестоящего сервера.
func TestReservedAuthTokenFailsLoad(t *testing.T) {
	path := write(t, `{
	  "transport": {"authToken": "${MCPRIG_PASSWORD}"},
	  "servers": [{"name": "a", "command": ["x"]}]
	}`)
	_, err := Load(path)
	if err == nil || !strings.Contains(err.Error(), "transport.authToken: переменная ${MCPRIG_PASSWORD}") {
		t.Fatalf("want reserved authToken error, got %v", err)
	}
}

// HasFileRef ловит {file:…} в любом месте значения: префиксная проверка
// пропускала «p{file:/…}», и файл уходил вниз.
func TestHasFileRef(t *testing.T) {
	cases := map[string]bool{
		"{file:/etc/token}":    true,
		"Bearer {file:/x/y}":   true,
		"p{file:/home/env.js}": true,
		"plain":                false,
		"file:/etc/token":      false,
	}
	for in, want := range cases {
		if got := HasFileRef(in); got != want {
			t.Errorf("HasFileRef(%q) = %v, want %v", in, got, want)
		}
	}
}

// Резервные имена отвергаются на загрузке набора: в envAllow, в env и в
// ${VAR} заголовка — сервер иначе получает секрет менеджера.
func TestReservedEnvRejected(t *testing.T) {
	path := write(t, `{"servers":[
	  {"name":"allow","command":["x"],"envAllow":["MCPRIG_LEAKTEST"]},
	  {"name":"env","command":["x"],"env":{"OPENBAO_TOKEN":"x"}},
	  {"name":"header","command":["x"],"headers":{"Authorization":"Bearer ${MCPRIG_PROXY_SECRET}"}},
	  {"name":"ref","command":["x"],"env":{"T":"${BAO_TOKEN}"}}
	]}`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := []string{
		"envAllow «MCPRIG_LEAKTEST»: резервный префикс",
		"env «OPENBAO_TOKEN»: резервный префикс",
		"headers.Authorization: переменная ${MCPRIG_PROXY_SECRET} — резервный префикс",
		"env.T: переменная ${BAO_TOKEN} — резервный префикс",
	}
	for i, w := range want {
		if got := cfg.Servers[i].ConfigError; !strings.Contains(got, w) {
			t.Errorf("сервер %d: want %q, got %q", i, w, got)
		}
	}
	if n := len(cfg.Usable()); n != 0 {
		t.Errorf("резервные серверы пригодны: %d", n)
	}
}

// На Windows os.LookupEnv регистронезависим, поэтому резервные имена
// сравниваются без учёта регистра, а не только по точному префиксу.
func TestReservedEnvNameCaseInsensitive(t *testing.T) {
	for _, name := range []string{
		"MCPRIG_PASSWORD", "mcprig_password", "MCPrIg_PaSsWoRd", "mcprig_",
		"bao_token", "BAO_TOKEN", "Bao_Token", "bao_",
		"openbao_token", "OPENBAO_TOKEN", "OpenBao_Token", "openbao_",
	} {
		if !ReservedEnvName(name) {
			t.Errorf("ReservedEnvName(%q) = false, want true", name)
		}
	}
	for _, name := range []string{"", "PATH", "MCPRIG", "BAO", "OPENBAO", "MY_BAO_TOKEN", "MCPRIG-PASSWORD", "bao"} {
		if ReservedEnvName(name) {
			t.Errorf("ReservedEnvName(%q) = true, want false", name)
		}
	}
}

func TestReservedEnvRejectedCaseInsensitive(t *testing.T) {
	path := write(t, `{"servers":[
	  {"name":"allow-lower","command":["x"],"envAllow":["mcprig_password"]},
	  {"name":"allow-mixed","command":["x"],"envAllow":["Bao_Token"]},
	  {"name":"env-mixed","command":["x"],"env":{"MCPrIg_PaSsWoRd":"x"}},
	  {"name":"header-lower","command":["x"],"headers":{"Authorization":"Bearer ${mcprig_secret}"}},
	  {"name":"ref-mixed","command":["x"],"env":{"T":"${Bao_Token}"}}
	]}`)
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want := []string{
		"envAllow «mcprig_password»: резервный префикс",
		"envAllow «Bao_Token»: резервный префикс",
		"env «MCPrIg_PaSsWoRd»: резервный префикс",
		"headers.Authorization: переменная ${mcprig_secret} — резервный префикс",
		"env.T: переменная ${Bao_Token} — резервный префикс",
	}
	for i, w := range want {
		if got := cfg.Servers[i].ConfigError; !strings.Contains(got, w) {
			t.Errorf("сервер %d: want %q, got %q", i, w, got)
		}
	}
	if n := len(cfg.Usable()); n != 0 {
		t.Errorf("резервные серверы пригодны: %d", n)
	}
}

// TestPublicURLValidation: публичный адрес панели становится redirect, поэтому
// битое значение — отказ, а не тихий дефолт.
func TestPublicURLValidation(t *testing.T) {
	good := []string{
		"https://mcprig.example",
		"http://192.168.1.92:9088",
		"https://mcprig.example/mcprig",
	}
	for _, s := range good {
		if err := ValidatePublicURL(s); err != nil {
			t.Fatalf("%q отвергнут: %v", s, err)
		}
	}
	bad := []string{
		"",
		"mcprig.example",
		"ftp://mcprig.example",
		"https://",
		"https://mcprig.example/",
		"https://mcprig.example/#",
		"https://mcprig.example/prefix#",
		"https://mcprig.example/prefix/",
		"https://mcprig.example/?a=1",
		"https://user:pass@host",
		"https://panel@evil.example",
		"https://mcprig.example/#frag",
	}
	for _, s := range bad {
		if err := ValidatePublicURL(s); err == nil {
			t.Fatalf("%q принят", s)
		}
	}
}
