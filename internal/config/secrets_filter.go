package config

import (
	"net"
	"net/url"
	"strings"
	"unicode"
)

const (
	minNamedSecretLen     = 4
	minRandomTokenLen     = 16
	minRandomTokenEntropy = 3.5
	maxURLOpaqueDepth     = 3
)

// appendSecretValues добавляет в инвентарь только те значения env/заголовка,
// которые нельзя выпускать наружу, но не превращает обычные настройки в маску.
// Сигнал — секретное имя поля, пароль/секретный параметр в URL или форма
// случайного токена; остальное (режимы, пути, хосты, JSON, стоп-слова)
// остаётся видимым.
func appendSecretValues(out []string, name, value string) []string {
	value = strings.TrimSpace(value)
	if value == "" {
		return out
	}
	if isSecretFieldName(name) {
		for _, v := range secretFieldValues(value) {
			if len(v) >= minNamedSecretLen {
				out = appendUnique(out, v)
			}
		}
		if isCookieFieldName(name) {
			out = appendCookieSecrets(out, value)
		}
		return out
	}
	if strings.Contains(value, "://") {
		return appendURLSecrets(out, value)
	}
	if urlHasCredentials(value) {
		return appendDSNSecrets(out, value)
	}
	if next := appendKeyValueSecrets(out, value); len(next) > len(out) {
		return next
	}
	if isRandomToken(value) {
		out = appendUnique(out, value)
	}
	return out
}

// secretFieldValues возвращает значение секретного поля после снятия схемы
// Authorization. Bearer сохраняет прежнюю форму (только токен), прочие схемы
// (Basic/Token/Digest) дают и остаток, и исходную строку целиком. Слово схемы
// без токена (token/basic/digest/bearer) — само значение; короткий остаток
// маскируется только полной строкой схемы ("Bearer abc"), не голым словом.
func secretFieldValues(value string) []string {
	scheme, rest, ok := splitAuthScheme(value)
	if !ok {
		if len(value) >= minNamedSecretLen {
			return []string{value}
		}
		return nil
	}
	if rest == "" {
		if trimmed := strings.TrimSpace(value); len(trimmed) >= minNamedSecretLen {
			return []string{trimmed}
		}
		return nil
	}
	if scheme == "bearer" {
		if len(rest) >= minNamedSecretLen {
			return []string{rest}
		}
		if len(value) >= minNamedSecretLen {
			return []string{value}
		}
		return nil
	}
	var out []string
	if len(rest) >= minNamedSecretLen {
		out = append(out, rest)
	}
	if len(value) >= minNamedSecretLen {
		out = appendUnique(out, value)
	}
	return out
}

// splitAuthScheme отрезает первое слово заголовка, если это схема
// Authorization; регистр не важен.
func splitAuthScheme(value string) (scheme, rest string, ok bool) {
	for _, s := range []string{"bearer", "basic", "token", "digest"} {
		if len(value) == len(s) && strings.EqualFold(value, s) {
			return s, "", true
		}
		if len(value) > len(s) && strings.EqualFold(value[:len(s)], s) &&
			(value[len(s)] == ' ' || value[len(s)] == '\t') {
			return s, strings.TrimSpace(value[len(s)+1:]), true
		}
	}
	return "", "", false
}

// isCookieFieldName узнаёт поля куки, для которых значение разбирается на
// пары name=value. Атрибуты вроде COOKIE_PATH сюда не доходят: их отсекает
// isSecretFieldName.
func isCookieFieldName(name string) bool {
	for _, token := range splitFieldName(name) {
		switch strings.ToUpper(token) {
		case "COOKIE", "COOKIES":
			return true
		}
	}
	return false
}

// appendCookieSecrets кладёт в инвентарь пары name=value, отдельные значения
// и исходную строку: эхо может повторить куку целиком или по частям.
func appendCookieSecrets(out []string, value string) []string {
	if len(value) >= minNamedSecretLen {
		out = appendUnique(out, value)
	}
	for _, pair := range strings.Split(value, ";") {
		pair = strings.TrimSpace(pair)
		if pair == "" {
			continue
		}
		name, val, found := strings.Cut(pair, "=")
		if !found {
			continue
		}
		name = strings.TrimSpace(name)
		val = strings.TrimSpace(val)
		if isCookieAttribute(name) {
			continue
		}
		normalized := name + "=" + val
		if len(normalized) >= minNamedSecretLen {
			out = appendUnique(out, normalized)
		}
		if len(val) >= minNamedSecretLen {
			out = appendUnique(out, val)
		}
	}
	return out
}

