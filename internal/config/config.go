// Package config reads the lazy-mcp `servers.json` format. The format is a
// contract with the sets this binary spawns, so it stays byte-compatible with
// what lazy-mcp already accepts.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

type TransportKind string

const (
	TransportStdio TransportKind = "stdio"
	TransportHTTP  TransportKind = "http"
)

// Server is one downstream MCP server. Validation never fails the load: an
// unusable entry keeps its ConfigError and shows up unhealthy, the rest works.
type Server struct {
	Name        string            `json:"name"`
	Description string            `json:"description,omitempty"`
	Transport   TransportKind     `json:"transport,omitempty"`
	Command     []string          `json:"command,omitempty"`
	Cwd         string            `json:"cwd,omitempty"`
	Env         map[string]string `json:"env,omitempty"`
	// EnvAllow — имена переменных окружения владельца, которые сервер получает
	// вдобавок к whitelist. Больше ничего из os.Environ() вниз не уходит.
	EnvAllow []string          `json:"envAllow,omitempty"`
	URL      string            `json:"url,omitempty"`
	Headers  map[string]string `json:"headers,omitempty"`
	Tags     []string          `json:"tags,omitempty"`
	Enabled  bool              `json:"enabled"`
	// Expose — какие поверхности сервера прокси отдаёт клиенту: "resources"
	// и/или "prompts". Пусто — ни одной: без явного разрешения клиент видит
	// только инструменты.
	Expose []string `json:"expose,omitempty"`
	// SkillsDir — каталог скиллов этого сервера: абсолютный путь или
	// очищенный относительный от каталога набора. Прокси читает его сам, без
	// сессии нижестоящего сервера. Вместе с expose:["skills"] допустим:
	// источник выбирает SkillsPriority.
	SkillsDir string `json:"skillsDir,omitempty"`
	// SkillsPriority — какой источник скиллов активен, когда заданы оба:
	// "extension" (по умолчанию, пустое значение) или "dir". Проигравший
	// источник не читается и не поднимается вовсе.
	SkillsPriority string `json:"skillsPriority,omitempty"`
	// Hint — одна строка «для чего сервер и с чего начать»: list_servers
	// показывает её агенту вместо встроенной подсказки по имени сервера.
	Hint string `json:"hint,omitempty"`
	// Aliases — слова, которыми агент зовёт этот сервер, не зная его имени:
	// "docker" для portainer-mcp, "git" для gitea. Их читает search_tools.
	// Без omitempty: `"aliases": []` — это «встроенные выключены», и пустой
	// массив обязан пережить запись реестра и servers.json.
	Aliases     []string     `json:"aliases"`
	Permissions *Permissions `json:"permissions,omitempty"`
	OAuth       *OAuth       `json:"oauth,omitempty"`
	Sandbox     *Sandbox     `json:"sandbox,omitempty"`
	ConfigError string       `json:"-"`
	// SetDir — каталог набора, из которого сервер загружен (json:-). Нужен
	// читателю skillsDir, чтобы на каждом чтении перепроверять запрещённое
	// дерево: симлинк могли перенацелить после Load. Пусто у сервера не из Load.
	SetDir string `json:"-"`
	// refSecrets — значения ${VAR}, подставленные менеджером при раскрытии
	// сервера (url, command, cwd, env, headers). Не сериализуется: это
	// runtime-копия для маскировки вывода, а не часть конфига.
	refSecrets []string
}

// Sandbox — изоляция stdio-сервера. Пустой блок означает умолчания: bwrap,
// сеть выключена, при недоступной песочнице сервер не стартует.
type Sandbox struct {
	Mode          string   `json:"mode,omitempty"`          // none | bwrap
	OnUnavailable string   `json:"onUnavailable,omitempty"` // deny | warn | allow
	RO            []string `json:"ro,omitempty"`
	RW            []string `json:"rw,omitempty"`
	Network       string   `json:"network,omitempty"` // none | allow
	MemoryMb      int      `json:"memoryMb,omitempty"`
	Pids          int      `json:"pids,omitempty"`
	TimeoutSec    int      `json:"timeoutSec,omitempty"`
	// TmpMb — размер tmpfs /tmp и заодно RLIMIT_FSIZE: иначе сервер набивает
	// tmpfs до лимита хоста.
	TmpMb int `json:"tmpMb,omitempty"`
}

const (
	SandboxModeNone  = "none"
	SandboxModeBwrap = "bwrap"

	OnUnavailableDeny  = "deny"
	OnUnavailableWarn  = "warn"
	OnUnavailableAllow = "allow"

	SandboxNetworkNone  = "none"
	SandboxNetworkAllow = "allow"

	// DefaultSandboxMemoryMb ограничивает виртуальную память (RLIMIT_AS), а не
	// RSS: под 512 МиБ не поднимается ни node, ни Go (проверено живьём —
	// canary на go-sdk падал «failed to reserve page summary memory»).
	DefaultSandboxMemoryMb = 2048
	DefaultSandboxPids     = 256
	DefaultSandboxTimeout  = 30
	// DefaultSandboxTmpMb — /tmp внутри песочницы: 128 МиБ хватает node и
	// python, а диск хоста не забивается.
	DefaultSandboxTmpMb = 128
)

// DefaultSandboxRO — минимум, без которого не живёт ни один интерпретатор.
// Несуществующие пути Wrap пропускает: bwrap падает на отсутствующем источнике.
var DefaultSandboxRO = []string{"/usr", "/bin", "/lib", "/lib64", "/etc/ssl", "/etc/resolv.conf", "/etc/passwd", "/etc/group"}

// setDefaults заполняет незаданные поля умолчаниями.
func (s *Sandbox) setDefaults() {
	if s.Mode == "" {
		s.Mode = SandboxModeBwrap
	}
	if s.OnUnavailable == "" {
		s.OnUnavailable = OnUnavailableDeny
	}
	if s.Network == "" {
		s.Network = SandboxNetworkNone
	}
	if len(s.RO) == 0 {
		s.RO = append([]string(nil), DefaultSandboxRO...)
	}
	if s.MemoryMb == 0 {
		s.MemoryMb = DefaultSandboxMemoryMb
	}
	if s.Pids == 0 {
		s.Pids = DefaultSandboxPids
	}
	if s.TimeoutSec == 0 {
		s.TimeoutSec = DefaultSandboxTimeout
	}
	if s.TmpMb == 0 {
		s.TmpMb = DefaultSandboxTmpMb
	}
}

// validate rejects a block whose values would become bwrap flags as-is: argv
// is an attack surface here (CVE-2026-55887), so paths must be absolute and
// every enum must be known.
func (s *Sandbox) validate() string {
	switch s.Mode {
	case SandboxModeNone, SandboxModeBwrap:
	default:
		return fmt.Sprintf("sandbox.mode: недопустимое значение %q, допустимые: none, bwrap", s.Mode)
	}
	switch s.OnUnavailable {
	case OnUnavailableDeny, OnUnavailableWarn, OnUnavailableAllow:
	default:
		return fmt.Sprintf("sandbox.onUnavailable: недопустимое значение %q, допустимые: deny, warn, allow", s.OnUnavailable)
	}
	switch s.Network {
	case SandboxNetworkNone, SandboxNetworkAllow:
	default:
		return fmt.Sprintf("sandbox.network: недопустимое значение %q, допустимые: none, allow", s.Network)
	}
	for _, field := range []struct {
		name  string
		paths []string
	}{{"ro", s.RO}, {"rw", s.RW}} {
		for _, p := range field.paths {
			if !filepath.IsAbs(p) || strings.HasPrefix(p, "-") {
				return fmt.Sprintf("sandbox.%s: %q — нужен абсолютный путь", field.name, p)
			}
		}
	}
	if s.MemoryMb < 0 || s.Pids < 0 || s.TimeoutSec < 0 || s.TmpMb < 0 {
		return "sandbox: memoryMb, pids, tmpMb и timeoutSec не могут быть отрицательными"
	}
	return ""
}

