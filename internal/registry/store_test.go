package registry

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/akrhin/mcprig/internal/config"
)

// TestMain снимает MCPRIG_TEST_PORT_BASE: этот пакет проверяет продовый
// контракт диапазона 9100–9199, и унаследованная из окружения тестовая база
// сдвинула бы его. Чужие процессы (manager, e2e) выставляют переменную сами.
func TestMain(m *testing.M) {
	os.Unsetenv("MCPRIG_TEST_PORT_BASE")
	os.Exit(m.Run())
}

// freePort ищет свободный порт диапазона наборов: 9100 может занимать живой
// стенд или другой пакет тестов.
func freePort(t *testing.T, skip ...int) int {
	t.Helper()
	for port := FirstPort; port <= LastPort; port++ {
		if slices.Contains(skip, port) {
			continue
		}
		ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", port))
		if err != nil {
			continue
		}
		ln.Close()
		return port
	}
	t.Fatal("нет свободного порта в диапазоне наборов")
	return 0
}

func openStore(t *testing.T, dir string) *Store {
	t.Helper()
	store, err := Open(dir)
	if err != nil {
		t.Fatalf("Open(%s): %v", dir, err)
	}
	return store
}

func addServer(t *testing.T, store *Store, body string) Server {
	t.Helper()
	srv, err := store.AddServer(json.RawMessage(body))
	if err != nil {
		t.Fatalf("AddServer(%s): %v", body, err)
	}
	return srv
}

func addSet(t *testing.T, store *Store, body string) *Set {
	t.Helper()
	set, err := store.AddSet(json.RawMessage(body))
	if err != nil {
		t.Fatalf("AddSet(%s): %v", body, err)
	}
	return set
}

func activeCount(keys []Key) int {
	n := 0
	for _, key := range keys {
		if key.RevokedAt == "" {
			n++
		}
	}
	return n
}

func TestSaveLoadRoundTrip(t *testing.T) {
	dir := t.TempDir()
	store := openStore(t, dir)
	addServer(t, store, `{"name":"fs","command":["npx","-y","server-fs"]}`)
	port := freePort(t)
	addSet(t, store, `{"name":"demo","servers":["fs"],"port":`+strconv.Itoa(port)+`}`)

	t.Run("file permissions", func(t *testing.T) {
		requirePOSIX(t, "права 0600 не отражаются в Mode Windows")
		path := filepath.Join(dir, RegistryFile)
		info, err := os.Stat(path)
		if err != nil {
			t.Fatalf("registry.json: %v", err)
		}
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Errorf("registry.json perms = %o, want 600", perm)
		}
		bakInfo, err := os.Stat(path + ".bak")
		if err != nil {
			t.Fatalf("registry.json.bak: %v", err)
		}
		if perm := bakInfo.Mode().Perm(); perm != 0o600 {
			t.Errorf(".bak perms = %o, want 600", perm)
		}
	})
	if err := store.saveLocked(); err != nil {
		t.Fatalf("saveLocked: %v", err)
	}

	reopened := openStore(t, dir)
	if reopened.Server("fs") == nil {
		t.Fatal("сервер fs не пережил перезагрузку")
	}
	set := reopened.Set("demo")
	if set == nil {
		t.Fatal("набор demo не пережил перезагрузку")
	}
	if set.Port != port || len(set.Servers) != 1 || set.Servers[0] != "fs" {
		t.Errorf("набор demo после загрузки: %+v", set)
	}
	if len(set.Keys) != 1 || set.Token != set.Keys[0].Token {
		t.Errorf("ключ набора demo после загрузки: keys=%v token=%q", set.Keys, set.Token)
	}
}

// Ошибка конфига — состояние запуска, а не запись реестра: сервер, помеченный
// ею, не должен навсегда оставаться битым после перезаписи registry.json.
func TestConfigErrorIsNotPersisted(t *testing.T) {
	dir := t.TempDir()
	store := openStore(t, dir)
	addServer(t, store, `{"name":"broken","command":["nope"]}`)
	store.Server("broken").ConfigError = "сервер #1: битый"
	if err := store.saveLocked(); err != nil {
		t.Fatalf("saveLocked: %v", err)
	}

	raw, err := os.ReadFile(filepath.Join(dir, RegistryFile))
	if err != nil {
		t.Fatalf("registry.json: %v", err)
	}
	if strings.Contains(string(raw), "_configError") {
		t.Errorf("ошибка конфига попала в реестр: %s", raw)
	}
	srv := openStore(t, dir).Server("broken")
	if srv == nil {
		t.Fatal("сервер broken не пережил перезагрузку")
	}
	if srv.ConfigError != "" {
		t.Errorf("ConfigError закреплён в реестре: %q", srv.ConfigError)
	}
}

func TestCorruptRegistryStartsEmpty(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, RegistryFile)
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	store := openStore(t, dir)
	if len(store.Servers()) != 0 || len(store.Sets()) != 0 {
		t.Errorf("после битого файла реестр не пуст: %v / %v", store.Servers(), store.Sets())
	}
	matches, err := filepath.Glob(path + ".corrupt-*")
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 1 {
		t.Fatalf("отложенных копий = %d, want 1", len(matches))
	}
	if _, err := os.Stat(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("registry.json остался на месте после битого файла")
	}
}

// Выдача ключа не отзывает прежние, а отзыв одного оставляет остальные
// действующими: набор держит несколько ключей сразу.
func TestRevokeOneKeyKeepsOthers(t *testing.T) {
	dir := t.TempDir()
	store := openStore(t, dir)
	addServer(t, store, `{"name":"fs","command":["npx","x"]}`)
	first := addSet(t, store, `{"name":"demo","servers":["fs"],"port":`+strconv.Itoa(freePort(t))+`}`)
	if len(first.Keys) != 1 || len(first.Token) != 48 || first.Token != first.Keys[0].Token {
		t.Fatalf("первый ключ: %+v", first)
	}

	plain, err := store.IssueKey("demo", "", "ci")
	if err != nil {
		t.Fatalf("IssueKey: %v", err)
	}
	if plain == first.Token || len(plain) != 48 {
		t.Errorf("новый токен = %q", plain)
	}
	set := store.Set("demo")
	if len(set.Keys) != 2 || activeCount(set.Keys) != 2 {
		t.Fatalf("после выдачи ключей: %d, активных %d", len(set.Keys), activeCount(set.Keys))
	}
	if set.Keys[0].RevokedAt != "" {
		t.Error("выдача нового ключа отозвала прежний")
	}
	if set.Token != first.Token {
		t.Errorf("token = %q, want прежний основной %q", set.Token, first.Token)
	}
	if got := ActiveTokens(set.Keys); len(got) != 2 || got[0] != first.Token || got[1] != plain {
		t.Errorf("действующие токены = %v", got)
	}

	remaining, err := store.RevokeKey("demo", set.Keys[1].ID)
	if err != nil || remaining != 1 {
		t.Fatalf("RevokeKey одного ключа: remainder=%d err=%v", remaining, err)
	}
	reopened := openStore(t, dir)
	set = reopened.Set("demo")
	if set.Token != first.Token || activeCount(set.Keys) != 1 {
		t.Errorf("после отзыва одного: token=%q активных=%d", set.Token, activeCount(set.Keys))
	}
	if _, err := reopened.RevokeKey("demo", "нет-такого"); err == nil {
		t.Error("отзыв несуществующего ключа не вернул ошибку")
	}
}

// Девятый действующий ключ не выдаётся: потолок виден текстом ошибки.
func TestKeyLimit(t *testing.T) {
	store := openStore(t, t.TempDir())
	addServer(t, store, `{"name":"fs","command":["npx","x"]}`)
	addSet(t, store, `{"name":"demo","servers":["fs"],"port":`+strconv.Itoa(freePort(t))+`}`)
	for i := 1; i < MaxActiveKeys; i++ {
		if _, err := store.IssueKey("demo", "", ""); err != nil {
			t.Fatalf("IssueKey #%d: %v", i, err)
		}
	}
	if n := activeCount(store.Set("demo").Keys); n != MaxActiveKeys {
		t.Fatalf("действующих ключей = %d, want %d", n, MaxActiveKeys)
	}
	_, err := store.IssueKey("demo", "", "")
	if err == nil || !strings.Contains(err.Error(), "действующих ключей") {
		t.Fatalf("девятый ключ: err = %v", err)
	}
}

