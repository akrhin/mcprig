package downstream

import (
	"context"
	"encoding/json"
	"net/http"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

func TestTransportRejectsBrokenServer(t *testing.T) {
	cases := []struct {
		name string
		srv  *config.Server
		want string
	}{
		{"stdio without command", &config.Server{Transport: config.TransportStdio}, "command пуст"},
		{"http without url", &config.Server{Transport: config.TransportHTTP}, "url пуст"},
		{"unknown transport", &config.Server{Transport: "grpc"}, "неизвестный transport"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			conn := &Connector{}
			_, _, err := conn.transport(context.Background(), c.srv)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("want error %q, got %v", c.want, err)
			}
		})
	}
}

// handshake поднимает in-memory фейковый апстрим и клиента с данными опциями:
// серверная сессия видит, что клиент объявил в рукопожатии.
func handshake(t *testing.T, ctx context.Context, opts *mcp.ClientOptions) (*mcp.ServerSession, *mcp.ClientSession) {
	t.Helper()
	upstream := mcp.NewServer(&mcp.Implementation{Name: "fake-upstream", Version: "test"},
		&mcp.ServerOptions{Capabilities: &mcp.ServerCapabilities{
			Tools: &mcp.ToolCapabilities{ListChanged: true},
		}})
	st, ct := mcp.NewInMemoryTransports()
	ss, err := upstream.Connect(ctx, st, nil)
	if err != nil {
		t.Fatalf("upstream connect: %v", err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "mcprig", Version: "test"}, opts)
	cs, err := client.Connect(ctx, ct, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() {
		cs.Close()
		ss.Close()
	})
	return ss, cs
}

// Набор не отдаёт roots, значит клиент не должен объявлять их поддержку:
// SDK при nil Capabilities подставляет roots с listChanged:true.
func TestClientOptionsAdvertiseNoRoots(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	ss, _ := handshake(t, ctx, ClientOptions(&config.Server{Name: "up"}, func(*config.Server) {}))
	params := ss.InitializeParams()
	if params == nil || params.Capabilities == nil {
		t.Fatal("клиент не передал capabilities")
	}
	if params.Capabilities.RootsV2 != nil { //nolint:staticcheck // проверяем отсутствие deprecated roots
		t.Errorf("клиент объявляет roots: %+v", params.Capabilities.RootsV2) //nolint:staticcheck // см. выше
	}
	if params.Capabilities.Roots.ListChanged { //nolint:staticcheck // проверяем отсутствие listChanged
		t.Error("клиент объявляет roots.listChanged")
	}
}

// Подписка на tools/list_changed продолжает работать: уведомление фейкового
// апстрима доходит до callback через SDK, а не только регистрируется в опциях.
func TestClientOptionsToolListChanged(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	srv := &config.Server{Name: "up"}
	changed := make(chan *config.Server, 1)
	ss, _ := handshake(t, ctx, ClientOptions(srv, func(s *config.Server) {
		select {
		case changed <- s:
		default:
		}
	}))
	for {
		select {
		case got := <-changed:
			if got != srv {
				t.Fatalf("callback получил %v, ждали %v", got, srv)
			}
			return
		case <-time.After(10 * time.Millisecond):
			// Подписка клиента открывается после Connect; шлём, пока она не готова.
			_ = ss.NotifyToolListChanged(ctx, nil)
		case <-ctx.Done():
			t.Fatal("ToolListChangedHandler не сработал")
		}
	}
}

// Keepalive не только выставлен в опциях, но и реально шлёт ping на legacy
// (stdio) сессии: счётчик в middleware фейкового апстрима это доказывает.
func TestClientOptionsKeepAlivePingsLegacyStdio(t *testing.T) {
	oldInterval := KeepAliveInterval
	KeepAliveInterval = 20 * time.Millisecond
	t.Cleanup(func() { KeepAliveInterval = oldInterval })

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	var pings atomic.Int32
	pinged := make(chan struct{}, 1)
	upstream := mcp.NewServer(&mcp.Implementation{Name: "fake-upstream", Version: "test"}, nil)
	upstream.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
			if method == "ping" {
				pings.Add(1)
				select {
				case pinged <- struct{}{}:
				default:
				}
			}
			return next(ctx, method, req)
		}
	})

	st, ct := mcp.NewInMemoryTransports()
	ss, err := upstream.Connect(ctx, st, nil)
	if err != nil {
		t.Fatalf("upstream connect: %v", err)
	}
	t.Cleanup(func() { ss.Close() })

	opts := ClientOptions(&config.Server{Name: "up", Transport: config.TransportStdio}, nil)
	if opts.KeepAlive != KeepAliveInterval || opts.KeepAliveFailureThreshold != KeepAliveFailureThreshold {
		t.Fatalf("keepalive в опциях = %v/%d, ждали %v/%d",
			opts.KeepAlive, opts.KeepAliveFailureThreshold, KeepAliveInterval, KeepAliveFailureThreshold)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "mcprig", Version: "test"}, opts)
	cs, err := client.Connect(ctx, ct, &mcp.ClientSessionOptions{ProtocolVersion: legacyProtocol})
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { cs.Close() })

	select {
	case <-pinged:
	case <-ctx.Done():
		t.Fatalf("keepalive не прислал ping за окно теста; счётчик %d", pings.Load())
	}
}

