package manager

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const (
	leakPassword = "r@%p9#longsecret"
	leakHeader   = "Bearer hdr-token-1234567890"
	oauthSecret  = "oauth-client-secret-value"
)

// leakyServer заводит http-сервер с длинным паролем в env и секретом в
// заголовке: оба обязаны уйти из всех read-ответов панели под маску.
func (e *env) leakyServer(t *testing.T, name string) *httptest.ResponseRecorder {
	t.Helper()
	w := e.do(t, http.MethodPost, "/api/servers", map[string]any{
		"name": name, "transport": "http", "url": "http://127.0.0.1:1/mcp",
		"env": map[string]string{
			"QBITTORRENT_PASSWORD": leakPassword,
			"QBITTORRENT_USERNAME": "sintez",
		},
		"headers": map[string]string{"X-Api-Key": leakHeader},
	})
	status(t, w, http.StatusCreated)
	return w
}

// assertPanelMasked: в теле нет литеральных секретов, но есть маска и
// короткое несекретное значение — ключи и форма карты сохранены.
func assertPanelMasked(t *testing.T, what, body string) {
	t.Helper()
	for _, literal := range []string{leakPassword, leakHeader, "hdr-token-1234567890"} {
		if strings.Contains(body, literal) {
			t.Fatalf("%s отдал литеральный секрет %q: %s", what, literal, body)
		}
	}
	if !strings.Contains(body, maskedSecret) {
		t.Fatalf("%s: в ответе нет маски %q: %s", what, maskedSecret, body)
	}
	if !strings.Contains(body, "sintez") {
		t.Fatalf("%s: короткое значение username пропало: %s", what, body)
	}
}

// Панель не видит литеральных env/headers ни в одном read-ответе: /api/state,
// GET /api/servers и POST/PUT /api/servers отдают ключи и маску "***".
func TestPanelReadAPIsMaskServerSecrets(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	assertPanelMasked(t, "POST /api/servers", e.leakyServer(t, "leaky").Body.String())

	cases := []struct {
		name   string
		method string
		path   string
		body   any
	}{
		{"GET /api/servers", http.MethodGet, "/api/servers", nil},
		{"PUT /api/servers/leaky", http.MethodPut, "/api/servers/leaky", map[string]any{"description": "edited"}},
		{"GET /api/state", http.MethodGet, "/api/state", nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := e.do(t, tc.method, tc.path, tc.body)
			status(t, w, http.StatusOK)
			assertPanelMasked(t, tc.name, w.Body.String())
		})
	}
}

