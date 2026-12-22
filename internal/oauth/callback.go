package oauth

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// DefaultCallbackAddr — адрес loopback-приёмника по умолчанию.
const DefaultCallbackAddr = "127.0.0.1:8947"

// callbackTimeout — сколько ждём редирект от браузера.
const callbackTimeout = 5 * time.Minute

// Result — параметры успешного редиректа авторизации.
type Result struct {
	Code  string
	State string
	Iss   string
}

// Callback — одноразовый HTTP-приёмник редиректа на loopback-адресе.
type Callback struct {
	srv    *http.Server
	url    string
	done   chan struct{}
	res    chan *Result
	errs   chan error
	closed sync.Once

	mu       sync.Mutex
	waiting  bool
	finished bool
	expected string
	// testHookAfterSelect — тестовая дверь между выбором ветки select в Wait и
	// фиксацией завершения под mu: детерминированно ловит гонку отмены и
	// повторной доставки. В бою nil.
	testHookAfterSelect func()
}

// NewCallback поднимает приёмник на addr ("127.0.0.1:8947"). Пустой addr —
// DefaultCallbackAddr; пустой порт — эфемерный, фактический виден в URL().
// state — ожидаемое значение из URL авторизации: пустой отвергается, потому
// что иначе приёмник принимал бы любой редирект. Слушается только loopback.
func NewCallback(addr, state string) (*Callback, error) {
	if state == "" {
		return nil, errors.New("oauth: не задан ожидаемый state для приёмника кода")
	}
	if addr == "" {
		addr = DefaultCallbackAddr
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, fmt.Errorf("oauth: неверный адрес приёмника кода %q: %w", addr, err)
	}
	if host == "" {
		host = "127.0.0.1"
	}
	if !isLoopbackHost(host) {
		return nil, fmt.Errorf("oauth: приёмник кода слушает только loopback, получен %q", host)
	}
	if port == "" {
		port = "0"
	}
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", net.JoinHostPort(host, port))
	if err != nil {
		return nil, fmt.Errorf("oauth: занять порт %s для приёма кода: %w (занят? смените callbackPort в настройках)", addr, err)
	}

	c := &Callback{
		done:     make(chan struct{}),
		res:      make(chan *Result, 1),
		errs:     make(chan error, 1),
		expected: state,
	}
	_, actualPort, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		_ = ln.Close()
		return nil, fmt.Errorf("oauth: определить порт приёмника: %w", err)
	}
	c.url = "http://" + net.JoinHostPort(host, actualPort) + "/callback"

	mux := http.NewServeMux()
	mux.HandleFunc("/callback", c.handleCallback)
	c.srv = &http.Server{Handler: mux, ReadHeaderTimeout: 10 * time.Second}
	go c.serve(ln)
	return c, nil
}

// serve обслуживает loopback-приёмник и будит Wait при нештатной остановке
// HTTP-сервера (ErrServerClosed после Close — штатный конец).
func (c *Callback) serve(ln net.Listener) {
	if err := c.srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
		c.fail(fmt.Errorf("oauth: HTTP-приёмник кода остановился: %w", err))
	}
}

// Wait ждёт редирект. Одновременно допускается один ожидающий.
func (c *Callback) Wait(ctx context.Context) (*Result, error) {
	c.mu.Lock()
	if c.waiting {
		c.mu.Unlock()
		return nil, errors.New("another authorization is already in progress")
	}
	c.waiting = true
	c.mu.Unlock()

	// Запасной предел — только для вызывающего без своего срока: у CLI и у
	// health-пробы срок свой, и он должен решать, а не это число.
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, callbackTimeout)
		defer cancel()
	}
	var (
		res     *Result
		err     error
		aborted bool
	)
	select {
	case r := <-c.res:
		res = r
	case err = <-c.errs:
	case <-ctx.Done():
		aborted = true
		err = fmt.Errorf("ожидание OAuth-кода прервано: %w", ctx.Err())
	case <-c.done:
		aborted = true
		err = errors.New("приём OAuth-кода закрыт")
	}
	if hook := c.testHookAfterSelect; hook != nil {
		hook()
	}
	c.mu.Lock()
	c.waiting = false
	// Выход Wait (успех, таймаут, отмена, Close) закрывает приём: новый
	// редирект не должен получать страницу ложного успеха.
	c.finished = true
	if aborted {
		// Пока select шёл, успешная доставка могла выиграть гонку и показать
		// браузеру успех. Тогда Wait обязан вернуть доставленный результат, а
		// не отмену: иначе токен потерян при зелёной странице в браузере.
		select {
		case r := <-c.res:
			res, err = r, nil
		case e := <-c.errs:
			res, err = nil, e
		default:
		}
	}
	c.mu.Unlock()
	return res, err
}

