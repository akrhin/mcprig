package mcpserver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

// statusFile готовит набору файл статуса: панель читает ровно его.
func statusFile(t *testing.T, m *Manager) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "runtime.status")
	m.StatusFile = path
	return path
}

func readStatus(t *testing.T, path string) RuntimeStatus {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("статус: %v", err)
	}
	var st RuntimeStatus
	if err := json.Unmarshal(body, &st); err != nil {
		t.Fatalf("статус: %v (%s)", err, body)
	}
	return st
}

// waitPrewarm ждёт конца прогрева: он идёт фоном, и тест не должен спать
// фиксированно.
func waitPrewarm(t *testing.T, m *Manager) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		m.warmMu.Lock()
		running := m.warm.Running
		m.warmMu.Unlock()
		if !running {
			m.writeStatus()
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("прогрев не закончился за 10 с")
}

// waitVectors ждёт, пока плотный слой дойдёт до нужного состояния, обновляя
// файл статуса: в бою это делает минутный цикл, тесту минута не нужна.
func waitVectors(t *testing.T, m *Manager, path, want string) RuntimeStatus {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	var st RuntimeStatus
	for time.Now().Before(deadline) {
		m.writeStatus()
		st = readStatus(t, path)
		if st.Search != nil && st.Search.Vectors == want {
			return st
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("векторы не дошли до %q: %+v", want, st.Search)
	return st
}

// Без prewarm: false набор ничего не греет по контакту: первый клиент платит
// только за свой сервер, остальные процессы не поднимаются вовсе.
func TestPrewarmOffOnFirstContact(t *testing.T) {
	off := false
	cfg := &config.Config{Prewarm: &off, Servers: []*config.Server{
		{Name: "a", Command: []string{"x"}, Enabled: true},
		{Name: "b", Command: []string{"x"}, Enabled: true},
	}}
	var dials int32
	m := testManager(cfg, &dials, 0)
	defer m.Close()
	path := statusFile(t, m)

	m.noteContact("tools/list")
	time.Sleep(20 * time.Millisecond)
	if n := atomic.LoadInt32(&dials); n != 0 {
		t.Fatalf("подключений %d, ожидалось 0: прогрев выключен", n)
	}
	m.writeStatus()
	st := readStatus(t, path)
	if st.Prewarm == nil || st.Prewarm.Running || st.Prewarm.Done != 0 {
		t.Fatalf("прогрев запустился при prewarm: false: %+v", st.Prewarm)
	}
	if st.Search == nil || st.Search.Vectors != "off" {
		t.Fatalf("плотный слой без search: %+v", st.Search)
	}
}

// Первый контакт клиента поднимает остальные серверы набора и читает их
// tools/list; выключенный сервер не трогают, а сам прогрев виден в статусе.
func TestPrewarmOnFirstContact(t *testing.T) {
	cfg := &config.Config{Servers: []*config.Server{
		{Name: "a", Command: []string{"x"}, Enabled: true},
		{Name: "b", Command: []string{"x"}, Enabled: true},
		{Name: "off", Command: []string{"x"}, Enabled: false},
	}}
	var dials int32
	m := testManager(cfg, &dials, 0)
	defer m.Close()
	path := statusFile(t, m)

	// initialize и уведомления каталога не требуют — прогрева по ним нет.
	m.noteContact("initialize")
	time.Sleep(20 * time.Millisecond)
	if n := atomic.LoadInt32(&dials); n != 0 {
		t.Fatalf("подключений %d после initialize, ожидалось 0", n)
	}

	m.noteContact("tools/list")
	waitPrewarm(t, m)
	for _, e := range m.entries[:2] {
		if e.cachedTools() == nil {
			t.Fatalf("%s: прогрев не прочитал список инструментов", e.server().Name)
		}
	}
	if n := atomic.LoadInt32(&dials); n != 2 {
		t.Fatalf("подключений %d, ожидалось 2 (выключенный сервер не трогаем)", n)
	}
	st := readStatus(t, path)
	if st.Prewarm == nil || st.Prewarm.Running || st.Prewarm.Done != 2 || len(st.Prewarm.Failed) != 0 {
		t.Fatalf("статус прогрева: %+v", st.Prewarm)
	}
}

// Упавший сервер не валит набор: его имя попадает в failed, остальные
// поднимаются, а обычные вызовы идут как раньше.
func TestPrewarmFailureIsReportedNotFatal(t *testing.T) {
	cfg := &config.Config{Servers: []*config.Server{
		{Name: "a", Command: []string{"x"}, Enabled: true},
		{Name: "bad", Command: []string{"x"}, Enabled: true},
	}}
	m := New(cfg, "test", nil)
	defer m.Close()
	path := statusFile(t, m)
	m.dial = func(ctx context.Context, srv *config.Server) (*mcp.ClientSession, error) {
		if srv.Name == "bad" {
			return nil, errors.New("процесс не поднялся")
		}
		return upstream(ctx)
	}

	m.noteContact("tools/list")
	waitPrewarm(t, m)

	st := readStatus(t, path)
	if st.Prewarm == nil || st.Prewarm.Done != 1 || len(st.Prewarm.Failed) != 1 || st.Prewarm.Failed[0] != "bad" {
		t.Fatalf("статус: %+v", st.Prewarm)
	}
	// Набор жив: здоровый сервер отвечает.
	raw, _ := json.Marshal(map[string]any{"servers": []string{"a"}})
	if res, err := m.listCommands(context.Background(), &mcp.CallToolRequest{
		Params: &mcp.CallToolParamsRaw{Name: "list_commands", Arguments: raw},
	}); err != nil || res.IsError {
		t.Fatalf("list_commands после неудачного прогрева: %v %v", err, res)
	}
}

// Проход, не поднявший ни одного сервера, не оставляет набор «прогретым»:
// следующий контакт с каталогом взводит прогрев заново.
func TestPrewarmRearmsAfterTotalFailure(t *testing.T) {
	cfg := &config.Config{Servers: []*config.Server{
		{Name: "bad", Command: []string{"x"}, Enabled: true},
	}}
	m := New(cfg, "test", nil)
	defer m.Close()
	statusFile(t, m)
	var dials int32
	m.dial = func(ctx context.Context, srv *config.Server) (*mcp.ClientSession, error) {
		atomic.AddInt32(&dials, 1)
		return nil, errors.New("процесс не поднялся")
	}

	m.noteContact("tools/list")
	waitPrewarm(t, m)
	if first := atomic.LoadInt32(&dials); first == 0 {
		t.Fatal("прогрев не пытался поднять сервер")
	}

	// Никто не поднялся — метка снята, второй контакт снова идёт в прогрев.
	m.noteContact("tools/list")
	waitPrewarm(t, m)
	if got := atomic.LoadInt32(&dials); got <= 1 {
		t.Fatalf("диал не повторился после полного отказа: %d", got)
	}
}

// Простой сервер гасится, следующий вызов поднимает его заново.
func TestIdleUnloadRedials(t *testing.T) {
	cfg := &config.Config{IdleTimeout: "1ms", Servers: []*config.Server{
		{Name: "a", Command: []string{"x"}, Enabled: true},
	}}
	var dials int32
	m := testManager(cfg, &dials, 0)
	defer m.Close()
	path := statusFile(t, m)

	raw, _ := json.Marshal(map[string]any{"servers": []string{"a"}})
	call := func() {
		t.Helper()
		if res, err := m.listCommands(context.Background(), &mcp.CallToolRequest{
			Params: &mcp.CallToolParamsRaw{Name: "list_commands", Arguments: raw},
		}); err != nil || res.IsError {
			t.Fatalf("list_commands: %v %v", err, res)
		}
	}
	call()
	time.Sleep(5 * time.Millisecond)
	if n := m.reapIdle(); n != 1 {
		t.Fatalf("выгружено %d серверов, ожидался 1", n)
	}
	m.writeStatus()
	st := readStatus(t, path)
	if len(st.Servers) != 1 || st.Servers[0].Running || st.Servers[0].IdleMs <= 0 {
		t.Fatalf("статус сервера после выгрузки: %+v", st.Servers)
	}
	if m.entries[0].cachedTools() != nil {
		t.Fatal("кэш инструментов пережил выгрузку")
	}

	call()
	if n := atomic.LoadInt32(&dials); n != 2 {
		t.Fatalf("подключений %d, ожидалось 2: вызов после выгрузки поднимает сервер", n)
	}
	m.writeStatus()
	if st := readStatus(t, path); !st.Servers[0].Running {
		t.Fatalf("сервер не поднялся: %+v", st.Servers)
	}
}

// Занятый сервер не гасится: под ним идёт вызов, и закрыть сессию значило бы
// оборвать ответ. Тот же сервер свободный — гасится.
func TestIdleKeepsBusyServer(t *testing.T) {
	cfg := &config.Config{IdleTimeout: "1ms", Servers: []*config.Server{
		{Name: "a", Command: []string{"x"}, Enabled: true},
	}}
	var dials int32
	m := testManager(cfg, &dials, 0)
	defer m.Close()

	raw, _ := json.Marshal(map[string]any{"servers": []string{"a"}})
	if res, err := m.listCommands(context.Background(), &mcp.CallToolRequest{
		Params: &mcp.CallToolParamsRaw{Name: "list_commands", Arguments: raw},
	}); err != nil || res.IsError {
		t.Fatalf("list_commands: %v %v", err, res)
	}
	e := m.entries[0]
	e.begin()
	time.Sleep(5 * time.Millisecond)
	if n := m.reapIdle(); n != 0 {
		t.Fatalf("выгружено %d серверов при вызове в полёте", n)
	}
	e.end()
	time.Sleep(5 * time.Millisecond)
	if n := m.reapIdle(); n != 1 {
		t.Fatalf("свободный сервер не выгружен: %d", n)
	}
}

// idle_timeout: "0" выключает выгрузку: процессы живут до остановки набора.
func TestIdleTimeoutZeroKeepsServers(t *testing.T) {
	cfg := &config.Config{IdleTimeout: "0", Servers: []*config.Server{
		{Name: "a", Command: []string{"x"}, Enabled: true},
	}}
	var dials int32
	m := testManager(cfg, &dials, 0)
	defer m.Close()

	raw, _ := json.Marshal(map[string]any{"servers": []string{"a"}})
	if res, err := m.listCommands(context.Background(), &mcp.CallToolRequest{
		Params: &mcp.CallToolParamsRaw{Name: "list_commands", Arguments: raw},
	}); err != nil || res.IsError {
		t.Fatalf("list_commands: %v %v", err, res)
	}
	// Состариваем простой вручную: иначе проверялось бы только «20 мс мало».
	e := m.entries[0]
	e.idleMu.Lock()
	e.lastUsed = time.Now().Add(-time.Hour)
	e.idleMu.Unlock()
	if n := m.reapIdle(); n != 0 {
		t.Fatalf("выгрузка при idle_timeout: 0 погасила %d серверов", n)
	}
	if !m.entries[0].conn.live() {
		t.Fatal("сервер выгружен при idle_timeout: 0")
	}
}

// Векторы поиска считаются по первому контакту: статус проходит warming →
// ready, и первый search_tools уже не платит за весь каталог.
func TestVectorsWarmingThenReady(t *testing.T) {
	release := make(chan struct{})
	embed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-release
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
	defer embed.Close()

	cfg := &config.Config{
		Search: &config.Search{
			EmbeddingsEndpoint: embed.URL,
			EmbeddingsModel:    "test",
			VectorCache:        t.TempDir(),
		},
		Servers: []*config.Server{{Name: "a", Command: []string{"x"}, Enabled: true}},
	}
	var dials int32
	m := testManager(cfg, &dials, 0)
	defer m.Close()
	path := statusFile(t, m)

	m.noteContact("tools/list")
	waitVectors(t, m, path, "warming")
	close(release)
	waitVectors(t, m, path, "ready")
}

// Прогрев не запускается дважды: второй контакт ничего не делает.
func TestPrewarmRunsOnce(t *testing.T) {
	cfg := &config.Config{Servers: []*config.Server{
		{Name: "a", Command: []string{"x"}, Enabled: true},
	}}
	var dials int32
	m := testManager(cfg, &dials, 0)
	defer m.Close()
	statusFile(t, m)

	m.noteContact("tools/list")
	waitPrewarm(t, m)
	m.noteContact("tools/list")
	waitPrewarm(t, m)
	if n := atomic.LoadInt32(&dials); n != 1 {
		t.Fatalf("подключений %d, ожидалось 1: второй контакт не греет заново", n)
	}
}

// Два цикла «контакт → прогрев → полный простой → выгрузка → контакт →
// прогрев»: перевзвод идёт только когда простой весь набор, иначе клиент с
// одним сервером гонял бы выгрузку и подъём по кругу.
func TestPrewarmRewarmsAfterIdle(t *testing.T) {
	cfg := &config.Config{IdleTimeout: "1ms", Servers: []*config.Server{
		{Name: "a", Command: []string{"x"}, Enabled: true},
		{Name: "b", Command: []string{"x"}, Enabled: true},
	}}
	var dials int32
	m := testManager(cfg, &dials, 0)
	defer m.Close()
	path := statusFile(t, m)

	m.noteContact("tools/list")
	waitPrewarm(t, m)
	if st := readStatus(t, path); st.Prewarm == nil || st.Prewarm.Done != 2 {
		t.Fatalf("первый прогрев: %+v", st.Prewarm)
	}

	time.Sleep(5 * time.Millisecond)
	if n := m.reapIdle(); n != 2 {
		t.Fatalf("выгружено %d серверов, ожидалось 2", n)
	}
	m.noteContact("tools/list")
	waitPrewarm(t, m)
	if n := atomic.LoadInt32(&dials); n != 4 {
		t.Fatalf("подключений %d, ожидалось 4: после простоя прогрев идёт заново", n)
	}
	if st := readStatus(t, path); st.Prewarm == nil || st.Prewarm.Done != 2 || st.Prewarm.Running {
		t.Fatalf("второй прогрев: %+v", st.Prewarm)
	}
}

// Выгруженный сервер в списке помечен state:"unloaded" и справка не поднимает
// его заново: проба выгруженного сервера — это диал.
func TestListServersShowsUnloaded(t *testing.T) {
	cfg := &config.Config{IdleTimeout: "1ms", Servers: []*config.Server{
		{Name: "a", Command: []string{"x"}, Enabled: true},
	}}
	var dials int32
	m := testManager(cfg, &dials, 0)
	defer m.Close()
	statusFile(t, m)

	list := func() []map[string]any {
		t.Helper()
		res, err := m.listServers(context.Background(), &mcp.CallToolRequest{
			Params: &mcp.CallToolParamsRaw{Name: "list_servers", Arguments: []byte(`{}`)},
		})
		if err != nil || res.IsError {
			t.Fatalf("list_servers: %v %v", err, res)
		}
		var out struct {
			Servers []map[string]any `json:"servers"`
		}
		if err := json.Unmarshal([]byte(resultText(t, res)), &out); err != nil {
			t.Fatalf("list_servers output: %v", err)
		}
		return out.Servers
	}

	raw, _ := json.Marshal(map[string]any{"servers": []string{"a"}})
	if res, err := m.listCommands(context.Background(), &mcp.CallToolRequest{
		Params: &mcp.CallToolParamsRaw{Name: "list_commands", Arguments: raw},
	}); err != nil || res.IsError {
		t.Fatalf("list_commands: %v %v", err, res)
	}
	if servers := list(); servers[0]["state"] != "ready" {
		t.Fatalf("живой сервер не ready: %v", servers[0])
	}

	time.Sleep(5 * time.Millisecond)
	if n := m.reapIdle(); n != 1 {
		t.Fatalf("выгружено %d, ожидался 1", n)
	}
	servers := list()
	if servers[0]["state"] != "unloaded" {
		t.Fatalf("выгруженный сервер без state:unloaded: %v", servers[0])
	}
	if healthy, ok := servers[0]["healthy"]; !ok || healthy != nil {
		t.Fatalf("выгруженный сервер не healthy:null: %v", servers[0])
	}
	if servers[0]["unknown"] != true {
		t.Fatalf("выгруженный сервер не unknown:true: %v", servers[0])
	}
	if n := atomic.LoadInt32(&dials); n != 1 {
		t.Fatalf("подключений %d, ожидалось 1: справка подняла выгруженный сервер", n)
	}

	if res, err := m.listCommands(context.Background(), &mcp.CallToolRequest{
		Params: &mcp.CallToolParamsRaw{Name: "list_commands", Arguments: raw},
	}); err != nil || res.IsError {
		t.Fatalf("list_commands после выгрузки: %v %v", err, res)
	}
	if servers := list(); servers[0]["state"] != "ready" {
		t.Fatalf("поднятый сервер не ready: %v", servers[0])
	}
}

// Сервер, выключенный правкой набора, гасится репером сразу: иначе его процесс
// живёт до рестарта набора.
func TestIdleReapsDisabledServer(t *testing.T) {
	cfg := &config.Config{IdleTimeout: "1h", Servers: []*config.Server{
		{Name: "a", Command: []string{"x"}, Enabled: true},
	}}
	var dials int32
	m := testManager(cfg, &dials, 0)
	defer m.Close()

	raw, _ := json.Marshal(map[string]any{"servers": []string{"a"}})
	if res, err := m.listCommands(context.Background(), &mcp.CallToolRequest{
		Params: &mcp.CallToolParamsRaw{Name: "list_commands", Arguments: raw},
	}); err != nil || res.IsError {
		t.Fatalf("list_commands: %v %v", err, res)
	}
	e := m.entries[0]
	off := &config.Server{Name: "a", Command: []string{"x"}, Enabled: false}
	e.srv.Store(off)
	if n := m.reapIdle(); n != 1 {
		t.Fatalf("выключенный сервер не погашен: %d", n)
	}
	if e.conn.live() {
		t.Fatal("сессия выключенного сервера осталась")
	}
}

// Вызов в полёте: репер его не рвёт — сессия жива, диал один, ответ доходит.
// После ответа тот же сервер свободен и гасится.
func TestIdleWaitsForInflightCall(t *testing.T) {
	cfg := &config.Config{IdleTimeout: "1ms", Servers: []*config.Server{
		{Name: "a", Command: []string{"x"}, Enabled: true},
	}}
	entered := make(chan struct{}, 1)
	release := make(chan struct{})
	var dials int32
	m := New(cfg, "test", nil)
	defer m.Close()
	m.dial = func(ctx context.Context, srv *config.Server) (*mcp.ClientSession, error) {
		atomic.AddInt32(&dials, 1)
		return blockingUpstream(ctx, entered, release)
	}
	cs := clientFor(t, m.Server())

	done := make(chan *mcp.CallToolResult, 1)
	go func() { done <- call(t, cs, "invoke_command", echoCall("a", "x", 0)) }()
	<-entered

	if n := m.reapIdle(); n != 0 {
		t.Fatalf("репер погасил %d серверов под вызовом", n)
	}
	close(release)
	res := <-done
	if res.IsError {
		t.Fatalf("вызов под репером: %s", resultText(t, res))
	}
	if got := atomic.LoadInt32(&dials); got != 1 {
		t.Fatalf("подключений %d, ожидался 1: вызов не переподключался", got)
	}

	time.Sleep(5 * time.Millisecond)
	if n := m.reapIdle(); n != 1 {
		t.Fatalf("свободный сервер после вызова не выгружен: %d", n)
	}
}

// blockingUpstream — апстрим с одним инструментом, который висит до release:
// так вызов гарантированно в полёте, пока тест зовёт репер.
func blockingUpstream(ctx context.Context, entered chan<- struct{}, release <-chan struct{}) (*mcp.ClientSession, error) {
	s := mcp.NewServer(&mcp.Implementation{Name: "downstream", Version: "test"}, nil)
	s.AddTool(&mcp.Tool{
		Name:        "echo",
		InputSchema: objectSchema(map[string]any{"text": map[string]any{"type": "string"}}),
	}, func(ctx context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		entered <- struct{}{}
		select {
		case <-release:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{
			Text: "готово:" + string(req.Params.Arguments),
		}}}, nil
	})
	st, ct := mcp.NewInMemoryTransports()
	if _, err := s.Connect(context.Background(), st, nil); err != nil {
		return nil, err
	}
	return mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil).Connect(context.Background(), ct, nil)
}

