// Package httplisten exposes one set as a stateless MCP HTTP endpoint:
// bearer auth, Host/Origin checks and a body cap in front of the go-sdk
// Streamable HTTP handler.
package httplisten

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/safelog"
	"github.com/akrhin/mcprig/internal/stats"
	"github.com/akrhin/mcprig/internal/toolout"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// maxBodyBytes is the contract limit for one proxied MCP request.
const maxBodyBytes = 4 << 20

// bodyReadTimeout — дедлайн чтения тела запроса: у сервера нет общего
// ReadTimeout (SSE-стримы живут дольше), поэтому медленное тело ограничено
// только на чтении. var — тест ставит миллисекунды.
var bodyReadTimeout = 10 * time.Second

// Server is the set's HTTP handler. The access policy can be swapped while the
// process runs: /api/sets/<id>/keys delivers a new key, and losing the last key
// of an open set opens it again, over reload, not over a restart of the set.
type Server struct {
	http.Handler
	auth *authSet
}

// SetAuth replaces the accepted tokens, the set's openness, the key labels and
// the service token in one step: a newly issued key starts working, a revoked
// one stops, and an open set that gained its first key stops admitting a caller
// without a header. The service token is swapped on reload too: SIGHUP is how
// the panel rotates it.
func (s *Server) SetAuth(tokens []string, allowAnonymous bool, names map[string]string, serviceToken string) {
	s.auth.set(tokens, allowAnonymous, names, serviceToken)
}

// authSet is the guard's live state. One swap per reload, and each request
// reads the state current at its start: a request never sees half a policy.
type authSet struct {
	policy atomic.Pointer[authPolicy]
}

// authPolicy is immutable once published: tokens, openness, key labels and
// service proof belong to the same reload generation.
type authPolicy struct {
	tokens    *tokenSet
	service   *[sha256.Size]byte
	anonymous bool
	names     map[string]string
}

func newAuthSet(tokens []string, allowAnonymous bool, names map[string]string, serviceToken string) *authSet {
	a := &authSet{}
	a.set(tokens, allowAnonymous, names, serviceToken)
	return a
}

func (a *authSet) set(tokens []string, allowAnonymous bool, names map[string]string, serviceToken string) {
	p := &authPolicy{
		tokens:    newTokenSet(tokens),
		anonymous: allowAnonymous,
		names:     maps.Clone(names),
	}
	// Хранится хэш, как у ключей: сам секрет в памяти не лежит, а сравнение
	// постоянное по времени. Пусто — доказательства нет вовсе.
	if serviceToken = strings.TrimSpace(serviceToken); serviceToken != "" {
		sum := sha256.Sum256([]byte(serviceToken))
		p.service = &sum
	}
	a.policy.Store(p)
}

// serviceOK reports whether presented is the configured service token. An
// unset token matches nothing: a set without one always serves redacted stats.
func (p *authPolicy) serviceOK(presented string) bool {
	if p.service == nil || presented == "" {
		return false
	}
	got := sha256.Sum256([]byte(presented))
	return subtle.ConstantTimeCompare(got[:], p.service[:]) == 1
}

// tokenSet хранит хэши токенов: сравнение идёт с хэшем предъявленного, поэтому
// длина токена не утекает, а сравнение с каждым элементом — постоянное по
// времени. Пустой набор принимает только открытый набор.
type tokenSet struct {
	hashes [][sha256.Size]byte
}

func newTokenSet(tokens []string) *tokenSet {
	hashes := make([][sha256.Size]byte, 0, len(tokens))
	for _, token := range tokens {
		if token = strings.TrimSpace(token); token != "" {
			hashes = append(hashes, sha256.Sum256([]byte(token)))
		}
	}
	return &tokenSet{hashes: hashes}
}