// Маска в панели — по секретному имени или явной форме токена, а не по
// длине значения: URL, хост, путь и обычное слово остаются видимыми, иначе
// редактор теряет конфигурацию, а сердца URL/путей выглядят секретами.
func TestPanelMasksByExplicitShapeOnly(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	visible := map[string]string{
		"RT_PLAIN":          "visible_value",
		"QBITTORRENT_HOST":  "192.168.1.156",
		"QDRANT_URL":        "http://192.168.1.156:6333",
		"TICKTICK_ENV_PATH": "/home/sintez/.config/ticktick/.env",
		"COMMAFEED_HOST":    "commafeed.example.com",
	}
	secret := map[string]string{
		"ARCANE_API_KEY":         "plain-value",
		"TICKTICK_CLIENT_SECRET": "plain-value",
		"PGPASSWORD":             "hunter2",
		"DB_PASS":                "hunter2",
		"label":                  "sk-live-abc123456789",
		"DATABASE_URL":           "postgres://user:pass@db:5432/app",
	}
	env := map[string]string{}
	for k, v := range visible {
		env[k] = v
	}
	for k, v := range secret {
		env[k] = v
	}
	w := e.do(t, http.MethodPost, "/api/servers", map[string]any{
		"name": "shapes", "transport": "http", "url": "http://127.0.0.1:1/mcp",
		"env": env,
	})
	status(t, w, http.StatusCreated)

	check := func(what, body string) {
		t.Helper()
		for name, value := range visible {
			if !strings.Contains(body, `"`+name+`":"`+value+`"`) {
				t.Fatalf("%s: %s должен остаться видимым: %s", what, name, body)
			}
		}
		for name := range secret {
			if !strings.Contains(body, `"`+name+`":"`+maskedSecret+`"`) {
				t.Fatalf("%s: %s должен быть под маской: %s", what, name, body)
			}
		}
		for _, literal := range []string{"sk-live-abc123456789", "postgres://user:pass@db:5432/app"} {
			if strings.Contains(body, literal) {
				t.Fatalf("%s отдал литеральный секрет %q: %s", what, literal, body)
			}
		}
	}
	check("POST /api/servers", w.Body.String())
	check("GET /api/state", e.do(t, http.MethodGet, "/api/state", nil).Body.String())

	// Маска по форме тоже значит keep-on-mask: редактор возвращает `***`,
	// а в реестре остаётся литерал.
	state := decode[struct {
		Servers []struct {
			Env map[string]string `json:"env"`
		} `json:"servers"`
	}](t, e.do(t, http.MethodGet, "/api/state", nil))
	if len(state.Servers) != 1 {
		t.Fatalf("серверов в /api/state: %d, ждали 1", len(state.Servers))
	}
	w = e.do(t, http.MethodPut, "/api/servers/shapes", map[string]any{"env": state.Servers[0].Env})
	status(t, w, http.StatusOK)
	srv := e.m.store.Server("shapes")
	if srv == nil {
		t.Fatal("сервер пропал после правки")
	}
	for name, literal := range map[string]string{
		"DATABASE_URL": "postgres://user:pass@db:5432/app",
		"label":        "sk-live-abc123456789",
		"RT_PLAIN":     "visible_value",
	} {
		if got := srv.Env[name]; got != literal {
			t.Fatalf("%s в реестре = %q, ждали сохранённый литерал", name, got)
		}
	}
}

// oauth.clientSecret — тот же секрет: он маскируется в /api/state, а PUT
// замаскированного тела возвращает сохранённое значение, не звёздочки.
func TestPanelMasksOAuthClientSecret(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	w := e.do(t, http.MethodPost, "/api/servers", map[string]any{
		"name": "oauthy", "transport": "http", "url": "http://127.0.0.1:1/mcp",
		"oauth": map[string]string{"clientId": "client", "clientSecret": oauthSecret},
	})
	status(t, w, http.StatusCreated)
	if body := w.Body.String(); strings.Contains(body, oauthSecret) || !strings.Contains(body, maskedSecret) {
		t.Fatalf("POST /api/servers отдал литеральный oauth-секрет: %s", body)
	}

	state := decode[struct {
		Servers []struct {
			OAuth *struct {
				ClientID     string `json:"clientId"`
				ClientSecret string `json:"clientSecret"`
			} `json:"oauth"`
		} `json:"servers"`
	}](t, e.do(t, http.MethodGet, "/api/state", nil))
	if len(state.Servers) != 1 || state.Servers[0].OAuth == nil {
		t.Fatalf("oauth не доехал до /api/state: %+v", state.Servers)
	}
	if got := state.Servers[0].OAuth; got.ClientSecret != maskedSecret || got.ClientID != "client" {
		t.Fatalf("oauth в /api/state = %+v, ждали clientId и маску", got)
	}

	w = e.do(t, http.MethodPut, "/api/servers/oauthy", map[string]any{
		"oauth": map[string]string{"clientId": "client", "clientSecret": maskedSecret},
	})
	status(t, w, http.StatusOK)
	if body := w.Body.String(); strings.Contains(body, oauthSecret) || !strings.Contains(body, maskedSecret) {
		t.Fatalf("PUT /api/servers/oauthy отдал литеральный oauth-секрет: %s", body)
	}
	srv := e.m.store.Server("oauthy")
	if srv == nil || srv.OAuth == nil {
		t.Fatal("oauth пропал после правки")
	}
	if srv.OAuth.ClientSecret != oauthSecret {
		t.Fatalf("clientSecret в реестре = %q, ждали сохранённый", srv.OAuth.ClientSecret)
	}
}