// Клиент работает с одним сервером: репер гасит остальные, но прогрев не
// взводится, и следующий invoke_command поднимает только свой сервер.
func TestPrewarmStaysOffAfterPartialIdle(t *testing.T) {
	cfg := &config.Config{IdleTimeout: "1ms", Servers: []*config.Server{
		{Name: "a", Command: []string{"x"}, Enabled: true},
		{Name: "b", Command: []string{"x"}, Enabled: true},
		{Name: "c", Command: []string{"x"}, Enabled: true},
	}}
	var dials int32
	m := testManager(cfg, &dials, 0)
	defer m.Close()
	statusFile(t, m)

	m.noteContact("tools/list")
	waitPrewarm(t, m)
	if n := atomic.LoadInt32(&dials); n != 3 {
		t.Fatalf("первый прогрев поднял %d серверов, ожидалось 3", n)
	}

	// alpha занят вызовом — он единственный, кого клиент трогает.
	alpha := m.entries[0]
	alpha.begin()
	time.Sleep(5 * time.Millisecond)
	if n := m.reapIdle(); n != 2 {
		t.Fatalf("выгружено %d, ожидалось 2: занятый сервер не гасится", n)
	}
	alpha.end()

	m.warmMu.Lock()
	armed := m.warmRun
	m.warmMu.Unlock()
	if !armed {
		t.Fatal("прогрев взведён заново после выгрузки двух серверов из трёх")
	}

	// Следующий вызов каталога не поднимает остальные: прогрев уже «сделан».
	m.noteContact("tools/list")
	waitPrewarm(t, m)
	if n := atomic.LoadInt32(&dials); n != 3 {
		t.Fatalf("подключений %d, ожидалось 3: частичный простой не взводит прогрев", n)
	}
}

