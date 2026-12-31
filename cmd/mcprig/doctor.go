package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/manager"
	"github.com/akrhin/mcprig/internal/oauth"
	"github.com/akrhin/mcprig/internal/registry"
	"github.com/akrhin/mcprig/internal/sandbox"
	"github.com/akrhin/mcprig/internal/toolout"
)

// errDoctorProblems — отчёт уже напечатан; main выходит с кодом 1 без лишней
// строки об ошибке.
var errDoctorProblems = errors.New("doctor: есть проблемы")

// doctorLine — одна проверка: ok либо проблема, с пояснением.
type doctorLine struct {
	OK   bool   `json:"ok"`
	Text string `json:"text"`
}

// doctorReport — те же разделы, что печатает текстовый режим.
type doctorReport struct {
	Version  []doctorLine `json:"version"`
	Config   []doctorLine `json:"config"`
	Sets     []doctorLine `json:"sets"`
	Keys     []doctorLine `json:"keys"`
	Secrets  []doctorLine `json:"secrets"`
	Services []doctorLine `json:"services"`
	Problems int          `json:"problems"`
	OK       bool         `json:"ok"`
}

// doctorOptions — всё, что нужно проверкам; в тестах подставляется целиком.
type doctorOptions struct {
	ConfigPath  string
	DataDir     string
	BindIP      string
	PanelHost   string
	PanelPort   int
	PanelTLS    bool
	TLSCertSet  bool
	TLSKeySet   bool
	TLSCertPath string
	TLSKeyPath  string
	PublicURL   string
	FirstPort   int
	LastPort    int
	Version     string
	Executable  string
	// AuthOff — панель запущена без пароля: MCPRIG_AUTH=off главнее пароля,
	// поэтому предупреждение зависит только от него. HasPassword лишь уточняет,
	// что заданный пароль проигнорирован. Это предупреждение, не проблема.
	AuthOff     bool
	HasPassword bool
}

func newDoctorFlags() (fs *flag.FlagSet, cfgPath *string, asJSON *bool) {
	fs = flag.NewFlagSet("doctor", flag.ContinueOnError)
	cfgPath = fs.String("config", defaultConfigPath(), "путь к файлу servers.json")
	asJSON = fs.Bool("json", false, "машинный вывод")
	return fs, cfgPath, asJSON
}

func runDoctor(args []string) error {
	fs, cfgPath, asJSON := newDoctorFlags()
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	return runDoctorConfig(cfgPath, asJSON)
}