// ok reports whether presented is one of the accepted tokens.
func (ts *tokenSet) ok(presented string) bool {
	if ts == nil || len(ts.hashes) == 0 {
		return false
	}
	got := sha256.Sum256([]byte(presented))
	match := 0
	for _, want := range ts.hashes {
		match |= subtle.ConstantTimeCompare(got[:], want[:])
	}
	return match == 1
}

// New builds the set's HTTP handler. A missing token is a startup error unless
// the set is open (AllowAnonymous): the proxy never listens without
// authentication by accident. The token list is transport.authTokens; a file
// with the single authToken still works. The listener port is
// transport.port — the default for a set started by hand.
func New(cfg *config.Config, srv *mcp.Server, log *slog.Logger, rec *stats.Recorder) (*Server, error) {
	return NewListening(cfg, srv, log, rec, 0)
}

// NewListening is New with the port the listener actually bound: `serve` may
// be told a different address with -addr, and transport.port would then name a
// port nothing listens on. The guard's request-Host authority (and the marker
// built from it) must name the served port. A zero listenPort keeps
// transport.port.
func NewListening(cfg *config.Config, srv *mcp.Server, log *slog.Logger, rec *stats.Recorder, listenPort int) (*Server, error) {
	if cfg == nil || cfg.Transport == nil {
		return nil, errors.New("httplisten: у набора нет transport — задайте stdio или http")
	}
	if srv == nil {
		return nil, errors.New("httplisten: у набора нет серверов")
	}
	if listenPort <= 0 {
		listenPort = cfg.Transport.Port
	}
	tokens := cfg.Transport.AuthTokens
	if len(tokens) == 0 && cfg.Transport.AuthToken != "" {
		tokens = []string{cfg.Transport.AuthToken}
	}
	allowAnonymous := cfg.Transport.AllowAnonymous
	if len(tokens) == 0 && !allowAnonymous {
		return nil, errors.New("httplisten: пустой authToken — выпустите ключ (без авторизации набор не стартует)")
	}
	if log == nil {
		log = slog.Default()
	}
	// The SDK's own DNS-rebinding guard is intentionally off, so this list is
	// the only Host policy: an empty config must not mean "any host". The
	// guard passes it to HostAllowed, which owns the loopback default.
	allowed := cfg.Transport.AllowedHosts
	if len(allowed) == 0 {
		log.Warn("httplisten: allowedHosts пуст — принимаем только loopback", "hosts", loopbackHosts)
	}
	for _, host := range allowed {
		if host == "*" {
			log.Warn("httplisten: allowedHosts содержит \"*\" — защита от rebinding отключена для любого Host")
		}
	}
	path := cfg.Transport.Path
	if path == "" {
		path = "/mcp"
	}
	if !strings.HasPrefix(path, "/") {
		return nil, errors.New("httplisten: path должен начинаться с «/»: получено " + path)
	}

	// Срок жизни выгрузки читается один раз: маркер обещает файл, и отдавать
	// его дольше этого срока нельзя, даже если чистка до файла не дошла.
	retention, warns := toolout.FromEnv()
	for _, w := range warns {
		log.Warn("httplisten: tool-out", "warn", safelog.Value(w))
	}
	// Набор под панелью получает срок из реестра (BuildSetConfig кладёт его в
	// servers.json): окружение набора собирается вручную, и MCPRIG_TOOLOUT_TTL
	// до него не доезжает. Ручной serve по-прежнему живёт на MCPRIG_TOOLOUT_TTL.
	if v := strings.TrimSpace(cfg.Transport.ToolOutTTL); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			retention.TTL = d
		} else {
			log.Warn("httplisten: tool-out", "warn",
				safelog.Value(fmt.Sprintf("transport.toolOutTtl=%q: срок должен быть положительной длительностью — беру %s", v, retention.TTL)))
		}
	}

	// Stateless 2026-07-28 per SEP-2567: one temporary session per POST. The
	// same handler still serves 2025-era protocol versions (the SDK
	// synthesizes their initialization state), so old clients work unchanged.
	// SDK-localhost DNS-rebinding protection is off: AllowedHosts below is the
	// one Host policy, and it can admit a configured non-loopback name.
	//
	// PropagateRequestCancellation ties the handler context to the POST's
	// context, so a client that disconnects cancels the work that has not
	// started yet (permissions, the slot, the dial) instead of letting it run
	// to the connect deadline. A call that did start is detached in callTool
	// (internal/mcpserver/entry.go detachCall) and still runs to its own
	// deadline; the option only affects >= 2026-07-28 requests, where the POST
	// is the whole request lifetime.
	mcpHandler := mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return srv },
		&mcp.StreamableHTTPOptions{
			Stateless:                    true,
			Logger:                       log,
			MaxRequestBodyBytes:          maxBodyBytes,
			DisableLocalhostProtection:   true,
			PropagateRequestCancellation: true,
		},
	)

	mux := http.NewServeMux()
	auth := newAuthSet(tokens, allowAnonymous, cfg.Transport.ClientNames, cfg.Transport.ServiceToken)
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok"))
	})
	mux.Handle(path, guard(mcpHandler, auth, true, allowed, listenPort))
	// Усечённый ответ лежит файлом рядом с этим процессом; клиент забирает его
	// тем же путём, что и /mcp. Послабления открытому набору нет: файл не
	// отдаётся анонимно никогда, даже когда /mcp пускает без ключа.
	toolOut := toolOutHandler(toolout.Dir(toolout.Base()), retention.TTL)
	mux.Handle("GET /tool-out/{name}", guard(toolOut, auth, false, allowed, listenPort))
	// Панель кладёт id набора в маркер: /tool-out/<set>/<dump> — один origin на
	// все наборы, прокси разводит их по пути. Чужой id — 404, не 403: путь не
	// должен подтверждать, что набор здесь есть. Пустой id — ручной serve без
	// набора: новый путь никому не отвечает, прежний работает.
	setID := strings.TrimSpace(cfg.Transport.SetID)
	if !toolout.ValidSetID(setID) {
		setID = ""
	}
	mux.Handle("GET /tool-out/{set}/{name}", guard(setScopedToolOut(setID, toolOut), auth, false, allowed, listenPort))
	if rec != nil {
		// Полный снимок — только служебному вызову панели: guard требует
		// заголовок-заявку X-MCPRig-Caller: panel и доказательство
		// X-MCPRig-Service-Token. Ключ набора видит счётчики и задержки, но
		// метки клиентов заменены на (аноним), а тексты ошибок апстрима пусты:
		// иначе любой валидный ключ читает чужие данные.
		if strings.TrimSpace(cfg.Transport.ServiceToken) == "" {
			// Набор без токена стартует, но полного снимка не отдаёт никому:
			// незаданный секрет не должен раскрывать статистику (fail closed).
			log.Warn("httplisten: transport.serviceToken пуст — /stats всегда редактирован")
		}
		mux.Handle("GET /stats", guard(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Редакция выбирается до снимка: собранная в редакции копия не
			// платит за полный снимок, который тут же был бы выброшен.
			snap := rec.SnapshotRedacted()
			if stats.ServiceCall(r.Context()) {
				snap = rec.Snapshot()
			}
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			_ = json.NewEncoder(w).Encode(snap)
		}), auth, true, allowed, listenPort))
	}
	return &Server{Handler: logRequests(mux, log), auth: auth}, nil
}