// Маска в oauth без сохранённого блока отбрасывает ключ, а не пишет звёздочки:
// новый oauth-cекрет из панели неоткуда взять.
func TestMaskedOAuthWithoutStoredSecretIsDropped(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.addServer(t, "plain")

	w := e.do(t, http.MethodPut, "/api/servers/plain", map[string]any{
		"oauth": map[string]string{"clientId": "client", "clientSecret": maskedSecret},
	})
	status(t, w, http.StatusOK)
	srv := e.m.store.Server("plain")
	if srv == nil || srv.OAuth == nil || srv.OAuth.ClientID != "client" {
		t.Fatalf("oauth-блок не сохранён: %+v", srv)
	}
	if srv.OAuth.ClientSecret != "" {
		t.Fatalf("маска записана как секрет: %q", srv.OAuth.ClientSecret)
	}
}

// parseServer разбирает oauth теми же правилами, что Load: не объект и секрет
// без clientId — 400, а явный null снимает блок с сохранённого сервера.
func TestOAuthStrictPaths(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})

	w := e.do(t, http.MethodPost, "/api/servers", map[string]any{
		"name": "notobj", "transport": "http", "url": "http://127.0.0.1:1/mcp",
		"oauth": "not-an-object",
	})
	status(t, w, http.StatusBadRequest)
	if body := w.Body.String(); !strings.Contains(body, "oauth") {
		t.Fatalf("400 не назвал oauth: %s", body)
	}

	w = e.do(t, http.MethodPost, "/api/servers", map[string]any{
		"name": "secretnoid", "transport": "http", "url": "http://127.0.0.1:1/mcp",
		"oauth": map[string]string{"clientSecret": oauthSecret},
	})
	status(t, w, http.StatusBadRequest)
	if body := w.Body.String(); !strings.Contains(body, "clientSecret указан без clientId") {
		t.Fatalf("400 не назвал clientSecret без clientId: %s", body)
	}

	w = e.do(t, http.MethodPost, "/api/servers", map[string]any{
		"name": "withoauth", "transport": "http", "url": "http://127.0.0.1:1/mcp",
		"oauth": map[string]string{"clientId": "client", "clientSecret": oauthSecret},
	})
	status(t, w, http.StatusCreated)

	w = e.do(t, http.MethodPut, "/api/servers/withoauth", map[string]any{"oauth": nil})
	status(t, w, http.StatusOK)
	if body := w.Body.String(); strings.Contains(body, `"oauth"`) {
		t.Fatalf("ответ несёт снятый oauth: %s", body)
	}
	if srv := e.m.store.Server("withoauth"); srv == nil || srv.OAuth != nil {
		t.Fatalf("oauth не снят с реестра: %+v", srv)
	}
}

// Маска на запись значит «оставить сохранённое»: правка, вернувшая тело из
// /api/state, не превращает секрет в "***". Новый ключ с маской без
// сохранённого значения отбрасывается, а не хранится звёздочками.
func TestMaskedServerUpdateKeepsStoredSecrets(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.leakyServer(t, "leaky")

	state := decode[struct {
		Servers []struct {
			Env     map[string]string `json:"env"`
			Headers map[string]string `json:"headers"`
		} `json:"servers"`
	}](t, e.do(t, http.MethodGet, "/api/state", nil))
	if len(state.Servers) != 1 {
		t.Fatalf("серверов в /api/state: %d, ждали 1", len(state.Servers))
	}
	body := map[string]any{
		"description": "edited",
		"env":         state.Servers[0].Env,
		"headers":     state.Servers[0].Headers,
	}
	body["env"].(map[string]string)["BRAND_NEW_TOKEN"] = maskedSecret

	w := e.do(t, http.MethodPut, "/api/servers/leaky", body)
	status(t, w, http.StatusOK)
	assertPanelMasked(t, "PUT /api/servers/leaky", w.Body.String())

	srv := e.m.store.Server("leaky")
	if srv == nil {
		t.Fatal("сервер пропал после правки")
	}
	if got := srv.Env["QBITTORRENT_PASSWORD"]; got != leakPassword {
		t.Fatalf("пароль в реестре = %q, ждали сохранённый", got)
	}
	if got := srv.Headers["X-Api-Key"]; got != leakHeader {
		t.Fatalf("заголовок в реестре = %q, ждали сохранённый", got)
	}
	if got := srv.Env["QBITTORRENT_USERNAME"]; got != "sintez" {
		t.Fatalf("username = %q, литерал должен пережить правку", got)
	}
	if _, ok := srv.Env["BRAND_NEW_TOKEN"]; ok {
		t.Fatal("ключ с маской без сохранённого значения записан в реестр")
	}
}