// isCookieAttribute узнаёт стандартные атрибуты Cookie/Set-Cookie: их значения
// (Path=/, Domain=..., Max-Age=3600) — настройки, а не секреты, и в маску не
// попадают.
func isCookieAttribute(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "path", "domain", "expires", "max-age", "samesite", "secure", "httponly", "priority", "partitioned":
		return true
	}
	return false
}

// isSecretFieldName расширяет IsSecretName токенами AUTH/COOKIE/SIG и парой
// API+KEY: имя разбирается на целые слова, поэтому MONKEY не матчится по KEY.
// Сегмент AUTH/COOKIE перед атрибутом (AUTH_MODE, COOKIE_PATH) — настройка, а
// не секрет.
func isSecretFieldName(name string) bool {
	if IsSecretName(name) {
		return true
	}
	tokens := splitFieldName(name)
	var api bool
	for i, token := range tokens {
		switch strings.ToUpper(token) {
		case "AUTH", "COOKIE", "COOKIES":
			if i+1 < len(tokens) && secretFieldAttribute[strings.ToUpper(tokens[i+1])] {
				continue
			}
			return true
		case "SIG", "SIGNATURE":
			return true
		case "API":
			api = true
		}
	}
	if !api {
		return false
	}
	for _, token := range tokens {
		switch strings.ToUpper(token) {
		case "KEY", "KEYS", "APIKEY", "APIKEYS":
			return true
		}
	}
	return false
}

// secretFieldAttribute — следующие сегменты AUTH/COOKIE, которые называют
// атрибут настройки, а не значение секрета.
var secretFieldAttribute = map[string]bool{
	"MODE":     true,
	"TYPE":     true,
	"METHOD":   true,
	"PATH":     true,
	"DOMAIN":   true,
	"NAME":     true,
	"MAX":      true,
	"AGE":      true,
	"EXPIRES":  true,
	"SAMESITE": true,
}

// appendURLSecrets берёт из URL только учётные данные: пароль (в raw и
// percent-decoded виде), секретный username/сегмент пути и значения
// query-параметров с секретным именем. Хост, порт и обычный путь остаются
// видимыми, а URL без них в инвентарь не попадает. Opaque-адрес (JDBC:
// jdbc:postgresql://user:pass@host/db) разбирается рекурсивно до внутреннего
// URL: иначе его userinfo не виден, а глубина ограничена maxURLOpaqueDepth.
func appendURLSecrets(out []string, value string) []string {
	return appendURLSecretsDepth(out, value, 1)
}

func appendURLSecretsDepth(out []string, value string, depth int) []string {
	u, err := url.Parse(value)
	if err != nil {
		return appendRawURLSecrets(out, value)
	}
	if u.Opaque != "" && strings.Contains(u.Opaque, "://") {
		if depth >= maxURLOpaqueDepth {
			return appendRawURLSecrets(out, u.Opaque)
		}
		return appendURLSecretsDepth(out, u.Opaque, depth+1)
	}
	if u.User != nil {
		username := u.User.Username()
		password, hasPassword := u.User.Password()
		if hasPassword && password != "" {
			raw := rawURLPassword(value)
			if len(password) >= minNamedSecretLen {
				out = appendUnique(out, password)
				if raw != password && len(raw) >= minNamedSecretLen {
					out = appendUnique(out, raw)
				}
			} else {
				if trimmed := strings.TrimSpace(value); len(trimmed) >= minNamedSecretLen {
					out = appendUnique(out, trimmed)
				}
				if info := u.User.String(); len(info) >= minNamedSecretLen {
					out = appendUnique(out, info)
				}
				if raw != password && len(raw) >= minNamedSecretLen {
					out = appendUnique(out, raw)
				}
			}
		}
		if secretURLUsername(username) {
			out = appendUnique(out, username)
		}
	}
	for _, segment := range strings.Split(u.Path, "/") {
		if segment == "" {
			continue
		}
		for _, secret := range pathSegmentSecrets(segment) {
			out = appendUnique(out, secret)
		}
	}
	if u.RawQuery != "" {
		out = appendURLQuerySecrets(out, u.RawQuery)
	}
	return out
}

// appendRawURLSecrets — запасной разбор, когда url.Parse споткнулся о кривой
// percent-escape или пробел в userinfo: raw-пароль и raw query всё равно
// обязаны попасть в инвентарь.
func appendRawURLSecrets(out []string, value string) []string {
	out = appendDecodedSecret(out, rawURLPassword(value))
	if q := strings.IndexByte(value, '?'); q >= 0 {
		query := value[q+1:]
		if i := strings.IndexAny(query, "# \t\r\n\"'"); i >= 0 {
			query = query[:i]
		}
		out = appendURLQuerySecrets(out, query)
	}
	return out
}