// toolOutName is the shape createToolOut gives a dump. Anything else is 404,
// not 400: a wrong name must not confirm that a tool-out directory exists.
var toolOutName = regexp.MustCompile(`^[0-9a-f]{16}$`)

// setScopedToolOut serves the set-qualified dump path. A request whose set id
// is not this process's id — or any set when this process has no id — is 404,
// not 403: a probe must not learn that a set exists here.
func setScopedToolOut(setID string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if setID == "" || r.PathValue("set") != setID {
			http.NotFound(w, r)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// toolOutHandler serves one saved answer from this process's tool-out. A name
// past its TTL is 410: the file was there and the marker's promise ran out.
//
// The dump belongs to the key whose call produced it and to the holder of the
// dump's token: <name>.owner holds that key's fingerprint and the token, and a
// reader with another key, without the token, or with no .owner beside the file
// gets 404, not 403, because a wrong name must not confirm that a dump exists.
// The token is what makes the name alone (or the key alone) insufficient: a
// second holder of the same key cannot read a dump whose marker it never saw.
// A caller without a key (an open set) owns the dump as
// toolout.AnonymousOwner and still proves itself with the token.
func toolOutHandler(dir string, ttl time.Duration) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		if !toolOutName.MatchString(name) {
			http.NotFound(w, r)
			return
		}
		rootReal, err := toolout.TrustedDir(dir)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		root, err := os.OpenRoot(rootReal)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer func() { _ = root.Close() }()
		base := name + ".txt"
		ownerBase := name + ".owner"
		ownerInfo, err := root.Lstat(ownerBase)
		if err != nil || !ownerInfo.Mode().IsRegular() {
			http.NotFound(w, r)
			return
		}
		owner, err := root.ReadFile(ownerBase)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		fp, token, ok := parseOwner(owner)
		if !ok || !sameSecret(fp, readerOwner(r)) || !sameSecret(token, r.URL.Query().Get("t")) {
			http.NotFound(w, r)
			return
		}
		info, err := root.Lstat(base)
		if err != nil || !info.Mode().IsRegular() {
			http.NotFound(w, r)
			return
		}
		if time.Since(info.ModTime()) > ttl {
			http.Error(w, "полный ответ больше не хранится", http.StatusGone)
			return
		}
		f, err := root.Open(base)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer func() { _ = f.Close() }()
		opened, err := f.Stat()
		if err != nil || !opened.Mode().IsRegular() {
			http.NotFound(w, r)
			return
		}
		if time.Since(opened.ModTime()) > ttl {
			http.Error(w, "полный ответ больше не хранится", http.StatusGone)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		// Тип дампа едет рядом с телом, а не внутри него: пользовательский
		// JSON не может выдать текстовую выгрузку за raw CallToolResult.
		if kindInfo, err := root.Lstat(name + ".raw"); err == nil && kindInfo.Mode().IsRegular() {
			if kind, err := root.ReadFile(name + ".raw"); err == nil && strings.TrimSpace(string(kind)) == toolout.RawDumpKind {
				w.Header().Set(toolout.DumpKindHeader, toolout.RawDumpKind)
			}
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		// Имя ведёт на выгрузку внутри эндпоинта набора: реферер наружу не нужен.
		w.Header().Set("Referrer-Policy", "no-referrer")
		// ServeContent режет Range и ставит Last-Modified по mtime.
		http.ServeContent(w, r, "", opened.ModTime(), f)
	}
}

// readerOwner is the fingerprint the guard recorded for this request. A request
// without a key matches the dump an open set wrote without one.
func readerOwner(r *http.Request) string {
	if fp := stats.ClientKey(r.Context()); fp != "" {
		return fp
	}
	return toolout.AnonymousOwner
}

// parseOwner splits the sidecar into the key fingerprint and the per-dump
// token. A sidecar from before the token, or one with anything else in it, is
// nobody's: ok is false and the handler answers 404.
func parseOwner(raw []byte) (fp, token string, ok bool) {
	fields := strings.Fields(string(raw))
	if len(fields) != 2 {
		return "", "", false
	}
	return fields[0], fields[1], true
}

// sameSecret compares two secrets without an early exit. Lengths are public
// (a 6-hex fingerprint, a 32-hex token), so an unequal length is not a leak.
func sameSecret(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// guard is the per-request policy in front of the MCP handler: method, Host,
// Origin, bearer token, body cap. openRoute marks the routes an open set also
// serves without a header; /tool-out is not one of them. listenPort is the
// port the set actually listens on; when it is known the request Host keeps
// only its name and the marker names the listener, not whatever port a proxy
// or a client put in the header.
func guard(next http.Handler, auth *authSet, openRoute bool, allowed []string, listenPort int) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		// HEAD бесплатен и у /mcp (тело не отдаётся), а /tool-out по нему
		// говорит длину выгрузки, не скачивая её.
		case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodDelete:
		default:
			w.Header().Set("Allow", "GET, HEAD, POST, DELETE")
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		if !HostAllowed(r.Host, allowed) {
			http.Error(w, "forbidden host", http.StatusForbidden)
			return
		}

		if origin := r.Header.Get("Origin"); origin != "" {
			u, err := url.Parse(origin)
			if err != nil || !HostAllowed(u.Host, allowed) {
				http.Error(w, "forbidden origin", http.StatusForbidden)
				return
			}
		}

		// No header at all is allowed only for an open set; a token that is
		// presented must always be the right one.
		// Открытость читается на каждом запросе: ключ, выданный или отозванный
		// под панелью, меняет её без перезапуска набора.
		// Открытый набор: предъявленный заголовок сравнивается с пустым токеном
		// и всегда получает 401 — клиент, который шлёт Authorization всегда,
		// в открытый набор не пройдёт (нужен ключ либо молчание).
		p := auth.policy.Load()
		if r.Header.Get("Authorization") == "" {
			if !openRoute || !p.anonymous {
				w.Header().Set("WWW-Authenticate", "Bearer")
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
		} else if !bearerOK(r, p.tokens) {
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}

		// Отпечаток ключа едет отдельно от метки: подпись ключа и _meta
		// clientInfo — не идентичность, а лимит частоты корзинит по ключу.
		if presented, ok := bearerToken(r); ok {
			r = r.WithContext(stats.WithClientKey(r.Context(), stats.Fingerprint(presented)))
		}
		// Служебный вызов панели (проба здоровья, каталог, /stats) — не
		// клиентский трафик: он не попадает ни в счётчики, ни в хвост, ни в
		// историю. Заголовок-заявка известен всем, поэтому одного его мало:
		// нужен ещё секрет набора. Неверное доказательство — обычный вызов,
		// и он честно считается в статистике.
		if r.Header.Get(stats.ServiceCallHeader) == stats.ServiceCallerPanel &&
			p.serviceOK(r.Header.Get(stats.ServiceTokenHeader)) {
			r = r.WithContext(stats.WithServiceCall(r.Context()))
		}
		// Адрес — то, чем опознаётся клиент открытого набора: ключа у него нет,
		// а метка самообъявлена. Порт срезан, иначе одна машина = много корзин.
		if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
			r = r.WithContext(stats.WithClientAddr(r.Context(), host))
		}
		r = r.WithContext(stats.WithClient(r.Context(), clientLabel(r, p.names)))
		// Хост запроса — адрес, по которому клиент уже дошёл до набора: на
		// wildcard-bind'е без публичного адреса только он и делает маркер
		// /tool-out абсолютным. Порт из Host — чужая работа (прокси, другой
		// порт клиента): /tool-out слушает набор, поэтому при известном порте
		// слушателя маркер несёт его, а имя остаётся из Host.
		authority := r.Host
		if listenPort > 0 {
			authority = net.JoinHostPort(HostOnly(r.Host), strconv.Itoa(listenPort))
		}
		r = r.WithContext(stats.WithRequestHost(r.Context(), authority))

		hasBody := hasRequestBody(r)
		if r.Body != nil {
			r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
		}
		if hasBody {
			// Дедлайн только на чтение тела: SSE-ответ и долгий MCP-вызов
			// после прочитанного тела не зависят от read deadline.
			_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(bodyReadTimeout))
		}
		next.ServeHTTP(w, r)
	})
}

