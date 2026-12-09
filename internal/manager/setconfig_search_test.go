package manager

import (
	"testing"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/registry"
)

// Блок search реестра доходит до servers.json набора: старт и перезагрузка не
// выключают плотный слой и решающую модель. Пустой aliases при этом обязан
// остаться пустым массивом — им отключают встроенные алиасы.
func TestBuildSetConfigCarriesSearch(t *testing.T) {
	set := &registry.Set{
		ID: "main", Port: 9101, Token: "tok-active", Servers: []string{"a"},
		Search: &config.Search{
			EmbeddingsEndpoint: "http://e/v1",
			EmbeddingsModel:    "embed",
			RerankEndpoint:     "http://r/v1",
			RerankModel:        "decider",
			RerankKey:          "secret",
		},
	}
	servers := []registry.Server{{
		Name: "a", Enabled: true, Command: []string{"x"},
		Aliases: []string{},
	}}
	body, err := BuildSetConfig(set, servers, "0.0.0.0", nil, "")
	if err != nil {
		t.Fatalf("BuildSetConfig: %v", err)
	}
	dir := t.TempDir()
	path, err := WriteSetConfig(dir, set.ID, body)
	if err != nil {
		t.Fatalf("WriteSetConfig: %v", err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Search == nil {
		t.Fatal("набор не прочитал блок search")
	}
	if cfg.Search.EmbeddingsModel != "embed" || cfg.Search.RerankModel != "decider" || cfg.Search.RerankKey != "secret" {
		t.Fatalf("search искажён: %+v", cfg.Search)
	}
	if len(cfg.Servers) != 1 {
		t.Fatalf("серверов %d", len(cfg.Servers))
	}
	if aliases := cfg.Servers[0].Aliases; aliases == nil || len(aliases) != 0 {
		t.Fatalf("пустой aliases превратился в %#v: встроенные алиасы вернулись бы", aliases)
	}
}

// prewarm:false и idle_timeout:"0" доезжают из реестра в servers.json и
// читаются набором как выключенный прогрев и выключенная выгрузка.
func TestBuildSetConfigCarriesPrewarmAndIdleTimeout(t *testing.T) {
	off := false
	set := &registry.Set{
		ID: "cold", Port: 9101, Token: "tok-active", Servers: []string{"a"},
		Prewarm: &off, IdleTimeout: "0",
	}
	servers := []registry.Server{{Name: "a", Enabled: true, Command: []string{"x"}}}
	body, err := BuildSetConfig(set, servers, "0.0.0.0", nil, "")
	if err != nil {
		t.Fatalf("BuildSetConfig: %v", err)
	}
	dir := t.TempDir()
	path, err := WriteSetConfig(dir, set.ID, body)
	if err != nil {
		t.Fatalf("WriteSetConfig: %v", err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Prewarm == nil || *cfg.Prewarm {
		t.Fatalf("prewarm:false не доехал: %+v", cfg.Prewarm)
	}
	if cfg.WantsPrewarm() {
		t.Fatal("набор греется, хотя prewarm:false")
	}
	if cfg.IdleTimeout != "0" || cfg.IdleTimeoutDuration() != 0 {
		t.Fatalf("idle_timeout = %q / %s, ожидалось \"0\" и выключенная выгрузка", cfg.IdleTimeout, cfg.IdleTimeoutDuration())
	}
}

// Без полей — умолчания: прогрев включён (nil значит «греть»), простой 10m.
func TestBuildSetConfigDefaultsPrewarmAndIdleTimeout(t *testing.T) {
	set := &registry.Set{ID: "warm", Port: 9101, Token: "tok-active", Servers: []string{"a"}}
	servers := []registry.Server{{Name: "a", Enabled: true, Command: []string{"x"}}}
	body, err := BuildSetConfig(set, servers, "0.0.0.0", nil, "")
	if err != nil {
		t.Fatalf("BuildSetConfig: %v", err)
	}
	dir := t.TempDir()
	path, err := WriteSetConfig(dir, set.ID, body)
	if err != nil {
		t.Fatalf("WriteSetConfig: %v", err)
	}
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Prewarm != nil || !cfg.WantsPrewarm() {
		t.Fatalf("отсутствие prewarm не дало умолчание «греть»: %+v", cfg.Prewarm)
	}
	if cfg.IdleTimeout != "" || cfg.IdleTimeoutDuration() != config.DefaultIdleTimeout {
		t.Fatalf("пустой idle_timeout = %q / %s", cfg.IdleTimeout, cfg.IdleTimeoutDuration())
	}
}
