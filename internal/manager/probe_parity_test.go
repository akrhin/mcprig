package manager

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/oauth2"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/oauth"
	"github.com/akrhin/mcprig/internal/registry"
)

// probeCapture подменяет соединение probe и отдаёт копию, которую менеджер
// подготовил: так видно ровно то, что получил бы Connector.
func probeCapture(t *testing.T, sec *Secrets) (*Manager, func() *config.Server) {
	t.Helper()
	var got *config.Server
	m := &Manager{sec: sec, version: "test", connect: func(_ context.Context, s *config.Server) (*mcp.ClientSession, error) {
		got = s
		return nil, fmt.Errorf("stop")
	}}
	return m, func() *config.Server { return got }
}

// Probe получает sandbox-умолчания набора: пустой блок означает bwrap с
// минимальным RO, иначе bwrap падал на пустом корне (bwrap: execvp).
func TestProbeAppliesSandboxDefaults(t *testing.T) {
	requirePOSIX(t, "bwrap-песочница и умолчания RO /usr — POSIX-only")
	m, got := probeCapture(t, &Secrets{})
	srv := &config.Server{
		Name: "p", Transport: config.TransportStdio, Command: []string{"/bin/true"},
		Sandbox: &config.Sandbox{},
	}
	res := m.probeServer(context.Background(), srv)
	if got() == nil {
		t.Fatalf("probe не дошёл до соединения: %s", res.Error)
	}
	sb := got().Sandbox
	if sb.Mode != config.SandboxModeBwrap || sb.OnUnavailable != config.OnUnavailableDeny {
		t.Fatalf("sandbox не заполнен: %+v", sb)
	}
	if !reflect.DeepEqual(sb.RO, config.DefaultSandboxRO) {
		t.Fatalf("RO не умолчания: %v", sb.RO)
	}
	if srv.Sandbox.Mode != "" {
		t.Fatal("probe изменил общий объект реестра")
	}
}

// Подготовка probe совпадает с тем, что config.Load отдаёт набору: значения
// env раскрыты, служебные имена отбиты, sandbox-умолчания те же.
func TestProbePreparationMatchesSetLoad(t *testing.T) {
	t.Setenv("PARITY_REF", "ref-value")
	ro := filepath.Join(t.TempDir(), "ro")
	roJSON, err := json.Marshal([]string{ro})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "servers.json")
	body := fmt.Sprintf(`{"servers":[
		{"name":"s","transport":"stdio","command":["/bin/true"],
		 "env":{"K":"${PARITY_REF}"},"sandbox":{"ro":%s}},
		{"name":"u","transport":"http","url":"https://${PARITY_REF}/mcp"}]}`, roJSON)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("config.Load: %v", err)
	}
	if len(cfg.Servers) != 2 || cfg.Servers[0].ConfigError != "" || cfg.Servers[1].ConfigError != "" {
		t.Fatalf("набор не принял сервер: %+v", cfg.Servers)
	}

	sec := &Secrets{local: &envFile{values: map[string]string{"PARITY_REF": "ref-value"}}}
	got := expandServer(&config.Server{
		Name: "s", Transport: config.TransportStdio, Command: []string{"/bin/true"},
		Env: map[string]string{"K": "${PARITY_REF}"}, Sandbox: &config.Sandbox{RO: []string{ro}},
	}, sec)
	if got.ConfigError != "" {
		t.Fatalf("probe отверг сервер набора: %s", got.ConfigError)
	}
	setSrv := cfg.Servers[0]
	if !reflect.DeepEqual(got.Env, setSrv.Env) {
		t.Fatalf("env расходятся: probe %v, набор %v", got.Env, setSrv.Env)
	}
	if !reflect.DeepEqual(got.Sandbox, setSrv.Sandbox) {
		t.Fatalf("sandbox расходятся: probe %+v, набор %+v", got.Sandbox, setSrv.Sandbox)
	}
	// url не раскрывается ни набором, ни probe: литерал — одна и та же поломка.
	gotURL := expandServer(&config.Server{
		Name: "u", Transport: config.TransportHTTP, URL: "https://${PARITY_REF}/mcp",
	}, sec)
	if gotURL.URL != cfg.Servers[1].URL {
		t.Fatalf("url расходятся: probe %q, набор %q", gotURL.URL, cfg.Servers[1].URL)
	}
}

