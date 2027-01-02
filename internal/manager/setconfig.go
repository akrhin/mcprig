package manager

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/akrhin/mcprig/internal/atomicfile"
	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/downstream"
	"github.com/akrhin/mcprig/internal/platform"
	"github.com/akrhin/mcprig/internal/registry"
	"github.com/akrhin/mcprig/internal/safelog"
	"github.com/akrhin/mcprig/internal/safepath"
	"github.com/akrhin/mcprig/internal/stats"
	"github.com/akrhin/mcprig/internal/toollock"
	"github.com/akrhin/mcprig/internal/toolout"
)

// Формат servers.json — вход lazy-mcp `serve`. ${VAR} остаются нераскрытыми:
// подстановку делает процесс набора, у него свои секреты.
type setTransport struct {
	Type      string `json:"type"`
	Host      string `json:"host"`
	Port      int    `json:"port"`
	Path      string `json:"path"`
	AuthToken string `json:"authToken,omitempty"`
	// AuthTokens — все действующие ключи набора: набор принимает любой из
	// них. authToken остаётся рядом ради прежних клиентов файла.
	AuthTokens   []string `json:"authTokens,omitempty"`
	AllowedHosts []string `json:"allowedHosts,omitempty"`
	// AllowAnonymous marks an open set: the proxy listens without a bearer.
	AllowAnonymous bool `json:"allowAnonymous,omitempty"`
	// ServiceToken — доказательство служебного вызова панели: без него
	// заголовок-заявка X-MCPRig-Caller не скрывает вызов из статистики, а
	// /stats отдаёт редакцию.
	ServiceToken string `json:"serviceToken,omitempty"`
	// ClientNames — подпись ключа по отпечатку: набор берёт её в метку
	// клиента статистики. Отпечаток, а не токен.
	ClientNames map[string]string `json:"clientNames,omitempty"`
	// KeyProfiles — профиль ключа по отпечатку: набор находит им профиль
	// вызывающего. Отпечаток, а не подпись: подпись клиент называет сам.
	KeyProfiles map[string]string `json:"keyProfiles,omitempty"`
	// ToolOutTTL — срок жизни выгрузки усечённого ответа. Маркер обещает файл
	// на этот срок, и панель чистит tool-out по тому же сроку.
	ToolOutTTL string `json:"toolOutTtl,omitempty"`
	// ToolOutMax — объём tool-out на каталог: зеркало ToolOutTTL для набора,
	// который чистит каталог сам. Под панелью каталог чистит она, со своим
	// MCPRIG_TOOLOUT_MAX.
	ToolOutMax string `json:"toolOutMax,omitempty"`
	// ToolOutBase — внешний адрес набора (scheme://host[:port]) для маркера
	// усечённого ответа: клиент забирает /tool-out у процесса набора, а не у
	// панели. Здесь только публичный адрес панели: без него процесс набора
	// сам берёт конкретный configured host и фактический порт слушателя.
	// Пусто — база берётся из Host запроса; относительный маркер остаётся
	// только для stdio и пустого/битого Host.
	ToolOutBase string `json:"toolOutBase,omitempty"`
	// SetID — id набора: маркер /tool-out несёт его в пути
	// (/tool-out/<set>/<dump>), чтобы прокси на общем origin мог развести
	// наборы по пути. Id панель знает при сборке servers.json.
	SetID string `json:"setId,omitempty"`
}

type setHealthMonitor struct {
	Interval int `json:"interval"`
	Timeout  int `json:"timeout"`
}

type setFile struct {
	Servers        []*config.Server `json:"servers"`
	Transport      setTransport     `json:"transport"`
	HealthMonitor  setHealthMonitor `json:"healthMonitor"`
	RequestTimeout int              `json:"requestTimeout"`
	// RateLimit — тот же блок, что в реестре: лимит исполняет сам набор.
	RateLimit *config.RateLimit `json:"rateLimit,omitempty"`
	// Profiles — тот же блок, что в реестре: профиль исполняет сам набор.
	Profiles map[string]*config.Profile `json:"profiles,omitempty"`
	// Search — тот же блок, что в реестре: слой поиска исполняет сам набор,
	// и пересборка конфига не должна его терять.
	Search *config.Search `json:"search,omitempty"`
	// Skills — свой каталог скиллов набора: процесс набора читает его с диска
	// при старте и по SIGHUP.
	Skills *config.Skills `json:"skills,omitempty"`
	// Prewarm и IdleTimeout — тоже из реестра: прогрев по первому контакту и
	// предел простоя исполняет процесс набора.
	Prewarm     *bool  `json:"prewarm,omitempty"`
	IdleTimeout string `json:"idle_timeout,omitempty"`
}