// hasRequestBody reports whether the request may carry a body worth a read
// deadline; GET/HEAD without a body keep the connection deadline untouched.
func hasRequestBody(r *http.Request) bool {
	return r.ContentLength != 0 || (r.Body != nil && r.Body != http.NoBody)
}

// clientLabel names the caller for the counters: the key's note when the owner
// has named the key, otherwise the User-Agent product token plus a short
// fingerprint of the presented key, so two harnesses on one key stay apart
// without the key itself ever reaching the stats.
func clientLabel(r *http.Request, names map[string]string) string {
	ua := ""
	if fields := strings.Fields(r.UserAgent()); len(fields) > 0 {
		ua = fields[0]
	}
	key := ""
	// Отпечаток считается только по реально предъявленному bearer-ключу:
	// пустой заголовок, "Bearer " без значения или чужую схему нельзя
	// превращать в «валидный» отпечаток пустой строки.
	if presented, ok := bearerToken(r); ok {
		key = stats.Fingerprint(presented)
	}
	// Подпись ключа важнее отпечатка: владелец уже назвал клиента, и метка
	// с User-Agent в этом случае только мешает.
	if name := names[key]; name != "" {
		return name
	}
	// Длину и управляющие символы метки режет stats.Record: это единственная
	// точка, где сходятся HTTP-метка и clientInfo из initialize.
	return stats.Label(key, ua)
}