// Служебная ${VAR} — отказ до соединения, как и у набора: значение не должно
// уйти в env ребёнка или в URL.
func TestProbeRejectsReservedRefWithoutConnecting(t *testing.T) {
	m, got := probeCapture(t, &Secrets{})
	srv := &config.Server{
		Name: "leak", Transport: config.TransportStdio, Command: []string{"/bin/true"},
		Env: map[string]string{"X": "${MCPRIG_PASSWORD}"},
	}
	res := m.probeServer(context.Background(), srv)
	if got() != nil {
		t.Fatal("probe соединился с сервером, который набор отверг бы")
	}
	if !strings.Contains(res.Error, "резервный префикс") {
		t.Fatalf("нет внятного отказа: %s", res.Error)
	}
}

// Probe-ребёнок получает только env/headers-ссылки: url/command/cwd набор не
// раскрывает, и значение оттуда не должно уйти в stderr ребёнка и в лог.
func TestProbeEnvResolvesOnlyEnvValueRefs(t *testing.T) {
	sec := &Secrets{local: &envFile{values: map[string]string{
		"PARITY_ENV": "env-value-123",
		"PARITY_URL": "url-value-123",
		"PARITY_CMD": "cmd-value-123",
	}}}
	envText := func(srv *config.Server) string {
		return strings.Join(managerEnv(sec)(srv), "\n")
	}

	stdio := &config.Server{
		Name: "s", Transport: config.TransportStdio,
		Command: []string{"/bin/echo", "${PARITY_CMD}"},
		Env:     map[string]string{"K": "${PARITY_ENV}"},
	}
	got := envText(stdio)
	if !strings.Contains(got, "PARITY_ENV=env-value-123") {
		t.Fatalf("env-ссылка не раскрыта: %s", got)
	}
	if strings.Contains(got, "cmd-value-123") {
		t.Fatalf("значение из command утекло в env probe: %s", got)
	}

	httpSrv := &config.Server{Name: "h", Transport: config.TransportHTTP, URL: "https://${PARITY_URL}/mcp"}
	if got := envText(httpSrv); strings.Contains(got, "url-value-123") {
		t.Fatalf("значение из url утекло в env probe: %s", got)
	}
}

// После входа в панели токен лежит в sets/<id>/oauth.json; probe обязан взять
// Connector с этим хранилищем, иначе OAuth-сервер снова получает 401.
func TestProbeConnectorUsesSetOAuthStore(t *testing.T) {
	dir := t.TempDir()
	srv := &config.Server{Name: "remote", Transport: config.TransportHTTP, URL: "https://mcp.example/mcp"}
	key := oauth.Key(srv.Name, srv.URL)
	save := func(id string, tok *oauth2.Token) *registry.Set {
		t.Helper()
		store, err := oauth.OpenStore(filepath.Join(dir, "sets", id))
		if err != nil {
			t.Fatalf("OpenStore %s: %v", id, err)
		}
		if err := store.Save(key, tok); err != nil {
			t.Fatalf("Save %s: %v", id, err)
		}
		return &registry.Set{ID: id, Servers: []string{"remote"}}
	}
	expired := save("set0", &oauth2.Token{AccessToken: "expired-value", Expiry: time.Now().Add(-time.Hour)})
	valid := save("set1", &oauth2.Token{AccessToken: "token-value", Expiry: time.Now().Add(time.Hour)})

	// Действующий токен важнее порядка наборов: истёкший в set0 не должен
	// выигрывать у свежего только потому, что набор идёт первым.
	conn := connectorForServer("test", &Secrets{}, dir, []*registry.Set{expired, valid}, srv)
	if conn.Store == nil {
		t.Fatal("Connector без Store: OAuth-сервер получит 401")
	}
	if tok, ok := conn.Store.Load(key); !ok || tok.AccessToken != "token-value" {
		t.Fatalf("Connector взял не тот токен: %+v", tok)
	}

	// Все токены истекли — не падаем: Connector получает хранилище, дальше
	// решает SDK (refresh) и «требуется вход».
	onlyExpired := connectorForServer("test", &Secrets{}, dir, []*registry.Set{expired}, srv)
	if onlyExpired.Store == nil {
		t.Fatal("Connector потерял истёкший токен")
	}
	if tok, ok := onlyExpired.Store.Load(key); !ok || tok.AccessToken != "expired-value" {
		t.Fatal("Connector не видит истёкший токен")
	}
}
