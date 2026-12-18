package downstream

import (
	"os"
	"runtime"
	"strings"
	"testing"

	"github.com/akrhin/mcprig/internal/config"
)

// Окружение — граница доверия: ключ хоста вниз не уходит, пока его не
// перечислили в envAllow.
func TestEnvWhitelist(t *testing.T) {
	t.Setenv("MCPRIG_TEST_SECRET", "s3cr3t")
	t.Setenv("OWN_SECRET", "own")
	t.Setenv("LC_ALL", "C")
	t.Setenv("XDG_DATA_HOME", "/tmp/x")

	got := strings.Join(EnvFor(&config.Server{}), "\n")
	if strings.Contains(got, "MCPRIG_TEST_SECRET") {
		t.Fatalf("секрет хоста утёк в сервер: %s", got)
	}
	for _, want := range []string{"PATH=", "LC_ALL=C", "XDG_DATA_HOME=/tmp/x"} {
		if !strings.Contains(got, want) {
			t.Errorf("whitelist потерял %q: %s", want, got)
		}
	}

	// envAllow — единственный способ провести переменную владельца вниз.
	got = strings.Join(EnvFor(&config.Server{EnvAllow: []string{"OWN_SECRET"}}), "\n")
	if !strings.Contains(got, "OWN_SECRET=own") {
		t.Fatalf("envAllow не сработал: %s", got)
	}
	if strings.Contains(strings.Join(BaseEnv(), "\n"), "OWN_SECRET") {
		t.Error("BaseEnv не должен знать про envAllow")
	}
	if _, ok := os.LookupEnv("MCPRIG_TEST_SECRET"); !ok {
		t.Fatal("t.Setenv не сработал")
	}
}

// Прокси-переменные — часть whitelist: без них сервер за прокси не выходит в
// сеть и отвечает «нет сети» вместо настоящего отказа.
func TestEnvKeepProxyVariables(t *testing.T) {
	proxies := map[string]string{
		"HTTP_PROXY":         "http://proxy:3128",
		"HTTPS_PROXY":        "http://proxy:3128",
		"NO_PROXY":           "localhost,127.0.0.1",
		"http_proxy":         "http://proxy:3128",
		"https_proxy":        "http://proxy:3128",
		"no_proxy":           "localhost,127.0.0.1",
		"NODE_USE_ENV_PROXY": "1",
		"OWN_PROXY_IV":       "не прокси",
	}
	for name, value := range proxies {
		t.Setenv(name, value)
	}

	env := EnvFor(&config.Server{})
	got := strings.Join(env, "\n")
	for name, value := range proxies {
		if name == "OWN_PROXY_IV" {
			continue
		}
		if runtime.GOOS == "windows" {
			// Имена переменных Windows регистронезависимы: NO_PROXY и no_proxy —
			// одна переменная, окружение хранит одно написание.
			found := false
			for _, kv := range env {
				k, v, ok := strings.Cut(kv, "=")
				if ok && strings.EqualFold(k, name) && v == value {
					found = true
					break
				}
			}
			if !found {
				t.Errorf("прокси %s не дошёл до сервера: %s", name, got)
			}
			continue
		}
		if !strings.Contains(got, name+"="+value) {
			t.Errorf("прокси %s не дошёл до сервера: %s", name, got)
		}
	}
	if strings.Contains(strings.ToUpper(got), "OWN_PROXY_IV") {
		t.Errorf("whitelist перестал быть fail-closed: %s", got)
	}
}

