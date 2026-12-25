package config

import (
	"math"
	"net"
	"strings"
	"unicode"
)

// secretNameTokens — слова имени поля, которые обещают секрет. Сравнение
// по целому слову, а не подстрокой: иначе «keywords» и «monkey» маскировались
// бы из-за KEY внутри, портя обычные данные инструмента.
var secretNameTokens = map[string]bool{
	"AUTHORIZATION": true,
	"TOKEN":         true,
	"TOKENS":        true,
	"SECRET":        true,
	"SECRETS":       true,
	"KEYS":          true,
	"PASSWORD":      true,
	"PASSWORDS":     true,
	"PASSWD":        true,
	"PASS":          true,
	"PASSPHRASE":    true,
	"PASSPHRASES":   true,
	"PASSCODE":      true,
	"PASSCODES":     true,
	"PWD":           true,
	"PW":            true,
	"CREDENTIAL":    true,
	"CREDENTIALS":   true,
	"APIKEY":        true,
	"APIKEYS":       true,
	"PRIVATEKEY":    true,
	"BEARER":        true,
	"KEY":           true,
}

// secretNameSuffixes ловит склеенные ALL-CAPS имена вроде PGPASSWORD и
// DBPASS, где токенизатор не видит границы слова. KEY не входит, иначе
// «monkey» стал бы секретом.
var secretNameSuffixes = []string{
	"PASSWORD", "PASSWORDS", "PASSWD",
	"PASSPHRASE", "PASSPHRASES", "PASSCODE", "PASSCODES",
	"CREDENTIALS", "CREDENTIAL",
	"SECRETS", "SECRET",
	"TOKENS", "TOKEN",
	"PWD", "PW",
	"PASS",
}

// secretNameSuffixExceptions — слова, которые лишь оканчиваются на суффикс:
// «compass» не пароль, хотя заканчивается на PASS.
var secretNameSuffixExceptions = map[string]bool{
	"COMPASS":  true,
	"BYPASS":   true,
	"SURPASS":  true,
	"TRESPASS": true,
	"WINDPASS": true,
}

// IsSecretName сообщает, обещает ли имя поля секрет. Прокси маскирует
// непустое строковое значение под таким именем, даже когда самого значения
// нет в инвентаре: сигнал здесь — имя, а не значение.
func IsSecretName(name string) bool {
	for _, token := range splitFieldName(name) {
		if secretNameTokens[strings.ToUpper(token)] {
			return true
		}
	}
	up := strings.ToUpper(name)
	if secretNameSuffixExceptions[up] {
		return false
	}
	for _, suffix := range secretNameSuffixes {
		if len(up) > len(suffix) && strings.HasSuffix(up, suffix) {
			return true
		}
	}
	return false
}

// IsSecretValue сообщает, несёт ли значение явную форму секрета. Панель
// маскирует по имени поля всегда, а по значению — только когда оно само
// выдаёт себя: известный префикс токена, URL с учётными данными или длинная
// high-entropy строка без формы URL/пути/хоста/IP. Прежний порог «8 символов»
// прятал в редакторе сердца URL, хосты и пути и мешал настраивать сервер.
// Инвентарь секретов прокси (config/secrets.go) этой функцией не пользуется,
// поэтому вывод инструментов и логи маскируются как раньше.
func IsSecretValue(value string) bool {
	value = strings.TrimSpace(value)
	if value == "" {
		return false
	}
	if len(value) > len("bearer ") && strings.EqualFold(value[:len("bearer ")], "bearer ") {
		return true
	}
	for _, prefix := range secretValuePrefixes {
		if strings.HasPrefix(value, prefix) {
			return true
		}
	}
	if urlHasCredentials(value) {
		return true
	}
	return highEntropyValue(value)
}

// secretValuePrefixes — начала известных токенов: OpenAI, GitHub, GitLab,
// Arcane, Slack, AWS и JWT. Это явная форма, длина здесь не важна.
var secretValuePrefixes = []string{"sk-", "ghp_", "ghs_", "glpat-", "arc_", "xoxb-", "AKIA", "eyJ"}

// urlHasCredentials отличает адрес с учётными данными (user:pass@host) от
// обычного: секрет в адресе маскируется, а сам URL под безобидным именем — нет.
// Схема не обязательна: DSN вида user:pass@tcp(host)/db тоже несёт пароль.
func urlHasCredentials(value string) bool {
	if scheme := strings.Index(value, "://"); scheme >= 0 {
		rest := value[scheme+3:]
		at := strings.IndexByte(rest, '@')
		if at <= 0 {
			return false
		}
		slash := strings.IndexByte(rest, '/')
		return slash < 0 || at < slash
	}
	at := strings.IndexByte(value, '@')
	if at <= 0 || strings.ContainsAny(value, " \t\r\n") {
		return false
	}
	return strings.IndexByte(value[:at], ':') > 0
}