// registry.json с одним ключом читается как список из одного: старый токен и
// прежнее поле note остаются рабочими.
func TestOldRegistrySingleKeyUpgrades(t *testing.T) {
	dir := t.TempDir()
	body := `{"version":1,"nextPort":9100,"servers":[{"name":"fs","command":["x"]}],"sets":[
		{"id":"old","name":"old","servers":["fs"],"port":9100,"token":"legacy-token"},
		{"id":"named","name":"named","servers":["fs"],"port":9101,"token":"t1","keys":[{"id":"k1","token":"t1","createdAt":"2026-01-01T00:00:00Z","note":"прежняя подпись"}]}
	]}`
	if err := os.WriteFile(filepath.Join(dir, RegistryFile), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	store := openStore(t, dir)

	old := store.Set("old")
	if old == nil || len(old.Keys) != 1 || old.Keys[0].ID != LegacyKeyID {
		t.Fatalf("старый единственный токен не стал ключом: %+v", old)
	}
	if old.Token != "legacy-token" || len(ActiveTokens(old.Keys)) != 1 || ActiveTokens(old.Keys)[0] != "legacy-token" {
		t.Errorf("действующие токены old = %v, token = %q", ActiveTokens(old.Keys), old.Token)
	}
	named := store.Set("named")
	if named == nil || len(named.Keys) != 1 {
		t.Fatalf("named: %+v", named)
	}
	if named.Keys[0].Label != "прежняя подпись" {
		t.Errorf("note не стал label: %+v", named.Keys[0])
	}
	if !CanServe(named) {
		t.Error("набор со старым ключом не может стартовать")
	}
	// Служебный токен появляется у старой записи при загрузке и пишется в
	// реестр канонически: перезапуск не должен его менять.
	if old.ServiceToken == "" || named.ServiceToken == "" {
		t.Fatalf("старым наборам не досоздан serviceToken: old=%q named=%q", old.ServiceToken, named.ServiceToken)
	}
	raw, err := os.ReadFile(filepath.Join(dir, RegistryFile))
	if err != nil {
		t.Fatalf("registry.json: %v", err)
	}
	if !strings.Contains(string(raw), `"serviceToken"`) {
		t.Fatalf("serviceToken не сохранён канонической записью: %s", raw)
	}
	if again := openStore(t, dir).Set("old").ServiceToken; again != old.ServiceToken {
		t.Fatalf("serviceToken сменился при перезагрузке: %q -> %q", old.ServiceToken, again)
	}
}

// Служебный токен стабилен: переживает перезагрузку реестра, правку набора и
// не выходит наружу через PublicSet.
func TestServiceTokenStableAndHidden(t *testing.T) {
	dir := t.TempDir()
	store := openStore(t, dir)
	addServer(t, store, `{"name":"fs","command":["npx","x"]}`)
	set := addSet(t, store, `{"name":"demo","servers":["fs"],"port":`+strconv.Itoa(freePort(t))+`}`)
	if len(set.ServiceToken) != 48 {
		t.Fatalf("serviceToken = %q, ожидались 48 hex", set.ServiceToken)
	}

	if _, err := store.UpdateSet("demo", json.RawMessage(`{"description":"правка"}`)); err != nil {
		t.Fatalf("UpdateSet: %v", err)
	}
	if got := store.Set("demo").ServiceToken; got != set.ServiceToken {
		t.Fatalf("serviceToken сменился правкой набора: %q -> %q", set.ServiceToken, got)
	}

	reopened := openStore(t, dir).Set("demo")
	if reopened == nil || reopened.ServiceToken != set.ServiceToken {
		t.Fatalf("serviceToken не пережил перезагрузку: %+v", reopened)
	}

	public, err := json.Marshal(PublicSet(reopened))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(public), set.ServiceToken) {
		t.Fatalf("PublicSet отдал служебный токен: %s", public)
	}
}

// Выдача порта идёт через AddSet: набор без поля port получает свободный порт
// диапазона, занятые в реестре и в системе пропускаются.
func TestAutoPortAllocation(t *testing.T) {
	store := openStore(t, t.TempDir())
	addServer(t, store, `{"name":"fs","command":["npx","x"]}`)

	if _, err := store.AddSet(json.RawMessage(`{"name":"high","servers":["fs"],"port":9200}`)); err == nil {
		t.Error("порт 9200 принят, а должен быть отвергнут")
	}
	if _, err := store.AddSet(json.RawMessage(`{"name":"low","servers":["fs"],"port":9099}`)); err == nil {
		t.Error("порт 9099 принят, а должен быть отвергнут")
	}
	first := freePort(t)
	second := freePort(t, first)
	addSet(t, store, `{"name":"demo","servers":["fs"],"port":`+strconv.Itoa(first)+`}`)
	addSet(t, store, `{"name":"second","servers":["fs"],"port":`+strconv.Itoa(second)+`}`)

	auto := addSet(t, store, `{"name":"auto","servers":["fs"]}`)
	if auto.Port == first || auto.Port == second || auto.Port < FirstPort || auto.Port > LastPort {
		t.Fatalf("автопорт = %d, ждали свободный порт вне %d и %d", auto.Port, first, second)
	}

	// Занять остаток диапазона: свободных портов быть не должно. Занятые в
	// системе порты пропускаем — их и выдача не вернёт.
	busyFill := 0
	for p := FirstPort; p <= LastPort; p++ {
		if p == first || p == second || p == auto.Port || portBusy(p) {
			busyFill++
			continue
		}
		addSet(t, store, `{"name":"fill`+strconv.Itoa(p)+`","servers":["fs"],"port":`+strconv.Itoa(p)+`}`)
	}
	// Соседний процесс (другая полоса гоняет свои тесты на том же диапазоне)
	// мог освободить порт между заливкой и выдачей: тогда он свободен по-настоящему.
	// Требование к выдаче — не выдавать занятый порт, а полный отказ проверить
	// можно только когда в системе ничего не занято.
	fresh, err := store.AddSet(json.RawMessage(`{"name":"full","servers":["fs"]}`))
	switch {
	case err != nil:
	case busyFill == 0:
		t.Errorf("автопорт = %d при полном диапазоне", fresh.Port)
	case portBusy(fresh.Port):
		t.Errorf("автопорт выдал занятый порт %d", fresh.Port)
	}
}

// TestAutoPortAllocationSkipsBusyOSPort: порт, занятый в системе, не выдаётся,
// даже если в реестре он свободен.
func TestAutoPortAllocationSkipsBusyOSPort(t *testing.T) {
	// 9100 занимает либо сам тест, либо чужой процесс (живой стенд) — в обоих
	// случаях выдача не должна его вернуть.
	if ln, err := net.Listen("tcp", "127.0.0.1:9100"); err == nil {
		defer ln.Close()
	}
	store := openStore(t, t.TempDir())
	addServer(t, store, `{"name":"fs","command":["npx","x"]}`)
	set := addSet(t, store, `{"name":"auto","servers":["fs"]}`)
	if set.Port == 9100 {
		t.Fatalf("автопорт выдал занятый 9100")
	}
}

// Слушатель на адресе хоста вне loopback тоже занимает порт: набор слушает
// wildcard, и такой бинд конфликтует с ним.
// Второй экземпляр того же сервера — не опечатка: набор открыл бы его дважды.
func TestAddSetRejectsDuplicateServers(t *testing.T) {
	store := openStore(t, t.TempDir())
	addServer(t, store, `{"name":"a","command":["x"]}`)
	addServer(t, store, `{"name":"b","command":["y"]}`)

	_, err := store.AddSet(json.RawMessage(`{"name":"demo","servers":["a","b","a"],"port":` + strconv.Itoa(freePort(t)) + `}`))
	if err == nil {
		t.Fatal("дубль в составе принят")
	}
	if !strings.Contains(err.Error(), `"a"`) || !strings.Contains(err.Error(), "дважды") {
		t.Fatalf("ошибка не называет дубль: %v", err)
	}
	if store.Set("demo") != nil {
		t.Fatal("набор с дублем записан")
	}
}