// Close останавливает приёмник; ожидающий Wait снимается.
func (c *Callback) Close() error {
	c.mu.Lock()
	c.closed.Do(func() {
		c.finished = true
		close(c.done)
	})
	c.mu.Unlock()
	return c.srv.Close()
}

func (c *Callback) handleCallback(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	// state сверяется первым: чужой редирект — в том числе с ?error= — не
	// должен снимать ожидание этого приёмника, иначе любой прохожий гасит
	// вход, открытый в браузере владельца.
	state := q.Get("state")
	if subtle.ConstantTimeCompare([]byte(state), []byte(c.expected)) != 1 {
		http.Error(w, "state mismatch", http.StatusBadRequest)
		return
	}

	if e := q.Get("error"); e != "" {
		msg := e
		if d := q.Get("error_description"); d != "" {
			msg = e + ": " + d
		}
		if !c.fail(fmt.Errorf("сервер авторизации вернул ошибку: %s", msg)) {
			http.Error(w, "authorization already completed or cancelled", http.StatusConflict)
			return
		}
		http.Error(w, "authorization failed: "+msg, http.StatusBadRequest)
		return
	}

	code := q.Get("code")
	if code == "" {
		if !c.fail(errors.New("редирект без параметра code")) {
			http.Error(w, "authorization already completed or cancelled", http.StatusConflict)
			return
		}
		http.Error(w, "missing code", http.StatusBadRequest)
		return
	}

	res := &Result{Code: code, State: state, Iss: q.Get("iss")}
	if !c.succeed(res) {
		http.Error(w, "authorization already completed or cancelled", http.StatusConflict)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	fmt.Fprint(w, successPage)
}

// succeed доставляет код до ответа браузеру. Если Wait уже завершился или
// результат уже доставлен, браузер получает false — и страницу ошибки вместо
// ложного «Авторизация завершена».
func (c *Callback) succeed(r *Result) bool {
	return c.deliver(r, nil)
}

func (c *Callback) fail(err error) bool {
	return c.deliver(nil, err)
}

func (c *Callback) deliver(r *Result, err error) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.finished {
		return false
	}
	select {
	case <-c.done:
		return false
	default:
	}
	if r != nil {
		select {
		case c.res <- r:
			// Приём закрывается в момент доставки под тем же mu: второй
			// редирект не проскочит до выхода Wait и не получит 200.
			c.finished = true
			return true
		default:
			return false
		}
	}
	select {
	case c.errs <- err:
		c.finished = true
		return true
	default:
		return false
	}
}

func isLoopbackHost(host string) bool {
	host = strings.Trim(host, "[]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

const successPage = `<!doctype html>
<html lang="ru">
<head><meta charset="utf-8"><title>Авторизация завершена</title></head>
<body style="margin:0;min-height:100vh;display:flex;align-items:center;justify-content:center;background:#06171C;color:#E6EFF1;font:16px/1.5 system-ui,sans-serif">
<main style="text-align:center;padding:24px">
<h1 style="font-size:20px;margin:0 0 8px">Авторизация завершена</h1>
<p style="margin:0">Вкладку можно закрыть.</p>
</main>
</body>
</html>
`