const (
	minSecretTokenLen     = 24
	minSecretTokenEntropy = 4.0
)

// highEntropyValue ищет длинный токен по форме: высокая энтропия и буквы с
// цифрами, но не URL, путь, хост:порт, хост, IP, число или слово. Голый hex
// от 32 символов — тоже токен: у него энтропия ниже порога, но форма
// однозначная.
func highEntropyValue(value string) bool {
	if len(value) < minSecretTokenLen || strings.ContainsAny(value, " \t\r\n") {
		return false
	}
	if strings.Contains(value, "://") || strings.ContainsAny(value, `/\`) {
		return false
	}
	if net.ParseIP(value) != nil || isHostPort(value) || isHostname(value) || isUUID(value) {
		return false
	}
	var letter, digit bool
	for _, r := range value {
		letter = letter || unicode.IsLetter(r)
		digit = digit || unicode.IsDigit(r)
	}
	// Слово без цифры (в т.ч. camelCase) и число без буквы — настройка, не токен.
	if !letter || !digit {
		return false
	}
	if len(value) >= 32 && isHex(value) {
		return true
	}
	return shannonEntropy(value) >= minSecretTokenEntropy
}

// isHostPort: host:port, включая IPv4 и IPv6 в скобках.
func isHostPort(value string) bool {
	host, port, err := net.SplitHostPort(value)
	if err != nil || host == "" || port == "" {
		return false
	}
	for _, r := range port {
		if !unicode.IsDigit(r) {
			return false
		}
	}
	return true
}

// isHostname: метки через точку, буквы/цифры/дефис. Версия вида v2.1.0-rc.3
// тоже попадает сюда и остаётся видимой.
func isHostname(value string) bool {
	if !strings.Contains(value, ".") {
		return false
	}
	for _, label := range strings.Split(value, ".") {
		if label == "" {
			return false
		}
		for _, r := range label {
			if !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-' {
				return false
			}
		}
	}
	return true
}

// isJWT узнаёт три base64url-сегмента JWT через точку: первый начинается с
// "eyJ" (base64url от `{"`) и не короче 12 символов. isHostname видит такую
// строку как DNS-имя, поэтому проверка идёт до него.
func isJWT(value string) bool {
	parts := strings.Split(value, ".")
	if len(parts) != 3 {
		return false
	}
	for _, part := range parts {
		if part == "" {
			return false
		}
		for _, r := range part {
			if !isBase64URLRune(r) {
				return false
			}
		}
	}
	return len(parts[0]) >= 12 && strings.HasPrefix(parts[0], "eyJ")
}

func isBase64URLRune(r rune) bool {
	return 'A' <= r && r <= 'Z' || 'a' <= r && r <= 'z' || '0' <= r && r <= '9' || r == '-' || r == '_'
}

func isHex(value string) bool {
	for _, r := range value {
		if !isHexRune(r) {
			return false
		}
	}
	return true
}

func isHexRune(r rune) bool {
	return ('0' <= r && r <= '9') || ('a' <= r && r <= 'f') || ('A' <= r && r <= 'F')
}

// isUUID узнаёт форму 8-4-4-4-12 hex с дефисами: под несекретным именем это
// идентификатор, а не токен, даже если длина и энтропия похожи на секрет.
func isUUID(value string) bool {
	if len(value) != 36 {
		return false
	}
	for i, r := range value {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if r != '-' {
				return false
			}
			continue
		}
		if !isHexRune(r) {
			return false
		}
	}
	return true
}

func shannonEntropy(value string) float64 {
	counts := make(map[rune]float64, len(value))
	var total float64
	for _, r := range value {
		counts[r]++
		total++
	}
	var entropy float64
	for _, count := range counts {
		p := count / total
		entropy -= p * math.Log2(p)
	}
	return entropy
}

// splitFieldName делит имя поля на слова по не-алфавитно-цифровым символам и
// границам camelCase: accessToken → access, Token; APIKey → API, Key.
func splitFieldName(name string) []string {
	runes := []rune(name)
	var out []string
	var word []rune
	flush := func() {
		if len(word) > 0 {
			out = append(out, string(word))
			word = word[:0]
		}
	}
	for i, r := range runes {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			flush()
			continue
		}
		if len(word) > 0 && unicode.IsUpper(r) {
			prev := word[len(word)-1]
			nextLower := i+1 < len(runes) && unicode.IsLower(runes[i+1])
			// Новая столица после строчной/цифры или конец аббревиатуры
			// перед строчной: «APIKey» → «API» + «Key».
			if unicode.IsLower(prev) || unicode.IsDigit(prev) || (unicode.IsUpper(prev) && nextLower) {
				flush()
			}
		}
		word = append(word, r)
	}
	flush()
	return out
}