// TestAddSetTakesIDAsTyped: имя вне шаблона — отказ, а не тихое переименование;
// регистр и пробелы по краям приводятся, внутренние пробелы — нет.
func TestAddSetTakesIDAsTyped(t *testing.T) {
	store := openStore(t, t.TempDir())
	port := strconv.Itoa(freePort(t))

	if _, err := store.AddSet(json.RawMessage(`{"name":"My Set","port":` + port + `}`)); err == nil {
		t.Fatal("имя с пробелом принято")
	} else if !strings.Contains(err.Error(), "имя набора") {
		t.Fatalf("ошибка не называет правило: %v", err)
	}
	if store.Set("my-set") != nil {
		t.Fatal("набор с подогнанным id записан")
	}

	set, err := store.AddSet(json.RawMessage(`{"name":"  My-Lab  ","port":` + port + `}`))
	if err != nil {
		t.Fatalf("AddSet: %v", err)
	}
	if set.ID != "my-lab" {
		t.Fatalf("id = %q, want my-lab", set.ID)
	}
}

func TestPortBusySeesListenerOutsideLoopback(t *testing.T) {
	host := hostIPv4(t)
	ln, err := net.Listen("tcp", net.JoinHostPort(host, "0"))
	if err != nil {
		t.Skipf("не удалось занять %s: %v", host, err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	if !portBusy(port) {
		t.Fatalf("порт %d занят на %s, а portBusy считает его свободным", port, host)
	}
}

// TestPortBusyProbesSpecificAddresses: на macOS и Windows бинд wildcard не
// конфликтует со слушателем на конкретном адресе, поэтому успех wildcard не
// должен останавливать обход адресов.
func TestPortBusyProbesSpecificAddresses(t *testing.T) {
	occupied, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("занять loopback: %v", err)
	}
	defer occupied.Close()
	port := occupied.Addr().(*net.TCPAddr).Port
	probes := []portProbe{{"tcp4", "0.0.0.0"}, {"tcp4", "127.0.0.1"}, {"tcp6", "::"}}
	listen := func(network, address string) (net.Listener, error) {
		host, _, err := net.SplitHostPort(address)
		if err != nil {
			t.Fatalf("адрес пробы %q: %v", address, err)
		}
		if host == "0.0.0.0" || host == "::" {
			return nil, nil
		}
		ln, err := net.Listen(network, address)
		if err != nil {
			return nil, err
		}
		ln.Close()
		return nil, nil
	}
	if !portBusyWith(port, probes, listen) {
		t.Fatalf("порт %d занят на 127.0.0.1, а обход адресов этого не увидел", port)
	}
	// Свободны все пробы → false; неадресная ошибка бинда (нет IPv6 и т.п.)
	// не признак занятости.
	free := func(string, string) (net.Listener, error) { return nil, nil }
	if portBusyWith(port, probes, free) {
		t.Fatal("свободный порт признан занятым")
	}
	unsupported := func(network, address string) (net.Listener, error) {
		return nil, &net.OpError{Op: "listen", Net: network, Err: errors.New("нет такого семейства адресов")}
	}
	if portBusyWith(port, probes, unsupported) {
		t.Fatal("неадресная ошибка бинда признана занятостью порта")
	}
}

func TestPortBusyProbeAddrsIncludeLocalAddresses(t *testing.T) {
	probes := portProbeAddrs()
	seen := make(map[string]bool, len(probes))
	for _, p := range probes {
		key := p.network + "|" + p.addr
		if seen[key] {
			t.Fatalf("дубль пробы %s", key)
		}
		seen[key] = true
	}
	for _, want := range []string{"tcp4|0.0.0.0", "tcp6|::", "tcp4|127.0.0.1", "tcp6|::1"} {
		if !seen[want] {
			t.Fatalf("в пробах нет %s: %v", want, probes)
		}
	}
	ifaces, err := net.InterfaceAddrs()
	if err != nil {
		t.Skipf("адреса интерфейсов: %v", err)
	}
	for _, raw := range ifaces {
		ipNet, ok := raw.(*net.IPNet)
		if !ok || ipNet.IP.IsUnspecified() || ipNet.IP.IsMulticast() || ipNet.IP.IsLinkLocalUnicast() {
			continue
		}
		ip := ipNet.IP
		network := "tcp6"
		if v4 := ip.To4(); v4 != nil {
			ip = v4
			network = "tcp4"
		}
		if !seen[network+"|"+ip.String()] {
			t.Fatalf("в пробах нет локального адреса %s (%s): %v", ip, network, probes)
		}
	}
}

func TestPortBusySeesLoopbackAndFreePort(t *testing.T) {
	for _, tc := range []struct{ network, addr string }{
		{"tcp4", "127.0.0.1"},
		{"tcp6", "::1"},
	} {
		ln, err := net.Listen(tc.network, net.JoinHostPort(tc.addr, "0"))
		if err != nil {
			if tc.network == "tcp6" {
				t.Logf("IPv6 недоступен, пропуск ::1: %v", err)
				continue
			}
			t.Fatalf("занять %s: %v", tc.addr, err)
		}
		port := ln.Addr().(*net.TCPAddr).Port
		if !portBusy(port) {
			ln.Close()
			t.Fatalf("порт %d занят на %s, а portBusy считает его свободным", port, tc.addr)
		}
		ln.Close()
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	if portBusy(port) {
		t.Fatalf("свободный порт %d считается занятым", port)
	}
}

// hostIPv4 — первый адрес хоста вне loopback; тест пропускается, если такого нет.
func hostIPv4(t *testing.T) string {
	t.Helper()
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		t.Skipf("адреса интерфейсов: %v", err)
	}
	for _, addr := range addrs {
		ip, ok := addr.(*net.IPNet)
		if !ok || ip.IP.IsLoopback() || ip.IP.To4() == nil {
			continue
		}
		return ip.IP.String()
	}
	t.Skip("нет адреса вне loopback")
	return ""
}

func TestDeleteServerStripsSets(t *testing.T) {
	dir := t.TempDir()
	store := openStore(t, dir)
	addServer(t, store, `{"name":"a","command":["x"]}`)
	addServer(t, store, `{"name":"b","command":["y"]}`)
	addSet(t, store, `{"name":"demo","servers":["a","b"],"port":`+strconv.Itoa(freePort(t))+`}`)

	if err := store.DeleteServer("a"); err != nil {
		t.Fatalf("DeleteServer: %v", err)
	}
	set := store.Set("demo")
	if len(set.Servers) != 1 || set.Servers[0] != "b" {
		t.Errorf("серверы набора после удаления: %v", set.Servers)
	}
	reopened := openStore(t, dir)
	if got := reopened.Set("demo").Servers; len(got) != 1 || got[0] != "b" {
		t.Errorf("после перезагрузки серверы набора: %v", got)
	}
	if err := store.DeleteServer("a"); err == nil {
		t.Error("повторное удаление не вернуло ошибку")
	}
}

// Удаление последнего сервера оставляет набор с пустым составом: ключ и порт
// принадлежат набору, а не его составу (решение 0004).
func TestDeleteServerLeavesSetEmpty(t *testing.T) {
	dir := t.TempDir()
	store := openStore(t, dir)
	addServer(t, store, `{"name":"a","command":["x"]}`)
	set := addSet(t, store, `{"name":"demo","servers":["a"],"port":`+strconv.Itoa(freePort(t))+`}`)

	if err := store.DeleteServer("a"); err != nil {
		t.Fatalf("DeleteServer: %v", err)
	}
	if store.Server("a") != nil {
		t.Error("сервер остался в реестре")
	}
	got := store.Set("demo")
	if got == nil {
		t.Fatal("набор исчез вместе с последним сервером")
	}
	if len(got.Servers) != 0 {
		t.Errorf("состав набора после удаления: %v", got.Servers)
	}
	if got.Token != set.Token || got.Port != set.Port {
		t.Errorf("ключ или порт набора потеряны: %+v", got)
	}
	if reopened := openStore(t, dir).Set("demo"); reopened == nil || len(reopened.Servers) != 0 {
		t.Errorf("после перезагрузки набор = %+v", reopened)
	}
}

func TestPublicSetHidesTokens(t *testing.T) {
	store := openStore(t, t.TempDir())
	addServer(t, store, `{"name":"fs","command":["npx","x"]}`)
	set := addSet(t, store, `{"name":"demo","servers":["fs"],"port":`+strconv.Itoa(freePort(t))+`}`)
	token := set.Token

	public := PublicSet(store.Set("demo"))
	body, err := json.Marshal(public)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(body), token) {
		t.Errorf("PublicSet содержит сырой токен: %s", body)
	}
	if strings.Contains(string(body), `"token"`) {
		t.Errorf("PublicSet содержит поле token: %s", body)
	}
	if public.KeyPrefix != token[:8] {
		t.Errorf("keyPrefix = %q, want %q", public.KeyPrefix, token[:8])
	}
	if len(public.Keys) != 1 || public.Keys[0].ID == "" {
		t.Errorf("keys в PublicSet: %+v", public.Keys)
	}
}

