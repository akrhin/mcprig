// Package registry owns the manager's persistent state: downstream servers,
// sets (one lazy-mcp instance each), their access keys and the port allocator.
// The format is registry.json from the TS reference, with the defects fixed:
// ports stay inside 9100–9199, tokens never leave through PublicSet, env and
// headers accept strings only, and writes are atomic.
package registry

import (
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/akrhin/mcprig/internal/config"
)

const (
	// RegistryFile is the registry file name inside the data directory.
	RegistryFile = "registry.json"
	// FirstPort and LastPort bound the published set ports.
	FirstPort = 9100
	LastPort  = 9199
	// LegacyKeyID is the id of the key back-filled from the old `token` field.
	LegacyKeyID = "legacy"
	// testPortBaseEnv shifts the range for tests. Пишущие/слушающие тесты
	// (manager, e2e) задают базу 9200: 9100–9199 на машине разработчика занят
	// живым стендом, и общий диапазон давал гонку «порт занят» между
	// выделением и стартом набора. Продовый бинарь переменную не выставляет.
	testPortBaseEnv = "MCPRIG_TEST_PORT_BASE"
)

// PortRange returns the set port bounds: the published 9100–9199 unless
// MCPRIG_TEST_PORT_BASE moves them (base..base+99). Кривое значение не
// расширяет диапазон молча — остаётся продовый.
func PortRange() (first, last int) {
	if raw := os.Getenv(testPortBaseEnv); raw != "" {
		if base, err := strconv.Atoi(raw); err == nil && base > 0 && base+99 <= 65535 {
			return base, base + 99
		}
	}
	return FirstPort, LastPort
}

// Server is one registry entry: exactly the shape lazy-mcp accepts in
// servers.json.
type Server = *config.Server

// Key is one access key of a set. A set serves every key with an empty
// RevokedAt; the rest is revocation history. Revoking sets RevokedAt and leaves
// the token in place, so the history still knows which key it was.
type Key struct {
	ID        string `json:"id"`
	Token     string `json:"token"`
	CreatedAt string `json:"createdAt"`
	RevokedAt string `json:"revokedAt,omitempty"`
	// Label — подпись ключа: её видит владелец в панели, а набор — в метке
	// клиента статистики. Note — прежнее имя того же поля в registry.json.
	Label string `json:"label,omitempty"`
	Note  string `json:"note,omitempty"`
	// Profile — имя профиля набора (Set.Profiles), который сужает права этого
	// ключа. Пусто — ключ ограничен только permissions.
	Profile string `json:"profile,omitempty"`
}

// Notify — куда набор шлёт события своей поломки. Один адрес на набор:
// события падения относятся ко всему процессу, а не к отдельному серверу.
type Notify struct {
	Webhook string `json:"webhook,omitempty"`
}

// Check возвращает описание дефекта; пустая строка — блок годен. Пустой
// адрес значит «уведомлений нет» и дефектом не считается.
func (n *Notify) Check() string {
	if n == nil || strings.TrimSpace(n.Webhook) == "" {
		return ""
	}
	u, err := url.Parse(strings.TrimSpace(n.Webhook))
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "notify.webhook: нужен адрес http:// или https:// с хостом"
	}
	return ""
}