// Каталог взводит прогрев, остальное — нет: list_servers и invoke_command
// поднимают только свой сервер, иначе набор грелся бы на каждом вызове.
func TestNoteContactOnlyCatalog(t *testing.T) {
	cfg := &config.Config{Servers: []*config.Server{
		{Name: "a", Command: []string{"x"}, Enabled: true},
	}}
	var dials int32
	m := testManager(cfg, &dials, 0)
	defer m.Close()
	statusFile(t, m)

	armed := func() bool {
		t.Helper()
		m.warmMu.Lock()
		defer m.warmMu.Unlock()
		return m.warmRun
	}

	for _, c := range []struct {
		method string
		tool   []string
	}{
		{"initialize", nil},
		{"notifications/initialized", nil},
		{"tools/call", []string{"invoke_command"}},
		{"tools/call", []string{"list_servers"}},
		{"tools/call", nil},
		{"resources/list", nil},
		{"prompts/list", nil},
	} {
		m.noteContact(c.method, c.tool...)
		if armed() {
			t.Fatalf("%s %v взвёл прогрев", c.method, c.tool)
		}
	}
	if res, err := m.listServers(context.Background(), &mcp.CallToolRequest{
		Params: &mcp.CallToolParamsRaw{Name: "list_servers", Arguments: []byte(`{}`)},
	}); err != nil || res.IsError {
		t.Fatalf("list_servers: %v %v", err, res)
	}
	if armed() {
		t.Fatal("list_servers взвёл прогрев")
	}
	if n := atomic.LoadInt32(&dials); n != 1 {
		t.Fatalf("подключений %d, ожидалось 1: справка поднимает только свой сервер", n)
	}

	// Запрос каталога — взводит.
	m.noteContact("tools/call", "list_commands")
	waitPrewarm(t, m)
	m.warmMu.Lock()
	done := m.warm.Done
	m.warmMu.Unlock()
	if done != 1 {
		t.Fatalf("list_commands не прогрел набор: done=%d", done)
	}
}

