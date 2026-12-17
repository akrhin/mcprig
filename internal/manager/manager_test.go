package manager

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/akrhin/mcprig/internal/downstream"
	"github.com/akrhin/mcprig/internal/registry"
	"github.com/akrhin/mcprig/internal/toollock"
)

// fakeBin — фейковый «прокси» набора, собранный один раз на пакет.
var fakeBin string

// testExeName добавляет .exe на Windows: os/exec ищет файл по точному имени,
// и бинарь без суффикса там не запускается.
func testExeName(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}

// sleepCmd — долгоживущий дочерний процесс из тестового бинарника вместо
// внешней команды sleep: работает и на Windows, а Unix-сигналы доходят как
// к обычному процессу без обработчиков.
func sleepCmd(t *testing.T) *exec.Cmd {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe)
	cmd.Env = append(os.Environ(), sleepHelperEnv+"=1")
	return cmd
}

// pdeathsigHelperEnv включает в TestMain режим родителя для теста Pdeathsig.
const pdeathsigHelperEnv = "MCPRIG_TEST_PDEATHSIG_HELPER"

// watchdogHelperEnv включает режим помощника сторожа родителя (parent/child).
const watchdogHelperEnv = "MCPRIG_TEST_WATCHDOG_HELPER"

// exitHelperEnv заставляет тестовый бинарник выйти с кодом из переменной —
// замена /bin/sh -c "exit N" в кроссплатформенных тестах.
const exitHelperEnv = "MCPRIG_TEST_EXIT_HELPER"

// sleepHelperEnv — помощник, который просто спит (тест Job на Windows).
const sleepHelperEnv = "MCPRIG_TEST_SLEEP_HELPER"

// sleepReadyEnv включает у помощника ожидание SIGHUP: он печатает "ready"
// после установки обработчика и выходит с sleepHupExitCode, когда сигнал дошёл.
const (
	sleepReadyEnv    = "MCPRIG_TEST_SLEEP_READY"
	sleepHupExitCode = 42
)