// Windows-переменные системных путей и профиля — часть whitelist: без них
// stdio-сервер не найдёт COMSPEC/Program Files/TEMP.
func TestEnvKeepWindowsVariables(t *testing.T) {
	windowsVars := []string{
		"SYSTEMROOT", "COMSPEC", "PATHEXT", "USERPROFILE", "APPDATA",
		"LOCALAPPDATA", "TEMP", "TMP", "SYSTEMDRIVE", "WINDIR",
		"ProgramFiles", "ProgramFiles(x86)", "ProgramData",
		"NUMBER_OF_PROCESSORS", "PROCESSOR_ARCHITECTURE",
	}
	for _, name := range windowsVars {
		t.Setenv(name, "value")
	}
	env := EnvFor(&config.Server{})
	got := strings.Join(env, "\n")
	for _, name := range windowsVars {
		found := false
		for k := range baseEnvKeep {
			if strings.EqualFold(k, name) {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("в baseEnvKeep нет Windows-переменной %s (без учёта регистра)", name)
		}
		if runtime.GOOS == "windows" {
			// Имена переменных Windows регистронезависимы, а окружение хранит
			// исходное написание (SystemRoot, ComSpec, windir): сверяем без
			// учёта регистра и требуем, чтобы значение дошло.
			if v, ok := envValueFold(env, name); !ok || v != "value" {
				t.Errorf("whitelist потерял Windows-переменную %s: %s", name, got)
			}
			continue
		}
		if !strings.Contains(got, name+"=value") {
			t.Errorf("whitelist потерял Windows-переменную %s: %s", name, got)
		}
	}
}

// Резервные имена не зависят от регистра: mcprig_*/bao_* не уходят вниз
// даже явным envAllow — на Windows LookupEnv нашёл бы MCPRIG_* по нижнему
// написанию.
func TestReservedEnvCaseInsensitive(t *testing.T) {
	names := []string{"mcprig_leaktest", "bao_token", "openbao_token"}
	for _, name := range names {
		t.Setenv(name, "secret")
	}
	got := EnvFor(&config.Server{EnvAllow: names})
	joined := strings.Join(got, "\n")
	for _, name := range names {
		if strings.Contains(strings.ToLower(joined), name+"=") {
			t.Errorf("резервное %s ушло вниз: %s", name, joined)
		}
	}
}

// Резервные имена не доходят до exec.Cmd.Env, даже когда перечислены в
// envAllow или заданы в env сервера.
func TestReservedEnvNeverPassesDown(t *testing.T) {
	reserved := []string{"MCPRIG_LEAKTEST", "BAO_TOKEN", "OPENBAO_TOKEN"}
	for _, name := range reserved {
		t.Setenv(name, "secret")
	}
	srv := &config.Server{EnvAllow: reserved}
	cmdEnv := strings.Join(append(withoutReserved(EnvFor(srv)),
		flatten(map[string]string{"OPENBAO_TOKEN": "x", "OWN": "1"})...), "\n")
	for _, name := range reserved {
		if strings.Contains(cmdEnv, name+"=") {
			t.Errorf("%s ушёл вниз: %s", name, cmdEnv)
		}
	}
	if !strings.Contains(cmdEnv, "OWN=1") {
		t.Errorf("свой env сервера потерян: %s", cmdEnv)
	}
}

// Прокси-креды в URL (user:pass@) вниз не уходят: userinfo срезается у
// переменных из whitelist, а явный envAllow по-прежнему передаёт значение как
// есть — владелец назвал переменную намеренно.
func TestEnvStripsProxyCredentials(t *testing.T) {
	raw := "http://user:supersecret@proxy:8080"
	names := []string{"HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy"}
	for _, name := range names {
		t.Setenv(name, raw)
	}

	env := EnvFor(&config.Server{})
	for _, name := range names {
		v, ok := envValueFold(env, name)
		if !ok {
			t.Fatalf("%s потерян из whitelist: %v", name, env)
		}
		if v != "http://proxy:8080" {
			t.Fatalf("%s = %q, ждали http://proxy:8080 без кредов", name, v)
		}
	}

	env = EnvFor(&config.Server{EnvAllow: names})
	for _, name := range names {
		v, ok := envValueFold(env, name)
		if !ok || v != raw {
			t.Fatalf("явный envAllow %s = %q (ok=%v), ждали %q", name, v, ok, raw)
		}
	}
}

// Битый proxy-URL с '@' url.Parse не разбирает: переменная из whitelist
// отбрасывается целиком (fail-closed), иначе креды прошли бы мимо срезания
// userinfo. Явный envAllow по-прежнему передаёт значение как есть.
func TestEnvDropsMalformedProxyWithCredentials(t *testing.T) {
	names := []string{"HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy"}
	for _, raw := range []string{
		"://user:supersecret@proxy",
		"http://user:supersecret@proxy:badport/",
	} {
		for _, name := range names {
			t.Setenv(name, raw)
		}
		env := EnvFor(&config.Server{})
		for _, name := range names {
			if v, ok := envValueFold(env, name); ok {
				t.Fatalf("%s с битым URL %q не отброшен: %q", name, raw, v)
			}
		}
		env = EnvFor(&config.Server{EnvAllow: names})
		for _, name := range names {
			if v, ok := envValueFold(env, name); !ok || v != raw {
				t.Fatalf("явный envAllow %s = %q (ok=%v), ждали %q", name, v, ok, raw)
			}
		}
	}
}

// URL без "//" и с opaque-частью url.Parse разбирает без ошибки (scheme=user
// или scheme=http, User==nil), но httpproxy/curl читают «@» как userinfo:
// такие значения без явного envAllow отбрасываются целиком, с envAllow
// передаются как есть.
func TestEnvDropsOpaqueProxyCredentials(t *testing.T) {
	names := []string{"HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy"}
	for _, raw := range []string{
		"user:supersecret@proxy:8080",
		"http:user:supersecret@proxy",
	} {
		for _, name := range names {
			t.Setenv(name, raw)
		}
		env := EnvFor(&config.Server{})
		for _, name := range names {
			if v, ok := envValueFold(env, name); ok {
				t.Fatalf("%s с userinfo без envAllow не отброшен: %q", name, v)
			}
		}
		env = EnvFor(&config.Server{EnvAllow: names})
		for _, name := range names {
			if v, ok := envValueFold(env, name); !ok || v != raw {
				t.Fatalf("явный envAllow %s = %q (ok=%v), ждали %q", name, v, ok, raw)
			}
		}
	}
}

func envValueFold(env []string, name string) (string, bool) {
	for _, kv := range env {
		k, v, ok := strings.Cut(kv, "=")
		if ok && strings.EqualFold(k, name) {
			return v, true
		}
	}
	return "", false
}