// Файл статуса пишется уникальным tmp-именем и не оставляет мусора рядом.
func TestWriteStatusLeavesOneFile(t *testing.T) {
	cfg := &config.Config{Servers: []*config.Server{
		{Name: "a", Command: []string{"x"}, Enabled: true},
	}}
	var dials int32
	m := testManager(cfg, &dials, 0)
	defer m.Close()
	dir := t.TempDir()
	m.StatusFile = filepath.Join(dir, "runtime.status")

	m.writeStatus()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatalf("каталог статуса: %v", err)
	}
	if len(entries) != 1 || entries[0].Name() != "runtime.status" {
		names := make([]string, len(entries))
		for i, e := range entries {
			names[i] = e.Name()
		}
		t.Fatalf("в каталоге статуса %v, ожидался один runtime.status", names)
	}
}

// Обвязка доносит имя инструмента: справка набор не поднимает, каталог — поднимает.
func TestContactMiddlewarePassesToolName(t *testing.T) {
	cfg := &config.Config{Servers: []*config.Server{
		{Name: "a", Command: []string{"x"}, Enabled: true},
	}}
	var dials int32
	m := testManager(cfg, &dials, 0)
	defer m.Close()
	statusFile(t, m)
	m.PrewarmOnContact = true
	cs := clientFor(t, m.Server())

	armed := func() bool {
		m.warmMu.Lock()
		defer m.warmMu.Unlock()
		return m.warmRun
	}

	call(t, cs, "list_servers", map[string]any{})
	if armed() {
		t.Fatal("list_servers через клиента взвёл прогрев")
	}
	call(t, cs, "list_commands", map[string]any{"detail": "names"})
	waitPrewarm(t, m)
	if !armed() {
		t.Fatal("list_commands через клиента не взвёл прогрев")
	}
}