// Нестроковое значение в env — отказ разбора (400), а не молчаливое
// превращение; маска при этом сохраняет прежнее значение ключа.
func TestServerUpdateRefusesNonStringEnv(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	w := e.do(t, http.MethodPost, "/api/servers", map[string]any{
		"name": "envy", "transport": "http", "url": "http://127.0.0.1:1/mcp",
		"env": map[string]string{"A": "stored-value"},
	})
	status(t, w, http.StatusCreated)

	w = e.do(t, http.MethodPut, "/api/servers/envy", map[string]any{
		"env": map[string]any{"A": maskedSecret, "B": 123},
	})
	status(t, w, http.StatusBadRequest)
	if srv := e.m.store.Server("envy"); srv != nil {
		if got := srv.Env["A"]; got != "stored-value" {
			t.Fatalf("env A после отказа = %q, ждали сохранённое", got)
		}
	}

	w = e.do(t, http.MethodPut, "/api/servers/envy", map[string]any{
		"env": map[string]any{"A": maskedSecret},
	})
	status(t, w, http.StatusOK)
	if srv := e.m.store.Server("envy"); srv != nil {
		if got := srv.Env["A"]; got != "stored-value" {
			t.Fatalf("env A после маски = %q, ждали сохранённое", got)
		}
	}
}

// Экспорт — операторская резервная копия: он намеренно остаётся литеральным,
// иначе восстановить реестр было бы нечем.
func TestExportStaysLiteralForOperatorBackup(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	e.leakyServer(t, "leaky")
	id := e.addSet(t, "leaky", "leaky")

	for _, tc := range []struct{ name, path string }{
		{"registry", "/api/export/registry"},
		{"set", "/api/export?set=" + id},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := e.do(t, http.MethodGet, tc.path, nil)
			status(t, w, http.StatusOK)
			body := w.Body.String()
			for _, literal := range []string{leakPassword, "hdr-token-1234567890"} {
				if !strings.Contains(body, literal) {
					t.Fatalf("%s: экспорт потерял литеральное значение %q: %s", tc.path, literal, body)
				}
			}
			if strings.Contains(body, maskedSecret) {
				t.Fatalf("%s: экспорт замаскирован, а это резервная копия: %s", tc.path, body)
			}
		})
	}
}

// /api/env остаётся «только имена»: сохранённое через него значение в ответ
// не попадает.
func TestEnvListStaysNamesOnly(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	status(t, e.do(t, http.MethodPut, "/api/env/DB_PASSWORD", map[string]any{"value": leakPassword}), http.StatusOK)

	w := e.do(t, http.MethodGet, "/api/env", nil)
	status(t, w, http.StatusOK)
	body := w.Body.String()
	if !strings.Contains(body, "DB_PASSWORD") {
		t.Fatalf("/api/env не назвал переменную: %s", body)
	}
	if strings.Contains(body, leakPassword) || strings.Contains(body, `"value"`) {
		t.Fatalf("/api/env отдал значение: %s", body)
	}
}