// ErrNoKey — набор ни закрыт, ни с ключом: собирать конфиг не из чего, старт
// такой набор всё равно отобьёт.
var ErrNoKey = errors.New("нет активного ключа — выдайте новый")

// BuildSetConfig собирает конфиг набора из реестра. publicURL — публичный
// адрес панели: он задаёт внешний адрес набора для маркера /tool-out целиком —
// схему, хост и явно названный порт. Без публичного адреса база не пишется:
// порт слушателя знает только сам процесс набора (см. docs/en/configuration.md).
func BuildSetConfig(set *registry.Set, servers []registry.Server, bindIP string, allowedHosts []string, publicURL string) ([]byte, error) {
	if set.Token == "" && !set.Open {
		return nil, fmt.Errorf("у набора %s %w", set.ID, ErrNoKey)
	}
	if bindIP == "" {
		bindIP = "0.0.0.0"
	}
	// Срок жизни выгрузки — тот, по которому панель чистит tool-out: маркер
	// обещает клиенту файл ровно на него, и набор обязан обещать то же.
	toolCfg, _ := toolout.FromEnv()
	byName := make(map[string]*config.Server, len(servers))
	for _, s := range servers {
		if s != nil {
			byName[s.Name] = s
		}
	}
	out := setFile{
		Servers: make([]*config.Server, 0, len(set.Servers)),
		Transport: setTransport{
			Type:           "http",
			Host:           bindIP,
			Port:           set.Port,
			Path:           "/mcp",
			AuthToken:      set.Token,
			AuthTokens:     registry.ActiveTokens(set.Keys),
			AllowedHosts:   allowedHosts,
			AllowAnonymous: set.Open && set.Token == "",
			ServiceToken:   set.ServiceToken,
			ClientNames:    clientNames(set.Keys),
			KeyProfiles:    keyProfiles(set.Keys),
			ToolOutTTL:     toolCfg.TTL.String(),
			ToolOutMax:     strconv.FormatInt(toolCfg.Max, 10),
			ToolOutBase:    setToolOutBase(publicURL),
			SetID:          set.ID,
		},
		HealthMonitor:  setHealthMonitor{Interval: 60000, Timeout: 120000},
		RequestTimeout: 120000,
		RateLimit:      set.RateLimit,
		Profiles:       set.Profiles,
		Search:         set.Search,
		Skills:         set.Skills,
		Prewarm:        set.Prewarm,
		IdleTimeout:    set.IdleTimeout,
	}
	for _, name := range set.Servers {
		srv := byName[name]
		if srv == nil {
			return nil, fmt.Errorf("сервера %s больше нет в реестре — набор не пересобран", name)
		}
		cp := *srv
		out.Servers = append(out.Servers, &cp)
	}
	body, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(body, '\n'), nil
}

