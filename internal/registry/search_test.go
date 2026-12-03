package registry

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Блок search хранится в реестре так же, как notify: перезапуск набора не
// теряет эмбеддинги и решающую модель, а rerank_key наружу не уходит.
func TestSetSearchSurvivesStoreAndIsMasked(t *testing.T) {
	dir := t.TempDir()
	store := openStore(t, dir)
	addServer(t, store, `{"name":"fs","command":["npx","x"]}`)

	// Поля нет — блока нет: встроенный порядок поиска.
	set, err := store.AddSet(json.RawMessage(`{"name":"plain","servers":["fs"]}`))
	if err != nil {
		t.Fatalf("AddSet без search: %v", err)
	}
	if set.Search != nil {
		t.Fatalf("без поля появился блок: %+v", set.Search)
	}

	// Пустой объект — тоже «настройки нет»: пустая форма панели не должна
	// выглядеть как настроенный слой.
	set, err = store.AddSet(json.RawMessage(`{"name":"empty","servers":["fs"],"search":{}}`))
	if err != nil {
		t.Fatalf("AddSet с пустым search: %v", err)
	}
	if set.Search != nil {
		t.Fatalf("пустой объект сохранён как блок: %+v", set.Search)
	}

	// Объект сохраняется целиком, включая ключ.
	body := `{"name":"dense","servers":["fs"],"search":{"embeddings_endpoint":"http://e/v1","embeddings_model":"m","rerank_endpoint":"http://r/v1","rerank_model":"d","rerank_key":"secret"}}`
	set, err = store.AddSet(json.RawMessage(body))
	if err != nil {
		t.Fatalf("AddSet с search: %v", err)
	}
	if set.Search == nil || set.Search.EmbeddingsModel != "m" || set.Search.RerankModel != "d" || set.Search.RerankKey != "secret" {
		t.Fatalf("search не сохранён: %+v", set.Search)
	}

	// Блок лежит в registry.json, а не только в памяти: его читает сборка
	// servers.json после перезагрузки панели.
	raw, err := os.ReadFile(filepath.Join(dir, "registry.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"search"`, `"embeddings_model": "m"`, `"rerank_key": "secret"`} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("registry.json без %s: %s", want, raw)
		}
	}

	// Публичный вид маскирует ключ, как токен: панель видит, что ключ задан.
	pub := PublicSet(store.Set("dense"))
	if pub.Search == nil || pub.Search.RerankKey != "***" {
		t.Fatalf("rerank_key не под маской: %+v", pub.Search)
	}
	if pub.Search.EmbeddingsModel != "m" {
		t.Fatalf("маска съела остальные поля: %+v", pub.Search)
	}

	// null снимает блок, а пропуск поля его не трогает.
	if _, err = store.UpdateSet("dense", json.RawMessage(`{"description":"правка"}`)); err != nil {
		t.Fatalf("UpdateSet без search: %v", err)
	}
	if s := store.Set("dense"); s.Search == nil || s.Search.RerankKey != "secret" {
		t.Fatalf("пропуск поля снял search: %+v", s.Search)
	}
	if _, err = store.UpdateSet("dense", json.RawMessage(`{"search":null}`)); err != nil {
		t.Fatalf("UpdateSet с null: %v", err)
	}
	if s := store.Set("dense"); s.Search != nil {
		t.Fatalf("null не снял блок: %+v", s.Search)
	}
}

// vector_cache — самостоятельное поле search: набор только с ним раньше терял
// весь блок, и кэш векторов молча не доезжал до servers.json.
func TestSetSearchVectorCacheAlone(t *testing.T) {
	dir := t.TempDir()
	store := openStore(t, dir)
	addServer(t, store, `{"name":"fs","command":["npx","x"]}`)

	set, err := store.AddSet(json.RawMessage(`{"name":"vec","servers":["fs"],"search":{"vector_cache":"/v"}}`))
	if err != nil {
		t.Fatalf("AddSet с vector_cache: %v", err)
	}
	if set.Search == nil || set.Search.VectorCache != "/v" {
		t.Fatalf("vector_cache не сохранён: %+v", set.Search)
	}

	// Частичная правка только с vector_cache не снимает блок.
	set, err = store.UpdateSet("vec", json.RawMessage(`{"search":{"vector_cache":"/w"}}`))
	if err != nil {
		t.Fatalf("UpdateSet с vector_cache: %v", err)
	}
	if set.Search == nil || set.Search.VectorCache != "/w" {
		t.Fatalf("UpdateSet потерял vector_cache: %+v", set.Search)
	}
}