func runDoctorConfig(cfgPath *string, asJSON *bool) error {
	// env панели читаем до сборки отчёта: в нём порт панели и пароль,
	// а порядок «сначала окружение, потом значения по умолчанию» важен.
	envLine, haveEnv := loadPanelEnv(filepath.Dir(*cfgPath))
	// Диапазон портов — фактический: под тестовой env он сдвинут, и doctor
	// обязан сверяться с той же границей, что и registry.
	firstPort, lastPort := registry.PortRange()
	tlsCert := os.Getenv("MCPRIG_TLS_CERT")
	tlsKey := os.Getenv("MCPRIG_TLS_KEY")
	tlsCertSet := strings.TrimSpace(tlsCert) != ""
	tlsKeySet := strings.TrimSpace(tlsKey) != ""
	rep := buildDoctorReport(doctorOptions{
		ConfigPath:  *cfgPath,
		DataDir:     stateDir(),
		BindIP:      envDefault("MCPRIG_BIND_IP", "0.0.0.0"),
		PanelHost:   envDefault("MCPRIG_HOST", "127.0.0.1"),
		PanelPort:   envPort("MCPRIG_PORT", 9091),
		PanelTLS:    tlsCertSet && tlsKeySet,
		TLSCertSet:  tlsCertSet,
		TLSKeySet:   tlsKeySet,
		TLSCertPath: tlsCert,
		TLSKeyPath:  tlsKey,
		PublicURL:   strings.TrimSpace(os.Getenv("MCPRIG_PUBLIC_URL")),
		FirstPort:   firstPort,
		LastPort:    lastPort,
		Version:     version,
		Executable:  executablePath(),
		AuthOff:     os.Getenv("MCPRIG_AUTH") == "off",
		HasPassword: strings.TrimSpace(os.Getenv("MCPRIG_PASSWORD")) != "" ||
			strings.TrimSpace(os.Getenv("MCPRIG_PASSWORD_HASH")) != "",
	}, envLine, haveEnv)

	var out []byte
	if *asJSON {
		body, err := json.MarshalIndent(rep, "", "  ")
		if err != nil {
			return err
		}
		body = append(body, '\n')
		out = body
	} else {
		out = renderDoctor(rep)
	}
	if _, err := os.Stdout.Write(out); err != nil {
		return err
	}
	if !rep.OK {
		return errDoctorProblems
	}
	return nil
}
func buildDoctorReport(o doctorOptions, envLine doctorLine, haveEnv bool) doctorReport {
	rep := doctorReport{
		Version: []doctorLine{{OK: true, Text: fmt.Sprintf("версия %s (%s)", o.Version, o.Executable)}},
	}
	reg, regRaw, regErr := readRegistry(o.DataDir)
	// Пустая установка — законное «ещё не настроено», а не поломка: проверять
	// нечего, и чужая панель с env пользователя к ней отношения не имеют.
	if installEmpty(o.ConfigPath, regErr) {
		rep.Config = []doctorLine{{OK: true, Text: fmt.Sprintf(
			"установка пуста: конфиг %s и реестр %s не созданы, запустите mcprig init",
			o.ConfigPath, filepath.Join(o.DataDir, registry.RegistryFile))}}
		// Пустые разделы — массивы, а не null: потребитель -json не должен
		// отличать «данных нет» от «не считали».
		rep.Sets, rep.Keys = []doctorLine{}, []doctorLine{}
		rep.Secrets, rep.Services = []doctorLine{}, []doctorLine{}
		rep.OK = true
		return rep
	}
	var scanRaw []byte
	var cfg *config.Config
	rep.Config, scanRaw, cfg = checkConfig(o.ConfigPath, reg, regRaw)
	rep.Sets, rep.Keys = checkSets(reg, regErr, o.DataDir, o.BindIP, o.FirstPort, o.LastPort)
	if haveEnv {
		// env панели — документированное место для секретов; без него doctor
		// из голого шелла показывал бы все имена как проблемы.
		rep.Secrets = append([]doctorLine{envLine}, checkSecrets(scanRaw, o.DataDir)...)
	} else {
		rep.Secrets = checkSecrets(scanRaw, o.DataDir)
	}
	rep.Services = append(checkSandbox(effectiveServers(cfg, reg)), checkServices(o, reg, regErr)...)
	services := []doctorLine{checkRedirect(o)}
	if line, ok := checkTLSConfig(o); ok {
		services = append(services, line)
	}
	rep.Services = append(services, rep.Services...)

	for _, lines := range [][]doctorLine{rep.Version, rep.Config, rep.Sets, rep.Keys, rep.Secrets, rep.Services} {
		for _, line := range lines {
			if !line.OK {
				rep.Problems++
			}
		}
	}
	rep.OK = rep.Problems == 0
	return rep
}

func renderDoctor(rep doctorReport) []byte {
	var b strings.Builder
	fmt.Fprintf(&b, "mcprig doctor, %s\n", rep.Version[0].Text)
	for _, sec := range []struct {
		title string
		lines []doctorLine
	}{
		{"конфиг", rep.Config},
		{"наборы", rep.Sets},
		{"ключи", rep.Keys},
		{"секреты", rep.Secrets},
		{"служебные", rep.Services},
	} {
		if len(sec.lines) == 0 {
			continue
		}
		fmt.Fprintf(&b, "\n[%s]\n", sec.title)
		for _, line := range sec.lines {
			prefix, text := "ok: ", line.Text
			if !line.OK {
				prefix = "проблема: "
			} else if warn, ok := strings.CutPrefix(text, "предупреждение: "); ok {
				// Предупреждение — не «ok»: иначе строка читается как «всё хорошо»
				// ровно там, где хозяин должен вмешаться.
				prefix, text = "внимание: ", warn
			}
			fmt.Fprintf(&b, "%s%s\n", prefix, text)
		}
	}
	fmt.Fprintf(&b, "\nитог: %d %s\n", rep.Problems, pluralBy(rep.Problems, "проблема", "проблемы", "проблем"))
	return []byte(b.String())
}

