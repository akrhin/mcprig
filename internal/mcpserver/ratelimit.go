package mcpserver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/time/rate"

	"github.com/akrhin/mcprig/internal/config"
)

const (
	// bucketSweepEvery — как часто (в вызовах) убирать простаивающие корзины:
	// ключ включает пару (клиент, инструмент), и без уборки map растёт от
	// каждого выдуманного имени инструмента.
	bucketSweepEvery = 1024
	// bucketIdle — сколько корзина живёт без вызова.
	bucketIdle = 10 * time.Minute
	// maxBuckets — потолок карты: ключ строит клиент (имя инструмента в вызове),
	// и один поток уникальных имён иначе держал бы память до bucketIdle.
	// За потолком корзина не заводится: вытеснить чужую — отобрать квоту у
	// соседа, вытеснить свою — вернуть ей burst, который вызов уже потратил
	// (E-P2-22). Новые пары сверх потолка идут без счёта, пока уборка не
	// освободит место. shortcut: при полной карте новые пары не ограничиваются;
	// поднять maxBuckets лечит ёмкость, но не враждебное приколотьё карты; если
	// лимит станет границей безопасности — пересмотреть cap-поведение
	// (deny-at-cap или подквоты на идентичность).
	maxBuckets = 4096
)

// catalogRefreshEvery — как часто одна идентичность может сбрасывать каталог
// одного сервера. refresh стоит обхода апстрима, а внутри окна не даёт нового:
// это тормоз, а не граница безопасности.
const catalogRefreshEvery = 5 * time.Second

const (
	// refreshSweepEvery — каждые сколько записей выметать протухшие метки
	// refreshAt: ключ включает пару (клиент, сервер), и без уборки карта
	// росла бы всю жизнь процесса.
	refreshSweepEvery = 1024
	// maxRefreshMarks — потолок карты: сверх него уборка идёт на каждой
	// записи.
	maxRefreshMarks = 4096
)

// withRefreshDeferred marks an answer built on a cached catalog: the refresh
// was held back by the throttle, and the caller deserves to know why.
func withRefreshDeferred(res *mcp.CallToolResult, names []string) *mcp.CallToolResult {
	if res == nil || len(names) == 0 {
		return res
	}
	// Merge, not replace: the same answer may already carry _meta.chain.
	if res.Meta == nil {
		res.Meta = mcp.Meta{}
	}
	res.Meta["refreshDeferred"] = strings.Join(names, ", ") + ": обновление каталога не чаще раза в " + catalogRefreshEvery.String()
	return res
}

// mayRefresh reports whether this identity may drop the server's cache now, and
// remembers the attempt.
func (m *Manager) mayRefresh(ctx context.Context, server string) bool {
	// Та же идентичность, что у лимитов: отпечаток ключа, а у открытого набора
	// адрес — иначе у всех клиентов набора ключ пустой и один общий.
	key := identityOf(ctx) + "\x00" + server
	m.refreshMu.Lock()
	defer m.refreshMu.Unlock()
	if m.refreshAt == nil {
		m.refreshAt = make(map[string]time.Time, 2)
	}
	now := time.Now()
	if last, ok := m.refreshAt[key]; ok && now.Sub(last) < catalogRefreshEvery {
		return false
	}
	m.refreshAt[key] = now
	// Метка старше catalogRefreshEvery уже ничего не подавляет, поэтому
	// протухшие записи выметаются, а не висят до конца процесса.
	m.refreshSweeps++
	if m.refreshSweeps%refreshSweepEvery == 0 || len(m.refreshAt) >= maxRefreshMarks {
		m.sweepRefresh(now)
	}
	return true
}

// sweepRefresh drops marks too old to suppress anything. Runs under refreshMu.
func (m *Manager) sweepRefresh(now time.Time) {
	for key, at := range m.refreshAt {
		if now.Sub(at) >= catalogRefreshEvery {
			delete(m.refreshAt, key)
		}
	}
}

