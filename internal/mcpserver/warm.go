package mcpserver

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

const (
	// prewarmWorkers ограничивает, сколько серверов поднимается одновременно:
	// пятнадцать холодных npx разом съедают и диск, и процессор.
	prewarmWorkers = 3
	// prewarmBudget — общий предел прогрева: не поднявшиеся за минуту серверы
	// остаются холодными до первого вызова к ним.
	prewarmBudget = 60 * time.Second
	// idleSweepEvery — как часто репер смотрит на простой. Чаще незачем: порог
	// простоя измеряется минутами, а не секундами.
	idleSweepEvery = time.Minute
)

// RuntimeStatus — что процесс набора рассказывает о себе: прогрев, плотный
// слой поиска и жив ли каждый сервер. Пишется файлом в каталоге набора, панель
// пересказывает его как есть (manager.RuntimeStatus).
type RuntimeStatus struct {
	Prewarm *PrewarmStatus `json:"prewarm,omitempty"`
	Search  *SearchStatus  `json:"search,omitempty"`
	Servers []ServerStatus `json:"servers,omitempty"`
}

// PrewarmStatus — ход прогрева: идёт ли он, сколько серверов поднято, какие не
// вышло и сколько это заняло. failed — имена, а не тексты ошибок: текст уже в
// логе, а панели хватает «кто именно».
type PrewarmStatus struct {
	Running bool     `json:"running"`
	Done    int      `json:"done"`
	Failed  []string `json:"failed"`
	Ms      int64    `json:"ms"`
}

// SearchStatus — состояние плотного слоя поиска: "off" — стартового прогрева
// нет (не настроен, отключён или не удался), "warming" — векторы считаются,
// "ready" — кэш каталога прочитан.
type SearchStatus struct {
	Vectors string `json:"vectors"`
}

// ServerStatus — жив ли дочерний сервер и сколько он простоял без вызовов.
// running=false при живом наборе значит «выгружен по простою, поднимется на
// следующем вызове».
type ServerStatus struct {
	Name    string `json:"name"`
	Running bool   `json:"running"`
	IdleMs  int64  `json:"idle_ms"`
}

// catalogTools — инструменты, которым нужен каталог набора: их вызов и значит
// «клиент читает список команд». invoke_command и list_servers сюда не входят:
// первый поднимает один сервер, второй вообще не греет.
var catalogTools = map[string]bool{
	"list_commands":     true,
	"search_tools":      true,
	"describe_commands": true,
}

// catalogRequest — нужен ли этому запросу каталог всего набора.
func catalogRequest(method string, tool []string) bool {
	switch method {
	case "tools/list":
		return true
	case "tools/call":
		return len(tool) > 0 && catalogTools[tool[0]]
	}
	// resources/* и prompts/* читают свои списки, а не каталог инструментов:
	// поднимать по ним весь набор незачем.
	return false
}

// noteContact — первый входящий запрос клиента, которому нужен каталог. С него
// набор греет остальные серверы. initialize, list_servers и invoke_command не в
// счёт: каталога они не требуют, и греть по ним значило бы поднимать весь набор
// ради одного вызванного сервера — ровно тот цикл, ради которого существует
// выгрузка простоя.
//
// Из tools/call взводят только инструменты каталога (catalogTools): их вызов и
// значит, что клиент читает список команд.
func (m *Manager) noteContact(method string, tool ...string) {
	if !catalogRequest(method, tool) {
		return
	}
	if !m.config().WantsPrewarm() {
		return
	}
	m.warmMu.Lock()
	if m.warmRun {
		m.warmMu.Unlock()
		return
	}
	m.warmRun = true
	m.warmAt = time.Now()
	m.warm = PrewarmStatus{Running: true, Failed: []string{}}
	m.warmMu.Unlock()
	m.writeStatus()
	// Прогрев не держит запрос клиента: он идёт фоном, а первый клиент ждёт
	// только свой сервер.
	go m.prewarm()
}