// Панель правит остальные поля search, видя rerank_key под маской: вернувшаяся
// маска обязана оставить сохранённый секрет, а не записать "***".
func TestUpdateSetKeepsMaskedRerankKey(t *testing.T) {
	dir := t.TempDir()
	store := openStore(t, dir)
	addServer(t, store, `{"name":"fs","command":["npx","x"]}`)
	if _, err := store.AddSet(json.RawMessage(`{"name":"s","servers":["fs"],"search":{"rerank_model":"d","rerank_key":"secret"}}`)); err != nil {
		t.Fatalf("AddSet: %v", err)
	}
	got, err := store.UpdateSet("s", json.RawMessage(`{"search":{"rerank_model":"d2","rerank_key":"***"}}`))
	if err != nil {
		t.Fatalf("UpdateSet: %v", err)
	}
	if got.Search == nil || got.Search.RerankModel != "d2" || got.Search.RerankKey != "secret" {
		t.Fatalf("маска затёрла секрет или правку: %+v", got.Search)
	}
	// Настоящий новый ключ по-прежнему заменяет сохранённый.
	got, err = store.UpdateSet("s", json.RawMessage(`{"search":{"rerank_model":"d2","rerank_key":"fresh"}}`))
	if err != nil || got.Search.RerankKey != "fresh" {
		t.Fatalf("новый ключ не записан: %+v, %v", got.Search, err)
	}
}

// Пустая строка и null возвращают idle_timeout к умолчанию: иначе поле нельзя
// сбросить правкой, а отсутствие поля по-прежнему оставляет прежнее значение.
func TestUpdateSetIdleTimeoutReset(t *testing.T) {
	dir := t.TempDir()
	store := openStore(t, dir)
	addServer(t, store, `{"name":"fs","command":["npx","x"]}`)
	set, err := store.AddSet(json.RawMessage(`{"name":"s","servers":["fs"],"idle_timeout":"2m"}`))
	if err != nil {
		t.Fatalf("AddSet: %v", err)
	}

	// Поля нет — значение остаётся.
	if got, err := store.UpdateSet(set.ID, json.RawMessage(`{"name":"s"}`)); err != nil {
		t.Fatalf("UpdateSet без поля: %v", err)
	} else if got.IdleTimeout != "2m" {
		t.Fatalf("отсутствие поля сбросило значение: %q", got.IdleTimeout)
	}

	// Пустая строка — сброс к умолчанию.
	if got, err := store.UpdateSet(set.ID, json.RawMessage(`{"idle_timeout":""}`)); err != nil {
		t.Fatalf("UpdateSet с пустой строкой: %v", err)
	} else if got.IdleTimeout != "" {
		t.Fatalf("пустая строка не сбросила: %q", got.IdleTimeout)
	}

	// Отрицательное — отказ.
	if _, err := store.UpdateSet(set.ID, json.RawMessage(`{"idle_timeout":"-5m"}`)); err == nil {
		t.Fatal("отрицательный idle_timeout принят")
	}
}

// prewarm и idle_timeout — настройки набора: переживают запись registry.json,
// видны в публичном виде, а отсутствие prewarm означает «греть».
func TestSetPrewarmIdleTimeoutSurviveStore(t *testing.T) {
	dir := t.TempDir()
	store := openStore(t, dir)
	addServer(t, store, `{"name":"fs","command":["npx","x"]}`)

	set, err := store.AddSet(json.RawMessage(`{"name":"cold","servers":["fs"],"prewarm":false,"idle_timeout":"0"}`))
	if err != nil {
		t.Fatalf("AddSet: %v", err)
	}
	if set.Prewarm == nil || *set.Prewarm {
		t.Fatalf("prewarm:false не сохранён: %+v", set.Prewarm)
	}
	if set.IdleTimeout != "0" {
		t.Fatalf("idle_timeout = %q, ожидалось \"0\"", set.IdleTimeout)
	}

	// Оба поля лежат в registry.json: их читает и панель, и сборка servers.json.
	raw, err := os.ReadFile(filepath.Join(dir, "registry.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"prewarm": false`, `"idle_timeout": "0"`} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("registry.json без %s: %s", want, raw)
		}
	}

	pub := PublicSet(store.Set(set.ID))
	if pub.Prewarm || pub.IdleTimeout != "0" {
		t.Fatalf("публичный вид искажён: %+v", pub)
	}

	// Пропуск поля не трогает значения, null у idle_timeout — сброс к умолчанию.
	if _, err = store.UpdateSet(set.ID, json.RawMessage(`{"description":"правка"}`)); err != nil {
		t.Fatalf("UpdateSet без полей: %v", err)
	}
	if s := store.Set(set.ID); s.Prewarm == nil || *s.Prewarm || s.IdleTimeout != "0" {
		t.Fatalf("пропуск полей сбросил настройки: %+v", s)
	}
	if _, err = store.UpdateSet(set.ID, json.RawMessage(`{"idle_timeout":null}`)); err != nil {
		t.Fatalf("UpdateSet с null: %v", err)
	}
	if s := store.Set(set.ID); s.IdleTimeout != "" {
		t.Fatalf("null не сбросил idle_timeout: %q", s.IdleTimeout)
	}

	// Набор без prewarm греется по умолчанию: отсутствие поля — не «выключено».
	plain, err := store.AddSet(json.RawMessage(`{"name":"warm","servers":["fs"]}`))
	if err != nil {
		t.Fatalf("AddSet без prewarm: %v", err)
	}
	if plain.Prewarm != nil || !PublicSet(plain).Prewarm {
		t.Fatalf("отсутствие prewarm не значит «греть»: %+v / %+v", plain.Prewarm, PublicSet(plain))
	}
}
