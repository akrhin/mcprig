package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

// Зависший эмбеддинг запроса ограничен настроенным бюджетом: пользователь
// ждёт ~150ms и получает лексическую выдачу, а следующий вызов не наследует
// зависание. Ожидание в хендлере будит r.Context().Done(), чтобы Close не ждал
// таймер.
func TestSearchToolsQueryEmbeddingTimeoutKeepsLexical(t *testing.T) {
	embed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		timer := time.NewTimer(10 * time.Second)
		defer timer.Stop()
		select {
		case <-r.Context().Done():
		case <-timer.C:
		}
	}))
	t.Cleanup(embed.Close)

	sc := &config.Search{
		EmbeddingsEndpoint: embed.URL,
		EmbeddingsModel:    "test-embed",
		QueryEmbedTimeout:  "150ms",
	}
	m := New(&config.Config{
		Servers: []*config.Server{stdio("alpha")},
		Search:  sc,
	}, "test", nil)
	defer m.Close()

	// Готовый кэш каталога: поиск доходит до синхронного эмбеддинга запроса.
	catalog := []catalogDoc{
		{server: "alpha", tool: &mcp.Tool{Name: "find_symbol", Description: "Find a symbol in the code and return its body."}},
		{server: "alpha", tool: &mcp.Tool{Name: "deploy_project", Description: "Redeploy a docker project on the host."}},
	}
	m.searchVecs.mu.Lock()
	m.searchVecs.docs = map[string][]float32{"alpha/find_symbol": {1, 0}, "alpha/deploy_project": {0, 1}}
	m.searchVecs.fingerprint = denseFingerprint(sc, catalog)
	m.searchVecs.mu.Unlock()

	check := func() {
		t.Helper()
		started := time.Now()
		out := searchOnce(t, m, "find a symbol in code")
		elapsed := time.Since(started)
		if elapsed >= time.Second {
			t.Fatalf("search waited %v for a stuck query embedding, budget is %v", elapsed, sc.QueryEmbedTimeoutDuration())
		}
		if out.Dense != "unavailable" {
			t.Fatalf("a stuck query embedding must be reported unavailable, got %q", out.Dense)
		}
		if out.DenseError == "" || !strings.Contains(out.DenseError, "таймаут") {
			t.Fatalf("dense timeout must name its reason, got %q", out.DenseError)
		}
		if len(out.Results) == 0 || out.Results[0].CommandName != "find_symbol" {
			t.Fatalf("lexical results must survive the timeout, got %+v", out.Results)
		}
		if out.Results[0].ScoreKind != "bm25" || out.Results[0].Score <= 0 || out.Results[0].Score != out.Results[0].ScoreRaw {
			t.Fatalf("timeout must leave the BM25 scale, got %+v", out.Results[0])
		}
	}
	check()
	check()
}