// StartStatus заводит репер простоя и обновление файла статуса; сразу пишет
// первый снимок, чтобы панель не ждала минуту. Одна горутина на процесс, живёт
// до Close. Без StatusFile файла нет, а репер всё равно нужен.
func (m *Manager) StartStatus() {
	m.writeStatus()
	go func() {
		tick := time.NewTicker(idleSweepEvery)
		defer tick.Stop()
		for {
			select {
			case <-m.ctx.Done():
				return
			case <-tick.C:
				m.reapIdle()
				m.writeStatus()
			}
		}
	}()
}

// prewarm поднимает серверы набора разом, по prewarmWorkers за раз и под общим
// дедлайном, а затем греет векторы поиска: каталог для них известен только
// теперь. Ошибка одного сервера — строка в лог и имя в статусе; набор живёт.
func (m *Manager) prewarm() {
	ctx, cancel := context.WithTimeout(m.ctx, prewarmBudget)
	defer cancel()

	sem := make(chan struct{}, prewarmWorkers)
	var wg sync.WaitGroup
	for _, e := range m.allEntries() {
		name := e.server().Name
		if !usable(e.server()) {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			m.warmOne(ctx, name)
		}()
	}
	wg.Wait()

	m.prewarmVectors(ctx)

	// Проход, не поднявший ни одного сервера, не должен оставлять набор
	// «прогретым»: живых сессий нет — следующему контакту взводить заново.
	alive := m.liveSessions()

	m.warmMu.Lock()
	m.warm.Running = false
	m.warm.Ms = time.Since(m.warmAt).Milliseconds()
	sort.Strings(m.warm.Failed)
	if !alive {
		m.warmRun = false
	}
	m.warmMu.Unlock()
	m.writeStatus()
}

// warmOne поднимает один сервер и читает его tools/list: тот же путь, что у
// обычного list_commands, только без единого вызова инструмента.
func (m *Manager) warmOne(ctx context.Context, name string) {
	e := m.find(name)
	if e == nil {
		return
	}
	start := time.Now()
	err := m.withSession(ctx, e, func(sess *mcp.ClientSession) error {
		_, err := m.toolsOf(ctx, e, sess)
		return err
	})
	ms := time.Since(start).Milliseconds()
	if err != nil {
		m.log().Warn("прогрев: сервер не поднялся", "server", name, "ms", ms, "err", err)
		m.warmMu.Lock()
		m.warm.Failed = append(m.warm.Failed, name)
		m.warm.Ms = time.Since(m.warmAt).Milliseconds()
		m.warmMu.Unlock()
		m.writeStatus()
		return
	}
	m.log().Info("прогрев: сервер поднят", "server", name, "ms", ms)
	m.warmMu.Lock()
	m.warm.Done++
	m.warm.Ms = time.Since(m.warmAt).Milliseconds()
	m.warmMu.Unlock()
	m.writeStatus()
}

// warmReload читает каталоги серверов, добавленных или перезапущенных reload-ом:
// без кэша счётчик схемы их не видит, и панель показывала бы старое число, пока
// клиент не вызовет list_commands. Статус прогрева не трогает: это не первый
// контакт клиента, и m.warmAt здесь нулевой.
func (m *Manager) warmReload(names []string) {
	ctx, cancel := context.WithTimeout(m.ctx, prewarmBudget)
	defer cancel()
	for _, name := range names {
		e := m.find(name)
		if e == nil || !usable(e.server()) {
			continue
		}
		err := m.withSession(ctx, e, func(sess *mcp.ClientSession) error {
			_, err := m.toolsOf(ctx, e, sess)
			return err
		})
		if err != nil {
			m.log().Warn("прогрев после reload: сервер не поднялся", "server", name, "err", err)
		}
	}
}