// TestPublicSetEmptyListsAreArrays: у набора без серверов (после удаления
// последнего) и без ключей (открытый набор) контракт обещает массивы, а не null.
func TestPublicSetEmptyListsAreArrays(t *testing.T) {
	public := PublicSet(&Set{ID: "demo", Name: "demo"})
	if public.Servers == nil || public.Keys == nil {
		t.Fatalf("срезы равны nil: servers=%v keys=%v", public.Servers, public.Keys)
	}
	body, err := json.Marshal(public)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `"servers":[]`) {
		t.Errorf("servers не массив: %s", body)
	}
	if !strings.Contains(string(body), `"keys":[]`) {
		t.Errorf("keys не массив: %s", body)
	}
}

func TestImport(t *testing.T) {
	store := openStore(t, t.TempDir())
	entries := map[string]json.RawMessage{
		"str":   json.RawMessage(`"npx -y server-a"`),
		"arr":   json.RawMessage(`["npx","-y","server-b"]`),
		"obj":   json.RawMessage(`{"command":["npx","x"],"env":{"A":"${VAR}"}}`),
		"num":   json.RawMessage(`{"command":["npx","x"],"env":{"A":1}}`),
		"junk":  json.RawMessage(`42`),
		"Upper": json.RawMessage(`{"command":["x"]}`),
	}
	added, skipped := store.Import(entries)

	if got, want := strings.Join(added, ","), "arr,obj"; got != want {
		t.Errorf("added = %q, want %q", got, want)
	}
	reasons := make(map[string]string, len(skipped))
	for _, skip := range skipped {
		reasons[skip.Name] = skip.Reason
	}
	if reasons["str"] != "command: передайте массив строк, а не строку" {
		t.Errorf("str: %q", reasons["str"])
	}
	if !strings.Contains(reasons["num"], "env.A") {
		t.Errorf("num: %q", reasons["num"])
	}
	if reasons["junk"] != "запись должна быть объектом или массивом команд" {
		t.Errorf("junk: %q", reasons["junk"])
	}
	if !strings.Contains(reasons["Upper"], "в имени допустимы") {
		t.Errorf("Upper: %q", reasons["Upper"])
	}
	if srv := store.Server("str"); srv != nil {
		t.Errorf("строковая команда импортирована: %+v", srv)
	}

	// Повторный импорт ничего не добавляет: имена уже есть.
	added, skipped = store.Import(entries)
	if len(added) != 0 || len(skipped) != len(entries) {
		t.Errorf("повторный импорт: added=%v skipped=%d", added, len(skipped))
	}

	addSet(t, store, `{"name":"demo","servers":["arr","obj"],"port":`+strconv.Itoa(freePort(t))+`}`)
	exported, err := store.ExportSet("demo")
	if err != nil {
		t.Fatalf("ExportSet: %v", err)
	}
	body, err := json.Marshal(exported)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `${VAR}`) {
		t.Errorf("экспорт раскрыл ссылку на переменную: %s", body)
	}
	if !strings.Contains(string(body), `"mcpServers"`) {
		t.Errorf("экспорт без mcpServers: %s", body)
	}
}

// Импорт идёт тем же parseServer: литеральный абсолютный skillsDir без каталога
// не пишется, а попадает в skipped с причиной — один плохой entry не мешает
// остальным и не валит запрос (API отвечает 200).
func TestImportSkillsDirMissingSkipped(t *testing.T) {
	store := openStore(t, t.TempDir())
	missing := filepath.Join(t.TempDir(), "nope")
	entries := map[string]json.RawMessage{
		"bad":  json.RawMessage(fmt.Sprintf(`{"command":["x"],"skillsDir":%s}`, mustJSON(t, missing))),
		"good": json.RawMessage(`{"command":["x"]}`),
	}
	added, skipped := store.Import(entries)
	if len(added) != 1 || added[0] != "good" {
		t.Fatalf("added = %v, want [good]", added)
	}
	if len(skipped) != 1 || skipped[0].Name != "bad" || !strings.Contains(skipped[0].Reason, "skillsDir") {
		t.Fatalf("skipped = %+v", skipped)
	}
	if store.Server("bad") != nil {
		t.Fatal("сервер с несуществующим skillsDir импортирован")
	}
	raw, err := os.ReadFile(store.path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), `"bad"`) {
		t.Fatalf("bad попал в registry.json: %s", raw)
	}
}

// Экспорт обязан отдавать permissions и expose: импорт их принимает, а без них
// бэкап → реимпорт молча снимал deny-правила и выключенные поверхности.
func TestExportKeepsPolicy(t *testing.T) {
	store := openStore(t, t.TempDir())
	addServer(t, store, `{"name":"alpha","command":["x"],
		"permissions":{"default":"deny","rules":[{"pattern":"read_*","action":"allow"}]},
		"expose":["resources","prompts"]}`)
	addServer(t, store, `{"name":"beta","command":["x"]}`)
	addSet(t, store, `{"name":"demo","servers":["alpha","beta"],"port":`+strconv.Itoa(freePort(t))+`}`)

	doc, err := store.ExportSet("demo")
	if err != nil {
		t.Fatalf("ExportSet: %v", err)
	}
	servers, _ := doc["mcpServers"].(map[string]any)
	bare, _ := servers["beta"].(map[string]any)
	if _, ok := bare["permissions"]; ok {
		t.Error("экспорт выдумал permissions у сервера без поля")
	}
	if _, ok := bare["expose"]; ok {
		t.Error("экспорт выдумал expose у сервера без поля")
	}
	body, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	var round map[string]map[string]json.RawMessage
	if err := json.Unmarshal(body, &round); err != nil {
		t.Fatal(err)
	}
	fresh := openStore(t, t.TempDir())
	if added, skipped := fresh.Import(round["mcpServers"]); len(skipped) != 0 || len(added) != 2 {
		t.Fatalf("импорт экспорта: added=%v skipped=%v", added, skipped)
	}
	srv := fresh.Server("alpha")
	if srv == nil || srv.Permissions == nil {
		t.Fatalf("permissions потерялись при импорте: %+v", srv)
	}
	if srv.Permissions.Default != config.PermissionDeny || len(srv.Permissions.Rules) != 1 || srv.Permissions.Rules[0].Pattern != "read_*" || srv.Permissions.Rules[0].Action != config.PermissionAllow {
		t.Fatalf("permissions искажены: %+v", srv.Permissions)
	}
	if strings.Join(srv.Expose, ",") != "resources,prompts" {
		t.Fatalf("expose искажён: %v", srv.Expose)
	}
}

