package mcpserver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io/fs"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

// searchCatalogCacheTTL ограничивает жизнь снимка каталога: сервер без
// tools.list_changed не должен отдавать устаревшие аннотации и описания вечно.
const searchCatalogCacheTTL = 15 * time.Minute

// searchCorpusBuilds считает фактические построения BM25-корпуса: тест
// параллельных поисков сверяет, что один отпечаток строит корпус один раз.
var searchCorpusBuilds atomic.Int64

type searchCatEntry struct {
	tools []*mcp.Tool
	at    time.Time
	// serverText — серверная строка вложенного пути: без неё снимок
	// выгруженного ребёнка нельзя пересобрать в те же документы.
	serverText string
	// owner и srvCfg привязывают снимок к живому *entry и его конфигурации:
	// Reload с новой записью или новым *config.Server делает снимок чужим.
	owner  *entry
	srvCfg *config.Server
}

type searchCorpusEntry struct {
	fingerprint string
	corpus      *bm25Corpus
}

func writeSearchHashField(h hash.Hash, s string) {
	fmt.Fprintf(h, "%d:", len(s))
	h.Write([]byte(s))
}

func (m *Manager) storeSearchCatalog(name string, tools []*mcp.Tool, serverText string, e *entry) {
	srvCfg := e.server()
	m.searchCatMu.Lock()
	if m.searchCat == nil {
		m.searchCat = make(map[string]searchCatEntry)
	}
	// Просроченные снимки чужих имён (Reload с новыми именами путей) не ждут
	// своего чтения: иначе карта растёт с каждой перезагрузкой набора.
	now := time.Now()
	for key, entry := range m.searchCat {
		if now.Sub(entry.at) >= searchCatalogCacheTTL {
			delete(m.searchCat, key)
		}
	}
	m.searchCat[name] = searchCatEntry{
		tools:      tools,
		at:         now,
		serverText: serverText,
		owner:      e,
		srvCfg:     srvCfg,
	}
	m.searchCatMu.Unlock()
}

// cachedSearchCatalog — сырой снимок без проверки владельца и срока: для
// диагностики; поиск читает через cachedSearchCatalogFor.
func (m *Manager) cachedSearchCatalog(name string) (searchCatEntry, bool) {
	m.searchCatMu.Lock()
	defer m.searchCatMu.Unlock()
	entry, ok := m.searchCat[name]
	return entry, ok
}

// cachedSearchCatalogFor отдаёт снимок, только пока он снят с того же *entry и
// той же конфигурации сервера и не старше searchCatalogCacheTTL; чужой или
// просроченный снимок удаляется, и поиск идёт живым путём.
func (m *Manager) cachedSearchCatalogFor(name string, e *entry) (searchCatEntry, bool) {
	// e.server() — атомарное чтение: до захвата searchCatMu, без m.mu внутри.
	srvNow := e.server()
	now := time.Now()
	m.searchCatMu.Lock()
	defer m.searchCatMu.Unlock()
	entry, ok := m.searchCat[name]
	if !ok {
		return searchCatEntry{}, false
	}
	if entry.owner != e || entry.srvCfg != srvNow || now.Sub(entry.at) >= searchCatalogCacheTTL {
		delete(m.searchCat, name)
		return searchCatEntry{}, false
	}
	return entry, true
}

// invalidateSearchCatalog сбрасывает снимок сервера и вложенных путей под ним:
// list_changed меняет сырой каталог, а поиск не должен отдавать старый набор.
func (m *Manager) invalidateSearchCatalog(name string) {
	prefix := name + "/"
	m.searchCatMu.Lock()
	delete(m.searchCat, name)
	for key := range m.searchCat {
		if strings.HasPrefix(key, prefix) {
			delete(m.searchCat, key)
		}
	}
	m.searchCatMu.Unlock()
}

// searchCatalogFor берёт сырой каталог локального сервера: живой кэш записи
// обновляет поисковый снимок, выгруженный по простою сервер отвечает из
// снимка без диала, сорванная сессия перечитывается как раньше.
func (m *Manager) searchCatalogFor(ctx context.Context, name string, e *entry) ([]*mcp.Tool, error) {
	if cached := e.cachedTools(); cached != nil {
		// TTL снимка стережёт только выгруженный сервер (cachedSearchCatalogFor):
		// у живого свежесть держат list_changed/refresh/reload, живой кэш не
		// протухает по возрасту, и пересохранение снимка с новым at не дает
		// ничего, кроме записи под замком на каждый поиск.
		tools, err := m.serverTools(ctx, name)
		if err != nil {
			return nil, err
		}
		if ctx.Err() == nil {
			m.storeSearchCatalog(name, tools, "", e)
		}
		return tools, nil
	}
	if e.wasUnloaded() {
		if entry, ok := m.cachedSearchCatalogFor(name, e); ok {
			return entry.tools, nil
		}
	}
	tools, err := m.serverTools(ctx, name)
	if err != nil {
		return nil, err
	}
	if ctx.Err() == nil {
		m.storeSearchCatalog(name, tools, "", e)
	}
	return tools, nil
}