// prewarmVectors читает кэш векторов каталога, а если файла нет — считает их в
// фоне: первый search_tools тогда не платит за весь каталог. Отпечаток считается
// по каталогу без профиля ключа; поиск с профилем пересчитает свой.
func (m *Manager) prewarmVectors(ctx context.Context) {
	sc := m.config().Search
	if !searchWarmable(sc) {
		return
	}
	m.warmMu.Lock()
	m.vectors = "warming"
	m.warmMu.Unlock()
	m.writeStatus()

	catalog := m.prewarmCatalog(ctx)
	if len(catalog) == 0 {
		m.warmMu.Lock()
		m.vectors = "off"
		m.warmMu.Unlock()
		return
	}
	keys := make([]string, len(catalog))
	texts := make([]string, len(catalog))
	for i, doc := range catalog {
		keys[i] = doc.server + "/" + doc.tool.Name
		texts[i] = docText(doc.server, doc.tool)
	}
	fp := denseFingerprint(sc, catalog)
	m.warmMu.Lock()
	m.warmWant = fp
	m.warmMu.Unlock()

	c := &m.searchVecs
	c.mu.Lock()
	if c.fingerprint == fp && c.docs != nil {
		c.mu.Unlock()
		m.vectorsReady()
		return
	}
	if cached, ok := loadVectors(sc.VectorCache, fp, len(keys)); ok {
		c.docs, c.fingerprint = cached, fp
		c.mu.Unlock()
		m.vectorsReady()
		return
	}
	// Тот же отпечаток уже греет search_tools — второй раз не считаем.
	if c.warming != fp {
		c.warming = fp
		go m.warmCatalogVectors(fp, sc, keys, texts)
	}
	c.mu.Unlock()
}

// prewarmCatalog собирает каталог всех включённых серверов — ключи и тексты
// векторов те же, что у search_tools.
func (m *Manager) prewarmCatalog(ctx context.Context) []catalogDoc {
	var mu sync.Mutex
	var out []catalogDoc
	var wg sync.WaitGroup
	sem := make(chan struct{}, prewarmWorkers)
	for _, e := range m.allEntries() {
		name := e.server().Name
		if !usable(e.server()) {
			continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			tools, err := m.serverTools(ctx, name)
			if err != nil {
				return
			}
			docs := make([]catalogDoc, 0, len(tools))
			for _, tool := range tools {
				docs = append(docs, catalogDoc{server: name, tool: tool})
			}
			mu.Lock()
			out = append(out, docs...)
			mu.Unlock()
		}()
	}
	wg.Wait()
	return out
}

func (m *Manager) vectorsReady() {
	m.warmMu.Lock()
	m.vectors = "ready"
	m.warmWant = ""
	m.warmMu.Unlock()
}

// refreshVectors переводит "warming" в "ready" или "off": warmCatalogVectors кладёт
// кэш в embCache, ничего не зная про статус, и узнать об этом можно только
// посмотрев на кэш.
func (m *Manager) refreshVectors() {
	m.warmMu.Lock()
	want := m.warmWant
	m.warmMu.Unlock()
	if want == "" {
		return
	}
	c := &m.searchVecs
	c.mu.Lock()
	ready := c.fingerprint == want && c.docs != nil
	failed := c.errFP == want && c.warming == ""
	err := c.lastErr
	c.mu.Unlock()
	if !ready && !failed {
		return
	}
	m.warmMu.Lock()
	m.warmWant = ""
	if ready {
		m.vectors = "ready"
	} else {
		m.vectors = "off"
	}
	m.warmMu.Unlock()
	if failed {
		m.log().Warn("прогрев векторов не удался: слой посчитает их на первом поиске", "err", err)
	}
}