// Экспорт обязан отдавать oauth: импорт его принимает, а без него бэкап →
// реимпорт терял блок целиком вместе с clientSecret.
func TestExportKeepsOAuth(t *testing.T) {
	store := openStore(t, t.TempDir())
	addServer(t, store, `{"name":"alpha","command":["x"],
		"oauth":{"callbackPort":8950,"redirectUrl":"http://127.0.0.1:8950/callback",
			"clientId":"id-1","clientSecret":"s3cret","scopes":["read","write"]}}`)
	addSet(t, store, `{"name":"demo","servers":["alpha"],"port":`+strconv.Itoa(freePort(t))+`}`)

	doc, err := store.ExportSet("demo")
	if err != nil {
		t.Fatalf("ExportSet: %v", err)
	}
	body, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	var round map[string]map[string]json.RawMessage
	if err := json.Unmarshal(body, &round); err != nil {
		t.Fatal(err)
	}
	fresh := openStore(t, t.TempDir())
	if added, skipped := fresh.Import(round["mcpServers"]); len(added) != 1 || len(skipped) != 0 {
		t.Fatalf("импорт экспорта: added=%v skipped=%v", added, skipped)
	}
	srv := fresh.Server("alpha")
	if srv == nil || srv.OAuth == nil {
		t.Fatalf("oauth потерялся при импорте: %+v", srv)
	}
	got, err := json.Marshal(srv.OAuth)
	if err != nil {
		t.Fatal(err)
	}
	want, err := json.Marshal(&config.OAuth{
		CallbackPort: 8950,
		RedirectURL:  "http://127.0.0.1:8950/callback",
		ClientID:     "id-1",
		ClientSecret: "s3cret",
		Scopes:       []string{"read", "write"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(want) {
		t.Fatalf("oauth искажён: %s, ждали %s", got, want)
	}
}

func TestSeedFillsEmptyRegistry(t *testing.T) {
	dir := t.TempDir()
	seedPath := filepath.Join(t.TempDir(), "seed.json")
	seed := `{"version":1,
"servers":[{"name":"fs","command":["npx","x"]}],
"sets":[{"id":"demo","name":"Demo","servers":["fs"],"port":9100},
        {"id":"pub","name":"Pub","servers":["fs"],"port":9101,"open":true}]}`
	if err := os.WriteFile(seedPath, []byte(seed), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MANAGER_SEED_FILE", seedPath)

	store := openStore(t, dir)
	demo := store.Set("demo")
	if demo == nil || len(demo.Keys) != 1 || len(demo.Token) != 48 {
		t.Fatalf("сид-набор demo: %+v", demo)
	}
	if pub := store.Set("pub"); pub == nil || len(pub.Keys) != 0 || pub.Token != "" || !pub.Open {
		t.Fatalf("сид-набор pub: %+v", pub)
	}
	token := demo.Token

	reopened := openStore(t, dir)
	if got := reopened.Set("demo"); got == nil || got.Token != token {
		t.Errorf("токен сида пересоздан: %+v", got)
	}
	if len(reopened.Sets()) != 2 {
		t.Errorf("наборов после перезагрузки: %d, want 2", len(reopened.Sets()))
	}
}

// Сид с литеральным абсолютным skillsDir без каталога не загружается: Open
// возвращает ошибку сида с именем сервера, а не молча теряет сервер.
func TestSeedRejectsMissingSkillsDir(t *testing.T) {
	seedPath := filepath.Join(t.TempDir(), "seed.json")
	missing := filepath.Join(t.TempDir(), "nope")
	seed := fmt.Sprintf(`{"version":1,
"servers":[{"name":"fs","command":["npx","x"],"skillsDir":%s}]}`, mustJSON(t, missing))
	if err := os.WriteFile(seedPath, []byte(seed), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MANAGER_SEED_FILE", seedPath)
	_, err := Open(t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "сервер fs") || !strings.Contains(err.Error(), "skillsDir") {
		t.Fatalf("сид с несуществующим skillsDir: %v", err)
	}
}

// Сид повторяет форму servers.json: requestTimeout и healthMonitor в нём —
// константы менеджера, а не ошибка. API-проверка buildSet при этом остаётся.
func TestSeedIgnoresManagerConstants(t *testing.T) {
	dir := t.TempDir()
	seedPath := filepath.Join(t.TempDir(), "seed.json")
	seed := `{"version":1,
"servers":[{"name":"fs","command":["npx","x"]}],
"sets":[{"id":"demo","name":"Demo","servers":["fs"],"port":9100,"requestTimeout":60000,"healthMonitor":{"interval":60000,"timeout":120000}}]}`
	if err := os.WriteFile(seedPath, []byte(seed), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MANAGER_SEED_FILE", seedPath)

	store := openStore(t, dir)
	if store.Set("demo") == nil {
		t.Fatal("сид-набор с константами менеджера не загрузился")
	}
	for _, body := range []string{
		`{"name":"api1","servers":["fs"],"requestTimeout":60000}`,
		`{"name":"api2","servers":["fs"],"healthMonitor":null}`,
	} {
		if _, err := store.AddSet(json.RawMessage(body)); err == nil {
			t.Fatalf("API AddSet принял %s", body)
		}
	}
}

func TestServerValidation(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string // "" — сервер должен приняться
	}{
		{"stdio", `{"name":"a","command":["npx","x"]}`, ""},
		{"command строкой", `{"name":"a","command":"npx -y x"}`, ""},
		{"http", `{"name":"a","url":"http://127.0.0.1/mcp"}`, ""},
		{"stdio без command", `{"name":"a","transport":"stdio"}`, "нужен ровно один из них: command[] или url"},
		{"http без url", `{"name":"a","transport":"http","description":"d"}`, "нужен ровно один из них: command[] или url"},
		{"command и url", `{"name":"a","command":["x"],"url":"http://x"}`, "ровно один из них"},
		{"cwd на http", `{"name":"a","url":"http://x","cwd":"/tmp"}`, "cwd допустим только"},
		{"env числом", `{"name":"a","command":["x"],"env":{"A":1}}`, "env.A: ожидалась строка"},
		{"headers числом", `{"name":"a","url":"http://x","headers":{"A":1}}`, "headers.A: ожидалась строка"},
		{"имя заглавными", `{"name":"A","command":["x"]}`, "в имени допустимы"},
		{"enabled строкой", `{"name":"a","command":["x"],"enabled":"yes"}`, "enabled: ожидалось true или false"},
		{"permissions default", `{"name":"a","command":["x"],"permissions":{"default":"ask"}}`, "permissions.default"},
		{"permissions.server в серверном блоке", `{"name":"a","command":["x"],"permissions":{"rules":[{"pattern":"x","action":"deny","server":"b"}]}}`, "permissions.rules[0].server"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := openStore(t, t.TempDir())
			_, err := store.AddServer(json.RawMessage(tc.body))
			if tc.want == "" {
				if err != nil {
					t.Fatalf("ожидался успех, ошибка: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("ожидалась ошибка с %q, сервер принят", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ошибка %q не содержит %q", err, tc.want)
			}
		})
	}
}

// A string command names the executable; splitting it into argv is MCPHub
// import shorthand only.
func TestCommandStringIsOneArgument(t *testing.T) {
	store := openStore(t, t.TempDir())
	str := addServer(t, store, `{"name":"str","command":"npx -y pkg"}`)
	if len(str.Command) != 1 || str.Command[0] != "npx -y pkg" {
		t.Fatalf("command строкой: want [\"npx -y pkg\"], got %v", str.Command)
	}
	arr := addServer(t, store, `{"name":"arr","command":["npx","-y","pkg"]}`)
	if len(arr.Command) != 3 || arr.Command[2] != "pkg" {
		t.Fatalf("command массивом: want [npx -y pkg], got %v", arr.Command)
	}
}

// Merging a patch rebuilds the entry from its marshalled form; enabled:false
// must survive both a patch without the field and an explicit false.
func TestUpdateKeepsEnabled(t *testing.T) {
	dir := t.TempDir()
	store := openStore(t, dir)
	addServer(t, store, `{"name":"off","command":["x"],"enabled":false}`)
	addServer(t, store, `{"name":"on","command":["x"]}`)

	srv, err := store.UpdateServer("off", json.RawMessage(`{"description":"d"}`))
	if err != nil {
		t.Fatalf("UpdateServer(off): %v", err)
	}
	if srv.Enabled {
		t.Fatal("патч без enabled включил выключенный сервер")
	}
	if on := store.Server("on"); on == nil || !on.Enabled {
		t.Fatal("create без enabled должен давать true")
	}
	if srv, err = store.UpdateServer("on", json.RawMessage(`{"enabled":false}`)); err != nil || srv.Enabled {
		t.Fatalf("явный enabled:false не применён: %+v %v", srv, err)
	}
	if srv, err = store.UpdateServer("on", json.RawMessage(`{"description":"e"}`)); err != nil || srv.Enabled {
		t.Fatalf("патч без enabled включил сервер обратно: %+v %v", srv, err)
	}

	reopened := openStore(t, dir)
	if got := reopened.Server("off"); got == nil || got.Enabled {
		t.Errorf("enabled:false не пережил перезагрузку: %+v", got)
	}
}

// aliases — часть записи сервера: патч без поля их не теряет, пустой массив
// переживает правку и экспорт (он выключает встроенные), а импорт экспорта
// возвращает те же значения.
func TestAliasesSurviveUpdateAndExport(t *testing.T) {
	dir := t.TempDir()
	store := openStore(t, dir)
	srv := addServer(t, store, `{"name":"gitea","command":["x"],"aliases":["git","scm"]}`)
	if !slices.Equal(srv.Aliases, []string{"git", "scm"}) {
		t.Fatalf("aliases = %v", srv.Aliases)
	}
	if empty := addServer(t, store, `{"name":"plain","command":["x"],"aliases":[]}`); empty.Aliases == nil || len(empty.Aliases) != 0 {
		t.Fatalf("пустой aliases = %#v, want пустой срез, а не nil", empty.Aliases)
	}
	if bare := addServer(t, store, `{"name":"bare","command":["x"]}`); bare.Aliases != nil {
		t.Fatalf("отсутствующий aliases = %#v, want nil", bare.Aliases)
	}
	if nul := addServer(t, store, `{"name":"nulled","command":["x"],"aliases":null}`); nul.Aliases != nil {
		t.Fatalf("aliases:null = %#v, want nil", nul.Aliases)
	}

	srv, err := store.UpdateServer("gitea", json.RawMessage(`{"enabled":false}`))
	if err != nil {
		t.Fatalf("UpdateServer(gitea): %v", err)
	}
	if !slices.Equal(srv.Aliases, []string{"git", "scm"}) || srv.Enabled {
		t.Fatalf("после патча: enabled=%v aliases=%v", srv.Enabled, srv.Aliases)
	}
	if srv, err = store.UpdateServer("plain", json.RawMessage(`{"description":"d"}`)); err != nil || srv.Aliases == nil {
		t.Fatalf("пустой aliases после патча: %#v %v", srv.Aliases, err)
	}

	reopened := openStore(t, dir)
	if got := reopened.Server("gitea"); got == nil || !slices.Equal(got.Aliases, []string{"git", "scm"}) {
		t.Fatalf("aliases не пережили перезагрузку: %+v", got)
	}
	if got := reopened.Server("plain"); got == nil || got.Aliases == nil || len(got.Aliases) != 0 {
		t.Fatalf("пустой aliases не пережил перезагрузку: %#v", got)
	}

	addSet(t, store, `{"name":"main","servers":["gitea","plain","bare"],"port":`+strconv.Itoa(freePort(t))+`}`)
	doc, err := store.ExportSet("main")
	if err != nil {
		t.Fatalf("ExportSet: %v", err)
	}
	servers, _ := doc["mcpServers"].(map[string]any)
	aliases, ok := servers["gitea"].(map[string]any)["aliases"].([]string)
	if !ok || !slices.Equal(aliases, []string{"git", "scm"}) {
		t.Fatalf("экспорт gitea: %#v", servers["gitea"])
	}
	if got, ok := servers["plain"].(map[string]any)["aliases"].([]string); !ok || got == nil {
		t.Fatalf("экспорт не сохранил пустой aliases: %#v", servers["plain"])
	}
	if _, ok := servers["bare"].(map[string]any)["aliases"]; ok {
		t.Fatal("экспорт выдумал aliases у сервера без поля")
	}

	body, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	var round map[string]map[string]json.RawMessage
	if err := json.Unmarshal(body, &round); err != nil {
		t.Fatal(err)
	}
	fresh := openStore(t, t.TempDir())
	if added, skipped := fresh.Import(round["mcpServers"]); len(skipped) != 0 || len(added) != 3 {
		t.Fatalf("импорт экспорта: added=%v skipped=%v", added, skipped)
	}
	if got := fresh.Server("gitea"); got == nil || !slices.Equal(got.Aliases, []string{"git", "scm"}) {
		t.Fatalf("aliases потерялись при импорте: %+v", got)
	}
	if got := fresh.Server("plain"); got == nil || got.Aliases == nil || len(got.Aliases) != 0 {
		t.Fatalf("пустой aliases потерялся при импорте: %#v", got)
	}
}

// CanServe is the single rule for "this set may be started".
func TestCanServe(t *testing.T) {
	store := openStore(t, t.TempDir())
	addServer(t, store, `{"name":"fs","command":["x"]}`)
	keyedPort := freePort(t)
	openPort := freePort(t, keyedPort)
	keyed := addSet(t, store, `{"name":"keyed","servers":["fs"],"port":`+strconv.Itoa(keyedPort)+`}`)
	open := addSet(t, store, `{"name":"open","servers":["fs"],"port":`+strconv.Itoa(openPort)+`,"open":true}`)
	if !CanServe(keyed) || !CanServe(open) {
		t.Fatal("набор с активным ключом или open должен стартовать")
	}
	if CanServe(&Set{Name: "bare"}) || CanServe(nil) {
		t.Fatal("набор без ключа и не open стартовать не должен")
	}
}

// A failed write must leave memory as it was: memory never runs ahead of disk.
func TestFailedWriteKeepsMemory(t *testing.T) {
	dir := t.TempDir()
	store := openStore(t, dir)
	addServer(t, store, `{"name":"keep","command":["x"]}`)
	servers, sets := len(store.Servers()), len(store.Sets())

	// Непустой каталог на месте registry.json: запись падает и rename его не
	// заменит.
	regPath := filepath.Join(dir, "registry.json")
	if err := os.Remove(regPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(regPath, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(regPath, "keep"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(regPath) })

	if _, err := store.AddServer(json.RawMessage(`{"name":"lost","command":["x"]}`)); err == nil {
		t.Fatal("запись при каталоге вместо registry.json должна падать")
	}
	if _, err := store.AddSet(json.RawMessage(`{"name":"lost","servers":["keep"],"port":` + strconv.Itoa(freePort(t)) + `}`)); err == nil {
		t.Fatal("запись набора при каталоге вместо registry.json должна падать")
	}
	if added, skipped := store.Import(map[string]json.RawMessage{
		"imp": json.RawMessage(`{"command":["x"]}`),
	}); added != nil || len(skipped) == 0 {
		t.Fatalf("Import при ошибке записи: added %v, skipped %v", added, skipped)
	}
	if len(store.Servers()) != servers || len(store.Sets()) != sets {
		t.Fatalf("после ошибки записи состояние изменилось: серверов %d/%d, наборов %d/%d",
			len(store.Servers()), servers, len(store.Sets()), sets)
	}
}

// Sets()/Set() hand out snapshots: writing through them cannot reach the store.
func TestSetSnapshots(t *testing.T) {
	store := openStore(t, t.TempDir())
	addServer(t, store, `{"name":"fs","command":["x"]}`)
	addSet(t, store, `{"name":"demo","servers":["fs"],"port":`+strconv.Itoa(freePort(t))+`}`)

	got := store.Set("demo")
	got.Name = "hacked"
	got.Servers[0] = "gone"
	got.Keys[0].Token = "leak"
	for _, set := range store.Sets() {
		set.Name = "list-hacked"
	}
	kept := store.Set("demo")
	if kept.Name != "demo" || kept.Servers[0] != "fs" || kept.Token == "leak" {
		t.Fatalf("запись через снапшот изменила реестр: %+v", kept)
	}
	if kept.Keys[0].Token == "leak" {
		t.Fatal("ключ в снапшоте тот же массив, что в реестре")
	}

	// Метаданные набора — тоже копия: карта профилей, лимит и notify не
	// должны меняться через снапшот в обход блокировки.
	addSet(t, store, `{"name":"rich","servers":["fs"],"port":`+strconv.Itoa(freePort(t, store.Set("demo").Port))+`,
		"profiles":{"p":{"deny":["alpha/*"]}},"rateLimit":{"perMinute":10},
		"notify":{"webhook":"http://127.0.0.1/hook"}}`)
	rich := store.Set("rich")
	rich.Profiles["p"].Deny[0] = "*"
	rich.Profiles["new"] = &config.Profile{Deny: []string{"*"}}
	rich.RateLimit.PerMinute = 999
	rich.Notify.Webhook = "http://evil.example/hook"
	if kept := store.Set("rich"); kept.Profiles["p"].Deny[0] != "alpha/*" ||
		len(kept.Profiles) != 1 || kept.RateLimit.PerMinute != 10 ||
		kept.Notify.Webhook != "http://127.0.0.1/hook" {
		t.Fatalf("метаданные набора изменены через снапшот: %+v", kept)
	}
}

// Порт, занятый другим набором, — ErrPortBusy: менеджер отвечает 409 через
// errors.Is, не разбирая текст ошибки.
func TestUpdateSetPortBusyIsTyped(t *testing.T) {
	store := openStore(t, t.TempDir())
	addServer(t, store, `{"name":"fs","command":["npx","x"]}`)
	addSet(t, store, `{"name":"a","servers":["fs"]}`)
	addSet(t, store, `{"name":"b","servers":["fs"]}`)
	busy := store.Set("a").Port
	_, err := store.UpdateSet("b", json.RawMessage(`{"port":`+strconv.Itoa(busy)+`}`))
	if !errors.Is(err, ErrPortBusy) {
		t.Fatalf("ошибка = %v, ждали ErrPortBusy", err)
	}
	if want := fmt.Sprintf("порт %d занят набором a", busy); err.Error() != want {
		t.Fatalf("текст ошибки = %q, ждали %q", err.Error(), want)
	}
}

func TestSetValidation(t *testing.T) {
	store := openStore(t, t.TempDir())
	addServer(t, store, `{"name":"fs","command":["npx","x"]}`)

	taken := freePort(t)
	cases := []struct {
		name string
		body string
	}{
		{"сервер не в реестре", `{"name":"demo","servers":["nope"]}`},
		{"autostart не bool", `{"name":"demo","servers":["fs"],"autostart":"true"}`},
		{"open не bool", `{"name":"demo","servers":["fs"],"open":1}`},
		{"порт занят", `{"name":"demo","servers":["fs"],"port":` + strconv.Itoa(taken) + `}`},
	}
	addSet(t, store, `{"name":"taken","servers":["fs"],"port":`+strconv.Itoa(taken)+`}`)
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := store.AddSet(json.RawMessage(tc.body)); err == nil {
				t.Fatal("ожидалась ошибка, набор принят")
			}
		})
	}

	set, err := store.UpdateSet("taken", json.RawMessage(`{"servers":["fs"],"description":"d"}`))
	if err != nil {
		t.Fatalf("UpdateSet: %v", err)
	}
	if set.ID != "taken" || set.Port != taken || len(set.Keys) != 1 {
		t.Errorf("UpdateSet потерял поля: %+v", set)
	}
}

// Пустой набор допустим, а отсутствие ключа servers в правке значит «не
// менять состав», а не «очистить» (решение 0004).
func TestEmptySetAllowed(t *testing.T) {
	store := openStore(t, t.TempDir())

	if set := addSet(t, store, `{"name":"explicit","servers":[]}`); len(set.Servers) != 0 {
		t.Errorf("явный пустой состав: %v", set.Servers)
	}
	if set := addSet(t, store, `{"name":"bare"}`); len(set.Servers) != 0 {
		t.Errorf("набор без ключа servers: %v", set.Servers)
	}

	addServer(t, store, `{"name":"fs","command":["x"]}`)
	full := addSet(t, store, `{"name":"full","servers":["fs"]}`)
	if _, err := store.UpdateSet(full.ID, json.RawMessage(`{"description":"d"}`)); err != nil {
		t.Fatalf("UpdateSet без servers: %v", err)
	}
	if got := store.Set(full.ID); len(got.Servers) != 1 || got.Servers[0] != "fs" {
		t.Errorf("правка без servers стёрла состав: %v", got.Servers)
	}
	if _, err := store.UpdateSet(full.ID, json.RawMessage(`{"servers":[]}`)); err != nil {
		t.Fatalf("UpdateSet с пустым servers: %v", err)
	}
	if got := store.Set(full.ID); len(got.Servers) != 0 {
		t.Errorf("явный [] не очистил состав: %v", got.Servers)
	}
}

// id набора уходит в путь sets/<id>/servers.json, поэтому загрузка обязана
// отбрасывать id вне шаблона, не роняя остальные записи.
func TestLoadDropsSetWithBadID(t *testing.T) {
	dir := t.TempDir()
	body := `{"version":1,"nextPort":9100,"servers":[{"name":"fs","command":["x"]}],"sets":[
		{"id":"ok","name":"ok","servers":["fs"],"port":9100,"keys":[{"id":"k1","token":"t1"},{"id":"../k","token":"t2"}]},
		{"id":"../evil","name":"evil","servers":["fs"],"port":9101,"keys":[{"id":"k2","token":"t3"}]}
	]}`
	if err := os.WriteFile(filepath.Join(dir, RegistryFile), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	store := openStore(t, dir)

	ok := store.Set("ok")
	if ok == nil {
		t.Fatal("целый набор ok не загрузился")
	}
	if len(ok.Keys) != 1 || ok.Keys[0].ID != "k1" {
		t.Errorf("ключи ok = %+v, want только k1", ok.Keys)
	}
	if store.Set("../evil") != nil {
		t.Error("набор с id ../evil не отброшен")
	}
	if len(store.Sets()) != 1 {
		t.Errorf("наборов = %d, want 1", len(store.Sets()))
	}
	if dropped := store.Dropped(); len(dropped) != 1 || !strings.Contains(dropped[0], "../evil") {
		t.Errorf("отчёт о загрузке = %v", dropped)
	}
}

// Опознаватель профиля с опечаткой ("denny") не должен тихо стать пустым
// профилем и разрешить всё: загрузка проверяет блок по сырому файлу, а не по
// разобранной записи, и отбрасывает его с причиной. Ключ, назвавший профиль,
// после этого получает отказ, а не свободу.
func TestLoadDropsBrokenProfiles(t *testing.T) {
	dir := t.TempDir()
	body := `{"version":1,"nextPort":9100,"servers":[{"name":"fs","command":["x"]}],"sets":[
		{"id":"bad","name":"bad","servers":["fs"],"port":9100,
		 "profiles":{"reader":{"denny":["*"]}},
		 "keys":[{"id":"k1","token":"t1","profile":"reader"}]},
		{"id":"good","name":"good","servers":["fs"],"port":9101,
		 "profiles":{"reader":{"deny":["*/*_write"]}}}
	]}`
	if err := os.WriteFile(filepath.Join(dir, RegistryFile), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	store := openStore(t, dir)

	bad := store.Set("bad")
	if bad == nil {
		t.Fatal("набор bad не загрузился")
	}
	if len(bad.Profiles) != 0 {
		t.Fatalf("битый блок оставлен: %+v", bad.Profiles)
	}
	if dropped := store.Dropped(); len(dropped) != 1 || !strings.Contains(dropped[0], "profiles набора \"bad\" отброшены") {
		t.Fatalf("отчёт о загрузке = %v", dropped)
	}
	// Ключ с несуществующим профилем сохранён: отказ даёт гейт, а не загрузка.
	if len(bad.Keys) != 1 || bad.Keys[0].Profile != "reader" {
		t.Fatalf("ключ потерял имя профиля: %+v", bad.Keys)
	}

	if good := store.Set("good"); good == nil || good.Profiles["reader"] == nil {
		t.Fatal("годный блок соседнего набора пострадал")
	}

	// Канонический файл больше не несёт опечатку: её не вернуть следующей
	// записью, а отчёт о потере уже отдан.
	raw, err := os.ReadFile(filepath.Join(dir, RegistryFile))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "denny") {
		t.Fatalf("опечатка осталась в registry.json: %s", raw)
	}
}

// Отсутствующий блок и null остаются в прежнем смысле: ключ без профиля и
// набор без профилей.
func TestLoadKeepsSetsWithoutProfiles(t *testing.T) {
	dir := t.TempDir()
	body := `{"version":1,"nextPort":9100,"servers":[{"name":"fs","command":["x"]}],"sets":[
		{"id":"none","name":"none","servers":["fs"],"port":9100},
		{"id":"null","name":"null","servers":["fs"],"port":9101,"profiles":null}
	]}`
	if err := os.WriteFile(filepath.Join(dir, RegistryFile), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	store := openStore(t, dir)
	if len(store.Sets()) != 2 {
		t.Fatalf("наборов = %d", len(store.Sets()))
	}
	if dropped := store.Dropped(); len(dropped) != 0 {
		t.Fatalf("отчёт о загрузке = %v", dropped)
	}
}

func TestKeyOpsMissingSet(t *testing.T) {
	store := openStore(t, t.TempDir())
	if _, err := store.IssueKey("nope", "", ""); err == nil || !strings.Contains(err.Error(), "набор nope не найден") {
		t.Errorf("IssueKey: err = %v", err)
	}
	if _, err := store.RevokeKey("nope", "k"); err == nil || !strings.Contains(err.Error(), "набор nope не найден") {
		t.Errorf("RevokeKey: err = %v", err)
	}
}

// permissions приходят тем же JSON, что читает config.Load для servers.json:
// панель пишет блок в реестр, browse читает его оттуда, а не из воздуха.
func TestServerPermissionsRoundTrip(t *testing.T) {
	dir := t.TempDir()
	store := openStore(t, dir)
	srv := addServer(t, store, `{"name":"alpha","command":["x"],"permissions":{"default":"deny","rules":[{"pattern":"read_*","action":"allow"}]}}`)
	if srv.Permissions == nil || srv.Permissions.Default != config.PermissionDeny || len(srv.Permissions.Rules) != 1 {
		t.Fatalf("permissions не разобраны: %+v", srv.Permissions)
	}
	reopened := openStore(t, dir).Server("alpha")
	if reopened == nil || reopened.Permissions == nil || reopened.Permissions.Rules[0].Pattern != "read_*" {
		t.Fatalf("permissions не пережили перезагрузку: %+v", reopened)
	}
	// Патч без поля блок сохраняет, явный null — убирает (как transport).
	if got, err := store.UpdateServer("alpha", json.RawMessage(`{"description":"d"}`)); err != nil || got.Permissions == nil {
		t.Fatalf("патч без permissions потерял блок: %+v %v", got, err)
	}
	if got, err := store.UpdateServer("alpha", json.RawMessage(`{"permissions":null}`)); err != nil || got.Permissions != nil {
		t.Fatalf("явный null не убрал permissions: %+v %v", got, err)
	}
}

// Заражённый registry.json: `_configError` от старой записи не должен осесть в
// памяти и пережить каноническую перезапись при Open.
func TestConfigErrorScrubbedFromInfectedFile(t *testing.T) {
	dir := t.TempDir()
	body := `{"version":1,"nextPort":9100,"servers":[{"name":"broken","command":["nope"],"_configError":"битый"}],"sets":[]}`
	if err := os.WriteFile(filepath.Join(dir, RegistryFile), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	srv := openStore(t, dir).Server("broken")
	if srv == nil {
		t.Fatal("сервер broken не загрузился")
	}
	if srv.ConfigError != "" {
		t.Fatalf("ConfigError из файла остался в памяти: %q", srv.ConfigError)
	}
	raw, err := os.ReadFile(filepath.Join(dir, RegistryFile))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "_configError") {
		t.Fatalf("ключ _configError пережил перезапись: %s", raw)
	}
}

// PUT с "token" после отзыва всех ключей заводит ключ с новым id. Фиксированный
// LegacyKeyID столкнулся бы с отозванным ключом той же истории, normalizeKeys
// оставил бы отозванный, и показанный владельцу токен молча перестал бы
// работать после перезапуска.
func TestPutTokenAfterAllKeysRevokedSurvivesReload(t *testing.T) {
	dir := t.TempDir()
	body := `{"version":1,"nextPort":9101,"servers":[{"name":"fs","command":["x"]}],"sets":[
		{"id":"old","name":"old","servers":["fs"],"port":9100,"token":"legacy-token"}
	]}`
	if err := os.WriteFile(filepath.Join(dir, RegistryFile), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	store := openStore(t, dir)
	if keys := store.Set("old").Keys; len(keys) != 1 || keys[0].ID != LegacyKeyID {
		t.Fatalf("подготовка: ключи %+v", keys)
	}
	if remaining, err := store.RevokeKey("old", LegacyKeyID); err != nil || remaining != 0 {
		t.Fatalf("отзыв единственного ключа: remaining=%d err=%v", remaining, err)
	}

	const fresh = "fresh-token-0123456789abcdef0123456789abcdef"
	if _, err := store.UpdateSet("old", json.RawMessage(`{"token":"`+fresh+`"}`)); err != nil {
		t.Fatalf("PUT token: %v", err)
	}

	set := openStore(t, dir).Set("old")
	if got := ActiveTokens(set.Keys); len(got) != 1 || got[0] != fresh {
		t.Fatalf("после перезагрузки действующие токены = %v, want %q", got, fresh)
	}
	if set.Token != fresh {
		t.Errorf("token после перезагрузки = %q, want %q", set.Token, fresh)
	}
	legacy := 0
	for _, key := range set.Keys {
		if key.ID == LegacyKeyID {
			legacy++
		}
	}
	if legacy != 1 {
		t.Errorf("ключей legacy в истории = %d, want 1: %+v", legacy, set.Keys)
	}
}

// C5 3.1: маска "***" в новом сервере значит «оставить сохранённое», а
// сохранённого у нового нет — она отбрасывается, а не становится секретом.
func TestAddServerDropsMaskedValues(t *testing.T) {
	dir := t.TempDir()
	store := openStore(t, dir)
	srv := addServer(t, store, `{"name":"alpha","command":["x"],
		"oauth":{"clientId":"id-1","clientSecret":"***"},
		"env":{"API_KEY":"***","PLAIN":"v"},
		"headers":{"Authorization":"***","X-Keep":"k"}}`)
	if srv.OAuth == nil || srv.OAuth.ClientID != "id-1" {
		t.Fatalf("oauth потерян: %+v", srv.OAuth)
	}
	if srv.OAuth.ClientSecret != "" {
		t.Fatalf("clientSecret сохранил маску: %q", srv.OAuth.ClientSecret)
	}
	if _, ok := srv.Env["API_KEY"]; ok || srv.Env["PLAIN"] != "v" {
		t.Fatalf("env маска не отброшена: %v", srv.Env)
	}
	if _, ok := srv.Headers["Authorization"]; ok || srv.Headers["X-Keep"] != "k" {
		t.Fatalf("headers маска не отброшена: %v", srv.Headers)
	}
	raw, err := os.ReadFile(filepath.Join(dir, RegistryFile))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "***") {
		t.Fatalf("в registry.json осталась маска: %s", raw)
	}
}