// Set is a named group of servers deployed as its own lazy-mcp instance.
// Token mirrors the primary (first active) key; the rest of the keys are
// served too. It is never sent to a client as is.
type Set struct {
	// Instance — идентификатор экземпляра записи в памяти: пересоздание набора с
	// тем же id получает новый номер, чтобы запоздавшие запросы не трогали чужой
	// набор. В registry.json не пишется.
	Instance    uint64   `json:"-"`
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Servers     []string `json:"servers"`
	Port        int      `json:"port"`
	Keys        []Key    `json:"keys"`
	Token       string   `json:"token"`
	// ServiceToken — секрет набора, которым панель доказывает служебный вызов
	// своего /stats. Живёт отдельно от ключей: переживает их выдачу и отзыв.
	ServiceToken string `json:"serviceToken,omitempty"`
	Autostart    bool   `json:"autostart,omitempty"`
	// Resume — поднимать набор при старте сервиса, если он работал в момент
	// остановки. Autostart главнее: autostart=true стартует всегда.
	Resume bool `json:"resume,omitempty"`
	// LastState — "running" или "stopped" на момент остановки менеджера. Пишет
	// только менеджер; пусто — состояние неизвестно (реестр до 0.9.4).
	LastState string  `json:"lastState,omitempty"`
	Open      bool    `json:"open,omitempty"`
	Notify    *Notify `json:"notify,omitempty"`
	// RateLimit — лимит частоты вызовов набора; нет поля или ноль — без него.
	RateLimit *config.RateLimit `json:"rateLimit,omitempty"`
	// Profiles — профили инструментов, на которые ссылаются ключи набора.
	// Профиль сужает permissions и не может их расширить.
	Profiles map[string]*config.Profile `json:"profiles,omitempty"`
	// Search — блок слоя поиска; тот же, что в servers.json набора, иначе
	// пересборка конфига теряла бы эмбеддинги и решающую модель.
	Search *config.Search `json:"search,omitempty"`
	// Skills — свои скиллы набора из каталога данных; nil — только встроенные.
	Skills *config.Skills `json:"skills,omitempty"`
	// Prewarm — греть серверы набора по первому контакту клиента; нет поля —
	// включено.
	Prewarm *bool `json:"prewarm,omitempty"`
	// IdleTimeout — сколько сервер живёт без вызовов (Go duration, "0" —
	// выгрузка выключена); пусто — умолчание набора.
	IdleTimeout string `json:"idle_timeout,omitempty"`
}

// Data is registry.json.
type Data struct {
	Version  int      `json:"version"`
	Servers  []Server `json:"servers"`
	Sets     []*Set   `json:"sets"`
	NextPort int      `json:"nextPort"`
}

// CanServe reports whether a set may be started: it has an active key or is
// explicitly open. A set with no key and not open must never run.
func CanServe(set *Set) bool {
	return set != nil && (set.Open || activeToken(set.Keys) != "")
}

// PublicKey is a key as a client may see it: no token.
type PublicKey struct {
	ID        string `json:"id"`
	CreatedAt string `json:"createdAt"`
	RevokedAt string `json:"revokedAt,omitempty"`
	Label     string `json:"label,omitempty"`
	// Note — только совместимость: повторяет Label для клиентов, написанных до
	// переименования поля. Новый код читает Label.
	Note    string `json:"note,omitempty"`
	Profile string `json:"profile,omitempty"`
}

// PublicSetEntry is the client-facing view of a set: no raw token, only the
// active key's 8-character prefix.
type PublicSetEntry struct {
	ID          string      `json:"id"`
	Name        string      `json:"name"`
	Description string      `json:"description,omitempty"`
	Servers     []string    `json:"servers"`
	Port        int         `json:"port"`
	Keys        []PublicKey `json:"keys"`
	KeyPrefix   string      `json:"keyPrefix"`
	Autostart   bool        `json:"autostart,omitempty"`
	Resume      bool        `json:"resume,omitempty"`
	Open        bool        `json:"open,omitempty"`
	// Profiles — имена профилей набора по алфавиту: панель предлагает их при
	// выдаче ключа, не читая правила.
	Profiles []string `json:"profiles,omitempty"`
	// Search — слой поиска набора как его видит клиент: rerank_key под маской,
	// как токен ключа, — секрет и здесь не уходит наружу.
	Search *config.Search `json:"search,omitempty"`
	// Skills — блок своих скиллов: enabled/dir для панели. Панель по нему
	// показывает тумблер и список; сами байты скиллов наружу не идут.
	Skills *config.Skills `json:"skills,omitempty"`
	// Prewarm — греется ли набор по первому контакту клиента.
	Prewarm bool `json:"prewarm"`
	// IdleTimeout — предел простоя сервера как он действует: пусто — 10m.
	IdleTimeout string `json:"idle_timeout,omitempty"`
}