func TestMain(m *testing.M) {
	// Режимы проверяются до сторожа: этот процесс — помощник, а не
	// stdio-сервер набора.
	if os.Getenv(exitHelperEnv) != "" {
		code, _ := strconv.Atoi(os.Getenv(exitHelperEnv))
		os.Exit(code)
	}
	if os.Getenv(sleepHelperEnv) != "" {
		// Режим ready ловит SIGHUP обработчиком: SIG_IGN, унаследованный от
		// nohup/сторожа, не отменяет доставку в signal.Notify, а тест получает
		// однозначное подтверждение, что сигнал дошёл до процесса.
		if os.Getenv(sleepReadyEnv) != "" {
			hup := make(chan os.Signal, 1)
			signal.Notify(hup, syscall.SIGHUP)
			fmt.Fprintln(os.Stdout, "ready")
			<-hup
			os.Exit(sleepHupExitCode)
		}
		for {
			time.Sleep(time.Minute)
		}
	}
	if os.Getenv(pdeathsigHelperEnv) != "" {
		pdeathsigHelper()
	}
	if os.Getenv(watchdogHelperEnv) != "" {
		watchdogHelper()
	}
	// Набор спавнит stdio-серверы сторожем child-guard: в тестах
	// os.Executable() — этот бинарник, поэтому режим перехватывается здесь.
	downstream.RunChildGuardMode(os.Args)
	// Тестовые наборы слушают 9200–9299: 9100–9199 на машине разработчика
	// занимает живой стенд, и общий диапазон давал гонку «порт занят» между
	// выделением и стартом. registry читает переменную в PortRange().
	if os.Getenv("MCPRIG_TEST_PORT_BASE") == "" {
		os.Setenv("MCPRIG_TEST_PORT_BASE", "9200")
	}
	dir, err := os.MkdirTemp("", "manager-test-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fakeBin = filepath.Join(dir, testExeName("fakeset"))
	cmd := exec.Command("go", "build", "-o", fakeBin, "./testdata/fakeset")
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		os.RemoveAll(dir)
		fmt.Fprintf(os.Stderr, "сборка фейкового набора: %v\n", err)
		os.Exit(1)
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

type env struct {
	m      *Manager
	dir    string
	secret string // MCPRIG_PROXY_SECRET: прокси обязан предъявить его в заголовке
}

func newEnv(t *testing.T, auth AuthOptions) *env {
	return newEnvLog(t, auth, nil)
}

func newEnvLog(t *testing.T, auth AuthOptions, log *slog.Logger) *env {
	t.Helper()
	dir := t.TempDir()
	// httptest.NewRequest ставит Host example.com: пустой список теперь значит
	// только loopback, поэтому тестовому менеджеру нужен явный хост.
	if auth.AllowedHosts == nil {
		auth.AllowedHosts = []string{"example.com"}
	}
	// httptest ставит пиру 192.0.2.1: в тестах он изображает обратный прокси —
	// иначе доверие к X-Forwarded-* пришлось бы прописывать в каждом.
	if auth.ProxySecret != "" && auth.TrustedProxies == "" {
		auth.TrustedProxies = "192.0.2.1"
	}
	if log == nil {
		log = slog.New(slog.NewTextHandler(io.Discard, nil))
	}
	m, err := New(Options{
		DataDir: dir,
		Version: "test",
		CLIPath: fakeBin,
		Auth:    auth,
		Log:     log,
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(m.Close)
	return &env{m: m, dir: dir, secret: auth.ProxySecret}
}

// do шлёт запрос в менеджер. body == nil — без тела.
func (e *env) do(t *testing.T, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	return e.doWithCookie(t, method, path, body, nil)
}

func (e *env) doWithCookie(t *testing.T, method, path string, body any, cookie *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	return e.doWithCookieOrigin(t, method, path, body, cookie, "")
}

// doWithCookieOrigin то же, но с заголовком Origin: браузер шлёт его на каждый
// небезопасный запрос, и checkCSRF этого требует при сессионной cookie.
func (e *env) doWithCookieOrigin(t *testing.T, method, path string, body any, cookie *http.Cookie, origin string) *httptest.ResponseRecorder {
	t.Helper()
	var rd io.Reader
	switch v := body.(type) {
	case nil:
	case string:
		rd = strings.NewReader(v)
	default:
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		rd = bytes.NewReader(b)
	}
	r := httptest.NewRequest(method, path, rd)
	if body != nil {
		r.Header.Set("Content-Type", "application/json")
	}
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	if cookie != nil {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	e.m.ServeHTTP(w, r)
	return w
}

func decode[T any](t *testing.T, w *httptest.ResponseRecorder) T {
	t.Helper()
	var v T
	if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
		t.Fatalf("разбор ответа %d %q: %v", w.Code, w.Body.String(), err)
	}
	return v
}

func status(t *testing.T, w *httptest.ResponseRecorder, want int) {
	t.Helper()
	if w.Code != want {
		t.Fatalf("код = %d, ожидался %d; тело: %s", w.Code, want, w.Body.String())
	}
}

// addServer заводит сервер и возвращает его имя.
func (e *env) addServer(t *testing.T, name string) {
	t.Helper()
	w := e.do(t, http.MethodPost, "/api/servers", map[string]any{
		"name": name, "transport": "stdio", "command": []string{"/bin/true"},
	})
	status(t, w, http.StatusCreated)
}

// addSet заводит набор и возвращает его id.
func (e *env) addSet(t *testing.T, name string, servers ...string) string {
	t.Helper()
	w := e.do(t, http.MethodPost, "/api/sets", map[string]any{"name": name, "servers": servers})
	status(t, w, http.StatusCreated)
	return decode[struct {
		ID string `json:"id"`
	}](t, w).ID
}

// set/sets — не поля ServerEntry: состав набора меняется через PUT /api/sets/<id>,
// и API говорит об этом прямо, а не молча теряет поле.
func TestServerSetFieldsRejected(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	cases := []struct {
		name   string
		method string
		path   string
		body   map[string]any
		want   int
	}{
		{"add with set", http.MethodPost, "/api/servers", map[string]any{
			"name": "a", "command": []string{"/bin/true"}, "set": "x",
		}, http.StatusBadRequest},
		{"add with null set", http.MethodPost, "/api/servers", map[string]any{
			"name": "nullset", "command": []string{"/bin/true"}, "set": nil,
		}, http.StatusBadRequest},
		{"add with null sets", http.MethodPost, "/api/servers", map[string]any{
			"name": "nullsets", "command": []string{"/bin/true"}, "sets": nil,
		}, http.StatusBadRequest},
		{"add plain", http.MethodPost, "/api/servers", map[string]any{
			"name": "a", "command": []string{"/bin/true"},
		}, http.StatusCreated},
		{"add unknown field", http.MethodPost, "/api/servers", map[string]any{
			"name": "b", "command": []string{"/bin/true"}, "foo": "bar",
		}, http.StatusCreated},
		{"update with sets", http.MethodPut, "/api/servers/a", map[string]any{
			"description": "d", "sets": []string{"x"},
		}, http.StatusBadRequest},
		{"update plain", http.MethodPut, "/api/servers/a", map[string]any{
			"description": "d",
		}, http.StatusOK},
		{"update unknown field", http.MethodPut, "/api/servers/a", map[string]any{
			"description": "d2", "foo": "bar",
		}, http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := e.do(t, tc.method, tc.path, tc.body)
			status(t, w, tc.want)
			if tc.want == http.StatusBadRequest && !strings.Contains(w.Body.String(), "/api/sets/") {
				t.Fatalf("сообщение не называет PUT /api/sets/: %s", w.Body.String())
			}
		})
	}
}

// requestTimeout — константа менеджера, а не поле набора: создание и правка
// отвергаются, а набор, созданный без неё, стартует как раньше.
func TestSetUpdateRejectsRequestTimeout(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "a")
	id := e.addSet(t, "timeout", "a")

	// POST и PUT делят buildSet, поэтому константу отвергают оба.
	w := e.do(t, http.MethodPost, "/api/sets", map[string]any{
		"name": "timeout-create", "servers": []string{"a"}, "requestTimeout": 60000,
	})
	status(t, w, http.StatusBadRequest)
	if !strings.Contains(w.Body.String(), "requestTimeout") {
		t.Fatalf("в ошибке создания нет requestTimeout: %s", w.Body.String())
	}

	w = e.do(t, http.MethodPut, "/api/sets/"+id, map[string]any{"requestTimeout": 60000})
	status(t, w, http.StatusBadRequest)
	if !strings.Contains(w.Body.String(), "requestTimeout") {
		t.Fatalf("в ошибке нет requestTimeout: %s", w.Body.String())
	}

	w = e.do(t, http.MethodPost, "/api/sets/"+id+"/start", nil)
	status(t, w, http.StatusOK)
}

// healthMonitor — вторая константа менеджера: POST и PUT её отвергают, как и
// requestTimeout, даже с null.
func TestSetRejectsHealthMonitor(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "a")
	id := e.addSet(t, "health", "a")

	w := e.do(t, http.MethodPost, "/api/sets", map[string]any{
		"name": "health-create", "servers": []string{"a"},
		"healthMonitor": map[string]any{"interval": 1000, "timeout": 2000},
	})
	status(t, w, http.StatusBadRequest)
	if !strings.Contains(w.Body.String(), "healthMonitor") {
		t.Fatalf("в ошибке создания нет healthMonitor: %s", w.Body.String())
	}

	w = e.do(t, http.MethodPut, "/api/sets/"+id, map[string]any{"healthMonitor": nil})
	status(t, w, http.StatusBadRequest)
	if !strings.Contains(w.Body.String(), "healthMonitor") {
		t.Fatalf("в ошибке правки нет healthMonitor: %s", w.Body.String())
	}

	w = e.do(t, http.MethodPost, "/api/sets/"+id+"/start", nil)
	status(t, w, http.StatusOK)
}

// Токен нового набора приходит в ответе на создание: иначе его берут из
// registry.json, где рядом лежит отозванный ключ, и получают 401.
func TestCreateSetReturnsTokenOnce(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "fake")

	w := e.do(t, http.MethodPost, "/api/sets", map[string]any{"name": "s1", "servers": []string{"fake"}})
	status(t, w, http.StatusCreated)
	created := decode[struct {
		Token string `json:"token"`
	}](t, w)
	if len(created.Token) < 8 {
		t.Fatalf("в ответе на создание нет токена: %s", w.Body.String())
	}
	list := e.do(t, http.MethodGet, "/api/sets", nil)
	status(t, list, http.StatusOK)
	if strings.Contains(list.Body.String(), created.Token) {
		t.Fatal("список наборов не должен повторять токен")
	}
}