// refreshCatalogs drops the named servers' cached catalogs, honouring the
// throttle, and returns the names the throttle held back. Only the requested
// servers: refreshing one must not empty the others' cache, which the
// quarantine compares against.
func (m *Manager) refreshCatalogs(ctx context.Context, wanted bool, names []string) []string {
	if !wanted {
		return nil
	}
	var deferred []string
	for _, name := range names {
		// Явный refresh отменяет доверие к снимку поиска: сбрасываем и
		// вложенные пути под ним, даже если в m.find записи нет.
		m.invalidateSearchCatalog(name)
		e := m.find(name)
		if e == nil {
			continue
		}
		if m.mayRefresh(ctx, name) {
			_ = m.storeTools(ctx, e, nil)
			continue
		}
		deferred = append(deferred, name)
	}
	return deferred
}

// bucket — token bucket одной пары (клиент, server/tool) и метка последнего
// использования для уборки.
type bucket struct {
	lim  *rate.Limiter
	used time.Time
}

// bucketKey hashes the identity with the pair: the tool name comes from the
// caller, so a raw string would park a megabyte-long key per invented name.
func bucketKey(ident, server, tool string) string {
	sum := sha256.Sum256([]byte(ident + "\x00" + server + "/" + tool))
	return hex.EncodeToString(sum[:8])
}

// rateLimits держит корзины набора. nil-значение (блока нет или он нулевой) —
// лимита нет, и никакого состояния не заводится.
type rateLimits struct {
	cfg     *config.RateLimit
	mu      sync.Mutex
	buckets map[string]*bucket
	calls   int
}

func newRateLimits(cfg *config.RateLimit) *rateLimits {
	if cfg.Empty() {
		return nil
	}
	return &rateLimits{cfg: cfg, buckets: make(map[string]*bucket, 4)}
}

// limitsFor picks a bucket's limit: perTool overrides the set-wide value, and a
// zero value on either level means that pair is unlimited.
func (l *rateLimits) limitsFor(server, tool string) (perMinute, burst int) {
	if t, ok := l.cfg.PerTool[server+"/"+tool]; ok {
		return t.PerMinute, t.Burst
	}
	return l.cfg.PerMinute, l.cfg.Burst
}

// allow takes one token for (ident, server/tool). A refused call comes back
// with the delay the same token bucket expects the caller to wait.
func (l *rateLimits) allow(ident, server, tool string) (ok bool, perMinute int, retry time.Duration) {
	perMinute, burst := l.limitsFor(server, tool)
	if perMinute <= 0 {
		return true, 0, 0
	}
	if burst <= 0 {
		burst = perMinute
	}
	key := bucketKey(ident, server, tool)
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	b := l.buckets[key]
	if b == nil {
		if len(l.buckets) >= maxBuckets {
			l.sweep(now)
			if len(l.buckets) >= maxBuckets {
				// Полная карта: не вытесняем никого — см. maxBuckets.
				return true, perMinute, 0
			}
		}
		b = &bucket{lim: rate.NewLimiter(rate.Limit(float64(perMinute)/60), burst)}
		l.buckets[key] = b
	}
	b.used = now
	res := b.lim.Reserve()
	delay := res.Delay()
	if delay > 0 {
		// Отвергнутый вызов не тратит токен: иначе отказ отнимал бы право
		// на следующий вызов у того, кому этот отказ выдан.
		res.Cancel()
	}
	l.calls++
	if l.calls%bucketSweepEvery == 0 {
		l.sweep(now)
	}
	return delay <= 0, perMinute, delay
}

// sweep drops buckets idle for bucketIdle. It runs inline under l.mu every
// bucketSweepEvery calls: no goroutine to stop with the Manager.
func (l *rateLimits) sweep(now time.Time) {
	for key, b := range l.buckets {
		if now.Sub(b.used) > bucketIdle {
			delete(l.buckets, key)
		}
	}
}