func nestedToolsFromCommands(cmds []commandInfo) []*mcp.Tool {
	tools := make([]*mcp.Tool, 0, len(cmds))
	for _, cmd := range cmds {
		name := cmd.Name
		if name == "" {
			name = cmd.Command
		}
		if name == "" || metaToolNames[name] {
			continue
		}
		tools = append(tools, &mcp.Tool{Name: name, Description: cmd.Description, Annotations: cmd.Annotations})
	}
	return tools
}

func nestedDocsFromTools(path, serverText string, tools []*mcp.Tool) []catalogDoc {
	docs := make([]catalogDoc, 0, len(tools))
	for _, tool := range tools {
		docs = append(docs, nestedCatalogDoc(path, tool, serverText))
	}
	return docs
}

func sortCatalogDocs(docs []catalogDoc) {
	sort.SliceStable(docs, func(i, j int) bool {
		a, b := docs[i], docs[j]
		if a.server != b.server {
			return a.server < b.server
		}
		an, bn := "", ""
		if a.tool != nil {
			an = a.tool.Name
		}
		if b.tool != nil {
			bn = b.tool.Name
		}
		if an != bn {
			return an < bn
		}
		ad, bd := "", ""
		if a.tool != nil {
			ad = a.tool.Description
		}
		if b.tool != nil {
			bd = b.tool.Description
		}
		return ad < bd
	})
}

func searchCorpusFingerprint(catalog []catalogDoc, aliasOf map[string]string) string {
	h := sha256.New()
	fmt.Fprintf(h, "bm25f1\n%d\n", len(catalog))
	for _, doc := range catalog {
		name, desc := "", ""
		var ann []byte
		if doc.tool != nil {
			name = doc.tool.Name
			desc = doc.tool.Description
			ann, _ = json.Marshal(doc.tool.Annotations)
		}
		writeSearchHashField(h, doc.server)
		writeSearchHashField(h, name)
		writeSearchHashField(h, desc)
		writeSearchHashField(h, aliasOf[doc.server])
		writeSearchHashField(h, string(ann))
		// Производные поля индекса входят в отпечаток: серверная строка
		// вложенного ребёнка не лежит в aliasOf, а её слова меняют скор.
		writeSearchHashField(h, strings.Join(doc.nameTokens, "\x00"))
		writeSearchHashField(h, strings.Join(doc.descTokens, "\x00"))
		writeSearchHashField(h, strings.Join(doc.serverTokens, "\x00"))
	}
	return hex.EncodeToString(h.Sum(nil))
}

// searchBM25Corpus отдаёт корпус под отпечаток из одного слота: построение
// идёт под замком, скоринг — уже по локальному неизменяемому указателю.
func (m *Manager) searchBM25Corpus(fingerprint string, catalog []catalogDoc) *bm25Corpus {
	m.searchCorpusMu.Lock()
	if m.searchCorpus.corpus != nil && m.searchCorpus.fingerprint == fingerprint {
		corpus := m.searchCorpus.corpus
		m.searchCorpusMu.Unlock()
		return corpus
	}
	corpus := newBM25Corpus(catalog)
	m.searchCorpus = searchCorpusEntry{fingerprint: fingerprint, corpus: corpus}
	m.searchCorpusMu.Unlock()
	return corpus
}

// markSearchChanged помечает финальные хиты, чей сырой дескриптор разошёлся с
// одобренным в карантине; запись не мутируется, а маска скраба на сравнение
// не влияет. Вложенные хиты не помечаются: их стаб без схем не с чем сверять.
func (m *Manager) markSearchChanged(hits []searchHit) {
	if m.LockPath == "" || len(hits) == 0 {
		return
	}
	lock, err := m.lockFile()
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return
		}
		m.log().Warn("карантин: tools.lock.json не прочитан — все хиты поиска помечены изменившимися",
			"path", m.LockPath, "err", err)
		for i := range hits {
			hits[i].Changed = true
		}
		return
	}
	for i := range hits {
		if hits[i].lockKey == "" {
			continue
		}
		if entry, ok := lock.Tools[hits[i].lockKey]; ok && entry.Hash != hits[i].lockHash {
			hits[i].Changed = true
		}
	}
}