// Пустой набор — законное состояние: его заводят до первого сервера, а
// удаление последнего сервера оставляет набор с ключом и портом (решение 0004).
func TestEmptySetLifecycle(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})

	w := e.do(t, http.MethodPost, "/api/sets", map[string]any{"name": "bare", "port": freePort(t)})
	status(t, w, http.StatusCreated)
	created := decode[struct {
		ID    string `json:"id"`
		Token string `json:"token"`
	}](t, w)
	if created.ID != "bare" || len(created.Token) < 8 {
		t.Fatalf("набор без серверов: %s", w.Body.String())
	}

	e.addServer(t, "solo")
	status(t, e.do(t, http.MethodPut, "/api/sets/"+created.ID, map[string]any{"servers": []string{"solo"}}), http.StatusOK)
	status(t, e.do(t, http.MethodDelete, "/api/servers/solo", nil), http.StatusOK)

	w = e.do(t, http.MethodGet, "/api/sets", nil)
	status(t, w, http.StatusOK)
	sets := decode[[]struct {
		ID      string   `json:"id"`
		Servers []string `json:"servers"`
	}](t, w)
	if len(sets) != 1 || sets[0].ID != "bare" || len(sets[0].Servers) != 0 {
		t.Fatalf("набор после удаления сервера: %+v", sets)
	}

	// Пустой набор запускается: клиент получает мета-тулы и пустой list_servers.
	w = e.do(t, http.MethodPost, "/api/sets/"+created.ID+"/start", nil)
	status(t, w, http.StatusOK)
	if !decode[RuntimeStatus](t, w).Running {
		t.Fatalf("пустой набор не запустился: %s", w.Body.String())
	}
	status(t, e.do(t, http.MethodPost, "/api/sets/"+created.ID+"/stop", nil), http.StatusOK)
}

// TestSetAddAutostart: autostart:true поднимает набор ещё в POST /api/sets,
// и ответ/список показывают живой процесс; autostart:false оставляет лежать.
func TestSetAddAutostart(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	type created struct {
		ID      string        `json:"id"`
		Runtime RuntimeStatus `json:"runtime"`
	}
	cases := []struct {
		name      string
		autostart bool
	}{
		{"auto-on", true},
		{"auto-off", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := e.do(t, http.MethodPost, "/api/sets", map[string]any{
				"name": tc.name, "servers": []string{}, "autostart": tc.autostart,
			})
			status(t, w, http.StatusCreated)
			got := decode[created](t, w)
			if got.Runtime.Running != tc.autostart {
				t.Fatalf("runtime.running в ответе = %v, ждали %v: %s", got.Runtime.Running, tc.autostart, w.Body.String())
			}

			w = e.do(t, http.MethodGet, "/api/sets", nil)
			status(t, w, http.StatusOK)
			found := false
			for _, s := range decode[[]created](t, w) {
				if s.ID != got.ID {
					continue
				}
				found = true
				if s.Runtime.Running != tc.autostart {
					t.Fatalf("runtime.running в списке = %v, ждали %v", s.Runtime.Running, tc.autostart)
				}
			}
			if !found {
				t.Fatalf("набор %s не найден в GET /api/sets", got.ID)
			}
		})
	}
}

func TestAuthFailClosed(t *testing.T) {
	if _, err := New(Options{DataDir: t.TempDir(), Auth: AuthOptions{}, Log: slog.New(slog.NewTextHandler(io.Discard, nil))}); err == nil {
		t.Fatal("без пароля и без MCPRIG_AUTH=off менеджер обязан не стартовать")
	} else if !strings.Contains(err.Error(), "API открыт") {
		t.Fatalf("неожиданная ошибка: %v", err)
	}
}

