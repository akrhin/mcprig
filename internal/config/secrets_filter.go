package config

import (
	"net/url"
	"strings"
	"unicode"
)

const (
	minNamedSecretLen     = 4
	minRandomTokenLen     = 16
	minRandomTokenEntropy = 3.5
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
		if v := stripBearer(value); len(v) >= minNamedSecretLen {
			out = append(out, v)
		}
		return out
	}
	if strings.Contains(value, "://") && !strings.ContainsAny(value, " \t\r\n") {
		return appendURLSecrets(out, value)
	}
	if isRandomToken(value) {
		out = append(out, value)
	}
	return out
}

// stripBearer снимает ведущий префикс Bearer в любом регистре.
func stripBearer(value string) string {
	value = strings.TrimSpace(value)
	if len(value) > len("bearer ") && strings.EqualFold(value[:len("bearer ")], "bearer ") {
		value = strings.TrimSpace(value[len("bearer "):])
	} else if strings.EqualFold(value, "bearer") {
		return ""
	}
	return value
}

// isSecretFieldName расширяет IsSecretName токенами AUTH/COOKIE/SIG и парой
// API+KEY: имя разбирается на целые слова, поэтому MONKEY не матчится по KEY.
func isSecretFieldName(name string) bool {
	if IsSecretName(name) {
		return true
	}
	var api bool
	for _, token := range splitFieldName(name) {
		switch strings.ToUpper(token) {
		case "AUTH", "COOKIE", "COOKIES", "SIG", "SIGNATURE":
			return true
		case "API":
			api = true
		}
	}
	if !api {
		return false
	}
	for _, token := range splitFieldName(name) {
		switch strings.ToUpper(token) {
		case "KEY", "KEYS", "APIKEY", "APIKEYS":
			return true
		}
	}
	return false
}

// appendURLSecrets берёт из URL только учётные данные: пароль (в raw и
// percent-decoded виде) и значения query-параметров с секретным именем. Хост,
// порт и путь остаются видимыми, а URL без них в инвентарь не попадает.
func appendURLSecrets(out []string, value string) []string {
	u, err := url.Parse(value)
	if err != nil {
		return out
	}
	if u.User != nil {
		if password, ok := u.User.Password(); ok && len(password) >= minNamedSecretLen {
			out = appendUnique(out, password)
			if raw := rawURLPassword(value); raw != password && len(raw) >= minNamedSecretLen {
				out = appendUnique(out, raw)
			}
		}
	}
	if u.RawQuery != "" {
		for _, part := range strings.Split(u.RawQuery, "&") {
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
	}
	return out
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
// без пробелов, не URL/путь/JSON-список/стоп-слово, с цифрой или смесью
// регистров и высокой энтропией (голый hex от 32 символов — тоже токен).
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
	if strings.ContainsAny(value, "{[,\":?]}'") {
		return false
	}
	if secretStopWords[strings.ToLower(value)] {
		return false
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
	if !digit && (!upper || !lower) {
		return false
	}
	if len(value) >= 32 && (isHex(value) || digit && letter) {
		return true
	}
	return shannonEntropy(value) > minRandomTokenEntropy
}