// reapIdle гасит серверы, простоявшие без вызовов дольше idle_timeout, и
// возвращает, сколько погасил. Занятый сервер не гасится никогда: под ним идёт
// вызов, и закрыть сессию значило бы оборвать ответ. Сервер, выключенный
// правкой набора, гасится сразу: иначе его процесс живёт до рестарта набора.
func (m *Manager) reapIdle() int {
	timeout := m.config().IdleTimeoutDuration()
	now := time.Now()
	n, live, idleOut := 0, 0, 0
	for _, e := range m.allEntries() {
		if !usable(e.server()) {
			if idle, ok := e.unloadIfIdle(now, 0); ok {
				m.log().Info("простой: сервер выключен, сессия закрыта",
					"server", e.server().Name, "idle", idle.Round(time.Second).String())
				n++
			}
			continue
		}
		live++
		if timeout <= 0 {
			continue
		}
		if idle, ok := e.unloadIfIdle(now, timeout); ok {
			m.log().Info("простой: сервер выгружен, следующий вызов поднимет его заново",
				"server", e.server().Name, "idle", idle.Round(time.Second).String())
			n++
			idleOut++
		}
	}
	// Перевзвод — только когда погас последний сервер набора. Клиент, работающий
	// с одним сервером, не должен заставлять поднимать остальные на каждом
	// idle_timeout: иначе выгрузка и прогрев ходят по кругу.
	//
	// Считаем живые сессии, а не записи конфига: серверы гаснут поочерёдно (свой
	// lastUsed у каждого), и сервер, не поднявшийся при прогреве, сессии не
	// имеет вовсе — по конфигу такой набор не «стих» бы никогда.
	if idleOut > 0 && live > 0 && !m.liveSessions() {
		m.warmMu.Lock()
		// Пока проход идёт, взводить нечего: он либо поднимает серверы, либо
		// сам сбросит метку в конце, если не поднял ни одного.
		if !m.warm.Running {
			m.warmRun = false
		}
		m.warmMu.Unlock()
	}
	return n
}

// liveSessions сообщает, осталась ли хоть одна живая сессия набора.
func (m *Manager) liveSessions() bool {
	for _, e := range m.allEntries() {
		if e.conn.live() {
			return true
		}
	}
	return false
}

// writeStatus пишет файл статуса набора. Файла нет — писать некуда: набор без
// каталога данных (stdio, тесты) работает как раньше.
func (m *Manager) writeStatus() {
	if m.StatusFile == "" {
		return
	}
	m.statusMu.Lock()
	defer m.statusMu.Unlock()
	m.refreshVectors()
	m.warmMu.Lock()
	st := RuntimeStatus{
		Prewarm: &PrewarmStatus{
			Running: m.warm.Running,
			Done:    m.warm.Done,
			Failed:  append([]string{}, m.warm.Failed...),
			Ms:      m.warm.Ms,
		},
		Search: &SearchStatus{Vectors: m.vectors},
	}
	m.warmMu.Unlock()
	now := time.Now()
	for _, e := range m.allEntries() {
		st.Servers = append(st.Servers, e.status(now))
	}
	body, err := json.Marshal(st)
	if err != nil {
		m.log().Warn("статус набора не записан", "err", err)
		return
	}
	// Своё имя tmp-файла на каждую запись: в одном каталоге могут писать два
	// процесса (набор и stdio), и общий `<файл>.tmp` они бы затирали друг другу.
	f, err := os.CreateTemp(filepath.Dir(m.StatusFile), "runtime.status-*")
	if err != nil {
		m.log().Warn("статус набора не записан", "path", m.StatusFile, "err", err)
		return
	}
	tmp := f.Name()
	_, werr := f.Write(append(body, '\n'))
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		_ = os.Remove(tmp)
		m.log().Warn("статус набора не записан", "path", m.StatusFile, "err", werr)
		return
	}
	// Замена файла целиком: панель не должна прочитать половину.
	if err := os.Rename(tmp, m.StatusFile); err != nil {
		_ = os.Remove(tmp)
		m.log().Warn("статус набора не записан", "path", m.StatusFile, "err", err)
	}
}

// searchWarmable — есть ли что греть в плотном слое: без эндпоинта, модели и
// каталога кэша прогревать нечего.
func searchWarmable(sc *config.Search) bool {
	return sc != nil && sc.EmbeddingsEndpoint != "" && sc.EmbeddingsModel != "" && sc.VectorCache != ""
}
