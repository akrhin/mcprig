package main

// Вход в панель, общий для warm, status и logs: адрес, пароль или секрет
// обратного прокси, cookie-сессия.

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"strings"
	"time"
)

// panelCreds — поля входа в панель; флаги warm, status, logs и approve
// регистрируют их через panelFlags.
type panelCreds struct {
	Password     string
	PasswordFile string
	Secret       string
	SecretFile   string
	User         string
}

// panelHelp — подсказка --panel у команд, которым адрес нужен только для
// входа; у warm она своя (адрес ещё и резолвит порт набора).
const panelHelp = "адрес панели (по умолчанию MCPRIG_PANEL_URL, иначе MCPRIG_PORT)"

// panelFlags регистрирует общий блок флагов панели. Имена, help-текст и
// env-фолбэки описаны в docs/*/cli.md — менять их значит менять документацию.
func panelFlags(fs *flag.FlagSet, panel *string, helpPanel string, creds *panelCreds) {
	fs.StringVar(panel, "panel", "", helpPanel)
	fs.StringVar(&creds.Password, "password", "", "пароль панели (небезопасно: виден в ps; лучше --password-file или MCPRIG_PASSWORD)")
	fs.StringVar(&creds.PasswordFile, "password-file", "", "файл с паролем панели или - для stdin")
	fs.StringVar(&creds.Secret, "secret", "", "секрет обратного прокси панели (небезопасно: виден в ps; лучше --secret-file или MCPRIG_PROXY_SECRET)")
	fs.StringVar(&creds.SecretFile, "secret-file", "", "файл с секретом обратного прокси панели или - для stdin")
	fs.StringVar(&creds.User, "user", "", "пользователь панели для входа (по умолчанию admin)")
}

// resolvePanelCreds читает секреты из --password-file/--secret-file (файл или
// "-" — stdin) до первого запроса. Старые --password/--secret оставлены для
// совместимости, но видны в argv (ps, история шелла), поэтому предупреждают в
// stderr; MCPRIG_PASSWORD/MCPRIG_PROXY_SECRET остаются фолбэком.
func resolvePanelCreds(c *panelCreds) error {
	if c.Password != "" && c.PasswordFile != "" {
		return &usageError{"выберите что-то одно: --password или --password-file"}
	}
	if c.Secret != "" && c.SecretFile != "" {
		return &usageError{"выберите что-то одно: --secret или --secret-file"}
	}
	if c.PasswordFile == "-" && c.SecretFile == "-" {
		return &usageError{"--password-file и --secret-file не могут оба читать stdin"}
	}
	if c.Password != "" {
		fmt.Fprintln(os.Stderr, "предупреждение: --password передаёт пароль в argv (виден в ps и истории шелла); используйте --password-file или MCPRIG_PASSWORD")
	}
	if c.Secret != "" {
		fmt.Fprintln(os.Stderr, "предупреждение: --secret передаёт секрет в argv (виден в ps и истории шелла); используйте --secret-file или MCPRIG_PROXY_SECRET")
	}
	if c.PasswordFile != "" {
		password, err := readSecretSource(c.PasswordFile, "пароль")
		if err != nil {
			return err
		}
		c.Password = password
	}
	if c.SecretFile != "" {
		secret, err := readSecretSource(c.SecretFile, "секрет")
		if err != nil {
			return err
		}
		c.Secret = secret
	}
	return nil
}

func readSecretSource(source, what string) (string, error) {
	if source == "-" {
		body, err := io.ReadAll(os.Stdin)
		if err != nil {
			return "", fmt.Errorf("не удалось прочитать %s из stdin: %w", what, err)
		}
		return strings.TrimSpace(string(body)), nil
	}
	body, err := os.ReadFile(source)
	if err != nil {
		return "", fmt.Errorf("не удалось прочитать %s из %s: %w", what, source, err)
	}
	return strings.TrimSpace(string(body)), nil
}

// panelBaseURL: --panel, иначе MCPRIG_PANEL_URL, иначе локальная панель на
// MCPRIG_PORT (9091 по умолчанию, как в deploy/mcprig.service).
func panelBaseURL(panel string) string {
	if panel != "" {
		return withScheme(panel)
	}
	if v := os.Getenv("MCPRIG_PANEL_URL"); v != "" {
		return withScheme(v)
	}
	return "http://127.0.0.1:" + envDefault("MCPRIG_PORT", "9091")
}