// Проба статуса не сдвигает простой: справка не оплачивает жизнь процесса.
func TestProbeDoesNotMoveLastUsed(t *testing.T) {
	cfg := &config.Config{Servers: []*config.Server{
		{Name: "a", Command: []string{"x"}, Enabled: true},
	}}
	var dials int32
	m := testManager(cfg, &dials, 0)
	defer m.Close()

	e := m.entries[0]
	// первый статус поднимает сессию и кэширует исход
	_, _, _ = m.status(context.Background(), e)
	e.idleMu.Lock()
	e.lastUsed = time.Now().Add(-time.Hour)
	before := e.lastUsed
	e.idleMu.Unlock()
	e.healthMu.Lock()
	e.health = healthState{} // заставляем пробу идти в сокет
	e.healthMu.Unlock()

	if _, _, unknown := m.status(context.Background(), e); unknown {
		t.Fatal("проба не началась")
	}
	e.idleMu.Lock()
	after := e.lastUsed
	e.idleMu.Unlock()
	if !after.Equal(before) {
		t.Fatalf("проба сдвинула простой: %v -> %v", before, after)
	}
}

// Сломанный конфиг виден и у погашенного сервера, живость при этом неизвестна.
func TestListServersShowsConfigErrorWhenUnloaded(t *testing.T) {
	cfg := &config.Config{Servers: []*config.Server{
		{Name: "a", Command: []string{"x"}, Enabled: true, ConfigError: "нет такой команды"},
	}}
	var dials int32
	m := testManager(cfg, &dials, 0)
	defer m.Close()
	m.entries[0].unloaded = true

	res, err := m.listServers(context.Background(), &mcp.CallToolRequest{
		Params: &mcp.CallToolParamsRaw{Name: "list_servers", Arguments: []byte(`{}`)},
	})
	if err != nil || res.IsError {
		t.Fatalf("list_servers: %v %v", err, res)
	}
	text := resultText(t, res)
	if !strings.Contains(text, "нет такой команды") {
		t.Fatalf("ConfigError скрыт у погашенного сервера: %s", text)
	}
	if atomic.LoadInt32(&dials) != 0 {
		t.Fatal("справка подняла погашенный сервер")
	}
}