// Зависшая решающая модель ограничена rerank_timeout, не открывает паузу и не
// переписывает BM25-порядок/шкалу; следующий поиск сразу снова идёт в сеть.
func TestSearchToolsRerankTimeoutKeepsBM25AndNoPause(t *testing.T) {
	var calls atomic.Int32
	rerank := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = io.Copy(io.Discard, r.Body)
		timer := time.NewTimer(10 * time.Second)
		defer timer.Stop()
		select {
		case <-r.Context().Done():
		case <-timer.C:
		}
	}))
	t.Cleanup(rerank.Close)

	plain := New(&config.Config{
		Servers: []*config.Server{stdio("alpha")},
	}, "test", nil)
	defer plain.Close()
	want := searchOnce(t, plain, "find a symbol in code")

	sc := &config.Search{
		RerankEndpoint: rerank.URL,
		RerankModel:    "test-rerank",
		RerankTimeout:  "150ms",
	}
	m := New(&config.Config{
		Servers: []*config.Server{stdio("alpha")},
		Search:  sc,
	}, "test", nil)
	defer m.Close()

	check := func(wantCalls int32) searchOutput {
		t.Helper()
		started := time.Now()
		out := searchOnce(t, m, "find a symbol in code")
		elapsed := time.Since(started)
		if elapsed >= time.Second {
			t.Fatalf("search waited %v for a stuck rerank, budget is %v", elapsed, sc.RerankTimeoutDuration())
		}
		if out.Rerank != "unavailable" {
			t.Fatalf("a stuck rerank must be unavailable, got %q", out.Rerank)
		}
		if out.RerankError == "" || !strings.Contains(out.RerankError, "таймаут") {
			t.Fatalf("rerank timeout must name its reason, got %q", out.RerankError)
		}
		if got := calls.Load(); got != wantCalls {
			t.Fatalf("calls = %d, want %d: a timeout is not paused nor retried", got, wantCalls)
		}
		if paused := m.rerankPaused(); paused != "" {
			t.Fatalf("a rerank timeout must not open a pause: %q", paused)
		}
		if len(out.Results) != len(want.Results) {
			t.Fatalf("rerank timeout must keep candidates: %d vs %d", len(out.Results), len(want.Results))
		}
		for i := range want.Results {
			got, exp := out.Results[i], want.Results[i]
			if got.CommandName != exp.CommandName || got.ScoreKind != exp.ScoreKind ||
				got.Score != exp.Score || got.ScoreRaw != exp.ScoreRaw {
				t.Fatalf("rerank timeout changed hit %d: got %+v, want %+v", i, got, exp)
			}
			if got.ScoreKind != "bm25" || got.Score <= 0 || got.Score != got.ScoreRaw {
				t.Fatalf("rerank timeout must leave BM25 scale, got %+v", got)
			}
		}
		return out
	}
	check(1)
	// Паузы нет: второй поиск сразу снова бьёт в эндпоинт.
	check(2)
}

// Решающая модель только переставляет пул: score/score_raw каждого хита
// совпадают с BM25-выдачей без rerank, меняется только порядок.
func TestRerankKeepsScores(t *testing.T) {
	plain := New(&config.Config{
		Servers: []*config.Server{stdio("alpha")},
	}, "test", nil)
	defer plain.Close()
	without := searchOnce(t, plain, "symbol docker project")
	if without.Rerank != "off" || len(without.Results) < 2 {
		t.Fatalf("нужны минимум два BM25-хита без rerank, got %q / %+v", without.Rerank, without.Results)
	}
	pick := without.Results[len(without.Results)-1]

	rerank := rerankUpstream(t, pick.Server+"/"+pick.CommandName, http.StatusOK, nil)
	withM := New(&config.Config{
		Servers: []*config.Server{stdio("alpha")},
		Search:  &config.Search{RerankEndpoint: rerank.URL, RerankModel: "test-rerank"},
	}, "test", nil)
	defer withM.Close()
	with := searchOnce(t, withM, "symbol docker project")
	if with.Rerank != "applied" {
		t.Fatalf("rerank must be applied, got %q / %q", with.Rerank, with.RerankError)
	}
	if len(with.Results) != len(without.Results) {
		t.Fatalf("rerank changed result count: %d vs %d", len(with.Results), len(without.Results))
	}
	if with.Results[0].CommandName != pick.CommandName {
		t.Fatalf("the pick must lead, got %+v", with.Results)
	}
	if with.Results[0].CommandName == without.Results[0].CommandName {
		t.Fatalf("rerank did not change the order: %+v", with.Results)
	}
	scoreOf := func(out searchOutput) map[string]struct {
		score, raw float64
		kind       string
	} {
		m := make(map[string]struct {
			score, raw float64
			kind       string
		}, len(out.Results))
		for _, h := range out.Results {
			m[h.Server+"/"+h.CommandName] = struct {
				score, raw float64
				kind       string
			}{h.Score, h.ScoreRaw, h.ScoreKind}
		}
		return m
	}
	a, b := scoreOf(with), scoreOf(without)
	for key, want := range b {
		got, ok := a[key]
		if !ok || got != want {
			t.Fatalf("hit %s: score changed by rerank: got %+v, want %+v", key, got, want)
		}
	}
	for _, h := range with.Results {
		if h.ScoreKind != "bm25" || h.Score <= 0 || h.Score != h.ScoreRaw {
			t.Fatalf("rerank must not rewrite the BM25 scale, got %+v", h)
		}
	}
}