// withScheme принимает адрес без схемы: «127.0.0.1:9091» — то, что человек
// копирует из `ss` или из браузера без http://.
func withScheme(v string) string {
	if strings.Contains(v, "://") {
		return v
	}
	return "http://" + v
}

// newPanelClient — клиент панели с cookie jar. Пароль задан — входит через
// /api/login, и дальше ходит с сессией; пустой — рассчитывает на обратный
// прокси, которому хватает panelHeaders.
func newPanelClient(ctx context.Context, base string, c panelCreds) (*http.Client, error) {
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, Timeout: 10 * time.Second}
	password := c.Password
	if password == "" && c.PasswordFile == "" {
		password = os.Getenv("MCPRIG_PASSWORD")
	}
	if password == "" {
		return client, nil
	}
	user := c.User
	if user == "" {
		user = "admin"
	}
	body, _ := json.Marshal(map[string]string{"user": user, "password": password})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/login", strings.NewReader(string(body)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	panelHeaders(req, c)
	res, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("панель %s: %w", base, err)
	}
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
	_ = res.Body.Close()
	if res.StatusCode != http.StatusOK {
		fmt.Fprintf(os.Stderr, "ответ панели: %s\n", strings.TrimSpace(string(raw)))
		return nil, fmt.Errorf("панель %s не приняла вход: HTTP %d", base, res.StatusCode)
	}
	return client, nil
}

// panelGet — GET панели с заголовками входа; what называет раздел в ошибке.
func panelGet(ctx context.Context, client *http.Client, base string, c panelCreds, path, what string) ([]byte, error) {
	raw, code, err := panelDo(ctx, client, base, c, path)
	if err != nil {
		return nil, err
	}
	if code != http.StatusOK {
		fmt.Fprintf(os.Stderr, "ответ панели: %s\n", strings.TrimSpace(string(raw)))
		return nil, fmt.Errorf("панель %s не отдала %s: HTTP %d", base, what, code)
	}
	return raw, nil
}

// panelDo — GET без разбора кода: необязательный запрос молчит об отказе,
// обязательный решает сам (panelGet).
func panelDo(ctx context.Context, client *http.Client, base string, c panelCreds, path string) ([]byte, int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+path, nil)
	if err != nil {
		return nil, 0, err
	}
	panelHeaders(req, c)
	req.Header.Set("Origin", panelOrigin(base))
	res, err := client.Do(req)
	if err != nil {
		return nil, 0, fmt.Errorf("панель %s: %w", base, err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	return raw, res.StatusCode, nil
}

// panelPost — POST панели с JSON-телом. Не-200 — ошибка с ответом панели:
// молчащий отказ здесь значил бы «одобрено», которого не было.
func panelPost(ctx context.Context, client *http.Client, base string, c panelCreds, path string, body any) ([]byte, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+path, strings.NewReader(string(raw)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	panelHeaders(req, c)
	// checkCSRF отбивает POST с сессионной cookie без Origin: браузер шлёт его
	// всегда, и CLI обязан вести себя как браузер.
	req.Header.Set("Origin", panelOrigin(base))
	res, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("панель %s: %w", base, err)
	}
	defer res.Body.Close()
	answer, _ := io.ReadAll(io.LimitReader(res.Body, 8<<20))
	if res.StatusCode != http.StatusOK {
		fmt.Fprintf(os.Stderr, "ответ панели: %s\n", strings.TrimSpace(string(answer)))
		return nil, fmt.Errorf("панель %s не приняла %s: HTTP %d", base, path, res.StatusCode)
	}
	return answer, nil
}

// panelOrigin — Origin запроса к панели: схема и хост её адреса. Панель
// сверяет его со своим хостом, поэтому подставить адрес из флага мало — нужен
// именно источник запроса.
func panelOrigin(base string) string {
	if u, err := url.Parse(base); err == nil && u.Host != "" {
		return u.Scheme + "://" + u.Host
	}
	return base
}

// panelHeaders — вход через обратный прокси: секрет и имя пользователя.
func panelHeaders(req *http.Request, c panelCreds) {
	secret := c.Secret
	if secret == "" && c.SecretFile == "" {
		secret = os.Getenv("MCPRIG_PROXY_SECRET")
	}
	if secret == "" {
		return
	}
	req.Header.Set("x-mcp-proxy-secret", secret)
	user := c.User
	if user == "" {
		user = "admin"
	}
	req.Header.Set(envDefault("MCPRIG_USER_HEADER", "Remote-User"), user)
}