// dec — число с одним знаком после запятой: «1,5», как принято в русском выводе.
func dec(v float64) string {
	return strings.Replace(fmt.Sprintf("%.1f", v), ".", ",", 1)
}

// readRegistry читает реестр без registry.Open: doctor не имеет права
// переписывать файл (нормализация и сид — дело панели).
func readRegistry(dataDir string) (*registry.Data, []byte, error) {
	path := filepath.Join(dataDir, registry.RegistryFile)
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	var data registry.Data
	if err := json.Unmarshal(raw, &data); err != nil {
		return nil, raw, fmt.Errorf("реестр %s: %w", path, err)
	}
	return &data, raw, nil
}

// installEmpty отличает «данных ещё нет» от «данные есть, но плохи»: пусто —
// только когда нет и реестра, и конфига. Битый реестр остаётся проблемой.
func installEmpty(configPath string, regErr error) bool {
	if !errors.Is(regErr, fs.ErrNotExist) {
		return false
	}
	_, err := os.Stat(configPath)
	return errors.Is(err, fs.ErrNotExist)
}

// checkConfig сообщает, какой источник конфигурации действует, и отдаёт его
// сырой текст: по нему ищутся ${VAR}.
func checkConfig(path string, reg *registry.Data, regRaw []byte) ([]doctorLine, []byte, *config.Config) {
	raw, err := os.ReadFile(path)
	switch {
	case err == nil:
		cfg, loadErr := config.Load(path)
		if loadErr != nil {
			return []doctorLine{{false, fmt.Sprintf("конфиг %s: %v", path, loadErr)}}, raw, nil
		}
		enabled, usable, problems := serverConfigProblems(cfg.Servers, func(srv *config.Server) string { return srv.ConfigError })
		lines := append([]doctorLine{}, problems...)
		for _, srv := range cfg.Servers {
			for _, w := range srv.Warnings() {
				lines = append(lines, doctorLine{true, fmt.Sprintf("предупреждение: %s: %s", srv.Name, w)})
			}
		}
		lines = append([]doctorLine{{true, fmt.Sprintf("конфиг %s: %d серверов, %d включено, пригодных %d", path, len(cfg.Servers), enabled, usable)}}, lines...)
		return lines, raw, cfg
	case errors.Is(err, fs.ErrNotExist):
		if reg != nil {
			enabled, usable, problems := serverConfigProblems(reg.Servers, func(srv *config.Server) string { return srv.Check() })
			lines := []doctorLine{{true, fmt.Sprintf("конфиг %s не найден; серверы взяты из реестра: %d, включено %d, пригодных %d", path, len(reg.Servers), enabled, usable)}}
			lines = append(lines, problems...)
			return lines, regRaw, nil
		}
		return []doctorLine{{false, fmt.Sprintf("конфиг %s не найден, реестр недоступен", path)}}, nil, nil
	default:
		return []doctorLine{{false, fmt.Sprintf("конфиг %s: %v", path, err)}}, nil, nil
	}
}

// serverConfigProblems считает включённые и пригодные записи и возвращает
// проблему для каждой включённой записи, которую набор не сможет запустить.
func serverConfigProblems(servers []*config.Server, defect func(*config.Server) string) (enabled, usable int, lines []doctorLine) {
	for _, srv := range servers {
		if srv == nil || !srv.Enabled {
			continue
		}
		enabled++
		if msg := defect(srv); msg != "" {
			lines = append(lines, doctorLine{false, fmt.Sprintf("сервер %s: %s", srv.Name, msg)})
			continue
		}
		usable++
	}
	return enabled, usable, lines
}