// timeoutNetError — сетевой таймаут без обёртки context.DeadlineExceeded:
// именно так http.Client.Timeout/диалер сообщают Timeout()==true.
type timeoutNetError struct{}

func (timeoutNetError) Error() string   { return "i/o timeout" }
func (timeoutNetError) Timeout() bool   { return true }
func (timeoutNetError) Temporary() bool { return true }

// fixedErrTransport возвращает заранее заданную ошибку, чтобы отделить
// классификацию таймаута от реальных задержек сети.
type fixedErrTransport struct {
	err   error
	calls *atomic.Int32
}

func (rt fixedErrTransport) RoundTrip(*http.Request) (*http.Response, error) {
	if rt.calls != nil {
		rt.calls.Add(1)
	}
	return nil, rt.err
}

// swapSearchHTTP подменяет общий клиент конвейера на время теста.
func swapSearchHTTP(t *testing.T, client *http.Client) {
	t.Helper()
	old := searchHTTP
	searchHTTP = client
	t.Cleanup(func() { searchHTTP = old })
}

// Классификация ошибок слоёв: сетевой таймаут (net.Error Timeout, в том числе
// http.Client.Timeout) — "таймаут", а не "отмена" и не обычный отказ;
// отмена — только явный context.Canceled.
func TestLayerErrKindClassification(t *testing.T) {
	timeoutOp := &net.OpError{Op: "read", Net: "tcp", Err: timeoutNetError{}}
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"deadline", context.DeadlineExceeded, "таймаут"},
		{"net timeout", timeoutOp, "таймаут"},
		{"wrapped net timeout", fmt.Errorf("post: %w", timeoutOp), "таймаут"},
		{"layer timeout", layerTimeoutError{reason: "embeddings: таймаут"}, "таймаут"},
		{"canceled", context.Canceled, "отмена"},
		{"wrapped canceled", fmt.Errorf("post: %w", context.Canceled), "отмена"},
		{"eof", io.EOF, ""},
		{"plain", errors.New("boom"), ""},
		{"nil", nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := layerErrKind(tc.err); got != tc.want {
				t.Fatalf("layerErrKind(%v) = %q, want %q", tc.err, got, tc.want)
			}
		})
	}
	if errors.Is(timeoutOp, context.DeadlineExceeded) {
		t.Fatal("тест должен проверять именно net.Error-ветку, а не DeadlineExceeded")
	}
}