// Поочерёдный простой: серверы гаснут в разные проходы, и перевзвод должен
// наступить, когда погас последний, — по конфигу это условие не выполнилось бы.
func TestPrewarmRewarmsAfterSerialIdle(t *testing.T) {
	cfg := &config.Config{Servers: []*config.Server{
		{Name: "a", Command: []string{"x"}, Enabled: true},
		{Name: "b", Command: []string{"x"}, Enabled: true},
	}, IdleTimeout: "10m"}
	var dials int32
	m := testManager(cfg, &dials, 0)
	defer m.Close()
	statusFile(t, m)

	m.noteContact("tools/list")
	waitPrewarm(t, m)

	now := time.Now()
	stale := now.Add(-time.Hour)
	arm := func(name string, when time.Time) {
		t.Helper()
		for _, e := range m.allEntries() {
			if e.server().Name == name {
				e.idleMu.Lock()
				e.lastUsed = when
				e.idleMu.Unlock()
				return
			}
		}
		t.Fatalf("нет записи %s", name)
	}
	armed := func() bool {
		m.warmMu.Lock()
		defer m.warmMu.Unlock()
		return m.warmRun
	}

	// b стих, a только что работал: набор не пуст, перевзвода нет.
	arm("a", now.Add(-time.Second))
	arm("b", stale)
	if n := m.reapIdle(); n != 1 {
		t.Fatalf("выгружено %d, ожидалось 1", n)
	}
	if !armed() {
		t.Fatal("частичный простой снял прогрев")
	}

	// Стих и a — сессий не осталось.
	arm("a", stale)
	if n := m.reapIdle(); n != 1 {
		t.Fatalf("выгружено %d, ожидалось 1", n)
	}
	if armed() {
		t.Fatal("последний сервер погас, а прогрев не перевзведён")
	}
}