func checkSets(reg *registry.Data, regErr error, dataDir, bindIP string, firstPort, lastPort int) (sets, keys []doctorLine) {
	if regErr != nil {
		// readRegistry уже назвал файл: второй «реестр <путь>:» — дубль.
		line := doctorLine{false, regErr.Error()}
		return []doctorLine{line}, []doctorLine{line}
	}
	if reg == nil || len(reg.Sets) == 0 {
		line := doctorLine{true, fmt.Sprintf("наборов нет (реестр %s)", filepath.Join(dataDir, registry.RegistryFile))}
		return []doctorLine{line}, []doctorLine{line}
	}

	dialHost := manager.LoopbackAddr(bindIP)
	for _, set := range reg.Sets {
		if set == nil {
			continue
		}
		effectiveKeys := registry.CanonicalKeys(set)
		prefix, active := activeKey(effectiveKeys)
		switch {
		case active:
			keys = append(keys, doctorLine{true, fmt.Sprintf("%s: ключей %d, активный — %s", set.ID, len(effectiveKeys), prefix)})
		case set.Open:
			keys = append(keys, doctorLine{true, fmt.Sprintf("%s: %d %s, набор открыт (ключ не нужен)", set.ID, len(effectiveKeys), pluralBy(len(effectiveKeys), "ключ", "ключа", "ключей"))})
		default:
			keys = append(keys, doctorLine{false, fmt.Sprintf("%s: %d %s, активного ключа нет — набор не стартует", set.ID, len(effectiveKeys), pluralBy(len(effectiveKeys), "ключ", "ключа", "ключей"))})
		}

		if set.Port < firstPort || set.Port > lastPort {
			sets = append(sets, doctorLine{false, fmt.Sprintf("%s: порт %d вне диапазона %d–%d", set.ID, set.Port, firstPort, lastPort)})
			continue
		}
		addr := net.JoinHostPort(dialHost, strconv.Itoa(set.Port))
		if !portOpen(addr) {
			if set.Autostart {
				sets = append(sets, doctorLine{false, fmt.Sprintf("%s: порт %d: автозапуск включён, но порт не слушается", set.ID, set.Port)})
			} else {
				sets = append(sets, doctorLine{true, fmt.Sprintf("%s: порт %d, остановлен (autostart выключен)", set.ID, set.Port)})
			}
			continue
		}
		code, err := healthz(addr)
		if err != nil || code != http.StatusOK {
			sets = append(sets, doctorLine{false, fmt.Sprintf("%s: порт %d слушает, /healthz %s", set.ID, set.Port, httpStatus(code, err))})
			continue
		}
		state := "слушает"
		if set.Autostart {
			state += ", autostart"
		}
		sets = append(sets, doctorLine{true, fmt.Sprintf("%s: порт %d, %s, /healthz 200", set.ID, set.Port, state)})
	}
	return sets, keys
}

// loadPanelEnv читает panel.env (документированное место секретов) и legacy
// env рядом с конфигом и добавляет недостающие переменные в окружение
// процесса. Значения наружу не печатаются; первое найденное значение выигрывает.
func loadPanelEnv(dir string) (doctorLine, bool) {
	var paths []string
	added := 0
	for _, name := range []string{"panel.env", "env"} {
		path := filepath.Join(dir, name)
		body, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		paths = append(paths, path)
		for key, value := range parseEnvFile(string(body)) {
			if _, set := os.LookupEnv(key); set {
				continue
			}
			if err := os.Setenv(key, value); err == nil {
				added++
			}
		}
	}
	if len(paths) == 0 {
		return doctorLine{}, false
	}
	return doctorLine{true, fmt.Sprintf("env панели %s: добавлено %d %s", strings.Join(paths, ", "), added, pluralBy(added, "переменная", "переменные", "переменных"))}, true
}

