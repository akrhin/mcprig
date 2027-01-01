package mcpserver

import (
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

// 4.3: storing a fresh catalog snapshot prunes expired entries so reload-unique
// names (e.g. with generation numbers) cannot grow searchCat without bound.
func TestP6StoreSearchCatalogPrunesExpired(t *testing.T) {
	m := New(&config.Config{Servers: []*config.Server{stdio("alpha")}}, "test", nil)
	defer m.Close()
	e := m.find("alpha")
	now := time.Now()
	m.searchCatMu.Lock()
	m.searchCat = map[string]searchCatEntry{
		"gone1": {at: now.Add(-searchCatalogCacheTTL - time.Second)},
		"gone2": {at: now.Add(-2 * searchCatalogCacheTTL)},
		"fresh": {at: now.Add(-searchCatalogCacheTTL + time.Minute)},
	}
	for i := 0; i < 50; i++ {
		m.searchCat["reload-unique-"+string(rune('a'+i%26))] = searchCatEntry{at: now.Add(-searchCatalogCacheTTL - time.Minute)}
	}
	m.searchCatMu.Unlock()

	m.storeSearchCatalog("alpha", []*mcp.Tool{{Name: "echo"}}, "", e)

	m.searchCatMu.Lock()
	defer m.searchCatMu.Unlock()
	if _, ok := m.searchCat["gone1"]; ok {
		t.Fatal("expired gone1 not pruned")
	}
	if _, ok := m.searchCat["gone2"]; ok {
		t.Fatal("expired gone2 not pruned")
	}
	if _, ok := m.searchCat["fresh"]; !ok {
		t.Fatal("fresh entry was pruned")
	}
	if _, ok := m.searchCat["alpha"]; !ok {
		t.Fatal("new entry missing")
	}
	if len(m.searchCat) != 2 {
		t.Fatalf("searchCat len = %d, want 2 (fresh + alpha); expired entries remain", len(m.searchCat))
	}
}