// CallTimeout — свой предел одного вызова инструмента; 0 — действует
// requestTimeout набора.
func (s *Server) CallTimeout() time.Duration {
	if s.Sandbox == nil || s.Sandbox.Mode == SandboxModeNone || s.Sandbox.TimeoutSec <= 0 {
		return 0
	}
	return time.Duration(s.Sandbox.TimeoutSec) * time.Second
}

// Warnings — некритичные замечания: npx/uvx без пина версии ставят «сегодняшний
// latest», а не тот код, который проверяли.
func (s *Server) Warnings() []string {
	var out []string
	if sb := s.Sandbox; sb != nil && sb.Mode == SandboxModeBwrap {
		// RLIMIT_AS — виртуальная память: node падает даже на 1 ГиБ.
		if sb.MemoryMb > 0 && sb.MemoryMb < 2048 && isNodeCommand(s.Command) {
			out = append(out, fmt.Sprintf("sandbox.memoryMb=%d: node/npx не поднимется, нужно ≥2048", sb.MemoryMb))
		}
	}
	if sb := s.Sandbox; sb != nil && sb.Mode == SandboxModeNone &&
		(sb.MemoryMb > 0 || sb.Pids > 0 || sb.TmpMb > 0 || sb.TimeoutSec > 0 || len(sb.RO) > 0 || len(sb.RW) > 0) {
		out = append(out, "sandbox.mode=none: лимиты и монтирования из блока не применяются")
	}
	for _, name := range s.EnvAllow {
		if _, ok := s.Env[name]; ok {
			continue
		}
		if _, ok := os.LookupEnv(name); !ok {
			out = append(out, fmt.Sprintf("envAllow: %s не задана в окружении — сервер получит пусто", name))
		}
	}
	if len(s.Command) == 0 {
		return out
	}
	switch filepath.Base(s.Command[0]) {
	case "npx", "uvx":
		pinned := false
		for _, a := range s.Command[1:] {
			if strings.HasPrefix(a, "-") {
				continue
			}
			if strings.Contains(strings.TrimPrefix(a, "@"), "@") || strings.Contains(a, "==") {
				pinned = true
			}
			break
		}
		if !pinned {
			out = append(out, fmt.Sprintf("%s без фиксации версии: код может подмениться", filepath.Base(s.Command[0])))
		}
	}
	return out
}

// isNodeCommand — команда, которой нужен запас виртуальной памяти.
func isNodeCommand(argv []string) bool {
	if len(argv) == 0 {
		return false
	}
	switch filepath.Base(argv[0]) {
	case "node", "npx", "npm", "pnpm", "yarn", "bun":
		return true
	}
	return false
}

// untrusted требует песочницы: сервер без неё может выгрести ключи хоста,
// а тег ставится именно на недоверенные серверы.
func (s *Server) untrusted() bool {
	for _, tag := range s.Tags {
		if strings.EqualFold(tag, "untrusted") {
			return true
		}
	}
	return false
}

// OAuth tunes the client-side authorization code flow for one server. An empty
// block is fine: the flow starts only when the server answers 401 or 403.
type OAuth struct {
	Disabled     bool     `json:"disabled,omitempty"`
	CallbackPort int      `json:"callbackPort,omitempty"` // loopback, default 8947
	RedirectURL  string   `json:"redirectUrl,omitempty"`
	ClientID     string   `json:"clientId,omitempty"`
	ClientSecret string   `json:"clientSecret,omitempty"`
	Scopes       []string `json:"scopes,omitempty"`
}

// DefaultCallbackPort is the loopback port the redirect listener uses unless a
// config overrides it. Fixed on purpose: some authorization servers only accept
// a redirect URI registered by hand.
const DefaultCallbackPort = 8947

// validate returns a defect description, empty when the block is usable.
func (o *OAuth) validate(prefix string) string {
	if o == nil {
		return ""
	}
	if o.CallbackPort < 0 || o.CallbackPort > 65535 {
		return fmt.Sprintf("%s.callbackPort: недопустимое значение %d: порт 0–65535", prefix, o.CallbackPort)
	}
	if o.ClientSecret != "" && o.ClientID == "" {
		return prefix + ".clientSecret указан без clientId"
	}
	if o.RedirectURL != "" {
		u, err := url.Parse(o.RedirectURL)
		if err != nil || u.Scheme != "http" || u.Hostname() == "" || !isLoopbackHostname(u.Hostname()) {
			safeURL := ScrubSecrets(o.RedirectURL, appendURLSecrets(nil, o.RedirectURL))
			return fmt.Sprintf("%s.redirectUrl: нужен http:// на loopback-адресе, получено %q", prefix, safeURL)
		}
	}
	return ""
}