// На HTTP-апстриме (modern 2026-07-28, ping удалён) и без сервера keepalive
// выключен: иначе SDK завёл бы тикер, который сразу упирается в method-not-found.
func TestClientOptionsKeepAliveOnlyStdio(t *testing.T) {
	if got := ClientOptions(nil, nil).KeepAlive; got != 0 {
		t.Errorf("без сервера KeepAlive = %v, ждали 0", got)
	}
	if got := ClientOptions(&config.Server{Name: "remote", Transport: config.TransportHTTP}, nil).KeepAlive; got != 0 {
		t.Errorf("http KeepAlive = %v, ждали 0", got)
	}
	if got := ClientOptions(&config.Server{Name: "local", Transport: config.TransportStdio}, nil).KeepAlive; got != KeepAliveInterval {
		t.Errorf("stdio KeepAlive = %v, ждали %v", got, KeepAliveInterval)
	}
}

// A missing binary must surface as a connect error carrying the server name,
// not a panic and not a bare exec error.
func TestConnectWrapsFailure(t *testing.T) {
	srv := &config.Server{
		Name:      "ghost",
		Transport: config.TransportStdio,
		Command:   []string{"/nonexistent/mcp-server"},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := (&Connector{Version: "test"}).Connect(ctx, srv)
	if err == nil {
		t.Fatal("want a connect error for a missing binary")
	}
	if !strings.Contains(err.Error(), "ghost") {
		t.Errorf("error must name the server, got %v", err)
	}
}

func TestHeadersAreApplied(t *testing.T) {
	var seen http.Header
	base := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		seen = r.Header.Clone()
		return &http.Response{StatusCode: 200, Body: http.NoBody}, nil
	})
	rt := withHeaders(base, map[string]string{"X-Token": "abc"})
	req, err := http.NewRequest("GET", "https://example.test/mcp", nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := rt.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if got := seen.Get("X-Token"); got != "abc" {
		t.Fatalf("header not applied, got %q", got)
	}
}

// Env заменяет os.Environ целиком: в env процесса сервера не должно быть ни
// лишних переменных вызывающего, ни потери собственного env сервера.
func TestConnectorEnvHook(t *testing.T) {
	t.Setenv("MCPRIG_PASSWORD", "secret")
	srv := &config.Server{
		Name:      "env",
		Transport: config.TransportStdio,
		Command:   []string{"sh", "-c", "env"},
		Env:       map[string]string{"OWN": "1"},
	}
	c := &Connector{Env: func(*config.Server) []string {
		return []string{"PATH=/bin", "ONLY=1"}
	}}
	tr, _, err := c.transport(context.Background(), srv)
	if err != nil {
		t.Fatal(err)
	}
	cmd := tr.(*groupTransport).Command
	got := map[string]bool{}
	for _, kv := range cmd.Env {
		got[kv] = true
	}
	want := []string{"PATH=/bin", "ONLY=1", "OWN=1"}
	for _, kv := range want {
		if !got[kv] {
			t.Errorf("в env нет %q: %v", kv, cmd.Env)
		}
	}
	if len(cmd.Env) != len(want) {
		t.Errorf("env = %v, ожидались только %v", cmd.Env, want)
	}
}