// appendURLQuerySecrets разбирает query на k=v и берёт значения секретных
// ключей в raw и percent-decoded форме.
func appendURLQuerySecrets(out []string, rawQuery string) []string {
	for _, part := range strings.Split(rawQuery, "&") {
		rawKey, rawValue, found := strings.Cut(part, "=")
		if !found || rawValue == "" {
			continue
		}
		key, err := url.QueryUnescape(rawKey)
		if err != nil {
			key = rawKey
		}
		if !isSecretFieldName(key) {
			continue
		}
		decoded, err := url.QueryUnescape(rawValue)
		if err != nil {
			decoded = rawValue
		}
		if len(decoded) >= minNamedSecretLen {
			out = appendUnique(out, decoded)
		}
		if rawValue != decoded && len(rawValue) >= minNamedSecretLen {
			out = appendUnique(out, rawValue)
		}
	}
	return out
}

// secretURLUsername: username — секрет только если это длинный токен или
// известный префикс провайдера; обычный user в URL остаётся видимым.
func secretURLUsername(username string) bool {
	if len(username) < 16 {
		return false
	}
	if isUUID(username) || isRandomToken(username) {
		return true
	}
	for _, prefix := range []string{"ghp_", "gho_", "ghs_", "ghr_", "github_pat_", "glpat-"} {
		if strings.HasPrefix(username, prefix) {
			return true
		}
	}
	return false
}

// pathSegmentSecrets ищет токен в сегменте пути. Telegram-токен после «bot»
// маскируется без префикса, чтобы в URL осталось bot***.
func pathSegmentSecrets(segment string) []string {
	if strings.HasPrefix(segment, "bot") && len(segment) > len("bot") {
		token := segment[len("bot"):]
		if isRandomToken(token) {
			return []string{token}
		}
		// Telegram bot token: "123456:AA..." — без двоеточия форма проверяется
		// как обычный токен, а маскируется настоящий токен с двоеточием.
		if strings.Contains(token, ":") && isRandomToken(strings.ReplaceAll(token, ":", "")) {
			return []string{token}
		}
	}
	if isRandomToken(segment) {
		return []string{segment}
	}
	return nil
}

// rawURLPassword достаёт пароль из исходной строки URL до percent-декодирования.
func rawURLPassword(value string) string {
	scheme := strings.Index(value, "://")
	if scheme < 0 {
		return ""
	}
	rest := value[scheme+3:]
	end := len(rest)
	if i := strings.IndexAny(rest, "/?#"); i >= 0 {
		end = i
	}
	authority := rest[:end]
	at := strings.LastIndexByte(authority, '@')
	if at < 0 {
		return ""
	}
	userinfo := authority[:at]
	colon := strings.IndexByte(userinfo, ':')
	if colon < 0 {
		return ""
	}
	return userinfo[colon+1:]
}

// appendDSNSecrets берёт userinfo-пароль из DSN без схемы (root:pass@tcp(host)/db).
// Пароль короче 4 символов отдельно не маскируется (ложные срабатывания на
// коротких словах), но пара user:pass контекстна и закрывает его внутри DSN.
func appendDSNSecrets(out []string, value string) []string {
	password := rawDSNPassword(value)
	if password == "" {
		return out
	}
	if len(password) >= minNamedSecretLen {
		return appendDecodedSecret(out, password)
	}
	return appendDecodedSecret(out, rawDSNUserinfo(value))
}

// rawDSNUserinfo возвращает user:pass до последнего @ (DSN без схемы).
func rawDSNUserinfo(value string) string {
	end := len(value)
	if i := strings.IndexAny(value, "/?"); i >= 0 {
		end = i
	}
	head := value[:end]
	at := strings.LastIndexByte(head, '@')
	if at <= 0 {
		return ""
	}
	return head[:at]
}

// rawDSNPassword: userinfo заканчивается на последнем @ перед хостом/базой,
// поэтому пароль с @ не рвётся, а "tcp(db:3306)" не путается с userinfo.
func rawDSNPassword(value string) string {
	userinfo := rawDSNUserinfo(value)
	colon := strings.IndexByte(userinfo, ':')
	if colon < 0 {
		return ""
	}
	return userinfo[colon+1:]
}

