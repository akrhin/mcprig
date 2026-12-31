package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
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

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/downstream"
	"github.com/akrhin/mcprig/internal/manager"
	"github.com/akrhin/mcprig/internal/mcpserver"
	"github.com/akrhin/mcprig/internal/oauth"
	"github.com/akrhin/mcprig/internal/platform"
)

// errWarmProblems — строки уже напечатаны; main выходит с кодом 1 без лишней
// строки об ошибке, как у doctor.
var errWarmProblems = errors.New("warm: есть ошибки")

// errWarmNoToken — явного ключа нет; для прямого --url это не ошибка, а повод
// попробовать анонимное соединение открытого набора.
var errWarmNoToken = errors.New("нет токена набора")

// warmConfig — всё, что нужно прогреву; в тестах подставляется целиком.
type warmConfig struct {
	URL       string
	Panel     string
	Set       string
	All       bool
	Timeout   time.Duration
	Token     string
	TokenFile string
	Config    string
	JSON      bool
	panelCreds

	// setOpen — набор открыт: отсутствующий токен не ошибка (только --all).
	setOpen bool
}

// warmResult — одна строка отчёта и один элемент -json.
type warmResult struct {
	Set   string  `json:"set"`
	Tools int     `json:"tools"`
	Ms    float64 `json:"ms"`
	Error string  `json:"error,omitempty"`
}

func newWarmFlags() (*flag.FlagSet, *warmConfig) {
	c := &warmConfig{}
	fs := flag.NewFlagSet("warm", flag.ContinueOnError)
	fs.StringVar(&c.URL, "url", "", "MCP-адрес набора, напр. http://127.0.0.1:9101/mcp (минует панель)")
	fs.StringVar(&c.Set, "set", "main", "имя набора: под ним берётся ~/.config/mcprig/<set>.token и печатается строка")
	fs.BoolVar(&c.All, "all", false, "все наборы из панели")
	fs.DurationVar(&c.Timeout, "timeout", 2*time.Minute, "бюджет одного набора")
	fs.StringVar(&c.Token, "token", "", "bearer-ключ набора (виден в ps; лучше --token-file)")
	fs.StringVar(&c.TokenFile, "token-file", "", "файл с bearer-ключом набора")
	fs.StringVar(&c.Config, "config", "", "локальный servers.json: прогрев без сети, через internal/mcpserver")
	fs.BoolVar(&c.JSON, "json", false, "машинный вывод")
	panelFlags(fs, &c.Panel, "адрес панели для --all и для резолва порта по имени набора (по умолчанию MCPRIG_PANEL_URL, иначе MCPRIG_PORT)", &c.panelCreds)
	return fs, c
}

func runWarm(args []string) error {
	fs, o := newWarmFlags()
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	return runWarmConfig(o)
}

func runWarmConfig(o *warmConfig) error {
	switch {
	case o.All && o.Config != "":
		return &usageError{"укажите что-то одно: --all или --config"}
	case o.All && o.Set != "main":
		return &usageError{"--all и --set несовместимы: прогреваются все наборы"}
	case o.All && o.URL != "":
		return &usageError{"--all ходит в панель: укажите --panel, а не --url"}
	case o.Token != "" && o.TokenFile != "":
		return &usageError{"выберите что-то одно: --token или --token-file"}
	case o.Timeout <= 0:
		return &usageError{"--timeout должен быть положительным"}
	}
	if err := resolvePanelCreds(&o.panelCreds); err != nil {
		return err
	}

	var results []warmResult
	switch {
	case o.Config != "":
		results = append(results, warmLocal(o))
	case o.All:
		results = warmAll(o)
	default:
		results = append(results, warmOne(o, o.Set, o.URL))
	}

	var out []byte
	if o.JSON {
		body, err := json.MarshalIndent(results, "", "  ")
		if err != nil {
			return err
		}
		body = append(body, '\n')
		out = body
	} else {
		out = renderWarm(results)
	}
	if _, err := os.Stdout.Write(out); err != nil {
		return err
	}
	for _, r := range results {
		if r.Error != "" {
			return errWarmProblems
		}
	}
	return nil
}