func TestHealthzBeforeAuth(t *testing.T) {
	e := newEnv(t, AuthOptions{Password: "pw"})

	w := e.do(t, http.MethodGet, "/healthz", nil)
	status(t, w, http.StatusOK)
	var healthz struct {
		Status string `json:"status"`
		Sets   int    `json:"sets"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &healthz); err != nil || healthz.Status != "ok" || healthz.Sets != 0 {
		t.Fatalf("healthz = %q", w.Body.String())
	}

	w = e.do(t, http.MethodGet, "/api/state", nil)
	status(t, w, http.StatusUnauthorized)
	if !decode[map[string]any](t, w)["login"].(bool) {
		t.Fatalf("401 без login:true: %s", w.Body.String())
	}
}

// Версия бинаря приходит в /api/state: панель печатает её, не храня в JS.
func TestStateReportsVersion(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})

	w := e.do(t, http.MethodGet, "/api/state", nil)
	status(t, w, http.StatusOK)
	if got := decode[map[string]any](t, w)["version"]; got != "test" {
		t.Fatalf("version = %v, ожидалось %q", got, "test")
	}
}

func TestLoginLogout(t *testing.T) {
	e := newEnv(t, AuthOptions{Password: "pw"})

	w := e.do(t, http.MethodPost, "/api/login", map[string]any{"user": "admin", "password": "bad"})
	status(t, w, http.StatusUnauthorized)

	// Пустое поле — ошибка запроса: клиент не должен править пароль, когда
	// забыл поле, и 400 отличает это от неверных данных.
	status(t, e.do(t, http.MethodPost, "/api/login", map[string]any{"password": "pw"}), http.StatusBadRequest)
	status(t, e.do(t, http.MethodPost, "/api/login", map[string]any{"user": "admin"}), http.StatusBadRequest)

	w = e.do(t, http.MethodPost, "/api/login", map[string]any{"user": "admin", "password": "pw"})
	status(t, w, http.StatusOK)
	cookies := w.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != sessionCookie || !cookies[0].HttpOnly {
		t.Fatalf("ожидался HttpOnly-cookie %s, получено %v", sessionCookie, cookies)
	}
	cookie := cookies[0]

	w = e.doWithCookie(t, http.MethodGet, "/api/state", nil, cookie)
	status(t, w, http.StatusOK)

	w = e.doWithCookieOrigin(t, http.MethodPost, "/api/logout", nil, cookie, "http://example.com")
	status(t, w, http.StatusOK)

	w = e.doWithCookie(t, http.MethodGet, "/api/state", nil, cookie)
	status(t, w, http.StatusUnauthorized)
}

func TestRouteErrors(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})

	status(t, e.do(t, http.MethodGet, "/api/nope", nil), http.StatusNotFound)

	w := e.do(t, http.MethodPost, "/api/state", nil)
	status(t, w, http.StatusMethodNotAllowed)
	if allow := w.Header().Get("Allow"); allow != http.MethodGet {
		t.Fatalf("Allow = %q", allow)
	}

	status(t, e.do(t, http.MethodPut, "/api/sets", nil), http.StatusMethodNotAllowed)
}

func TestEnvValueMustBeString(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	w := e.do(t, http.MethodPost, "/api/servers", `{"name":"a","transport":"stdio","command":["/bin/true"],"env":{"A":1}}`)
	// Кривое поле — вина тела: 400 с причиной, и клиент знает, что править.
	status(t, w, http.StatusBadRequest)
	if body := w.Body.String(); !strings.Contains(body, "env.A") || !strings.Contains(body, "ожидалась строка") {
		t.Fatalf("причина не в ответе: %s", body)
	}

	status(t, e.do(t, http.MethodPost, "/api/servers", "не json"), http.StatusBadRequest)
}

func TestPortOutOfRange(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "a")

	// Проба всегда вне действующего диапазона: last+1 (9300 при тестовой базе
	// 9200, 9200 при продовой 9100-9199). Хардкод разъезжался бы со сдвигом.
	_, last := registry.PortRange()
	w := e.do(t, http.MethodPost, "/api/sets", map[string]any{"name": "s", "servers": []string{"a"}, "port": last + 1})
	status(t, w, http.StatusBadRequest)
	if body := w.Body.String(); !strings.Contains(body, "диапазоне") {
		t.Fatalf("диапазон не назван: %s", body)
	}
}

func TestSetsHideToken(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "a")
	id := e.addSet(t, "s", "a")

	w := e.do(t, http.MethodPost, "/api/sets/"+id+"/keys", nil)
	status(t, w, http.StatusOK)
	token := decode[struct {
		Token string `json:"token"`
	}](t, w).Token
	if len(token) != 48 {
		t.Fatalf("токен = %q", token)
	}

	w = e.do(t, http.MethodGet, "/api/sets", nil)
	status(t, w, http.StatusOK)
	body := w.Body.String()
	if strings.Contains(body, token) {
		t.Fatal("GET /api/sets отдал полный токен")
	}
	// Служебный токен панели — такой же секрет: наружу он не уходит.
	set := e.m.store.Set(id)
	if set == nil || set.ServiceToken == "" {
		t.Fatalf("у набора нет служебного токена: %+v", set)
	}
	if strings.Contains(body, set.ServiceToken) {
		t.Fatal("GET /api/sets отдал служебный токен")
	}
	// Набор отдаёт префикс основного (первого действующего) ключа: выдача
	// второго ключа его не меняет.
	prefix := decode[[]struct {
		KeyPrefix string `json:"keyPrefix"`
	}](t, e.do(t, http.MethodGet, "/api/sets", nil))[0].KeyPrefix
	if prefix == "" || prefix == token[:8] {
		t.Fatalf("keyPrefix = %q, ждали префикс прежнего ключа", prefix)
	}
	if !strings.Contains(body, prefix) {
		t.Fatalf("в ответе нет префикса ключа: %s", body)
	}
}

// Девятый действующий ключ не выдаётся: лимит набора — 8.
func TestKeyLimitReturnsConflict(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "a")
	id := e.addSet(t, "s", "a")

	for i := 0; i < registry.MaxActiveKeys-1; i++ {
		status(t, e.do(t, http.MethodPost, "/api/sets/"+id+"/keys", nil), http.StatusOK)
	}
	w := e.do(t, http.MethodPost, "/api/sets/"+id+"/keys", nil)
	status(t, w, http.StatusConflict)
	if !strings.Contains(w.Body.String(), "действующих ключей") {
		t.Fatalf("ответ не назвал причину: %s", w.Body.String())
	}
}

// Подпись ключа ставится и снимается через PATCH: она видна в /api/sets и
// уходит в метку клиента статистики.
func TestKeyNotePatch(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "a")
	id := e.addSet(t, "s", "a")

	w := e.do(t, http.MethodPost, "/api/sets/"+id+"/keys", nil)
	status(t, w, http.StatusOK)
	keyID := decode[struct {
		Key struct{ ID string } `json:"key"`
	}](t, w).Key.ID

	type keyNote struct {
		Key struct{ Note string } `json:"key"`
	}
	w = e.do(t, http.MethodPatch, "/api/sets/"+id+"/keys/"+keyID, map[string]any{"note": "hermes"})
	status(t, w, http.StatusOK)
	if got := decode[keyNote](t, w).Key.Note; got != "hermes" {
		t.Fatalf("note = %q, want hermes", got)
	}

	w = e.do(t, http.MethodGet, "/api/sets", nil)
	status(t, w, http.StatusOK)
	if !strings.Contains(w.Body.String(), `"note":"hermes"`) {
		t.Fatalf("в списке наборов нет подписи: %s", w.Body.String())
	}

	// Пустая строка снимает подпись.
	w = e.do(t, http.MethodPatch, "/api/sets/"+id+"/keys/"+keyID, map[string]any{"note": ""})
	status(t, w, http.StatusOK)
	if got := decode[keyNote](t, w).Key.Note; got != "" {
		t.Fatalf("note = %q, want empty", got)
	}
	status(t, e.do(t, http.MethodGet, "/api/sets", nil), http.StatusOK)

	status(t, e.do(t, http.MethodPatch, "/api/sets/"+id+"/keys/nope", map[string]any{"note": "x"}), http.StatusNotFound)
	status(t, e.do(t, http.MethodPatch, "/api/sets/nope/keys/"+keyID, map[string]any{"note": "x"}), http.StatusNotFound)
	status(t, e.do(t, http.MethodPatch, "/api/sets/"+id+"/keys/"+keyID, "не json"), http.StatusBadRequest)
}

func TestImportExport(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})

	w := e.do(t, http.MethodPost, "/api/import", map[string]any{
		"mcpServers": map[string]any{"imp1": map[string]any{"command": []string{"/bin/true"}}},
	})
	status(t, w, http.StatusOK)
	added := decode[struct {
		Added []string `json:"added"`
	}](t, w).Added
	if len(added) != 1 || added[0] != "imp1" {
		t.Fatalf("added = %v", added)
	}

	w = e.do(t, http.MethodGet, "/api/export/registry", nil)
	status(t, w, http.StatusOK)
	if !strings.Contains(w.Body.String(), "imp1") || strings.Contains(w.Body.String(), "token") {
		t.Fatalf("экспорт реестра: %s", w.Body.String())
	}

	id := e.addSet(t, "s", "imp1")
	w = e.do(t, http.MethodGet, "/api/export?set="+id, nil)
	status(t, w, http.StatusOK)
	if !strings.Contains(w.Body.String(), "mcpServers") {
		t.Fatalf("экспорт набора: %s", w.Body.String())
	}

	status(t, e.do(t, http.MethodGet, "/api/export", nil), http.StatusBadRequest)
	status(t, e.do(t, http.MethodGet, "/api/export?set=nope", nil), http.StatusNotFound)
}

func TestStartStopFakeSet(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "fake")
	id := e.addSet(t, "run", "fake")

	w := e.do(t, http.MethodPost, "/api/sets/"+id+"/start", nil)
	status(t, w, http.StatusOK)
	if !decode[RuntimeStatus](t, w).Running {
		t.Fatalf("набор не запустился: %s", w.Body.String())
	}

	w = e.do(t, http.MethodGet, "/api/sets/"+id+"/logs", nil)
	status(t, w, http.StatusOK)

	w = e.do(t, http.MethodPost, "/api/sets/"+id+"/stop", nil)
	status(t, w, http.StatusOK)
	if decode[RuntimeStatus](t, w).Running {
		t.Fatalf("набор не остановился: %s", w.Body.String())
	}
}

func TestBodyErrors(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})

	w := e.do(t, http.MethodPost, "/api/servers", "не json")
	status(t, w, http.StatusBadRequest)
	if got := decode[map[string]string](t, w)["error"]; got != "тело запроса должно быть JSON" {
		t.Fatalf("ошибка = %q", got)
	}

	big := `{"name":"a","description":"` + strings.Repeat("x", 1<<20) + `"}`
	status(t, e.do(t, http.MethodPost, "/api/servers", big), http.StatusBadRequest)
}

func TestCSRFAndHost(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true, AllowedHosts: []string{"allowed.example"}})

	r := httptest.NewRequest(http.MethodGet, "/api/state", nil)
	r.Host = "evil.example"
	w := httptest.NewRecorder()
	e.m.ServeHTTP(w, r)
	status(t, w, http.StatusForbidden)

	r = httptest.NewRequest(http.MethodGet, "/api/state", nil)
	r.Host = "allowed.example"
	w = httptest.NewRecorder()
	e.m.ServeHTTP(w, r)
	status(t, w, http.StatusOK)

	csrf := func(origin, site string) int {
		r := httptest.NewRequest(http.MethodPost, "/api/servers", strings.NewReader(`{"name":"z"}`))
		r.Header.Set("Content-Type", "application/json")
		r.Host = "allowed.example"
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		if site != "" {
			r.Header.Set("Sec-Fetch-Site", site)
		}
		w := httptest.NewRecorder()
		e.m.ServeHTTP(w, r)
		return w.Code
	}
	if got := csrf("http://evil.example", ""); got != http.StatusForbidden {
		t.Fatalf("чужой Origin: код %d", got)
	}
	if got := csrf("", "cross-site"); got != http.StatusForbidden {
		t.Fatalf("cross-site: код %d", got)
	}
	if got := csrf("http://allowed.example", "same-origin"); got == http.StatusForbidden {
		t.Fatal("свой Origin отбит")
	}
}

func TestSetCreateDropsClientToken(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "a")

	w := e.do(t, http.MethodPost, "/api/sets", map[string]any{
		"token": "deadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeef",
		"name":  "s", "servers": []string{"a"},
	})
	status(t, w, http.StatusCreated)
	got := decode[struct {
		ID    string `json:"id"`
		Token string `json:"token"`
	}](t, w)
	if got.ID != "s" {
		t.Fatalf("id навязан клиентом: %q", got.ID)
	}
	if got.Token == "" {
		t.Fatal("в ответе на создание ожидался выданный токен")
	}
	if got.Token == "deadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeef" {
		t.Fatalf("клиентский token принят: %q", got.Token)
	}
}

// Реестр переживает перезапуск менеджера — набор, созданный через API, виден
// новому менеджеру на том же каталоге.
func TestRegistrySurvivesRestart(t *testing.T) {
	dir := t.TempDir()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	m1, err := New(Options{DataDir: dir, Auth: AuthOptions{Off: true, AllowedHosts: []string{"example.com"}}, CLIPath: fakeBin, Log: log})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	body := `{"name":"persist","transport":"stdio","command":["/bin/true"]}`
	req := httptest.NewRequest(http.MethodPost, "/api/servers", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	m1.ServeHTTP(w, req)
	status(t, w, http.StatusCreated)
	m1.Close()

	m2, err := New(Options{DataDir: dir, Auth: AuthOptions{Off: true, AllowedHosts: []string{"example.com"}}, CLIPath: fakeBin, Log: log})
	if err != nil {
		t.Fatalf("повторный New: %v", err)
	}
	defer m2.Close()
	if m2.store.Server("persist") == nil {
		t.Fatal("сервер не пережил перезапуск менеджера")
	}
	if len(m2.store.Sets()) != 0 {
		t.Fatalf("лишние наборы: %v", m2.store.Sets())
	}
}

// addServerWithEnv заводит stdio-сервер с ссылками на ${VAR}.
func (e *env) addServerWithEnv(t *testing.T, name string, vars map[string]string) {
	t.Helper()
	w := e.do(t, http.MethodPost, "/api/servers", map[string]any{
		"name": name, "transport": "stdio", "command": []string{"/bin/true"}, "env": vars,
	})
	status(t, w, http.StatusCreated)
}

// Правка переменной перезапускает только наборы, чьи серверы на неё ссылаются.
func TestEnvPutRestartsOnlySetsUsingVar(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServerWithEnv(t, "db", map[string]string{"PASSWORD": "${DB_PASSWORD}"})
	e.addServer(t, "other")
	dbSet := e.addSet(t, "db", "db")
	otherSet := e.addSet(t, "other", "other")
	// Оба «работают»: проверяется выбор набора, а не старт — иначе тест
	// ловит чужой процесс на порту 91xx из параллельного пакета.
	for _, id := range []string{dbSet, otherSet} {
		markRunning(e.m, id, e.m.store.Set(id).Port)
	}
	e.m.rt.mu.Lock()
	dbProc, otherProc := e.m.rt.procs[dbSet], e.m.rt.procs[otherSet]
	e.m.rt.mu.Unlock()

	w := e.do(t, http.MethodPut, "/api/env/DB_PASSWORD", map[string]any{"value": "s3cret"})
	status(t, w, http.StatusOK)
	out := decode[struct {
		Restarted []string         `json:"restarted"`
		Skipped   []skippedRestart `json:"skipped"`
	}](t, w)
	if len(out.Restarted) != 1 || out.Restarted[0] != dbSet || len(out.Skipped) != 0 {
		t.Fatalf("ответ на PUT: restarted=%v skipped=%+v", out.Restarted, out.Skipped)
	}

	// Перезапуск идёт в ответе: запись набора уже заменена новым процессом.
	e.m.rt.mu.Lock()
	gotDB, gotOther := e.m.rt.procs[dbSet], e.m.rt.procs[otherSet]
	e.m.rt.mu.Unlock()
	if gotDB == nil || gotDB == dbProc {
		t.Fatal("набор со ссылкой на переменную не перезапускался")
	}
	if gotOther != otherProc {
		t.Fatal("набор без ссылки на переменную перезапущен")
	}
	// Перезапущенный процесс пишет лог внутрь TempDir: гасим его и ждём выхода
	// до уборки каталога, иначе RemoveAll падает на «directory not empty».
	done := gotDB.done
	if w := e.do(t, http.MethodPost, "/api/sets/"+dbSet+"/stop", nil); w.Code != http.StatusOK {
		t.Fatalf("остановка набора: %d %s", w.Code, w.Body.String())
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("перезапущенный набор не завершился после остановки")
	}
}

// Рестарт после смены секрета не переживает панель: после Close не остаётся
// живой дочерний процесс, который держит порт набора.
func TestEnvRestartStopsWithManager(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServerWithEnv(t, "db", map[string]string{"PASSWORD": "${DB_PASSWORD}"})
	id := e.addSet(t, "db", "db")
	// Переменная должна разрешиться: иначе старт отбит, а тест — про рестарт.
	if w := e.do(t, http.MethodPut, "/api/env/DB_PASSWORD", map[string]any{"value": "first"}); w.Code != http.StatusOK {
		t.Fatalf("завести переменную: %d %s", w.Code, w.Body.String())
	}
	set := e.m.store.Set(id)
	if _, err := e.m.rt.Start(context.Background(), set, e.m.store.Servers()); err != nil {
		t.Fatalf("старт: %v", err)
	}

	w := e.do(t, http.MethodPut, "/api/env/DB_PASSWORD", map[string]any{"value": "s3cret"})
	status(t, w, http.StatusOK)

	e.m.Close()

	deadline := time.Now().Add(500 * time.Millisecond)
	for {
		e.m.rt.mu.Lock()
		_, alive := e.m.rt.procs[id]
		e.m.rt.mu.Unlock()
		ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(set.Port)))
		if err == nil {
			ln.Close()
		}
		if !alive && err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("после Close: процесс в rt=%v, порт %d свободен=%v", alive, set.Port, err == nil)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// Правка env сервера, чей набор не перезапустился, едет в reloadErrors: иначе
// панель показывает «сохранено», а набор живёт на старом окружении.
func TestServerEnvUpdateReportsFailedRestart(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "a")
	id := e.addSet(t, "s", "a")
	port := e.m.store.Set(id).Port
	markRunning(e.m, id, port)
	// Порт занят: рестарт с новым окружением упирается в него.
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		t.Fatalf("занять порт %d: %v", port, err)
	}
	defer ln.Close()

	w := e.do(t, http.MethodPut, "/api/servers/a", map[string]any{
		"name": "a", "transport": "stdio", "command": []string{"/bin/true"}, "env": map[string]string{"X": "1"},
	})
	status(t, w, http.StatusOK)
	got := decode[struct {
		Reloaded     []string          `json:"reloaded"`
		ReloadErrors map[string]string `json:"reloadErrors"`
	}](t, w)
	if len(got.Reloaded) != 0 {
		t.Fatalf("reloaded = %v, ждали пусто", got.Reloaded)
	}
	if !strings.Contains(got.ReloadErrors[id], "занят другим процессом") {
		t.Fatalf("reloadErrors = %v", got.ReloadErrors)
	}
}

// Правка секрета ждётся в ответе: набор, который не перезапустился, назван в
// reloadErrors, а не остаётся жить с отозванным ключом под 200 «restarted».
func TestEnvPutReportsFailedRestart(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServerWithEnv(t, "db", map[string]string{"PASSWORD": "${DB_PASSWORD}"})
	id := e.addSet(t, "db", "db")
	port := e.m.store.Set(id).Port
	markRunning(e.m, id, port)
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		t.Fatalf("занять порт %d: %v", port, err)
	}
	defer ln.Close()

	w := e.do(t, http.MethodPut, "/api/env/DB_PASSWORD", map[string]any{"value": "s3cret"})
	status(t, w, http.StatusOK)
	got := decode[struct {
		Restarted    []string          `json:"restarted"`
		ReloadErrors map[string]string `json:"reloadErrors"`
	}](t, w)
	if len(got.Restarted) != 0 {
		t.Fatalf("restarted = %v, ждали пусто", got.Restarted)
	}
	if !strings.Contains(got.ReloadErrors[id], "занят другим процессом") {
		t.Fatalf("reloadErrors = %v", got.ReloadErrors)
	}
}

// Reload остановленного набора без действующего ключа — не ошибка: применять
// нечего и собирать нечего, поэтому 200 с причиной, и servers.json на диске не
// появляется — иначе старт взял бы половинный конфиг молча.
func TestReloadStoppedSetWithoutKey(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "a")
	id := e.addSet(t, "s", "a")

	keys := decode[struct {
		Keys []struct {
			ID string `json:"id"`
		} `json:"keys"`
	}](t, e.do(t, http.MethodGet, "/api/sets/"+id+"/keys", nil))
	if len(keys.Keys) == 0 {
		t.Fatal("ключей нет: набор создан без ключа")
	}
	status(t, e.do(t, http.MethodDelete, "/api/sets/"+id+"/keys/"+keys.Keys[0].ID, nil), http.StatusOK)

	w := e.do(t, http.MethodPost, "/api/sets/"+id+"/reload", nil)
	status(t, w, http.StatusOK)
	got := decode[struct {
		Reloaded bool   `json:"reloaded"`
		Reason   string `json:"reason"`
	}](t, w)
	if got.Reloaded {
		t.Fatalf("reloaded = true: %s", w.Body.String())
	}
	if !strings.Contains(got.Reason, "нет активного ключа") {
		t.Fatalf("причина = %q", got.Reason)
	}
	if _, err := os.Stat(filepath.Join(e.dir, "sets", id, "servers.json")); !os.IsNotExist(err) {
		t.Fatalf("servers.json записан при отказе: %v", err)
	}
}

// Набор с id вне шаблона отбрасывается при загрузке — но не молча.
func TestNewLogsDroppedSets(t *testing.T) {
	dir := t.TempDir()
	body := `{"version":1,"nextPort":9100,"servers":[{"name":"fs","command":["x"]}],"sets":[
		{"id":"Demo Set","name":"Demo Set","servers":["fs"],"port":9100}
	]}`
	if err := os.WriteFile(filepath.Join(dir, "registry.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	m, err := New(Options{
		DataDir: dir, Version: "test", CLIPath: fakeBin,
		Auth: AuthOptions{Off: true},
		Log:  slog.New(slog.NewTextHandler(&buf, nil)),
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(m.Close)

	if m.store.Set("Demo Set") != nil {
		t.Fatal("набор Demo Set не отброшен")
	}
	if !strings.Contains(buf.String(), "запись отброшена") {
		t.Fatalf("предупреждения в логе нет: %s", buf.String())
	}
}

// Нечитаемый реестр уезжает в .corrupt-*: панель встаёт с пустым реестром, и
// владелец должен узнать об этом из журнала — с путём к резервной копии и
// масштабом потери, а не догадываться, куда пропали наборы.
func TestNewLogsCorruptRegistry(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "registry.json"), []byte(`{"sets":[`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "sets", "one"), 0o700); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	m, err := New(Options{
		DataDir: dir, Version: "test", CLIPath: fakeBin,
		Auth: AuthOptions{Off: true},
		Log:  slog.New(slog.NewTextHandler(&buf, nil)),
	})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(m.Close)

	if n := len(m.store.Sets()); n != 0 {
		t.Fatalf("наборов после битого реестра: %d", n)
	}
	backups, err := filepath.Glob(filepath.Join(dir, "registry.json.corrupt-*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(backups) != 1 {
		t.Fatalf("резервных копий: %v", backups)
	}
	logged := buf.String()
	if !strings.Contains(logged, "level=ERROR") || !logHasPath(logged, backups[0]) ||
		!strings.Contains(logged, "каталогов наборов на диске 1") {
		t.Fatalf("в логе нет ошибки или пути %q: %s", backups[0], logged)
	}
}

// Явный порт проверяется в системе: занятый процессом — 409, а не 200.
func TestUpdateSetRejectsBusyPort(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "a")
	id := e.addSet(t, "s", "a")

	busy := freePort(t, e.m.store.Set(id).Port)
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(busy)))
	if err != nil {
		t.Fatalf("занять порт %d: %v", busy, err)
	}
	defer ln.Close()

	w := e.do(t, http.MethodPut, "/api/sets/"+id, map[string]any{"port": busy})
	status(t, w, http.StatusConflict)
	if msg := decode[map[string]string](t, w)["error"]; !strings.Contains(msg, "занят процессом") {
		t.Fatalf("ошибка = %q", msg)
	}
}

// Порт другого набора в правке — 409 через ErrPortBusy, а не 500.
func TestUpdateSetRejectsPortOfAnotherSet(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "a")
	one := e.addSet(t, "one", "a")
	two := e.addSet(t, "two", "a")

	w := e.do(t, http.MethodPut, "/api/sets/"+two, map[string]any{"port": e.m.store.Set(one).Port})
	status(t, w, http.StatusConflict)
	if msg := decode[map[string]string](t, w)["error"]; !strings.Contains(msg, "занят набором one") {
		t.Fatalf("ошибка = %q", msg)
	}
}

// Создание с явным занятым портом отбивается 409, а не падением на старте.
func TestAddSetRejectsBusyPort(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "a")

	busy := freePort(t)
	ln, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(busy)))
	if err != nil {
		t.Fatalf("занять порт %d: %v", busy, err)
	}
	defer ln.Close()

	w := e.do(t, http.MethodPost, "/api/sets", map[string]any{"name": "busy", "servers": []string{"a"}, "port": busy})
	status(t, w, http.StatusConflict)
	if msg := decode[map[string]string](t, w)["error"]; !strings.Contains(msg, "занят процессом") {
		t.Fatalf("ошибка = %q", msg)
	}

	w = e.do(t, http.MethodPost, "/api/sets", map[string]any{"name": "free", "servers": []string{"a"}, "port": freePort(t)})
	status(t, w, http.StatusCreated)
}

// Перезапуск сервера внутри набора не существует: остаётся наборный.
func TestServerRestartRouteRemoved(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "a")
	id := e.addSet(t, "s", "a")

	status(t, e.do(t, http.MethodPost, "/api/sets/"+id+"/servers/a/restart", nil), http.StatusNotFound)
	status(t, e.do(t, http.MethodPost, "/api/sets/"+id+"/restart", nil), http.StatusOK)
}

// Удаление набора убирает каталог с servers.json (в нём bearer-ключ).
func TestDeleteSetRemovesDir(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "a")
	id := e.addSet(t, "s", "a")
	status(t, e.do(t, http.MethodPost, "/api/sets/"+id+"/start", nil), http.StatusOK)

	dir := filepath.Join(e.dir, "sets", id)
	if _, err := os.Stat(filepath.Join(dir, "servers.json")); err != nil {
		t.Fatalf("servers.json не создан: %v", err)
	}
	status(t, e.do(t, http.MethodDelete, "/api/sets/"+id, nil), http.StatusOK)
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("каталог удалённого набора остался: %v", err)
	}
}

// failRestart делает перезапуск любого набора невозможным.
func failRestart(t *testing.T, e *env) {
	t.Helper()
	e.m.rt.mu.Lock()
	e.m.rt.closed = true
	e.m.rt.mu.Unlock()
}

// Правка уже в реестре к моменту применения: неудача рестарта — поле failed в
// ответе 200, а не 500. Иначе клиент считает правку потерянной, хотя она на
// диске, и повторяет запрос поверх собственного результата.
func TestSetUpdateKeepsCommittedEditWhenRestartFails(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "a")
	id := e.addSet(t, "s", "a")
	status(t, e.do(t, http.MethodPost, "/api/sets/"+id+"/start", nil), http.StatusOK)
	failRestart(t, e)

	w := e.do(t, http.MethodPut, "/api/sets/"+id, map[string]any{"description": "x"})
	status(t, w, http.StatusOK)
	got := decode[struct {
		Description string            `json:"description"`
		Failed      map[string]string `json:"failed"`
	}](t, w)
	if !strings.Contains(got.Failed[id], "менеджер остановлен") {
		t.Fatalf("причина отказа не в failed: %s", w.Body.String())
	}
	if got.Description != "x" {
		t.Fatalf("описание в ответе = %q", got.Description)
	}

	// Правка сохранена на диске, а не только в ответе.
	raw, err := os.ReadFile(filepath.Join(e.dir, "registry.json"))
	if err != nil {
		t.Fatal(err)
	}
	var saved struct {
		Sets []struct {
			ID          string `json:"id"`
			Description string `json:"description"`
		} `json:"sets"`
	}
	if err := json.Unmarshal(raw, &saved); err != nil {
		t.Fatalf("registry.json: %v", err)
	}
	found := false
	for _, s := range saved.Sets {
		if s.ID == id {
			found = true
			if s.Description != "x" {
				t.Fatalf("описание на диске = %q", s.Description)
			}
		}
	}
	if !found {
		t.Fatalf("набора %s нет в registry.json", id)
	}
}

// При выдаче ключа токен уже ушёл клиенту: ошибка рестарта — полем restartError.
func TestKeyIssueReturnsRestartError(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "a")
	id := e.addSet(t, "s", "a")
	status(t, e.do(t, http.MethodPost, "/api/sets/"+id+"/start", nil), http.StatusOK)
	failRestart(t, e)

	w := e.do(t, http.MethodPost, "/api/sets/"+id+"/keys", nil)
	status(t, w, http.StatusOK)
	got := decode[struct {
		Token        string `json:"token"`
		RestartError string `json:"restartError"`
	}](t, w)
	if got.Token == "" {
		t.Fatal("токен не выдан")
	}
	if !strings.Contains(got.RestartError, "менеджер остановлен") {
		t.Fatalf("restartError = %q", got.RestartError)
	}
}

// Клиентский id в POST /api/sets — 400, а не тихое переименование: id выводится
// из name, и панель обещает отказ вместо подмены.
func TestSetAddRejectsClientID(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	w := e.do(t, http.MethodPost, "/api/sets", map[string]any{
		"id": "Bad_Name!", "name": "ident-test",
	})
	status(t, w, http.StatusBadRequest)
	if msg := decode[map[string]string](t, w)["error"]; !strings.Contains(msg, "id") {
		t.Fatalf("отказ не называет поле: %q", msg)
	}
	if e.m.store.Set("ident-test") != nil {
		t.Fatal("набор создан, хотя id отбит")
	}

	w = e.do(t, http.MethodPost, "/api/sets", map[string]any{"name": "ident-test"})
	status(t, w, http.StatusCreated)
	if got := decode[struct {
		ID string `json:"id"`
	}](t, w).ID; got != "ident-test" {
		t.Fatalf("id = %q, want ident-test", got)
	}
}

// Панель показывает только живые пары server×tool: запись ушедшего из каталога
// инструмента остаётся в файле, но не в списке и не в «одобрить всё».
func TestSetToolsHidesStale(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	id := e.addSet(t, "stale-test")
	path := toollock.Path(e.dir, id)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("каталог набора: %v", err)
	}
	if err := toollock.Write(path, toollock.File{Tools: map[string]toollock.Entry{
		"alpha/live": {Hash: "h1", ApprovedAt: "2026-12-01T00:00:00Z", ApprovedBy: "auto"},
		"alpha/gone": {Hash: "h2", Seen: "h2b", ApprovedAt: "2026-12-01T00:00:00Z", ApprovedBy: "panel", Stale: true},
	}}); err != nil {
		t.Fatalf("подготовка лока: %v", err)
	}

	w := e.do(t, http.MethodGet, "/api/sets/"+id+"/tools", nil)
	status(t, w, http.StatusOK)
	got := decode[struct {
		Tools []toolView `json:"tools"`
	}](t, w).Tools
	if len(got) != 1 || got[0].Tool != "live" {
		t.Fatalf("в списке не только живая пара: %+v", got)
	}

	w = e.do(t, http.MethodPost, "/api/sets/"+id+"/tools/approve", map[string]any{"all": true})
	status(t, w, http.StatusOK)
	tools := toollock.Read(path).Tools
	if tools["alpha/gone"].Seen != "h2b" {
		t.Fatalf("stale-ожидание одобрено через --all: %+v", tools["alpha/gone"])
	}
}
