package manager

import (
	"slices"
	"strings"
	"sync"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/oauth"
	"github.com/akrhin/mcprig/internal/registry"
)

// panelServerSecrets — инвентарь секретов сервера для маскировки в ответах
// панели: раскрытые env/headers/refSecrets плюс OAuth clientSecret и текущие
// AccessToken/RefreshToken хранилища того набора, чьё хранилище возьмёт
// connectorForServer. ClientSecret маскируется всегда (как в mcpserver), а
// токены хранилища не читаются при OAuth.Disabled и пустом/отсутствующем
// хранилище.
func panelServerSecrets(expanded *config.Server, dataDir string, sets []*registry.Set) []string {
	if expanded == nil {
		return nil
	}
	out := append([]string(nil), expanded.Secrets()...)
	disabled := expanded.OAuth != nil && expanded.OAuth.Disabled
	add := func(v string) {
		v = strings.TrimSpace(v)
		if v != "" {
			out = append(out, v)
		}
	}
	if expanded.OAuth != nil {
		add(expanded.OAuth.ClientSecret)
	}
	if !disabled && expanded.URL != "" {
		if store := oauthStoreForServer(dataDir, sets, expanded); store != nil {
			if tok, ok := store.Load(oauth.Key(expanded.Name, expanded.URL)); ok && tok != nil {
				add(tok.AccessToken)
				add(tok.RefreshToken)
			}
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// panelSecretInventory — динамический инвентарь на время probe/browse: хранит
// все прошлые поколения секретов и при каждом обращении добавляет свежие из
// хранилища. Обновлённый connector'ом токен (T1→T2) попадает в маску до того,
// как его повторит ошибка или ответ апстрима.
type panelSecretInventory struct {
	expanded *config.Server
	dataDir  string
	sets     []*registry.Set

	mu      sync.Mutex
	seen    []string
	seenSet map[string]bool
}

// readPanelSecrets — шов для теста числа снимков инвентаря; боевой путь —
// panelServerSecrets.
var readPanelSecrets = panelServerSecrets

func newPanelSecretInventory(expanded *config.Server, dataDir string, sets []*registry.Set) *panelSecretInventory {
	inv := &panelSecretInventory{expanded: expanded, dataDir: dataDir, sets: sets, seenSet: map[string]bool{}}
	// Предподключенческое поколение токенов (T1) фиксируется сразу: connector
	// или параллельный процесс может обновить/очистить oauth.json до scrub.
	inv.mu.Lock()
	inv.addLocked(readPanelSecrets(expanded, dataDir, sets))
	inv.mu.Unlock()
	return inv
}

func (inv *panelSecretInventory) addLocked(fresh []string) {
	for _, v := range fresh {
		if !inv.seenSet[v] {
			inv.seenSet[v] = true
			inv.seen = append(inv.seen, v)
		}
	}
}

// secrets отдаёт объединение прежних и текущих секретов сервера.
func (inv *panelSecretInventory) secrets() []string {
	if inv == nil {
		return nil
	}
	fresh := readPanelSecrets(inv.expanded, inv.dataDir, inv.sets)
	inv.mu.Lock()
	defer inv.mu.Unlock()
	inv.addLocked(fresh)
	return append([]string(nil), inv.seen...)
}

// scrub маскирует текст свежим снимком инвентаря.
func (inv *panelSecretInventory) scrub(text string) string {
	return config.ScrubSecrets(text, inv.secrets())
}