// warmOne греет один набор по HTTP. Пустой endpoint — резолв через панель по
// порту набора; --url экономит этот поход.
func warmOne(o *warmConfig, set, endpoint string) warmResult {
	ctx, cancel := context.WithTimeout(context.Background(), o.Timeout)
	defer cancel()

	if endpoint == "" {
		var err error
		endpoint, err = endpointFor(ctx, o, set)
		if err != nil {
			return warmResult{Set: set, Error: err.Error()}
		}
	}
	return warmEndpoint(ctx, o, set, endpoint)
}

func warmEndpoint(ctx context.Context, o *warmConfig, set, endpoint string) warmResult {
	token, err := warmToken(o, set)
	noKey := false
	if err != nil {
		if errors.Is(err, errWarmNoToken) && (o.setOpen || o.URL != "") {
			token = ""
			noKey = true
		} else {
			return warmResult{Set: set, Error: err.Error()}
		}
	}

	start := time.Now()
	transport := downstream.HTTPTransport(endpoint, token, "", "", o.Timeout)
	client := mcp.NewClient(&mcp.Implementation{Name: "mcprig-warm", Version: version}, downstream.ClientOptions(nil, nil))
	cs, err := client.Connect(ctx, transport, nil)
	if err != nil {
		werr := warmConnectError(err, set)
		if noKey && !strings.Contains(err.Error(), "Unauthorized") && !strings.Contains(err.Error(), "401") {
			werr = fmt.Errorf("%w; %w %q: --token, --token-file, MCPRIG_TOKEN или %s; клиентскую настройку печатает mcprig init", err, errWarmNoToken, set, tokenPath(set))
		}
		return warmResult{Set: set, Error: werr.Error(), Ms: elapsedMs(start)}
	}
	defer cs.Close()

	return finishWarm(ctx, set, start, cs)
}

func warmConnectError(err error, set string) error {
	msg := err.Error()
	if strings.Contains(msg, "401") || strings.Contains(msg, "Unauthorized") {
		return fmt.Errorf("%w — сервер требует ключ набора %q (HTTP 401): --token, --token-file, MCPRIG_TOKEN или %s; клиентскую настройку печатает mcprig init", err, set, tokenPath(set))
	}
	return err
}

// warmLocal греет набор без сети: тот же mcpserver, клиент — на in-memory
// транспорте. Токен не нужен, порт не нужен.
func warmLocal(o *warmConfig) warmResult {
	set := filepath.Base(filepath.Dir(o.Config))
	ctx, cancel := context.WithTimeout(context.Background(), o.Timeout)
	defer cancel()

	cfg, err := config.Load(o.Config)
	if err != nil {
		return warmResult{Set: set, Error: err.Error()}
	}
	start := time.Now()
	store, err := oauth.OpenStore(stateDir())
	if err != nil {
		return warmResult{Set: set, Error: err.Error()}
	}
	conn := &downstream.Connector{Version: version, OAuth: cfg.OAuth, Store: store, Env: downstream.EnvFor}
	mgr := mcpserver.New(cfg, version, conn)
	defer func() {
		if err := mgr.Close(); err != nil {
			slog.Default().Warn("закрытие менеджера", "err", err)
		}
	}()

	st, ct := mcp.NewInMemoryTransports()
	if _, err := mgr.Server().Connect(ctx, st, nil); err != nil {
		return warmResult{Set: set, Error: err.Error(), Ms: elapsedMs(start)}
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "mcprig-warm", Version: version}, downstream.ClientOptions(nil, nil))
	cs, err := client.Connect(ctx, ct, nil)
	if err != nil {
		return warmResult{Set: set, Error: err.Error(), Ms: elapsedMs(start)}
	}
	defer cs.Close()

	return finishWarm(ctx, set, start, cs)
}