// TestConnectStdioLegacyServer: сервер на mcp SDK ≤ 1.9 не отвечает на
// server/discover (падает), поэтому stdio обязан идти через initialize.
func TestConnectStdioLegacyServer(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "legacyserver")
	build := exec.Command("go", "build", "-o", bin, "./testdata/legacyserver")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("сборка legacyserver: %v\n%s", err, out)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c := &Connector{Version: "test"}
	session, err := c.Connect(ctx, &config.Server{
		Name:      "legacy",
		Transport: config.TransportStdio,
		Command:   []string{bin},
	})
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	defer session.Close()

	res, err := session.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("tools/list: %v", err)
	}
	if len(res.Tools) != 0 {
		t.Fatalf("инструментов %d, ждали 0", len(res.Tools))
	}
}

// Причина отказа старта приходит в stderr ребёнка, а Go без cmd.Stderr
// отправляет его в /dev/null: наружу был только EOF.
func TestConnectKeepsChildStderr(t *testing.T) {
	srv := &config.Server{
		Name:      "noisy",
		Transport: config.TransportStdio,
		Command:   []string{"/bin/sh", "-c", "echo 'bwrap: execvp /opt/node: No such file or directory' >&2; exit 1"},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := (&Connector{Version: "test"}).Connect(ctx, srv)
	if err == nil {
		t.Fatal("want a connect error")
	}
	if !strings.Contains(err.Error(), "execvp /opt/node") {
		t.Fatalf("stderr ребёнка потерялся: %v", err)
	}
}

// Кольцевой хвост держит последние байты: вечно болтающий сервер не должен
// копить stderr в памяти.
func TestStderrTailKeepsLast(t *testing.T) {
	var tail stderrTail
	if _, err := tail.Write([]byte(strings.Repeat("a", stderrLimit))); err != nil {
		t.Fatalf("запись в хвост: %v", err)
	}
	if _, err := tail.Write([]byte("конец")); err != nil {
		t.Fatalf("запись в хвост: %v", err)
	}
	got := tail.String()
	if len(got) != stderrLimit || !strings.HasSuffix(got, "конец") {
		t.Fatalf("хвост %d байт, suffix %q", len(got), got[len(got)-10:])
	}
}

// Песочница запрошена, но недоступна при onUnavailable:allow — набор обязан
// узнать об этом, иначе сервер молча живёт без изоляции.
func TestSandboxFallbackReported(t *testing.T) {
	t.Setenv("PATH", "/nonexistent") // bwrap не найдётся
	srv := &config.Server{
		Name:      "boxed",
		Transport: config.TransportStdio,
		Command:   []string{"/bin/sh", "-c", "exit 1"},
		Sandbox:   &config.Sandbox{Mode: config.SandboxModeBwrap, OnUnavailable: config.OnUnavailableAllow},
	}
	var seen string
	c := &Connector{Version: "test", OnSandboxFallback: func(_ *config.Server, reason string) { seen = reason }}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := c.Connect(ctx, srv); err == nil {
		t.Fatal("want a connect error from a dead server")
	}
	if seen == "" {
		t.Fatal("деградация песочницы не дошла до набора")
	}
	if !strings.Contains(seen, "bwrap") {
		t.Errorf("причина не та: %q", seen)
	}
}

// deny-отказ — тоже деградация: маркер изоляции обязан дойти до набора,
// иначе list_servers обещает bwrap серверу, который не стартует.
func TestSandboxDenyReported(t *testing.T) {
	t.Setenv("PATH", "/nonexistent")
	srv := &config.Server{
		Name:      "boxed",
		Transport: config.TransportStdio,
		Command:   []string{"/bin/sh", "-c", "exit 1"},
		Sandbox:   &config.Sandbox{Mode: config.SandboxModeBwrap}, // deny по умолчанию
	}
	var seen string
	c := &Connector{Version: "test", OnSandboxFallback: func(_ *config.Server, reason string) { seen = reason }}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := c.Connect(ctx, srv); err == nil {
		t.Fatal("deny должен вернуть ошибку подключения")
	}
	if seen == "" {
		t.Fatal("deny-отказ не дошёл до маркера изоляции")
	}
	if strings.Contains(seen, "sandbox unavailable") {
		t.Fatalf("менеджер сам ставит «без изоляции:», префикс дублируется: %q", seen)
	}
}

// TestSkillsWireShape pins the JSON both sides agree on: it must stay identical
// to the mcpserver manifests, or a downstream mcprig and the proxy would read
// different documents.
func TestSkillsWireShape(t *testing.T) {
	digest := "sha256:" + strings.Repeat("a", 64)
	res := &SkillsListResult{
		ResultType: "complete",
		Skills: []SkillManifest{{
			URI:         "skill://mcprig/alpha/SKILL.md",
			Frontmatter: SkillFrontmatter{Name: "alpha", Description: "A: b"},
			Resources:   []SkillResourceRef{{URI: "skill://mcprig/alpha/SKILL.md", Digest: digest, Size: 3}},
		}},
		TTLMs: 60000, CacheScope: "public", NextCursor: "page-2",
	}
	got, err := json.Marshal(res)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"resultType":"complete","skills":[{"uri":"skill://mcprig/alpha/SKILL.md",` +
		`"frontmatter":{"name":"alpha","description":"A: b"},` +
		`"resources":[{"uri":"skill://mcprig/alpha/SKILL.md","digest":"` + digest + `","size":3}]}],` +
		`"ttlMs":60000,"cacheScope":"public","nextCursor":"page-2"}`
	if string(got) != want {
		t.Fatalf("skills/list wire shape:\n got %s\nwant %s", got, want)
	}
	params, err := json.Marshal(&SkillsListParams{Cursor: "page-2"})
	if err != nil {
		t.Fatal(err)
	}
	if string(params) != `{"cursor":"page-2"}` {
		t.Fatalf("skills/list params = %s", params)
	}
	getParams, err := json.Marshal(&SkillsGetParams{URI: "skill://mcprig/alpha/SKILL.md"})
	if err != nil {
		t.Fatal(err)
	}
	if string(getParams) != `{"uri":"skill://mcprig/alpha/SKILL.md"}` {
		t.Fatalf("skills/get params = %s", getParams)
	}
}

// TestRegisterSkillsClient: without the registration CallCustomMethod refuses the
// method; with it the two skills methods travel over a session.
func TestRegisterSkillsClient(t *testing.T) {
	man := SkillManifest{
		URI:         "skill://mcprig/alpha/SKILL.md",
		Frontmatter: SkillFrontmatter{Name: "alpha", Description: "A."},
		Resources: []SkillResourceRef{{
			URI: "skill://mcprig/alpha/SKILL.md", Digest: "sha256:" + strings.Repeat("0", 64), Size: 3,
		}},
	}
	s := mcp.NewServer(&mcp.Implementation{Name: "skills", Version: "test"}, nil)
	if err := mcp.AddReceivingCustomMethod(s, "skills/list", func(context.Context, *mcp.ServerSession, *SkillsListParams) (*SkillsListResult, error) {
		return &SkillsListResult{ResultType: "complete", Skills: []SkillManifest{man}, TTLMs: 60000, CacheScope: "public"}, nil
	}); err != nil {
		t.Fatalf("skills/list: %v", err)
	}
	if err := mcp.AddReceivingCustomMethod(s, "skills/get", func(context.Context, *mcp.ServerSession, *SkillsGetParams) (*SkillsGetResult, error) {
		return &SkillsGetResult{ResultType: "complete", Skill: man, TTLMs: 60000, CacheScope: "public"}, nil
	}); err != nil {
		t.Fatalf("skills/get: %v", err)
	}
	st, ct := mcp.NewInMemoryTransports()
	if _, err := s.Connect(context.Background(), st, nil); err != nil {
		t.Fatalf("connect server: %v", err)
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil)
	if err := RegisterSkillsClient(client); err != nil {
		t.Fatalf("RegisterSkillsClient: %v", err)
	}
	cs, err := client.Connect(context.Background(), ct, nil)
	if err != nil {
		t.Fatalf("connect client: %v", err)
	}
	defer cs.Close()

	list, err := mcp.CallCustomMethod[*SkillsListParams, *SkillsListResult](context.Background(), cs, "skills/list", &SkillsListParams{})
	if err != nil {
		t.Fatalf("skills/list: %v", err)
	}
	if len(list.Skills) != 1 || list.Skills[0].Frontmatter.Name != "alpha" || list.TTLMs != 60000 {
		t.Fatalf("skills/list = %+v", list)
	}
	got, err := mcp.CallCustomMethod[*SkillsGetParams, *SkillsGetResult](
		context.Background(), cs, "skills/get", &SkillsGetParams{URI: man.URI})
	if err != nil {
		t.Fatalf("skills/get: %v", err)
	}
	if got.Skill.URI != man.URI || got.CacheScope != "public" {
		t.Fatalf("skills/get = %+v", got)
	}
}