func isLoopbackHostname(host string) bool {
	host = strings.Trim(host, "[]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// ParseOAuth декодирует oauth-блок сервера теми же правилами, что Load:
// объект, допустимый callbackPort и секрет только вместе с clientId. Нужен
// реестру, чтобы панель не сохранила блок, который набор пометит дефектным.
func ParseOAuth(raw json.RawMessage) (*OAuth, string) {
	var o OAuth
	if err := json.Unmarshal(raw, &o); err != nil {
		return nil, "oauth: ожидался объект"
	}
	if msg := o.validate("oauth"); msg != "" {
		return nil, msg
	}
	return &o, ""
}

// merge lays one server's block over the set-wide one.
func (o *OAuth) merge(global *OAuth) *OAuth {
	out := &OAuth{}
	for _, src := range []*OAuth{global, o} {
		if src == nil {
			continue
		}
		if src.Disabled {
			out.Disabled = true
		}
		if src.CallbackPort != 0 {
			out.CallbackPort = src.CallbackPort
		}
		if src.RedirectURL != "" {
			out.RedirectURL = src.RedirectURL
		}
		if src.ClientID != "" {
			out.ClientID = src.ClientID
		}
		if src.ClientSecret != "" {
			out.ClientSecret = src.ClientSecret
		}
		if len(src.Scopes) > 0 {
			out.Scopes = src.Scopes
		}
	}
	if out.CallbackPort == 0 {
		out.CallbackPort = DefaultCallbackPort
	}
	if out.RedirectURL == "" {
		out.RedirectURL = fmt.Sprintf("http://127.0.0.1:%d/callback", out.CallbackPort)
	}
	return out
}

// PermissionAction is allow or deny; lazy-mcp's "ask" is not implemented.
type PermissionAction string

const (
	PermissionAllow PermissionAction = "allow"
	PermissionDeny  PermissionAction = "deny"
)

// Permissions is the experimental allow/deny block, on the top level or one
// server. Without it everything is allowed.
type Permissions struct {
	Default PermissionAction `json:"default,omitempty"`
	Rules   []Rule           `json:"rules,omitempty"`
}

// Rule matches the command name by glob; Server is only allowed on global
// rules and matches the server name (default "*").
type Rule struct {
	Server  string           `json:"server,omitempty"`
	Pattern string           `json:"pattern"`
	Action  PermissionAction `json:"action"`
	Message string           `json:"message,omitempty"`
}

// validate returns a defect description, empty when the block is usable.
func (p *Permissions) validate(prefix string, global bool) string {
	if p == nil {
		return ""
	}
	switch p.Default {
	case "", PermissionAllow, PermissionDeny:
	default:
		return fmt.Sprintf("%s.default: недопустимое значение %q: допустимо allow или deny", prefix, p.Default)
	}
	for i, r := range p.Rules {
		rp := fmt.Sprintf("%s.rules[%d]", prefix, i)
		if r.Pattern == "" {
			return rp + ".pattern: пустой шаблон"
		}
		switch r.Action {
		case PermissionAllow, PermissionDeny:
		default:
			return fmt.Sprintf("%s.action: ожидалось allow или deny, получено %q", rp, r.Action)
		}
		if !global && r.Server != "" {
			return rp + ".server допустим только в глобальном блоке"
		}
	}
	return ""
}

// UnmarshalJSON accepts both command forms: the array form and the legacy
// `"command": "npx"` plus `"args": […]`.
func (s *Server) UnmarshalJSON(data []byte) error {
	type raw struct {
		Name        string          `json:"name"`
		Description string          `json:"description"`
		Transport   string          `json:"transport"`
		Command     json.RawMessage `json:"command"`
		Args        []string        `json:"args"`
		Cwd         string          `json:"cwd"`
		Env         map[string]any  `json:"env"`
		URL         string          `json:"url"`
		Headers     map[string]any  `json:"headers"`
		Tags        []string        `json:"tags"`
		Enabled     *bool           `json:"enabled"`
		Permissions json.RawMessage `json:"permissions"`
		OAuth       *OAuth          `json:"oauth"`
		Sandbox     json.RawMessage `json:"sandbox"`
		EnvAllow    []string        `json:"envAllow"`
		Expose      json.RawMessage `json:"expose"`
		SkillsDir   string          `json:"skillsDir"`
		// SkillsPriority выбирает источник, когда заданы оба: extension | dir.
		SkillsPriority string   `json:"skillsPriority"`
		Hint           string   `json:"hint"`
		Aliases        []string `json:"aliases"`
	}
	var r raw
	if err := json.Unmarshal(data, &r); err != nil {
		return err
	}
	s.Name, s.Description, s.Cwd, s.URL, s.Tags = r.Name, r.Description, r.Cwd, r.URL, r.Tags
	s.SkillsDir = r.SkillsDir
	s.SkillsPriority = r.SkillsPriority
	s.Hint = r.Hint
	s.Aliases = r.Aliases
	s.Transport = TransportKind(r.Transport)
	s.Enabled = r.Enabled == nil || *r.Enabled
	if len(r.Command) > 0 {
		var argv []string
		if err := json.Unmarshal(r.Command, &argv); err == nil {
			s.Command = argv
		} else {
			var one string
			if err := json.Unmarshal(r.Command, &one); err != nil {
				return fmt.Errorf("command: ожидалась строка или массив строк")
			}
			s.Command = append([]string{one}, r.Args...)
		}
	}
	s.Env = stringMap(r.Env, &s.ConfigError, "env")
	s.EnvAllow = r.EnvAllow
	s.Headers = stringMap(r.Headers, &s.ConfigError, "headers")
	s.decodeSandbox(r.Sandbox)
	s.decodePermissions(r.Permissions)
	s.decodeExpose(r.Expose)
	if msg := r.OAuth.validate("oauth"); msg != "" {
		if s.ConfigError == "" {
			s.ConfigError = msg
		}
	} else if r.OAuth != nil {
		s.OAuth = r.OAuth
	}
	return nil
}

// decodePermissions soft-fails a broken block onto the server, like lazy-mcp.
func (s *Server) decodePermissions(data json.RawMessage) {
	p, msg := ParsePermissions(data)
	if msg != "" {
		if s.ConfigError == "" {
			s.ConfigError = msg
		}
		return
	}
	if p != nil {
		s.Permissions = p
	}
}

// decodeSandbox soft-fails: a typo in the block must not brick the whole file.
func (s *Server) decodeSandbox(data json.RawMessage) {
	if len(data) == 0 || string(data) == "null" {
		return
	}
	var sb Sandbox
	if err := json.Unmarshal(data, &sb); err != nil {
		if s.ConfigError == "" {
			s.ConfigError = "sandbox: " + err.Error()
		}
		return
	}
	// Опечатка в имени поля иначе молча даёт умолчание: "memoryMB" или
	// "networkk" выглядели бы как «настроено», а сервер шёл бы с дефолтами.
	if unknown := UnknownSandboxKeys(data); len(unknown) > 0 {
		if s.ConfigError == "" {
			s.ConfigError = "sandbox: неизвестные поля: " + strings.Join(unknown, ", ")
		}
		return
	}
	s.Sandbox = &sb
}

// Exposed surfaces a server may contribute to the proxy.
const (
	ExposeResources = "resources"
	ExposePrompts   = "prompts"
	ExposeSkills    = "skills"
)

// Sources of a server's skills: when both are configured, SkillsPriority names
// the one served. Empty means the extension.
const (
	SkillsPriorityExtension = "extension"
	SkillsPriorityDir       = "dir"
)

// ParseExpose reads the expose block: absent or null is no surfaces at all.
// The kinds themselves are checked by validateSandbox, so Load, Check and the
// registry agree on what a valid list is.
func ParseExpose(data json.RawMessage) ([]string, string) {
	if len(data) == 0 || string(data) == "null" {
		return nil, ""
	}
	var list []string
	if err := json.Unmarshal(data, &list); err != nil {
		return nil, "expose: ожидался массив строк: " + err.Error()
	}
	return list, ""
}

// decodeExpose soft-fails a broken block onto the server; the allowed values are
// checked in validateSandbox, so Check and Load agree.
func (s *Server) decodeExpose(data json.RawMessage) {
	list, msg := ParseExpose(data)
	if msg != "" {
		if s.ConfigError == "" {
			s.ConfigError = msg
		}
		return
	}
	s.Expose = list
}

// sandboxFields — единственные имена, которые понимает Sandbox.
var sandboxFields = map[string]bool{
	"mode": true, "onUnavailable": true, "ro": true, "rw": true,
	"network": true, "memoryMb": true, "pids": true, "timeoutSec": true, "tmpMb": true,
}

// UnknownSandboxKeys возвращает имена полей sandbox, которых нет в схеме.
func UnknownSandboxKeys(data json.RawMessage) []string {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil
	}
	var out []string
	for k := range raw {
		if !sandboxFields[k] {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

func stringMap(in map[string]any, configErr *string, field string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		str, ok := v.(string)
		if !ok {
			if *configErr == "" {
				*configErr = fmt.Sprintf("%s.%s: ожидалась строка", field, k)
			}
			continue
		}
		out[k] = str
	}
	return out
}

var (
	varRefPattern  = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)
	fileRefPattern = regexp.MustCompile(`\{file:([^}]+)\}`)
)

// EnvRefs возвращает имена ${VAR} в порядке появления, без повторов. Одна
// грамматика на всех: раскрывает config, а проверяют набор и doctor.
func EnvRefs(text string) []string {
	var out []string
	seen := map[string]bool{}
	for _, m := range varRefPattern.FindAllStringSubmatch(text, -1) {
		if !seen[m[1]] {
			seen[m[1]] = true
			out = append(out, m[1])
		}
	}
	return out
}

// HasFileRef сообщает, есть ли {file:…} в любом месте строки: раскрыватель
// матчит шаблон где угодно, поэтому проверка по префиксу пропускает
// «p{file:/…}» и уносит файл вниз.
func HasFileRef(value string) bool {
	return fileRefPattern.MatchString(value)
}

// ReservedEnvPrefixes — переменные менеджера и хранилища секретов. Их имена
// не уходят вниз ни через env/envAllow, ни через ${VAR} набора: иначе сервер
// получает пароль панели или токен OpenBao.
var ReservedEnvPrefixes = []string{"MCPRIG_", "BAO_", "OPENBAO_"}

// ReservedEnvName — имя принадлежит менеджеру, а не нижестоящему серверу.
// Сравнение без учёта регистра: os.LookupEnv на Windows ищет переменную
// регистронезависимо, поэтому «mcprig_password» выдал бы пароль панели.
func ReservedEnvName(name string) bool {
	for _, prefix := range ReservedEnvPrefixes {
		if len(name) >= len(prefix) && strings.EqualFold(name[:len(prefix)], prefix) {
			return true
		}
	}
	return false
}

// reservedEnvName — резервное имя в envAllow/env вместе с текстом ошибки;
// пустая строка — нарушений нет.
func reservedEnvName(s *Server) string {
	for _, name := range s.EnvAllow {
		if ReservedEnvName(name) {
			return fmt.Sprintf("envAllow «%s»: резервный префикс, передача вниз запрещена", name)
		}
	}
	names := make([]string, 0, len(s.Env))
	for name := range s.Env {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if ReservedEnvName(name) {
			return fmt.Sprintf("env «%s»: резервный префикс, передача вниз запрещена", name)
		}
	}
	return ""
}

// expandSecrets resolves the two reference forms the TS manager supports:
// `{file:/abs/path}` reads a secret file (one trailing newline stripped),
// `${VAR}` takes the variable from the process environment. A relative secret
// path or an unset variable is an error; the caller turns it into a ConfigError.
func expandSecrets(value string) (string, error) {
	return expandSecretsWith(value, os.LookupEnv)
}

// expandSecretsWith is expandSecrets over an explicit lookup: probe resolves
// through the manager's secret chain instead of the process environment.
func expandSecretsWith(value string, lookup func(string) (string, bool)) (string, error) {
	var firstErr error
	out := fileRefPattern.ReplaceAllStringFunc(value, func(match string) string {
		if firstErr != nil {
			return match
		}
		path := strings.TrimSpace(match[len("{file:") : len(match)-1])
		if !filepath.IsAbs(path) {
			firstErr = fmt.Errorf("{file:%s}: нужен абсолютный путь", path)
			return match
		}
		data, err := os.ReadFile(path)
		if err != nil {
			firstErr = fmt.Errorf("{file:%s}: %w", path, err)
			return match
		}
		return strings.TrimSuffix(strings.TrimSuffix(string(data), "\n"), "\r")
	})
	if firstErr != nil {
		return "", firstErr
	}
	out = varRefPattern.ReplaceAllStringFunc(out, func(match string) string {
		if firstErr != nil {
			return match
		}
		name := match[2 : len(match)-1]
		val, ok := lookup(name)
		if !ok {
			firstErr = fmt.Errorf("переменная %s не задана в окружении", name)
			return match
		}
		return val
	})
	return out, firstErr
}

// reservedRef — резервное имя ${VAR} в тексте: раскрывать его нельзя, значение
// ушло бы в env или заголовок нижестоящего сервера.
func reservedRef(text string) (string, bool) {
	for _, m := range varRefPattern.FindAllStringSubmatch(text, -1) {
		if ReservedEnvName(m[1]) {
			return m[1], true
		}
	}
	return "", false
}

func (s *Server) expandSecretsWith(lookup func(string) (string, bool)) {
	expandMap := func(field string, m map[string]string) {
		for key, value := range m {
			if name, ok := reservedRef(value); ok {
				if s.ConfigError == "" {
					s.ConfigError = fmt.Sprintf("%s.%s: переменная ${%s} — резервный префикс, передача вниз запрещена", field, key, name)
				}
				continue
			}
			out, err := expandSecretsWith(value, lookup)
			if err != nil {
				if s.ConfigError == "" {
					s.ConfigError = fmt.Sprintf("%s.%s: %v", field, key, err)
				}
				continue
			}
			m[key] = out
		}
	}
	expandMap("env", s.Env)
	expandMap("headers", s.Headers)
	// skillsDir — путь, а не секрет: {file:…} здесь запрещён целиком, даже
	// абсолютный. ${VAR} раскрывается тем же раскрывателем, что env/headers,
	// но уходит в текст пути, поэтому служебные имена отбиваются как везде.
	if s.SkillsDir != "" {
		if HasFileRef(s.SkillsDir) {
			if s.ConfigError == "" {
				s.ConfigError = "skillsDir: {file:…} недопустим: это путь, а не секрет"
			}
		} else if name, ok := reservedRef(s.SkillsDir); ok {
			if s.ConfigError == "" {
				s.ConfigError = fmt.Sprintf("skillsDir: переменная ${%s} — резервный префикс, передача вниз запрещена", name)
			}
		} else if out, err := expandSecretsWith(s.SkillsDir, lookup); err != nil {
			if s.ConfigError == "" {
				s.ConfigError = fmt.Sprintf("skillsDir: %v", err)
			}
		} else {
			s.SkillsDir = out
		}
	}
}

// validate fills ConfigError. Returns false when the entry is unusable.
func (s *Server) validate() bool {
	if s.ConfigError != "" {
		return false
	}
	return s.validateSandbox(s.Sandbox)
}

// skillsDirMaxLen — предел длины пути: PATH_MAX в Linux (4096 байт вместе с
// завершающим NUL), длиннее не откроет ни одна ФС.
const skillsDirMaxLen = 4096

// SkillsDirProblem reports why dir cannot be a server's skills directory. Only
// the rules that need no set directory live here; Load adds the
// skills-downstream/lock refusal once it knows that directory. An absolute path
// is taken as is, a relative one must be clean and stay inside the set.
func SkillsDirProblem(dir string) string {
	if dir == "" {
		return ""
	}
	switch {
	case strings.ContainsRune(dir, 0):
		return "NUL-байт в пути недопустим"
	case len(dir) > skillsDirMaxLen:
		return fmt.Sprintf("путь длиннее %d байт", skillsDirMaxLen)
	case strings.Contains(dir, `\`):
		return "обратный слэш не допускается"
	}
	if filepath.IsAbs(dir) {
		return ""
	}
	// Относительный путь с первым компонентом skills-downstream/lock заведомо
	// лежит в запрещённом поддереве набора: это видно и без setDir, поэтому
	// Check (и API) отбивает его сразу, а не только Load.
	if first, _, _ := strings.Cut(dir, "/"); first == "skills-downstream" || first == "skills.lock.json" {
		return "путь в запрещённом поддереве набора: skills-downstream и skills.lock.json (файл блокировки) не читаются"
	}
	for _, part := range strings.Split(dir, "/") {
		if part == ".." {
			return "«..» в пути не допускается"
		}
	}
	if path.Clean(dir) != dir {
		return "путь должен быть очищен: без «./», двойных и хвостовых слэшей"
	}
	return ""
}

// SetSkillsDirProblem reports why dir cannot be the set's skills directory.
// An empty dir is the default "skills" and is valid; otherwise the path is
// relative to the set directory (absolute paths would leave it) and is not
// the set directory itself ("."). The rest are SkillsDirProblem's rules, so a
// set-level caller cannot accept what the server-level check rejects.
func SetSkillsDirProblem(dir string) string {
	if dir == "" {
		return ""
	}
	if path.IsAbs(dir) || filepath.IsAbs(dir) {
		return "нужен путь относительно каталога набора, а не абсолютный"
	}
	if msg := SkillsDirProblem(dir); msg != "" {
		return msg
	}
	if dir == "." {
		return "«.» в пути не допускается"
	}
	return ""
}

// forbiddenSkillsDir reports a path that would let a set approve its own
// skills: the set directory itself or an ancestor of it (a tool dir must not
// contain the set), inside <setDir>/skills-downstream, or the lock file itself.
// Symlinks are resolved first — a link into the forbidden tree is the same tree
// — while a path that does not exist yet keeps its literal tail. Load calls it
// after resolving a relative path against the set directory.
func forbiddenSkillsDir(dir, setDir string) string {
	dir = filepath.Clean(dir)
	setDir = filepath.Clean(setDir)
	resolved := resolveSkillsPath(dir)
	setResolved := resolveSkillsPath(setDir)
	inside := func(parent, child string) bool {
		rel, err := filepath.Rel(parent, child)
		return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
	}
	if resolved == setResolved {
		return fmt.Sprintf("skillsDir: %s — каталог набора: инструмент не должен читать сам набор", resolved)
	}
	if inside(resolved, setResolved) {
		return fmt.Sprintf("skillsDir: %s — предок каталога набора %s: инструмент не должен содержать набор", resolved, setResolved)
	}
	// Кандидаты резолвятся тоже: skills-downstream или lock сами могут быть
	// симлинком, и тогда литеральный путь не совпал бы с целью.
	for _, down := range []string{
		filepath.Join(setDir, "skills-downstream"),
		filepath.Join(setResolved, "skills-downstream"),
	} {
		if link := resolveSkillsPath(down); inside(link, resolved) {
			return fmt.Sprintf("skillsDir: %s внутри %s — набор не должен одобрять свои же копии", resolved, link)
		}
	}
	for _, lock := range []string{
		filepath.Join(setDir, "skills.lock.json"),
		filepath.Join(setResolved, "skills.lock.json"),
	} {
		if link := resolveSkillsPath(lock); resolved == link {
			return fmt.Sprintf("skillsDir: %s — файл блокировки набора, скиллы из него не читаются", resolved)
		}
	}
	return ""
}

// ForbiddenSkillsDir is forbiddenSkillsDir for the dir-skills reader: it
// re-checks the resolved directory on every read, so a symlink retargeted into
// the set's own copies after Load cannot turn them into trusted skills. An
// empty setDir (a server built outside Load) skips the check.
func ForbiddenSkillsDir(dir, setDir string) string {
	if setDir == "" {
		return ""
	}
	return forbiddenSkillsDir(dir, setDir)
}

// resolveSkillsPath resolves the symlinks of every prefix that exists today and
// keeps the rest literal: EvalSymlinks fails on a missing path, but the literal
// tail cannot hide a symlink that does not exist yet.
func resolveSkillsPath(p string) string {
	p = filepath.Clean(p)
	tail := ""
	cur := p
	for {
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			return filepath.Join(resolved, tail)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return p
		}
		tail = filepath.Join(filepath.Base(cur), tail)
		cur = parent
	}
}

// validateSandbox — те же правила над явно переданным блоком песочницы:
// Check проверяет копию, не трогая общий объект реестра.
func (s *Server) validateSandbox(sandbox *Sandbox) bool {
	if s.Name == "" {
		s.ConfigError = "у сервера нет имени"
		return false
	}
	if name := reservedEnvName(s); name != "" {
		s.ConfigError = name
		return false
	}
	// Неизвестный вид — ошибка, а не тихое «ничего не отдаём»: опечатка в
	// "ressources" иначе выглядела бы как сознательный запрет.
	for _, kind := range s.Expose {
		if kind != ExposeResources && kind != ExposePrompts && kind != ExposeSkills {
			s.ConfigError = fmt.Sprintf("expose: неизвестный вид %q (допустимо resources, prompts, skills)", kind)
			return false
		}
	}
	// skillsDir и expose:["skills"] допустимы вместе: активный источник
	// выбирает skillsPriority, а проигравший не читается вовсе. Опечатка в
	// приоритете не должна тихо выбрать источник, поэтому неизвестное
	// значение — ConfigError, как у expose.
	switch s.SkillsPriority {
	case "", SkillsPriorityExtension, SkillsPriorityDir:
	default:
		s.ConfigError = fmt.Sprintf("skillsPriority: неизвестное значение %q (допустимо extension, dir)", s.SkillsPriority)
		return false
	}
	if msg := SkillsDirProblem(s.SkillsDir); msg != "" {
		s.ConfigError = "skillsDir: " + msg
		return false
	}
	switch s.Transport {
	case "":
		switch {
		case s.URL != "":
			s.Transport = TransportHTTP
		case len(s.Command) > 0:
			s.Transport = TransportStdio
		default:
			s.ConfigError = "не удалось определить тип: ни url, ни command"
			return false
		}
	case TransportStdio:
		if len(s.Command) == 0 {
			s.ConfigError = "для stdio нужен command"
			return false
		}
		if s.URL != "" {
			s.ConfigError = "у stdio не бывает url"
			return false
		}
	case TransportHTTP:
		if s.URL == "" {
			s.ConfigError = "для http нужен url"
			return false
		}
		if len(s.Command) > 0 {
			s.ConfigError = "у http не бывает command"
			return false
		}
	default:
		s.ConfigError = fmt.Sprintf("неизвестный transport %q", s.Transport)
		return false
	}
	if s.Cwd != "" && s.Transport != TransportStdio {
		s.ConfigError = "cwd допустим только для stdio"
		return false
	}
	if sandbox != nil {
		if s.Transport != TransportStdio {
			s.ConfigError = "sandbox допустим только для stdio"
			return false
		}
		sandbox.setDefaults()
		if msg := sandbox.validate(); msg != "" {
			s.ConfigError = msg
			return false
		}
	}
	if s.untrusted() && (sandbox == nil || sandbox.Mode == SandboxModeNone) {
		s.ConfigError = "тег untrusted требует sandbox: сервер без изоляции не стартует"
		return false
	}
	// warn/allow разрешают старт без изоляции, когда bwrap недоступен, — для
	// untrusted это тот же запуск без песочницы, только тише.
	if s.untrusted() && sandbox.OnUnavailable != OnUnavailableDeny {
		s.ConfigError = fmt.Sprintf("тег untrusted требует sandbox.onUnavailable=deny, задано %q", sandbox.OnUnavailable)
		return false
	}
	return true
}

// Check прогоняет те же правила, что Load, над сервером, собранным снаружи
// файла: реестр проверяет вход до записи, а probe/browse берут
// PrepareForConnect. Работает на копии: стор отдаёт общий объект, а
// setDefaults и ConfigError — запись в него. Пустая строка — сервер годен.
func (s *Server) Check() string {
	tmp := *s
	tmp.ConfigError = ""
	if s.Sandbox != nil {
		cp := *s.Sandbox
		tmp.Sandbox = &cp
	}
	if tmp.validateSandbox(tmp.Sandbox) {
		return ""
	}
	return tmp.ConfigError
}

// PrepareForConnect returns a copy of srv prepared exactly as Load prepares a
// server for the set process: env/header value references resolved through
// lookup (nil — the process environment), reserved names rejected, transport
// inferred and sandbox defaults filled. probe and browse connect this copy, so
// their verdict matches the set's instead of following a second set of rules.
func (s *Server) PrepareForConnect(lookup func(string) (string, bool)) *Server {
	cp := *s
	if s.Env != nil {
		cp.Env = make(map[string]string, len(s.Env))
		for k, v := range s.Env {
			cp.Env[k] = v
		}
	}
	if s.Headers != nil {
		cp.Headers = make(map[string]string, len(s.Headers))
		for k, v := range s.Headers {
			cp.Headers[k] = v
		}
	}
	if s.Sandbox != nil {
		sb := *s.Sandbox
		sb.RO = append([]string(nil), s.Sandbox.RO...)
		sb.RW = append([]string(nil), s.Sandbox.RW...)
		cp.Sandbox = &sb
	}
	if lookup == nil {
		lookup = os.LookupEnv
	}
	cp.expandSecretsWith(lookup)
	cp.validate()
	return &cp
}

// HTTPTransport is the listener the set exposes to MCP clients.
type HTTPTransport struct {
	Type      string `json:"type,omitempty"`
	Host      string `json:"host,omitempty"`
	Port      int    `json:"port,omitempty"`
	Path      string `json:"path,omitempty"`
	AuthToken string `json:"authToken,omitempty"`
	// AuthTokens — все действующие ключи набора: принимается любой из них.
	// authToken остаётся ради файлов с одним ключом; пустой список означает
	// «смотреть на authToken».
	AuthTokens []string `json:"authTokens,omitempty"`
	// AllowAnonymous lets the listener start without an authToken and accepts
	// requests carrying no Authorization header; a presented token is still
	// checked. Set only for an open set.
	AllowAnonymous bool     `json:"allowAnonymous,omitempty"`
	AllowedHosts   []string `json:"allowedHosts,omitempty"`
	// ServiceToken — секрет набора для служебных вызовов панели: только с ним
	// /stats отдаёт полный снимок, а не редакцию. Пусто — набор стартует и
	// всегда отдаёт редакцию (fail closed без отказа в запуске).
	ServiceToken string `json:"serviceToken,omitempty"`
	// ClientNames — имя клиента из подписи ключа: отпечаток ключа (6 hex от
	// sha256 токена) → подпись. Отпечаток, а не токен: ключ набора в конфиг
	// набора не попадает, а метка в статистике становится человеческой.
	ClientNames map[string]string `json:"clientNames,omitempty"`
	// KeyProfiles — профиль ключа по его отпечатку; ключ без профиля не
	// ограничен ничем, кроме permissions. Отпечаток, а не метка: метку клиент
	// называет сам.
	KeyProfiles map[string]string `json:"keyProfiles,omitempty"`
	// ToolOutTTL — сколько живёт выгрузка усечённого ответа, длительностью
	// ("24h"). Маркер обещает файл на этот срок, поэтому набор берёт его из
	// реестра: у набора под панелью MCPRIG_TOOLOUT_TTL не доезжает. Пусто —
	// переменная окружения, затем DefaultTTL.
	ToolOutTTL string `json:"toolOutTtl,omitempty"`
	// ToolOutMax — объём tool-out на каталог ("256MiB"). Зеркало ToolOutTTL:
	// окружение панели до ребёнка не доходит, поэтому набор, который чистит
	// каталог сам, берёт объём из конфига. Пусто — переменная окружения
	// MCPRIG_TOOLOUT_MAX, затем DefaultMax.
	ToolOutMax string `json:"toolOutMax,omitempty"`
	// ToolOutBase — внешний адрес набора (scheme://host[:port]), которым клиент
	// добирается до /tool-out: набор пишет его в маркер усечённого ответа.
	// Пусто — база берётся из Host запроса, который принёс ответ; относительный
	// /tool-out/… остаётся только для stdio и пустого/битого Host. Панель
	// пишет сюда только MCPRIG_PUBLIC_URL (схема и явный порт); без него
	// процесс набора сам берёт конкретный configured host и фактический порт
	// слушателя — порт из Port не годится, когда -addr назвал другой.
	ToolOutBase string `json:"toolOutBase,omitempty"`
	// SetID — id набора, которому принадлежит этот слушатель. Маркер /tool-out
	// несёт его в пути (/tool-out/<set>/<dump>), чтобы прокси на общем origin
	// развёл наборы по пути. Пусто — ручной serve без набора: путь прежний,
	// /tool-out/<dump>.
	SetID string `json:"setId,omitempty"`
}

type HealthMonitor struct {
	Interval int `json:"interval,omitempty"` // ms
	Timeout  int `json:"timeout,omitempty"`  // ms
}

// Search tunes the `search_tools` pipeline: dense candidates and a deciding
// model on top of BM25F. Every field is optional; without them search stays
// lexical and makes no network call.
type Search struct {
	// EmbeddingsEndpoint is an OpenAI-compatible base ("http://127.0.0.1:8787/v1"):
	// the query and the catalog are embedded against {endpoint}/embeddings.
	EmbeddingsEndpoint string `json:"embeddings_endpoint,omitempty"`
	EmbeddingsModel    string `json:"embeddings_model,omitempty"`
	// RerankEndpoint defaults to https://openrouter.ai/api/alpha/decisions.
	RerankEndpoint string `json:"rerank_endpoint,omitempty"`
	RerankModel    string `json:"rerank_model,omitempty"`
	RerankKey      string `json:"rerank_key,omitempty"`
	// VectorCache — каталог для векторов каталога на диске. Пусто — кэш только
	// в памяти, и после рестарта векторы считаются заново.
	VectorCache string `json:"vector_cache,omitempty"`
	// QueryEmbedTimeout — предел синхронного эмбеддинга запроса (Go duration).
	// Пусто, битое или <=0 — DefaultQueryEmbedTimeout (4s).
	QueryEmbedTimeout string `json:"query_embed_timeout,omitempty"`
	// RerankTimeout — предел одной попытки решающей модели (Go duration).
	// Пусто, битое или <=0 — DefaultRerankTimeout (4s).
	RerankTimeout string `json:"rerank_timeout,omitempty"`
}

// DefaultQueryEmbedTimeout и DefaultRerankTimeout — бюджеты внешних вызовов
// поиска, когда query_embed_timeout/rerank_timeout не заданы: их сумма 8s
// остаётся меньше общего бюджета конвейера (10s).
const (
	DefaultQueryEmbedTimeout = 4 * time.Second
	DefaultRerankTimeout     = 4 * time.Second
)

// QueryEmbedTimeoutDuration — предел синхронного эмбеддинга запроса.
// Битое или неположительное значение — умолчание: опечатка не должна
// выключать или растягивать ожидание.
func (s *Search) QueryEmbedTimeoutDuration() time.Duration {
	if s == nil {
		return DefaultQueryEmbedTimeout
	}
	d, err := time.ParseDuration(strings.TrimSpace(s.QueryEmbedTimeout))
	if err != nil || d <= 0 {
		return DefaultQueryEmbedTimeout
	}
	return d
}

// RerankTimeoutDuration — предел одной попытки решающей модели.
func (s *Search) RerankTimeoutDuration() time.Duration {
	if s == nil {
		return DefaultRerankTimeout
	}
	d, err := time.ParseDuration(strings.TrimSpace(s.RerankTimeout))
	if err != nil || d <= 0 {
		return DefaultRerankTimeout
	}
	return d
}

// Skills — свои скиллы набора из каталога данных. Встроенный mcprig-usage
// отдаётся всегда; блок управляет только каталогом `<dataDir>/sets/<id>/`.
type Skills struct {
	// Enabled — пусто или true: каталог читается; false: только встроенные.
	Enabled *bool `json:"enabled,omitempty"`
	// Dir — подкаталог каталога набора, по умолчанию "skills". Только
	// относительный очищенный путь без "..".
	Dir string `json:"dir,omitempty"`
}

// Config is one set's file: the servers it proxies plus its listener.
type Config struct {
	Servers        []*Server      `json:"servers"`
	Transport      *HTTPTransport `json:"transport,omitempty"`
	HealthMonitor  *HealthMonitor `json:"healthMonitor,omitempty"`
	RequestTimeout int            `json:"requestTimeout,omitempty"` // ms
	Permissions    *Permissions   `json:"permissions,omitempty"`
	OAuth          *OAuth         `json:"oauth,omitempty"`
	// RateLimit — лимит вызовов на клиента; пустое или нулевое поле — без него.
	RateLimit *RateLimit `json:"rateLimit,omitempty"`
	// Profiles — профили инструментов на ключ, см. internal/config/profiles.go.
	Profiles map[string]*Profile `json:"profiles,omitempty"`
	// Search — необязательный слой поверх BM25F в search_tools.
	Search *Search `json:"search,omitempty"`
	// Skills — свои скиллы набора из каталога данных; nil — только встроенные
	// и каталог по умолчанию.
	Skills *Skills `json:"skills,omitempty"`
	// Prewarm — греть остальные серверы набора по первому контакту клиента.
	// Отсутствие поля — включено: первый клиент ждёт только свой сервер.
	Prewarm *bool `json:"prewarm,omitempty"`
	// IdleTimeout — сколько сервер живёт без вызовов, формат Go duration.
	// Пусто — 10m, "0" — выгрузка выключена.
	IdleTimeout string `json:"idle_timeout,omitempty"`
}

// DefaultIdleTimeout — сколько дочерний сервер остаётся поднятым без вызовов,
// когда idle_timeout не задан. Процессов «просто так» держать не нужно, но и
// гасить раньше жалко: npx поднимается десятками секунд.
const DefaultIdleTimeout = 10 * time.Minute

// WantsPrewarm — греется ли набор по первому контакту клиента.
func (c *Config) WantsPrewarm() bool {
	return c == nil || c.Prewarm == nil || *c.Prewarm
}

// IdleTimeoutDuration — предел простоя сервера; 0 — выгрузка выключена.
// Битое значение — умолчание, а не тихое отключение: иначе опечатка в
// конфиге оставила бы процессы жить вечно.
func (c *Config) IdleTimeoutDuration() time.Duration {
	if c == nil || strings.TrimSpace(c.IdleTimeout) == "" {
		return DefaultIdleTimeout
	}
	d, err := time.ParseDuration(c.IdleTimeout)
	if err != nil || d < 0 {
		return DefaultIdleTimeout
	}
	if d == 0 {
		return 0
	}
	return d
}

// ValidatePublicURL проверяет админский публичный адрес панели: абсолютный
// http(s) с хостом, без query/fragment и без хвостового «/». Адрес становится
// единственным источником OAuth-redirect, поэтому битое значение — отказ
// конфигурации, а не тихий дефолт.
func ValidatePublicURL(raw string) error {
	// По сырой строке: url.Parse("https://host#") даёт пустой Fragment, и
	// значение прошло бы.
	if strings.ContainsAny(raw, "?#") {
		return fmt.Errorf("publicUrl: query и fragment запрещены: %q", raw)
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("publicUrl: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("publicUrl: нужна схема http или https: %q", raw)
	}
	if u.Host == "" {
		return fmt.Errorf("publicUrl: пустой хост: %q", raw)
	}
	if u.User != nil {
		return fmt.Errorf("publicUrl: креденшелы в URL не допускаются: %q", raw)
	}
	if u.RawQuery != "" || u.Fragment != "" || u.ForceQuery {
		return fmt.Errorf("publicUrl: query и fragment запрещены: %q", raw)
	}
	if strings.HasSuffix(u.Path, "/") {
		return fmt.Errorf("publicUrl: хвостовой «/» запрещён: %q", raw)
	}
	return nil
}

// ValidateToolOutBase проверяет транспортный toolOutBase: абсолютный
// http(s)-адрес с хостом, без userinfo, query и fragment. Невалидное
// значение — отказ загрузки конфига, а не тихая подстановка в маркер.
func ValidateToolOutBase(raw string) error {
	// Errors name the field and a neutral reason; the raw value (which may
	// carry credentials or tokens) is never echoed back to stderr/logs.
	if strings.ContainsAny(raw, "?#") {
		return fmt.Errorf("query/fragment недопустим")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("некорректный URL")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("нужна схема http или https")
	}
	if u.Host == "" {
		return fmt.Errorf("пустой хост")
	}
	if u.User != nil {
		return fmt.Errorf("userinfo недопустим")
	}
	if u.RawQuery != "" || u.Fragment != "" || u.ForceQuery {
		return fmt.Errorf("query/fragment недопустим")
	}
	return nil
}

// OAuthFor returns the effective OAuth settings for one server, set-wide block
// under the server's own, defaults filled in.
func (c *Config) OAuthFor(srv *Server) *OAuth {
	var own *OAuth
	if srv != nil {
		own = srv.OAuth
	}
	return own.merge(c.OAuth)
}

// Load reads a config file. A server without a name fails the whole load; a
// server that does not decode is kept with a ConfigError like every other
// defect, so one typo never bricks the set.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var shape struct {
		Servers        []json.RawMessage `json:"servers"`
		Transport      *HTTPTransport    `json:"transport"`
		HealthMonitor  *HealthMonitor    `json:"healthMonitor"`
		RequestTimeout int               `json:"requestTimeout"`
		Permissions    json.RawMessage   `json:"permissions"`
		OAuth          *OAuth            `json:"oauth"`
		RateLimit      json.RawMessage   `json:"rateLimit"`
		Profiles       json.RawMessage   `json:"profiles"`
		Search         *Search           `json:"search"`
		Skills         *Skills           `json:"skills"`
		Prewarm        *bool             `json:"prewarm"`
		IdleTimeout    string            `json:"idle_timeout"`
	}
	if err := json.Unmarshal(data, &shape); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if shape.Transport != nil && shape.Transport.AuthToken != "" {
		if name, ok := reservedRef(shape.Transport.AuthToken); ok {
			return nil, fmt.Errorf("%s: transport.authToken: переменная ${%s} — резервный префикс, передача вниз запрещена", path, name)
		}
		token, err := expandSecrets(shape.Transport.AuthToken)
		if err != nil {
			return nil, fmt.Errorf("%s: transport.authToken: %w", path, err)
		}
		shape.Transport.AuthToken = token
	}
	// authTokens — список из реестра, а не написанный руками: ${VAR} в нём не
	// раскрываем, но и резервный префикс не пропускаем.
	if shape.Transport != nil {
		for i, token := range shape.Transport.AuthTokens {
			if name, ok := reservedRef(token); ok {
				return nil, fmt.Errorf("%s: transport.authTokens[%d]: переменная ${%s} — резервный префикс, передача вниз запрещена", path, i, name)
			}
		}
	}
	if shape.Transport != nil && shape.Transport.ToolOutBase != "" {
		if err := ValidateToolOutBase(shape.Transport.ToolOutBase); err != nil {
			return nil, fmt.Errorf("%s: transport.toolOutBase: %w", path, err)
		}
	}
	cfg := &Config{Transport: shape.Transport, HealthMonitor: shape.HealthMonitor, RequestTimeout: shape.RequestTimeout, Search: shape.Search, Skills: shape.Skills, Prewarm: shape.Prewarm, IdleTimeout: shape.IdleTimeout}
	// Битый idle_timeout — не повод валить набор, но и молча вернуть «без
	// выгрузки» нельзя: процессы копились бы незаметно. Берём умолчание и
	// говорим об этом.
	if shape.IdleTimeout != "" {
		d, err := time.ParseDuration(shape.IdleTimeout)
		if err != nil || d < 0 {
			slog.Default().Warn("idle_timeout отброшен: остаётся 10m", "path", path, "idle_timeout", shape.IdleTimeout)
			cfg.IdleTimeout = ""
		}
	}
	// Битый блок лимита отбрасывается, как и битый глобальный OAuth: опечатка
	// не должна валить набор, а «нет лимита» — сегодняшнее поведение. Молча —
	// нет: владелец должен увидеть, что лимита, на который он рассчитывал, нет.
	if len(shape.RateLimit) > 0 {
		var rl RateLimit
		err := rl.Decode(shape.RateLimit)
		if err == nil {
			if msg := rl.Check(); msg != "" {
				err = errors.New(msg)
			}
		}
		switch {
		case err != nil:
			slog.Default().Warn("rateLimit отброшен: набор работает без лимита", "path", path, "err", err)
		case !rl.Empty():
			cfg.RateLimit = &rl
		}
	}
	// A broken global OAuth block is dropped too: a typo must not brick the set,
	// but the owner must see why the set ended up without an OAuth handler.
	if msg := shape.OAuth.validate("oauth"); msg != "" {
		slog.Default().Warn("блок oauth отброшен", "path", path, "err", msg)
	} else {
		cfg.OAuth = shape.OAuth
	}
	// A broken profiles block is dropped as well: keys that name a profile in
	// it will be refused, which is the safe side of a typo.
	if profiles, err := ParseProfiles(shape.Profiles); err != nil {
		slog.Default().Warn("блок profiles отброшен: ключи, назвавшие профиль, будут отвергаться", "path", path, "err", err)
	} else {
		cfg.Profiles = profiles
	}
	// A broken global block fails the load: dropping it would turn a typo in
	// "deny" into allow-all.
	p, msg := decodeGlobalPermissions(shape.Permissions)
	if msg != "" {
		return nil, fmt.Errorf("%s: %s", path, msg)
	}
	cfg.Permissions = p
	seen := make(map[string]bool, len(shape.Servers))
	setDir := filepath.Dir(path)
	for i, raw := range shape.Servers {
		srv := &Server{}
		if err := json.Unmarshal(raw, srv); err != nil {
			// Битый сервер не валит набор: он остаётся в списке с пометкой,
			// чтобы панель показала причину, а остальные продолжили работать.
			if srv.Name == "" {
				srv.Name = fmt.Sprintf("#%d", i+1)
			} else {
				// Имя занято битой записью: здоровый тёзка получит «дубль
				// имени», иначе поиск по имени молча отдал бы битого.
				seen[srv.Name] = true
			}
			srv.ConfigError = fmt.Sprintf("сервер #%d: %v", i+1, err)
			cfg.Servers = append(cfg.Servers, srv)
			continue
		}
		if srv.Name == "" {
			return nil, fmt.Errorf("%s: сервер #%d без имени", path, i+1)
		}
		if seen[srv.Name] {
			srv.ConfigError = "имя уже занято другим сервером"
		}
		seen[srv.Name] = true
		prepared := srv.PrepareForConnect(nil)
		prepared.SetDir = setDir
		// Относительный путь считается от каталога набора — только здесь он
		// известен; абсолютный остаётся как задан.
		if prepared.SkillsDir != "" && SkillsDirProblem(prepared.SkillsDir) == "" {
			if !filepath.IsAbs(prepared.SkillsDir) {
				prepared.SkillsDir = filepath.Join(setDir, filepath.FromSlash(prepared.SkillsDir))
			}
			if msg := forbiddenSkillsDir(prepared.SkillsDir, setDir); msg != "" && prepared.ConfigError == "" {
				prepared.ConfigError = msg
			}
		}
		cfg.Servers = append(cfg.Servers, prepared)
	}
	return cfg, nil
}

// decodeGlobalPermissions returns the global policy, or a defect description.
// Absent or null means everything is allowed; a malformed block is a defect,
// because dropping it would turn a typo in "deny" into allow-all.
func decodeGlobalPermissions(data json.RawMessage) (*Permissions, string) {
	if len(data) == 0 || string(data) == "null" {
		return nil, ""
	}
	var p Permissions
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		return nil, "permissions: " + err.Error()
	}
	if msg := p.validate("permissions", true); msg != "" {
		return nil, msg
	}
	return &p, ""
}

// Usable reports whether the set can be served: at least one healthy server.
func (c *Config) Usable() []*Server {
	out := make([]*Server, 0, len(c.Servers))
	for _, s := range c.Servers {
		if s.ConfigError == "" && s.Enabled {
			out = append(out, s)
		}
	}
	return out
}