func finishWarm(ctx context.Context, set string, start time.Time, cs *mcp.ClientSession) warmResult {
	tools, err := warmSession(ctx, cs)
	res := warmResult{Set: set, Tools: tools, Ms: elapsedMs(start)}
	if err != nil {
		res.Error = err.Error()
	}
	return res
}

// warmSession делает ровно то, что клиент сделает первым: берёт список
// серверов и просит их инструменты. Путь тот же, поэтому кэш прогревается именно
// для последующих вызовов; refresh НЕ передаётся — он сбросил бы кэш.
func warmSession(ctx context.Context, cs *mcp.ClientSession) (int, error) {
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "list_servers"})
	if err != nil {
		return 0, err
	}
	if res.IsError {
		return 0, errors.New(manager.FirstText(res))
	}
	var state struct {
		Servers []struct {
			Name string `json:"name"`
		} `json:"servers"`
	}
	if text := manager.FirstText(res); text != "" {
		if err := json.Unmarshal([]byte(text), &state); err != nil {
			return 0, fmt.Errorf("list_servers: %w", err)
		}
	}
	names := make([]string, 0, len(state.Servers))
	for _, s := range state.Servers {
		names = append(names, s.Name)
	}
	if len(names) == 0 {
		return 0, nil
	}

	res, err = cs.CallTool(ctx, &mcp.CallToolParams{
		Name:      "list_commands",
		Arguments: map[string]any{"servers": names},
	})
	if err != nil {
		return 0, err
	}
	if res.IsError {
		return 0, errors.New(manager.FirstText(res))
	}
	var perServer map[string]json.RawMessage
	if text := manager.FirstText(res); text != "" {
		if err := json.Unmarshal([]byte(text), &perServer); err != nil {
			return 0, fmt.Errorf("list_commands: %w", err)
		}
	}
	total := 0
	var down []string
	for name, raw := range perServer {
		var cmds []json.RawMessage
		if err := json.Unmarshal(raw, &cmds); err != nil {
			down = append(down, name)
			continue
		}
		total += len(cmds)
	}
	if len(down) > 0 {
		sort.Strings(down)
		return total, fmt.Errorf("не ответили серверы: %s — проверьте, что они запущены, или поднимите --timeout", strings.Join(down, ", "))
	}
	return total, nil
}

// warmToken: --token, --token-file, MCPRIG_TOKEN, иначе ~/.config/mcprig/<set>.token.
func warmToken(o *warmConfig, set string) (string, error) {
	if o.Token != "" {
		return o.Token, nil
	}
	if o.TokenFile != "" {
		tok, err := readToken(o.TokenFile)
		if err != nil {
			return "", fmt.Errorf("токен: %w", err)
		}
		return tok, nil
	}
	if tok := strings.TrimSpace(os.Getenv("MCPRIG_TOKEN")); tok != "" {
		return tok, nil
	}
	path := tokenPath(set)
	tok, err := readToken(path)
	if err == nil {
		return tok, nil
	}
	return "", fmt.Errorf("%w %q: --token, --token-file, MCPRIG_TOKEN или %s; клиентскую настройку печатает mcprig init", errWarmNoToken, set, path)
}

func tokenPath(set string) string {
	return filepath.Join(mcprigConfigDir(), set+".token")
}

func readToken(path string) (string, error) {
	body, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	tok := strings.TrimSpace(string(body))
	if tok == "" {
		return "", fmt.Errorf("файл %s пуст — передайте токен через --token", path)
	}
	return tok, nil
}

func mcprigConfigDir() string {
	if dir := platform.DefaultConfigDir(); dir != "." {
		return dir
	}
	return "mcprig"
}

// ─── панель ──────────────────────────────────────────────────────────────────

// panelSet — поля /api/sets, нужные прогреву.
type panelSet struct {
	ID        string `json:"id"`
	Port      int    `json:"port"`
	Autostart bool   `json:"autostart"`
	Open      bool   `json:"open"`
}