// Проба в полёте держит сервер от выгрузки: справка не рвётся и не платит
// холодным стартом.
func TestProbeHoldsServerFromReaper(t *testing.T) {
	cfg := &config.Config{Servers: []*config.Server{
		{Name: "a", Command: []string{"x"}, Enabled: true},
	}, IdleTimeout: "1m"}
	var dials int32
	m := testManager(cfg, &dials, 0)
	defer m.Close()

	e := m.entries[0]
	_, _, _ = m.status(context.Background(), e)
	e.idleMu.Lock()
	e.lastUsed = time.Now().Add(-time.Hour)
	e.idleMu.Unlock()

	e.beginProbe()
	if n := m.reapIdle(); n != 0 {
		t.Fatalf("репер погасил сервер под пробой: %d", n)
	}
	e.endProbe()
	if n := m.reapIdle(); n != 1 {
		t.Fatalf("после пробы репер выгрузил %d, ожидалось 1", n)
	}
}

// Бюджет фонового расчёта растёт с числом пачек: один восьмисекундный таймаут
// на весь каталог не давал досчитать 700+ инструментов.
func TestWarmBudgetScalesWithBatches(t *testing.T) {
	if got := warmBudget(3); got <= searchNetTimeout {
		t.Fatalf("three batches must get more than one timeout, got %v", got)
	}
	if got := warmBudget(1000); got != warmBudgetCap {
		t.Fatalf("the budget must hit the cap, got %v", got)
	}
}

