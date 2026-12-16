package downstream

import (
	"net/url"
	"os"
	"runtime"
	"sort"
	"strings"

	"github.com/akrhin/mcprig/internal/config"
)

// baseEnvKeep — что stdio-сервер получает по умолчанию. Остальное окружение
// владельца (ключи, токены, прокси-креды) вниз не уходит: пакет, который
// выгребает os.Environ(), не должен видеть чужие секреты.
var baseEnvKeep = map[string]bool{
	"PATH": true, "HOME": true, "LANG": true, "TZ": true, "TMPDIR": true,
	"NODE_EXTRA_CA_CERTS": true,
	// Windows: системные пути и каталоги профиля нужны любому процессу,
	// иначе не найти COMSPEC/Program Files/TEMP.
	"SYSTEMROOT": true, "COMSPEC": true, "PATHEXT": true,
	"USERPROFILE": true, "APPDATA": true, "LOCALAPPDATA": true,
	"TEMP": true, "TMP": true, "SYSTEMDRIVE": true, "WINDIR": true,
	"ProgramFiles": true, "ProgramFiles(x86)": true, "ProgramData": true,
	"NUMBER_OF_PROCESSORS": true, "PROCESSOR_ARCHITECTURE": true,
	// Прокси — адрес сети, а не секрет; без них stdio-сервер за прокси видит
	// «нет сети» и врёт про аутентификацию. Прокси-креды (user:pass@ в URL)
	// вниз не уходят: envSelect срезает userinfo, если имя не перечислено явно
	// в envAllow. Значения не логируются.
	"HTTP_PROXY": true, "HTTPS_PROXY": true, "NO_PROXY": true,
	"http_proxy": true, "https_proxy": true, "no_proxy": true,
	"NODE_USE_ENV_PROXY": true,
}

var baseEnvPrefixes = []string{"LC_", "XDG_", "SSL_"}

// reservedName — переменные менеджера и хранилища секретов: вниз не уходят,
// даже когда названы в envAllow. Список один — в config, там же отбивается
// загрузка набора.
func reservedName(name string) bool { return config.ReservedEnvName(name) }

// BaseEnv — whitelist окружения stdio-процесса.
func BaseEnv() []string { return envSelect(nil) }

// EnvFor — BaseEnv плюс переменные из srv.EnvAllow: сервер получает из
// окружения владельца только то, что перечислено явно.
func EnvFor(srv *config.Server) []string {
	if srv == nil {
		return BaseEnv()
	}
	return envSelect(srv.EnvAllow)
}

func envSelect(extra []string) []string {
	want := make(map[string]bool, len(extra))
	for _, name := range extra {
		want[name] = true
	}
	out := make([]string, 0, 32)
	for _, kv := range os.Environ() {
		name, _, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		if reservedName(name) {
			continue
		}
		if envKept(name, want) {
			out = append(out, kv)
			continue
		}
		if !envKept(name, baseEnvKeep) && !hasEnvPrefix(name) {
			continue
		}
		if isProxyVar(name) {
			value := kv[len(name)+1:]
			clean, ok := stripProxyUserinfo(value)
			if !ok {
				continue
			}
			kv = name + "=" + clean
		}
		out = append(out, kv)
	}
	sort.Strings(out)
	return out
}

// proxyVars — прокси-переменные из baseEnvKeep, в URL которых может быть
// user:pass@: их userinfo срезается, если имя не названо явно в envAllow.
func isProxyVar(name string) bool {
	switch strings.ToLower(name) {
	case "http_proxy", "https_proxy":
		return true
	}
	return false
}

// stripProxyUserinfo убирает user:pass@ из URL прокси. Некорректный URL с «@»
// не пропускаем целиком: иначе креды прошли бы мимо разбора.
func stripProxyUserinfo(value string) (string, bool) {
	u, err := url.Parse(value)
	if err != nil {
		if strings.Contains(value, "@") {
			return "", false
		}
		return value, true
	}
	if u.User == nil {
		// url.Parse принимает "user:pass@proxy:3128" и "http:user:pass@proxy"
		// за схему с opaque-частью, а httpproxy/curl читают эти формы как
		// креды: без «@» оставляем как есть, с ним — fail-closed, иначе
		// пароль прошёл бы мимо срезания userinfo.
		if strings.Contains(value, "@") {
			return "", false
		}
		return value, true
	}
	u.User = nil
	return u.String(), true
}

// envKept: имена переменных Windows регистронезависимы (SystemRoot и
// SYSTEMROOT — одна переменная), на Unix — точное совпадение.
func envKept(name string, set map[string]bool) bool {
	if set[name] {
		return true
	}
	if runtime.GOOS != "windows" {
		return false
	}
	for k := range set {
		if strings.EqualFold(k, name) {
			return true
		}
	}
	return false
}

func hasEnvPrefix(name string) bool {
	for _, prefix := range baseEnvPrefixes {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}