// Сетевой таймаут транспорта (net.Error Timeout без DeadlineExceeded) — не
// повтор, не down и не пауза; обычная сетевая ошибка по-прежнему down.
func TestPipelineNetTimeoutNoRetryNoPause(t *testing.T) {
	timeoutOp := &net.OpError{Op: "read", Net: "tcp", Err: timeoutNetError{}}
	var calls atomic.Int32
	swapSearchHTTP(t, &http.Client{Transport: fixedErrTransport{err: timeoutOp, calls: &calls}})

	start := time.Now()
	_, reason, retry, down := rerankCall(context.Background(), "http://127.0.0.1:1/rerank", "k", []byte(`{}`), 4*time.Second)
	if elapsed := time.Since(start); elapsed >= time.Second {
		t.Fatalf("rerankCall waited %v on a net timeout", elapsed)
	}
	if !strings.Contains(reason, "таймаут") || retry || down {
		t.Fatalf("сетевой таймаут rerank: reason=%q retry=%v down=%v", reason, retry, down)
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("rerank timeout must not retry, got %d calls", got)
	}

	vecs, er, eretry, etimedOut := embedCall(context.Background(), "http://127.0.0.1:1", "m", []string{"a"})
	if vecs != nil || !strings.Contains(er, "таймаут") || eretry || !etimedOut {
		t.Fatalf("сетевой таймаут embed: vecs=%v reason=%q retry=%v timedOut=%v", vecs, er, eretry, etimedOut)
	}
	if _, err := embedTexts(context.Background(), "http://127.0.0.1:1", "m", []string{"a"}); layerErrKind(err) != "таймаут" {
		t.Fatalf("embedTexts must keep the timeout marker, got %v", err)
	}

	// Пауза не открывается и у решающей модели.
	sc := &config.Search{RerankEndpoint: "http://127.0.0.1:1/rerank", RerankModel: "m"}
	m := New(&config.Config{}, "test", nil)
	defer m.Close()
	if _, reason := m.rerankPool(context.Background(), sc, "deploy", layerHits()); !strings.Contains(reason, "таймаут") {
		t.Fatalf("rerankPool timeout reason = %q", reason)
	}
	if paused := m.rerankPaused(); paused != "" {
		t.Fatalf("a net timeout must not open a pause: %q", paused)
	}

	// Обычный сетевой сбой — down=true, как прежде.
	swapSearchHTTP(t, &http.Client{Transport: fixedErrTransport{err: io.EOF}})
	_, reason, retry, down = rerankCall(context.Background(), "http://127.0.0.1:1/rerank", "k", []byte(`{}`), 4*time.Second)
	if !down || retry || strings.Contains(reason, "таймаут") {
		t.Fatalf("обычный сетевой сбой: reason=%q retry=%v down=%v", reason, retry, down)
	}
}

// Короткий клиентский Timeout (эмуляция searchNetTimeout): зависшие rerank и
// embed укладываются в <1s, дают "таймаут" и не открывают паузу.
func TestPipelineClientTimeoutFast(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	t.Cleanup(srv.Close)
	swapSearchHTTP(t, &http.Client{Timeout: 150 * time.Millisecond})

	m := New(&config.Config{}, "test", nil)
	defer m.Close()
	sc := &config.Search{RerankEndpoint: srv.URL, RerankModel: "m"}
	start := time.Now()
	if _, reason := m.rerankPool(context.Background(), sc, "deploy", layerHits()); !strings.Contains(reason, "таймаут") {
		t.Fatalf("client timeout rerank reason = %q", reason)
	}
	if elapsed := time.Since(start); elapsed >= time.Second {
		t.Fatalf("rerank waited %v for a 150ms client timeout", elapsed)
	}
	if paused := m.rerankPaused(); paused != "" {
		t.Fatalf("client timeout must not open a pause: %q", paused)
	}
	start = time.Now()
	_, reason, retry, timedOut := embedCall(context.Background(), srv.URL, "m", []string{"a"})
	if elapsed := time.Since(start); elapsed >= time.Second {
		t.Fatalf("embed waited %v for a 150ms client timeout", elapsed)
	}
	if !strings.Contains(reason, "таймаут") || retry || !timedOut {
		t.Fatalf("client timeout embed: reason=%q retry=%v timedOut=%v", reason, retry, timedOut)
	}
}

// effectiveLayerTimeout показывает реальный предел слоя: меньшее из бюджета,
// таймаута HTTP-клиента и остатка родительского дедлайна.
func TestEffectiveLayerTimeout(t *testing.T) {
	for _, tc := range []struct {
		name              string
		budget, clientCap time.Duration
		ctxRemain         time.Duration
		hasDeadline       bool
		want              time.Duration
	}{
		{"client cap wins", 15 * time.Second, 8 * time.Second, 0, false, 8 * time.Second},
		{"budget wins", 2 * time.Second, 8 * time.Second, 10 * time.Second, true, 2 * time.Second},
		{"parent deadline wins", 15 * time.Second, 8 * time.Second, 3 * time.Second, true, 3 * time.Second},
		{"zero budget uses client cap", 0, 8 * time.Second, 0, false, 8 * time.Second},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := effectiveLayerTimeout(tc.budget, tc.clientCap, tc.ctxRemain, tc.hasDeadline); got != tc.want {
				t.Fatalf("effectiveLayerTimeout(...) = %v, want %v", got, tc.want)
			}
		})
	}
	if got := effectiveLayerTimeout(15*time.Second, 8*time.Second, -1*time.Second, true); got < 0 {
		t.Fatalf("expired parent deadline must not make the effective timeout negative, got %v", got)
	}
}