func endpointFor(ctx context.Context, o *warmConfig, set string) (string, error) {
	sets, err := fetchPanelSets(ctx, o)
	if err != nil {
		return "", err
	}
	for _, s := range sets {
		if s.ID == set {
			// открытый набор в панели виден как Open: без ключа он всё равно
			// прогревается, поэтому warmEndpoint не считает это ошибкой.
			o.setOpen = s.Open
			return setEndpoint(panelBaseURL(o.Panel), s.Port), nil
		}
	}
	return "", fmt.Errorf("набор %q не найден в панели %s", set, panelBaseURL(o.Panel))
}

func setEndpoint(panelURL string, port int) string {
	u, err := url.Parse(panelURL)
	if err != nil || u.Hostname() == "" {
		return "http://" + net.JoinHostPort("127.0.0.1", strconv.Itoa(port)) + "/mcp"
	}
	return u.Scheme + "://" + net.JoinHostPort(u.Hostname(), strconv.Itoa(port)) + "/mcp"
}

func fetchPanelSets(ctx context.Context, o *warmConfig) ([]panelSet, error) {
	base := strings.TrimRight(panelBaseURL(o.Panel), "/")
	creds := o.panelCreds
	client, err := newPanelClient(ctx, base, creds)
	if err != nil {
		return nil, err
	}
	raw, err := panelGet(ctx, client, base, creds, "/api/sets", "наборы")
	if err != nil {
		return nil, err
	}
	var sets []panelSet
	if err := json.Unmarshal(raw, &sets); err != nil {
		return nil, fmt.Errorf("панель %s: /api/sets: %w", base, err)
	}
	return sets, nil
}

func warmAll(o *warmConfig) []warmResult {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	sets, err := fetchPanelSets(ctx, o)
	cancel()
	if err != nil {
		return []warmResult{{Set: "panel", Error: err.Error()}}
	}
	if len(sets) == 0 {
		return []warmResult{{Set: "panel", Error: "в панели нет наборов"}}
	}
	base := panelBaseURL(o.Panel)
	results := make([]warmResult, 0, len(sets))
	for _, s := range sets {
		one := *o
		one.Set = s.ID
		one.setOpen = s.Open
		ctx, cancel := context.WithTimeout(context.Background(), o.Timeout)
		results = append(results, warmEndpoint(ctx, &one, s.ID, setEndpoint(base, s.Port)))
		cancel()
	}
	return results
}

// ─── вывод ───────────────────────────────────────────────────────────────────

func renderWarm(results []warmResult) []byte {
	var b strings.Builder
	tools, ms, fails := 0, 0.0, 0
	for _, r := range results {
		if r.Error != "" {
			fails++
			fmt.Fprintf(&b, "%s: не ответил: %s\n", r.Set, r.Error)
			continue
		}
		tools += r.Tools
		ms += r.Ms
		fmt.Fprintf(&b, "%s: %d %s, %s мс\n", r.Set, r.Tools, pluralBy(r.Tools, "инструмент", "инструмента", "инструментов"), dec(r.Ms))
	}
	fmt.Fprintf(&b, "итог: %d %s, %d %s, %s мс", len(results), pluralBy(len(results), "набор", "набора", "наборов"), tools, pluralBy(tools, "инструмент", "инструмента", "инструментов"), dec(ms))
	if fails > 0 {
		fmt.Fprintf(&b, ", %d %s", fails, pluralBy(fails, "ошибка", "ошибки", "ошибок"))
	}
	b.WriteByte('\n')
	return []byte(b.String())
}

func elapsedMs(start time.Time) float64 {
	return float64(time.Since(start).Microseconds()) / 1000
}

// pluralBy выбирает форму слова по числу: одна, две–четыре, много.
func pluralBy(n int, one, few, many string) string {
	if n%10 == 1 && n%100 != 11 {
		return one
	}
	if n%10 >= 2 && n%10 <= 4 && (n%100 < 10 || n%100 >= 20) {
		return few
	}
	return many
}