// Все пачки каталога успевают, даже если каждая идёт 300 мс: дедлайн считается
// по числу пачек, а не один на весь каталог.
func TestWarmVectorsCoversAllBatches(t *testing.T) {
	var calls atomic.Int32
	embed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		time.Sleep(300 * time.Millisecond)
		var in struct {
			Input []string `json:"input"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		data := make([]map[string]any, len(in.Input))
		for i := range in.Input {
			data[i] = map[string]any{"index": i, "embedding": []float64{0, 1}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	t.Cleanup(embed.Close)
	m := New(&config.Config{
		Servers: []*config.Server{stdio("alpha")},
		Search:  &config.Search{EmbeddingsEndpoint: embed.URL, EmbeddingsModel: "m"},
	}, "test", nil)
	defer m.Close()

	// Первый текст идёт один, затем две полные пачки по searchEmbedBatch.
	const n = 1 + 2*searchEmbedBatch
	keys := make([]string, n)
	texts := make([]string, n)
	for i := range keys {
		keys[i] = fmt.Sprintf("alpha/t%d", i)
		texts[i] = "text"
	}
	fp := "test-fp"
	m.searchVecs.mu.Lock()
	m.searchVecs.warming = map[string]bool{fp: true}
	m.searchVecs.mu.Unlock()
	m.warmCatalogVectors(fp, m.config().Search, keys, texts)
	m.searchVecs.mu.Lock()
	docs, gotFP := len(m.searchVecs.docs), m.searchVecs.fingerprint
	m.searchVecs.mu.Unlock()
	if gotFP != fp || docs != n {
		t.Fatalf("vectors not published: fp=%q docs=%d of %d (calls %d)", gotFP, docs, n, calls.Load())
	}
	if got := calls.Load(); got != 3 {
		t.Fatalf("one single call plus two batches, got %d calls", got)
	}
}