// parseEnvFile разбирает подмножество systemd EnvironmentFile, которого
// хватает panel.env: «KEY=value», необязательный «export », комментарии
// целой строкой, пробелы вокруг имени. Продолжения строк через «\» и
// escape \n/\t не поддерживаются.
func parseEnvFile(body string) map[string]string {
	out := make(map[string]string)
	for _, raw := range strings.Split(body, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		name, value, found := strings.Cut(line, "=")
		name = strings.TrimSpace(name)
		if !found || name == "" {
			continue
		}
		out[name] = unquoteEnvValue(strings.TrimSpace(value))
	}
	return out
}

// unquoteEnvValue снимает одну пару кавычек: внутри двойных раскрываются \"
// и \\, как в systemd; незакрытая кавычка остаётся частью значения. Других
// escape-последовательностей парсер не знает.
func unquoteEnvValue(value string) string {
	if len(value) < 2 {
		return value
	}
	q := value[0]
	if (q != '"' && q != '\'') || value[len(value)-1] != q {
		return value
	}
	inner := value[1 : len(value)-1]
	if q == '\'' {
		return inner
	}
	inner = strings.ReplaceAll(inner, `\"`, `"`)
	return strings.ReplaceAll(inner, `\\`, `\`)
}

func checkSecrets(raw []byte, dataDir string) []doctorLine {
	names := mentionedSecrets(raw)
	if len(names) == 0 {
		return []doctorLine{{true, "переменных ${VAR} в конфиге нет"}}
	}

	var lines []doctorLine
	sec, err := manager.NewSecrets(dataDir)
	if err != nil {
		lines = append(lines, doctorLine{false, fmt.Sprintf("env.json: %v", err)})
	}
	for _, name := range names {
		source := ""
		if sec != nil {
			// Значение отбрасываем: печатаются только имена и источник.
			_, source = sec.Get(name)
		} else if _, ok := os.LookupEnv(name); ok {
			source = "env"
		}
		if source == "" {
			lines = append(lines, doctorLine{false, fmt.Sprintf("%s: не найден ни в OpenBao, ни в env.json, ни в окружении — проверьте BAO_ADDR", name)})
			continue
		}
		lines = append(lines, doctorLine{true, fmt.Sprintf("%s: %s", name, secretSourceLabel(source))})
	}
	if sec != nil && sec.RemoteError() != "" {
		lines = append(lines, doctorLine{false, fmt.Sprintf("OpenBao: %s", sec.RemoteError())})
	}
	return lines
}

// checkSandbox спрашивает то же, что проверит Wrap: bwrap и prlimit есть,
// userns разрешён. Проблема — только когда bwrap обязателен включённому
// серверу; выключенные и допускающие fallback серверы дают предупреждение.
func checkSandbox(servers []*config.Server) []doctorLine {
	required, optional := false, false
	for _, srv := range servers {
		if srv == nil || srv.Sandbox == nil {
			continue
		}
		sb := srv.Sandbox
		if sb.Mode != "" && sb.Mode != config.SandboxModeBwrap {
			continue
		}
		deny := sb.OnUnavailable == "" || sb.OnUnavailable == config.OnUnavailableDeny
		if srv.Enabled && deny {
			required = true
		} else {
			optional = true
		}
	}
	if err := doctorSandboxProbe(); err != nil {
		switch {
		case required:
			return []doctorLine{{false, fmt.Sprintf("песочница: %v — её требуют включённые серверы с onUnavailable=deny", err)}}
		case optional:
			return []doctorLine{{true, fmt.Sprintf("предупреждение: песочница: %v — выключенные серверы или onUnavailable=warn/allow переживут запуск без неё", err)}}
		default:
			return []doctorLine{{true, fmt.Sprintf("песочница: %v", err)}}
		}
	}
	return []doctorLine{{true, "песочница: bwrap запускается, userns разрешён"}}
}

// doctorSandboxProbe — шов для герметичных тестов: боевой путь — sandbox.Probe.
var doctorSandboxProbe = sandbox.Probe

// effectiveServers — серверы действующего источника: конфига, а при его
// отсутствии реестра.
func effectiveServers(cfg *config.Config, reg *registry.Data) []*config.Server {
	if cfg != nil {
		return cfg.Servers
	}
	if reg != nil {
		return reg.Servers
	}
	return nil
}

// checkTLSConfig — проблема неполной пары TLS: панель требует оба файла и
// молча не стартует, если задан только один.
func checkTLSConfig(o doctorOptions) (doctorLine, bool) {
	if o.TLSCertSet == o.TLSKeySet {
		return doctorLine{}, false
	}
	missing := "MCPRIG_TLS_CERT"
	if o.TLSCertSet {
		missing = "MCPRIG_TLS_KEY"
	}
	return doctorLine{false, fmt.Sprintf("TLS панели: не задан %s — MCPRIG_TLS_CERT и MCPRIG_TLS_KEY нужны только вместе, иначе панель не запустится", missing)}, true
}

// checkRedirect печатает эффективный адрес приёма кода и ругается, когда он
// ведёт в пустоту: провайдер отвергнет регистрацию, а человек — ссылку.
func checkRedirect(o doctorOptions) doctorLine {
	if o.PublicURL != "" {
		if err := config.ValidatePublicURL(o.PublicURL); err != nil {
			return doctorLine{false, fmt.Sprintf("redirect OAuth: %v", err)}
		}
	}
	redirect, err := manager.CallbackURLFor(o.PublicURL, o.PanelHost, o.PanelPort, o.PanelTLS)
	if err != nil {
		return doctorLine{false, fmt.Sprintf("redirect OAuth: %v", err)}
	}
	u, err := url.Parse(redirect)
	if err != nil {
		return doctorLine{false, fmt.Sprintf("redirect OAuth %q: %v", redirect, err)}
	}
	host := u.Hostname()
	switch {
	case host == "":
		return doctorLine{false, fmt.Sprintf("redirect OAuth %s: нет хоста", redirect)}
	case u.Port() == "0":
		return doctorLine{false, fmt.Sprintf("redirect OAuth %s: порт 0", redirect)}
	case u.Scheme == "https" && (strings.EqualFold(host, "localhost") || (net.ParseIP(host) != nil && net.ParseIP(host).IsLoopback())):
		return doctorLine{false, fmt.Sprintf("redirect OAuth %s: loopback при https недостижим снаружи", redirect)}
	}
	return doctorLine{true, "redirect OAuth: " + redirect}
}

func checkServices(o doctorOptions, reg *registry.Data, regErr error) []doctorLine {
	var lines []doctorLine

	setPorts := map[int]bool{}
	if regErr == nil && reg != nil {
		for _, set := range reg.Sets {
			if set != nil {
				setPorts[set.Port] = true
			}
		}
	}
	var foreign []string
	for port := o.FirstPort; port <= o.LastPort; port++ {
		if setPorts[port] {
			continue
		}
		if portOpen(net.JoinHostPort("127.0.0.1", strconv.Itoa(port))) {
			foreign = append(foreign, strconv.Itoa(port))
		}
	}
	if len(foreign) == 0 {
		lines = append(lines, doctorLine{true, fmt.Sprintf("чужих слушателей в диапазоне %d–%d нет", o.FirstPort, o.LastPort)})
	} else {
		// Выдача портов пропускает занятые в системе, поэтому это не проблема.
		lines = append(lines, doctorLine{true, fmt.Sprintf("чужие порты в диапазоне %d–%d: %s (выдача портов их пропускает)", o.FirstPort, o.LastPort, strings.Join(foreign, ", "))})
	}

	if regErr == nil && reg != nil {
		found := false
		for _, set := range reg.Sets {
			if set == nil {
				continue
			}
			setDir := filepath.Join(o.DataDir, "sets", set.ID)
			path := filepath.Join(setDir, "oauth.json")
			info, statErr := os.Stat(path)
			if statErr == nil {
				found = true
			}
			if verr := oauth.ValidateStore(setDir); verr != nil {
				lines = append(lines, doctorLine{false, fmt.Sprintf("sets/%s: %v", set.ID, verr)})
				continue
			}
			switch {
			case statErr == nil:
				lines = append(lines, doctorLine{true, fmt.Sprintf("sets/%s/oauth.json: %s", set.ID, humanBytes(info.Size()))})
			case errors.Is(statErr, fs.ErrNotExist):
			default:
				lines = append(lines, doctorLine{false, fmt.Sprintf("sets/%s/oauth.json: %v", set.ID, statErr)})
			}
		}
		if !found {
			lines = append(lines, doctorLine{true, "sets/*/oauth.json нет"})
		}
	}

	lines = append(lines, toolOutLine(o.DataDir))

	addr := net.JoinHostPort(manager.LoopbackAddr(o.PanelHost), strconv.Itoa(o.PanelPort))
	scheme := "http"
	var tlsConf *tls.Config
	if o.PanelTLS {
		scheme = "https"
		conf, err := panelTLSConfig(o)
		if err != nil {
			lines = append(lines, doctorLine{false, fmt.Sprintf("TLS панели: %v", err)})
		} else {
			tlsConf = conf
		}
	}
	if !o.PanelTLS || tlsConf != nil {
		code, err := doctorPanelHealthz(addr, scheme, tlsConf)
		switch {
		case err != nil:
			lines = append(lines, doctorLine{false, fmt.Sprintf("панель %s недоступна: %v", addr, err)})
		case code != http.StatusOK:
			lines = append(lines, doctorLine{false, fmt.Sprintf("панель %s: /healthz %d", addr, code)})
		default:
			lines = append(lines, doctorLine{true, fmt.Sprintf("панель %s: /healthz 200", addr)})
		}
	}
	if o.AuthOff {
		hint := "задайте MCPRIG_PASSWORD"
		if o.HasPassword {
			hint = "MCPRIG_AUTH=off главнее заданного MCPRIG_PASSWORD — уберите MCPRIG_AUTH=off, чтобы включить пароль"
		}
		lines = append(lines, doctorLine{true, "предупреждение: панель без пароля (MCPRIG_AUTH=off) — доступна всем, кто дотянется до порта; " + hint})
	}
	return lines
}

func mentionedSecrets(raw []byte) []string {
	names := config.EnvRefs(string(raw))
	sort.Strings(names)
	return names
}

func secretSourceLabel(source string) string {
	switch source {
	case "openbao":
		return "OpenBao"
	case "file":
		return "env.json"
	case "env":
		return "окружение"
	}
	return source
}

func activeKey(keys []registry.Key) (prefix string, ok bool) {
	for _, key := range keys {
		if key.RevokedAt != "" || key.Token == "" {
			continue
		}
		if len(key.Token) > 8 {
			return key.Token[:8], true
		}
		return key.Token, true
	}
	return "", false
}

// panelTLSIdentities — настроенные имена, по которым doctor вправе проверить
// локальную панель: сначала локальное имя (не-wildcard MCPRIG_HOST или
// loopback-адрес dial), затем HTTPS-хост MCPRIG_PUBLIC_URL. Локальное нужно за
// TLS-прокси с отдельным публичным сертификатом; публичное — когда панель сама
// обслуживает это имя. Проверка сертификата при этом не отключается.
func panelTLSIdentities(o doctorOptions) []string {
	local := strings.Trim(manager.LoopbackAddr(o.PanelHost), "[]")
	names := make([]string, 0, 2)
	if local != "" {
		names = append(names, local)
	}
	if o.PublicURL != "" {
		if u, err := url.Parse(o.PublicURL); err == nil && strings.EqualFold(u.Scheme, "https") && u.Hostname() != "" {
			public := u.Hostname()
			if len(names) == 0 || !strings.EqualFold(names[0], public) {
				names = append(names, public)
			}
		}
	}
	return names
}

// panelTLSServerName выбирает первое настроенное имя, которое покрывает
// сертификат из MCPRIG_TLS_CERT; если не подошло ни одно, возвращает локальное
// имя, чтобы handshake упал на проверке имени, а не пропустил её.
func panelTLSServerName(o doctorOptions, leaf *x509.Certificate) string {
	names := panelTLSIdentities(o)
	if len(names) == 0 {
		return ""
	}
	if leaf != nil {
		for _, name := range names {
			if leaf.VerifyHostname(name) == nil {
				return name
			}
		}
	}
	return names[0]
}

// panelTLSConfig загружает пару панели и строит проверяющий TLS-клиент:
// доверяем только сертификату из MCPRIG_TLS_CERT, проверку имени и цепочки не
// отключаем.
func panelTLSConfig(o doctorOptions) (*tls.Config, error) {
	pair, err := tls.LoadX509KeyPair(o.TLSCertPath, o.TLSKeyPath)
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	var leaf *x509.Certificate
	for i, der := range pair.Certificate {
		cert, err := x509.ParseCertificate(der)
		if err != nil {
			return nil, err
		}
		if i == 0 {
			leaf = cert
		}
		pool.AddCert(cert)
	}
	return &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12, ServerName: panelTLSServerName(o, leaf)}, nil
}

var doctorClient = &http.Client{Timeout: 2 * time.Second}

// doctorPanelHealthz — шов для герметичных тестов: боевой путь — panelHealthz.
var doctorPanelHealthz = panelHealthz

func panelHealthz(addr, scheme string, conf *tls.Config) (int, error) {
	// Отмены у doctor нет: срок задаёт таймаут клиента.
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, scheme+"://"+addr+"/healthz", nil)
	if err != nil {
		return 0, err
	}
	client := doctorClient
	if conf != nil {
		client = &http.Client{Timeout: doctorClient.Timeout, Transport: &http.Transport{TLSClientConfig: conf}}
	}
	res, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 4096))
	return res.StatusCode, nil
}

func healthz(addr string) (int, error) {
	return panelHealthz(addr, "http", nil)
}

func httpStatus(code int, err error) string {
	if err != nil {
		return err.Error()
	}
	return strconv.Itoa(code)
}

func portOpen(addr string) bool {
	conn, err := (&net.Dialer{Timeout: 500 * time.Millisecond}).DialContext(context.Background(), "tcp", addr)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

// toolOutLine describes the saved truncated answers: how many, how big and how
// old the next one to expire is.
func toolOutLine(dataDir string) doctorLine {
	size, count, oldest, err := toolout.Usage(dataDir)
	switch {
	case err == nil:
		line := fmt.Sprintf("tool-out: %d %s, %s", count, pluralBy(count, "файл", "файла", "файлов"), humanBytes(size))
		if count > 0 {
			line += fmt.Sprintf(", самый старый %s", humanAge(time.Since(oldest)))
		}
		return doctorLine{true, line}
	case errors.Is(err, fs.ErrNotExist):
		return doctorLine{true, "tool-out: файлов нет"}
	default:
		return doctorLine{false, fmt.Sprintf("tool-out: %v", err)}
	}
}

func humanAge(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "меньше минуты назад"
	case d < time.Hour:
		return fmt.Sprintf("%d мин назад", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%d ч назад", int(d.Hours()))
	default:
		return fmt.Sprintf("%d дн назад", int(d.Hours()/24))
	}
}

func humanBytes(n int64) string {
	const unit = 1024
	switch {
	case n < unit:
		return fmt.Sprintf("%d Б", n)
	case n < unit*unit:
		return dec(float64(n)/unit) + " КБ"
	case n < unit*unit*unit:
		return dec(float64(n)/(unit*unit)) + " МБ"
	default:
		return dec(float64(n)/(unit*unit*unit)) + " ГБ"
	}
}

func executablePath() string {
	if path, err := os.Executable(); err == nil {
		return path
	}
	return os.Args[0]
}

func envDefault(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}

func envPort(name string, def int) int {
	if v := os.Getenv(name); v != "" {
		if port, err := strconv.Atoi(v); err == nil {
			return port
		}
	}
	return def
}