// setToolOutBase — внешний адрес набора для маркера /tool-out: ровно тот,
// каким клиент видит набор. Публичный адрес панели даёт схему, хост и — если
// он там назван явно — порт; путь и query к маркеру отношения не имеют и
// отбрасываются. Без публичного адреса здесь пусто: порт набора знает только
// процесс набора — он берёт конкретный configured host и фактический порт
// слушателя (cmd/mcprig/main.go, serveTransport), потому что transport.port
// может не совпадать с -addr. Неопределённый публичный адрес (0.0.0.0, ::, ::0)
// клиенту ничего не обещает. Пусто — база маркера берётся из Host запроса;
// относительный вид остаётся только для stdio и битого Host.
func setToolOutBase(publicURL string) string {
	if publicURL == "" {
		return ""
	}
	u, err := url.Parse(publicURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") ||
		u.Hostname() == "" || isUnspecifiedAddr(u.Hostname()) || u.User != nil {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

// isUnspecifiedAddr reports whether host is a wildcard address rather than one
// a client can dial: 0.0.0.0, ::, ::0 and any other zero form.
func isUnspecifiedAddr(host string) bool {
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsUnspecified()
}

// clientNames — подпись каждого ключа под его отпечатком. Подпись берётся из
// label (прежнее имя — note). Ключ без токена (такой остаётся только в истории
// отзыва) и пустая подпись имени не дают.
func clientNames(keys []registry.Key) map[string]string {
	out := make(map[string]string, len(keys))
	for _, key := range keys {
		label := strings.TrimSpace(key.Label)
		if label == "" {
			label = strings.TrimSpace(key.Note)
		}
		if key.Token == "" || label == "" {
			continue
		}
		out[stats.Fingerprint(key.Token)] = label
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// keyProfiles — профиль каждого ключа под его отпечатком. Ключ без профиля или
// без токена (история отзыва) в карту не попадает: набор считает его
// неограниченным по профилю.
func keyProfiles(keys []registry.Key) map[string]string {
	out := make(map[string]string, len(keys))
	for _, key := range keys {
		profile := strings.TrimSpace(key.Profile)
		if key.Token == "" || profile == "" {
			continue
		}
		out[stats.Fingerprint(key.Token)] = profile
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// setConfigLockWait — предел ожидания межпроцессного замка карантина для
// WriteSetConfig без контекста вызывающего: тот же порядок, что у
// toollock.defaultLockWait, чтобы старые вызовы не висели вечно.
const setConfigLockWait = 10 * time.Second

// lockWaitCeiling — локальный потолок ожидания межпроцессного замка в
// pruneLock: даже контекст без дедлайна (автостарт, фон) не ждёт чужой
// держатель вечно, и замок набора отпускается за конечное время.
const defaultLockWaitCeiling = 10 * time.Second

// var — шов тестов: укорачивает потолок, не меняя продакшн-значение.
var lockWaitCeiling = defaultLockWaitCeiling

func effectiveLockWaitCeiling() time.Duration {
	if lockWaitCeiling <= 0 {
		return defaultLockWaitCeiling
	}
	return lockWaitCeiling
}

// operationTimeout — верхняя граница операции менеджера с замками набора:
// ожидание внешнего замка плюс штатный бюджет готовности набора.
func operationTimeout() time.Duration {
	return effectiveLockWaitCeiling() + readyBudget
}

// WriteSetConfig пишет <dataDir>/sets/<id>/servers.json атомарно, 0600.
// Ошибка после rename (durability) возвращается явно вместе с путём: файл уже
// заменён, и вызывающий не должен считать конфигурацию незаписанной.
func WriteSetConfig(dataDir, id string, body []byte) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), setConfigLockWait)
	defer cancel()
	return WriteSetConfigContext(ctx, dataDir, id, body)
}

// WriteSetConfigContext — WriteSetConfig с контекстом ожидания замков
// карантина. Отмена до записи не трогает servers.json; отмена после rename
// (включая ожидание замка pruneLock) возвращает CommittedError с путём и
// причиной: конфигурация уже записана, откатывать её нельзя.
func WriteSetConfigContext(ctx context.Context, dataDir, id string, body []byte) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	dir, err := safepath.Join(dataDir, "sets", id)
	if err != nil {
		return "", fmt.Errorf("каталог набора %s: %w", id, err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	if err := platform.ProtectDir(dir, 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(dir, "servers.json")
	if err := writeAtomic(path, body); err != nil {
		if !atomicfile.Committed(err) {
			return "", err
		}
		if perr := pruneLock(ctx, dataDir, id, body); perr != nil {
			return path, &atomicfile.CommittedError{Err: fmt.Errorf("servers.json записан, но durability не подтверждена и карантин не очищен: %w; %w", err, perr)}
		}
		return path, fmt.Errorf("servers.json записан, но durability не подтверждена: %w", err)
	}
	if perr := pruneLock(ctx, dataDir, id, body); perr != nil {
		return path, &atomicfile.CommittedError{Err: fmt.Errorf("servers.json записан, но карантин не очищен: %w", perr)}
	}
	return path, nil
}

// pruneLock снимает записи карантина у серверов, которых в наборе больше нет:
// файл лежит в каталоге набора, и сам он не уменьшится. То же для скиллов:
// одобрения переживают правку набора, но уходят вместе с сервером. Контекст
// ограничивает ожидание межпроцессных замков; при отмене возвращается ошибка,
// чтобы не продолжать без обязательного замка.
func pruneLock(ctx context.Context, dataDir, id string, body []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	waitCtx, cancel := context.WithTimeout(ctx, effectiveLockWaitCeiling())
	defer cancel()

	var cfg struct {
		Servers []struct {
			Name string `json:"name"`
		} `json:"servers"`
	}
	if err := json.Unmarshal(body, &cfg); err != nil {
		slog.Warn("карантин не очищен: конфигурация набора не разобрана", "set", safelog.Value(id), "err", safelog.Value(err.Error()))
		return nil
	}
	keep := make(map[string]bool, len(cfg.Servers))
	for _, srv := range cfg.Servers {
		keep[srv.Name] = true
	}
	waitAbort := func() error {
		if ctxErr := ctx.Err(); ctxErr != nil {
			return ctxErr
		}
		if wErr := waitCtx.Err(); wErr != nil {
			return wErr
		}
		return nil
	}
	if err := toollock.UpdateContext(waitCtx, toollock.Path(dataDir, id), func(lock *toollock.File) bool {
		dirty := false
		for key := range lock.Tools {
			if server, _ := toollock.Split(key); !keep[server] {
				delete(lock.Tools, key)
				dirty = true
			}
		}
		return dirty
	}); err != nil {
		slog.Warn("карантин инструментов не очищен", "set", safelog.Value(id), "err", safelog.Value(err.Error()))
		if ferr := waitAbort(); ferr != nil {
			return fmt.Errorf("ожидание замка инструментов: %w", ferr)
		}
	}
	if err := waitAbort(); err != nil {
		return fmt.Errorf("ожидание замка скиллов: %w", err)
	}
	if err := toollock.UpdateSkillsContext(waitCtx, toollock.SkillsPath(dataDir, id), func(lock *toollock.SkillFile) bool {
		dirty := false
		for key := range lock.Skills {
			if server, _ := toollock.Split(key); !keep[server] {
				delete(lock.Skills, key)
				dirty = true
			}
		}
		return dirty
	}); err != nil {
		slog.Warn("карантин скиллов не очищен", "set", safelog.Value(id), "err", safelog.Value(err.Error()))
		if ferr := waitAbort(); ferr != nil {
			return fmt.Errorf("ожидание замка скиллов: %w", ferr)
		}
	}
	if err := waitAbort(); err != nil {
		return fmt.Errorf("ожидание замка скиллов: %w", err)
	}
	return nil
}

// LogPath — <dataDir>/sets/<id>/mcprig.log.
func LogPath(dataDir, id string) string {
	return filepath.Join(dataDir, "sets", id, "mcprig.log")
}

// ServerLogPath — <dataDir>/sets/<id>/serverlogs/<server>.log: хвост вывода
// процесса сервера, который ведёт сам набор.
func ServerLogPath(dataDir, id, name string) string {
	return downstream.ServerLogPath(filepath.Join(dataDir, "sets", id), name)
}

// clearServerLogs убирает хвосты серверов на первом запуске набора: строки
// прошлого сеанса не должны выглядеть текущими, а автоперезапуск после падения
// дописывает в тот же файл под новой меткой, чтобы трейс не пропадал.
func clearServerLogs(dataDir, id string) error {
	if !safepath.Name(id) {
		return fmt.Errorf("имя набора %q вне шаблона", id)
	}
	return os.RemoveAll(filepath.Join(dataDir, "sets", id, "serverlogs"))
}

// migrateLog переносит унаследованный lazy-mcp.log в mcprig.log один раз: без
// этого хвост старого лога пропал бы из панели после переименования.
func migrateLog(log *slog.Logger, dataDir, id string) {
	dir := filepath.Join(dataDir, "sets", id)
	old := filepath.Join(dir, "lazy-mcp.log")
	if _, err := os.Stat(old); err != nil {
		return
	}
	next := filepath.Join(dir, "mcprig.log")
	if _, err := os.Stat(next); err == nil {
		return
	}
	if err := os.Rename(old, next); err != nil && log != nil {
		log.Warn("лог набора не переименован", "set", safelog.Value(id), "err", safelog.Value(err.Error()))
	}
}

// writeAtomic делегирует в atomicfile.Write: та же замена через rename, но с
// fsync каталога. Файлы наборов и секретов всегда 0600.
// var — тест подменяет сбой durability после rename.
var writeAtomic = atomicfile.Write

// addRefs собирает имена ${VAR} из строки в seen.
func addRefs(seen map[string]bool, text string) {
	for _, name := range config.EnvRefs(text) {
		seen[name] = true
	}
}

// serverEnvRefs — имена ${VAR}, на которые ссылается сервер: env, headers,
// url, cwd, command[], skillsDir. Отсортированы без повторов.
func serverEnvRefs(s *config.Server) []string {
	seen := map[string]bool{}
	if s != nil {
		for name, value := range s.Env {
			addRefs(seen, name)
			addRefs(seen, value)
		}
		for name, value := range s.Headers {
			addRefs(seen, name)
			addRefs(seen, value)
		}
		addRefs(seen, s.URL)
		addRefs(seen, s.Cwd)
		addRefs(seen, s.SkillsDir)
		for _, part := range s.Command {
			addRefs(seen, part)
		}
	}
	out := make([]string, 0, len(seen))
	for name := range seen {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// envRefs — имена ${VAR} всех серверов набора, без повторов.
func envRefs(servers []registry.Server) []string {
	seen := map[string]bool{}
	for _, s := range servers {
		for _, name := range serverEnvRefs(s) {
			seen[name] = true
		}
	}
	out := make([]string, 0, len(seen))
	for name := range seen {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// envValueRefs — имена ${VAR} только из значений env/headers, без url/command/
// cwd: ровно те, что раскрывает и набор, и probe/browse.
func envValueRefs(servers []registry.Server) []string {
	seen := map[string]bool{}
	for _, s := range servers {
		for _, name := range serverValueRefs(s) {
			seen[name] = true
		}
	}
	out := make([]string, 0, len(seen))
	for name := range seen {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// reservedRefs — служебные ${VAR} сервера, которые нельзя раскрывать: иначе
// импортированный конфиг уносит секрет панели в env набора или в URL.
func reservedRefs(s *config.Server) []string {
	out := []string{}
	for _, name := range serverEnvRefs(s) {
		if reservedSecret(name) {
			out = append(out, name)
		}
	}
	return out
}

// fileRefs — {file:…} в env или заголовке: значение читается с диска и уходит
// в процесс набора или на URL. Импортированный конфиг так уносит env.json с
// ключами всех наборов, поэтому такая ссылка отклоняется, а не разрешается.
// Шаблон ищется в любом месте строки: раскрыватель config матчит его не только
// в начале, и «p{file:…}» иначе проходит проверку.
func fileRefs(s *config.Server) (string, bool) {
	if config.HasFileRef(s.SkillsDir) {
		return "skillsDir", true
	}
	scan := func(m map[string]string) (string, bool) {
		for key, value := range m {
			if config.HasFileRef(value) {
				return key, true
			}
		}
		return "", false
	}
	if key, ok := scan(s.Env); ok {
		return key, true
	}
	return scan(s.Headers)
}

// setServers — серверы набора в его порядке.
func setServers(set *registry.Set, servers []registry.Server) []registry.Server {
	byName := make(map[string]registry.Server, len(servers))
	for _, s := range servers {
		if s != nil {
			byName[s.Name] = s
		}
	}
	out := make([]registry.Server, 0, len(set.Servers))
	for _, name := range set.Servers {
		if s, ok := byName[name]; ok {
			out = append(out, s)
		}
	}
	return out
}

// serverValueRefs — имена ${VAR} только в значениях env/headers и в skillsDir:
// набор раскрывает ссылки лишь там, url/command/cwd остаются литералами.
func serverValueRefs(s *config.Server) []string {
	seen := map[string]bool{}
	if s != nil {
		for _, value := range s.Env {
			addRefs(seen, value)
		}
		for _, value := range s.Headers {
			addRefs(seen, value)
		}
		addRefs(seen, s.SkillsDir)
	}
	out := make([]string, 0, len(seen))
	for name := range seen {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// expandServer готовит копию сервера к соединению по правилам набора: ${VAR}
// раскрываются только в значениях env/headers, служебные имена отбиваются,
// sandbox-умолчания заполнены. Раньше probe/browse раскрывали ещё url/command/
// cwd — такой сервер проходил Check, а набор подключал литерал и падал.
func expandServer(srv *config.Server, sec *Secrets) *config.Server {
	// Параллельно: последовательный обход даёт 5 с на ссылку больного OpenBao.
	vals := map[string]secretValue{}
	var resolved []string
	if sec != nil {
		names := serverValueRefs(srv)
		for i, v := range sec.Resolve(names) {
			vals[names[i]] = v
			resolved = append(resolved, v.value)
		}
	}
	lookup := func(name string) (string, bool) {
		v := vals[name]
		return v.value, v.source != ""
	}
	cp := srv.PrepareForConnect(lookup)
	// Раскрытые значения уходят наружу в тексте ошибок probe/browse — маска
	// должна их знать.
	cp.SetRefSecrets(resolved)
	return cp
}

// reloadHiddenDetails — контролируемая причина вместо сырого текста,
// когда в снимке есть ${VAR}, которого нет в локальном кэше/env.json/окружении:
// без значения маскировать диагностику безопасно нельзя, а ждать OpenBao
// после дедлайна reload запрещено.
const reloadHiddenDetails = "детали ошибки скрыты: секреты набора недоступны без OpenBao"

// expandServerCached — expandServer для маскировки без сетевых обращений:
// раскрывает только локальные и уже закэшированные значения. complete=false,
// если хотя бы одна неслужебная ссылка ${VAR} неизвестна.
func expandServerCached(srv *config.Server, sec *Secrets) (*config.Server, bool) {
	vals := map[string]secretValue{}
	var resolved []string
	complete := true
	names := serverValueRefs(srv)
	var got []secretValue
	if sec != nil {
		got, complete = sec.ResolveCached(names)
	} else {
		got = make([]secretValue, len(names))
		for _, name := range names {
			if !reservedSecret(name) {
				complete = false
			}
		}
	}
	for i, v := range got {
		vals[names[i]] = v
		resolved = append(resolved, v.value)
	}
	lookup := func(name string) (string, bool) {
		v := vals[name]
		return v.value, v.source != ""
	}
	cp := srv.PrepareForConnect(lookup)
	cp.SetRefSecrets(resolved)
	return cp, complete
}

// setSecrets — секреты всех серверов набора в раскрытом виде: свободный текст
// лога может процитировать ключ не только своего сервера.
func (m *Manager) setSecrets(set *registry.Set) []string {
	out := make([]string, 0, len(set.Servers))
	for _, name := range set.Servers {
		if srv := m.store.Server(name); srv != nil {
			out = append(out, panelServerSecrets(expandServer(srv, m.sec), m.opts.DataDir, []*registry.Set{set})...)
		}
	}
	return out
}

// setSecretsFromServers — инвентарь секретов по уже полученному снимку
// реестра без Store.mu и без OpenBao: только активный кэш/env.json/окружение.
// complete=false запрещает отдавать сырой текст диагностики.
func (m *Manager) setSecretsFromServers(set *registry.Set, servers []registry.Server) ([]string, bool) {
	byName := make(map[string]registry.Server, len(servers))
	for i := range servers {
		byName[servers[i].Name] = servers[i]
	}
	out := make([]string, 0, len(set.Servers))
	complete := true
	for _, name := range set.Servers {
		if srv := byName[name]; srv != nil {
			expanded, ok := expandServerCached(srv, m.sec)
			if !ok {
				complete = false
			}
			out = append(out, panelServerSecrets(expanded, m.opts.DataDir, []*registry.Set{set})...)
		}
	}
	return out, complete
}

func mentions(line, name string) bool {
	if name == "" {
		return false
	}
	for i := 0; ; {
		j := strings.Index(line[i:], name)
		if j < 0 {
			return false
		}
		j += i
		end := j + len(name)
		beforeOK := j == 0 || !wordByte(line[j-1])
		afterOK := end == len(line) || !wordByte(line[end])
		if beforeOK && afterOK {
			return true
		}
		i = j + 1
	}
}

func wordByte(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '_' || b == '-' || b == '.'
}