// bearerToken — значение Bearer-заголовка: схема без учёта регистра, пробелы
// вокруг значения срезаются. Метка клиента и проверка токена обязаны
// понимать заголовок одинаково, иначе "Bearer  tok" даёт метку и 401.
func bearerToken(r *http.Request) (string, bool) {
	const scheme = "bearer "
	h := r.Header.Get("Authorization")
	if len(h) <= len(scheme) || !strings.EqualFold(h[:len(scheme)], scheme) {
		return "", false
	}
	tok := strings.TrimSpace(h[len(scheme):])
	return tok, tok != ""
}

func bearerOK(r *http.Request, tokens *tokenSet) bool {
	presented, ok := bearerToken(r)
	if !ok {
		return false
	}
	return tokens.ok(presented)
}

// loopbackHosts is the Host policy when none is configured: one copy for the
// set endpoint and the panel, so "not set" never comes to mean "any host".
var loopbackHosts = []string{"127.0.0.1", "localhost", "::1"}

// HostOnly drops the port: AllowedHosts is a host list, not a listener list.
func HostOnly(hostport string) string {
	if host, _, err := net.SplitHostPort(hostport); err == nil {
		return host
	}
	return strings.Trim(hostport, "[]")
}

// HostAllowed is the one Host/rebinding policy for a set endpoint and for the
// panel. An empty list means loopback; an entry may carry a port, ignored like
// the checked host's.
func HostAllowed(hostport string, allowed []string) bool {
	if len(allowed) == 0 {
		allowed = loopbackHosts
	}
	host := HostOnly(hostport)
	for _, a := range allowed {
		if a == "*" || strings.EqualFold(HostOnly(a), host) {
			return true
		}
	}
	return false
}

// statusWriter records the status for the access log. Unwrap keeps SSE
// flushing (http.ResponseController) working through the wrapper.
type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func logRequests(next http.Handler, log *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w}
		next.ServeHTTP(sw, r)
		if sw.status == 0 {
			sw.status = http.StatusOK
		}
		// Headers, body and the Authorization value never reach this line; the
		// query is left out too — /tool-out carries its per-dump token there.
		log.Info("http",
			"method", safelog.Value(r.Method),
			"path", safelog.Value(r.URL.Path),
			"status", sw.status,
			"duration", time.Since(start),
			"remote", safelog.Value(r.RemoteAddr),
		)
	})
}