// appendDecodedSecret добавляет raw-значение и его percent-decoded форму, если
// она отличается и обе достаточно длинные.
func appendDecodedSecret(out []string, raw string) []string {
	if len(raw) < minNamedSecretLen {
		return out
	}
	out = appendUnique(out, raw)
	if strings.Contains(raw, "%") {
		if decoded, err := url.PathUnescape(raw); err == nil && decoded != raw && len(decoded) >= minNamedSecretLen {
			out = appendUnique(out, decoded)
		}
	}
	return out
}

// appendKeyValueSecrets разбирает строки подключения key=value (разделители
// «;» и пробел, значения в кавычках) и кладёт в инвентарь значения секретных
// ключей; benign-пары вроде Server=db / User Id=sa остаются видимыми.
func appendKeyValueSecrets(out []string, value string) []string {
	for i := 0; i < len(value); {
		for i < len(value) && isKVSeparator(value[i]) {
			i++
		}
		if i >= len(value) {
			break
		}
		start := i
		for i < len(value) && value[i] != '=' && value[i] != ';' {
			i++
		}
		if i >= len(value) || value[i] != '=' {
			for i < len(value) && value[i] != ';' {
				i++
			}
			continue
		}
		key := strings.TrimSpace(value[start:i])
		i++
		for i < len(value) && (value[i] == ' ' || value[i] == '\t') {
			i++
		}
		var rawValue string
		if i < len(value) && (value[i] == '\'' || value[i] == '"') {
			quote := value[i]
			i++
			valueStart := i
			for i < len(value) && value[i] != quote {
				i++
			}
			rawValue = value[valueStart:i]
			if i < len(value) && value[i] == quote {
				i++
			}
		} else {
			valueStart := i
			for i < len(value) && !isKVSeparator(value[i]) {
				i++
			}
			rawValue = value[valueStart:i]
		}
		if isSecretFieldName(key) {
			out = appendDecodedSecret(out, rawValue)
		}
	}
	return out
}

func isKVSeparator(b byte) bool {
	return b == ';' || b == ' ' || b == '\t' || b == '\r' || b == '\n'
}

func appendUnique(out []string, value string) []string {
	for _, existing := range out {
		if existing == value {
			return out
		}
	}
	return append(out, value)
}

// secretStopWords — обычные значения настроек: даже если длина и энтропия
// случайно высоки, это не токен.
var secretStopWords = map[string]bool{
	"production":       true,
	"development":      true,
	"staging":          true,
	"testing":          true,
	"test":             true,
	"localhost":        true,
	"external":         true,
	"internal":         true,
	"enabled":          true,
	"disabled":         true,
	"default":          true,
	"application/json": true,
	"true":             true,
	"false":            true,
	"none":             true,
	"null":             true,
	"auto":             true,
	"local":            true,
	"remote":           true,
	"sandbox":          true,
	"debug":            true,
	"info":             true,
	"warn":             true,
	"error":            true,
}

// isRandomToken отличает случайный токен от обычного значения: длина от 16,
// без пробелов, не URL/путь/JSON-список/стоп-слово, не IP/хост/хост:порт/UUID,
// с цифрой или смесью регистров и высокой энтропией; голый hex от 32
// символов — тоже токен, даже если это только буквы a-f.
func isRandomToken(value string) bool {
	if len(value) < minRandomTokenLen {
		return false
	}
	if strings.ContainsAny(value, " \t\r\n") || strings.Contains(value, "://") {
		return false
	}
	if strings.HasPrefix(value, "/") || strings.HasPrefix(value, "~") || strings.HasPrefix(value, ".") ||
		strings.ContainsAny(value, `/\`) {
		return false
	}
	if secretStopWords[strings.ToLower(value)] {
		return false
	}
	if isJWT(value) {
		return true
	}
	if net.ParseIP(value) != nil || isHostPort(value) || isHostname(value) || isUUID(value) {
		return false
	}
	if strings.ContainsAny(value, "{[,\":?]}'") {
		return false
	}
	if len(value) >= 32 && isHex(value) {
		return true
	}
	var digit, letter, upper, lower bool
	for _, r := range value {
		if unicode.IsDigit(r) {
			digit = true
			continue
		}
		if unicode.IsLetter(r) {
			letter = true
			if unicode.IsUpper(r) {
				upper = true
			} else if unicode.IsLower(r) {
				lower = true
			}
		}
	}
	if !letter {
		return false
	}
	hasCase := upper && lower
	if !digit && !hasCase {
		return false
	}
	if len(value) >= 32 && digit && letter {
		return true
	}
	return shannonEntropy(value) > minRandomTokenEntropy
}