// Текст таймаута rerank показывает фактический предел (родительский дедлайн
// 150ms), а не настроенный бюджет 15s.
func TestRerankTimeoutTextShowsEffectiveLimit(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		timer := time.NewTimer(5 * time.Second)
		defer timer.Stop()
		select {
		case <-r.Context().Done():
		case <-timer.C:
		}
	}))
	t.Cleanup(srv.Close)

	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, reason, retry, down := rerankCall(ctx, srv.URL, "k", []byte(`{}`), 15*time.Second)
	if elapsed := time.Since(start); elapsed >= time.Second {
		t.Fatalf("rerankCall waited %v with a 150ms parent deadline", elapsed)
	}
	if !strings.Contains(reason, "таймаут") {
		t.Fatalf("reason must name the timeout, got %q", reason)
	}
	if strings.Contains(reason, "15s") {
		t.Fatalf("reason must show the effective limit, not the configured budget: %q", reason)
	}
	if retry || down {
		t.Fatalf("parent deadline timeout must not retry or mark endpoint down: retry=%v down=%v", retry, down)
	}
}

// Таймаут фонового прогрева каталога не открывает 30s-паузу: следующий поиск
// снова греет кэш, и здоровый эндпоинт доводит слой до applied.
func TestDenseWarmTimeoutDoesNotOpenPause(t *testing.T) {
	var hang atomic.Bool
	hang.Store(true)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hang.Load() {
			_, _ = io.Copy(io.Discard, r.Body)
			select {
			case <-r.Context().Done():
			case <-time.After(5 * time.Second):
			}
			return
		}
		var in struct {
			Input []string `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		data := make([]map[string]any, len(in.Input))
		for i := range in.Input {
			data[i] = map[string]any{"index": i, "embedding": []float64{1, 0}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	t.Cleanup(srv.Close)
	swapSearchHTTP(t, &http.Client{Timeout: 150 * time.Millisecond})

	m := New(&config.Config{
		Servers: []*config.Server{stdio("alpha")},
		Search:  &config.Search{EmbeddingsEndpoint: srv.URL, EmbeddingsModel: "test-embed"},
	}, "test", nil)
	defer m.Close()

	if cold := searchOnce(t, m, "find a symbol in code"); cold.Dense != "warming" {
		t.Fatalf("cold cache must warm, got %q / %q", cold.Dense, cold.DenseError)
	}
	deadline := time.Now().Add(2 * time.Second)
	for {
		m.searchVecs.mu.Lock()
		warming := len(m.searchVecs.warming) == 0
		attempts, blocked := m.searchVecs.attempts, m.searchVecs.blocked()
		m.searchVecs.mu.Unlock()
		if warming {
			if attempts != 0 || blocked {
				t.Fatalf("warm timeout opened a pause: attempts=%d blocked=%v", attempts, blocked)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("фоновый прогрев не завершился по таймауту")
		}
		time.Sleep(5 * time.Millisecond)
	}

	hang.Store(false)
	if again := searchOnce(t, m, "find a symbol in code"); again.Dense == "unavailable" {
		t.Fatalf("после таймаута слой на паузе: %q / %q", again.Dense, again.DenseError)
	}
	waitDenseReady(t, m)
	if out := searchOnce(t, m, "find a symbol in code"); out.Dense != "applied" {
		t.Fatalf("после здорового прогрева ждали applied, got %q / %q", out.Dense, out.DenseError)
	}
}
