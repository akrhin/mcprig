package config

import (
	"slices"
	"strings"
)

// Secrets собирает значения, которые нельзя выпускать наружу: секретно
// названные env и заголовки (от 4 символов), пароли и секретные query-параметры
// URL, значения формы случайного токена плюс значения ${VAR}, раскрытые
// менеджером в env/headers (SetRefSecrets). Безобидные режимы, пути, хосты и
// JSON-строки в маску не попадают — иначе инструмент теряет обычные данные
// (см. appendSecretValues). Совсем короткое значение не маскируется: случайное
// совпадение испортит обычный текст.
func (s *Server) Secrets() []string {
	out := make([]string, 0, len(s.Env)+len(s.Headers)+len(s.refSecrets))
	for name, value := range s.Env {
		out = appendSecretValues(out, name, value)
	}
	for name, value := range s.Headers {
		out = appendSecretValues(out, name, value)
	}
	for _, value := range s.ExplicitSecrets() {
		out = appendUnique(out, value)
	}
	if u := strings.TrimSpace(s.URL); u != "" {
		out = appendURLSecrets(out, u)
	}
	if s.OAuth != nil {
		out = appendURLSecrets(out, s.OAuth.RedirectURL)
	}
	return append(out, s.refSecrets...)
}

// SetRefSecrets запоминает значения, раскрытые менеджером в env/headers
// сервера: они уходят наружу так же, как остальные env и заголовки.
func (s *Server) SetRefSecrets(values []string) {
	s.refSecrets = nil
	for _, value := range values {
		if v, ok := secretValue(value); ok {
			s.refSecrets = append(s.refSecrets, v)
		}
	}
}

// secretValue нормализует значение из менеджера (SetRefSecrets) и отбрасывает
// то, что короче 8 символов: случайное совпадение в обычном тексте испортит
// его сильнее, чем сократит скраб.
func secretValue(value string) (string, bool) {
	value = strings.TrimSpace(value)
	if low := strings.ToLower(value); strings.HasPrefix(low, "bearer ") {
		value = strings.TrimSpace(value[len("bearer "):])
	}
	return value, len(value) >= 8
}

// explicitSecretName — имя поля обещает секрет: значение под ним отказ, а не
// маска. Та же сегментная логика, что у Secrets: иначе MONKEY попадал бы в
// явные секреты из-за KEY, а «Accept: application/json» стоил бы серверу
// каталога скиллов.
func explicitSecretName(name string) bool {
	return isSecretFieldName(name)
}

// ExplicitSecrets — значения под именами из explicitSecretName, разобранные
// тем же способом, что и секретные поля Secrets (схемы Authorization, пары
// Cookie, порог minNamedSecretLen). Это предикат допуска (совпадение —
// отказ); Secrets остаётся широким для маскировки вывода.
func (s *Server) ExplicitSecrets() []string {
	out := make([]string, 0, len(s.Env)+len(s.Headers))
	collect := func(name, value string) {
		if !explicitSecretName(name) {
			return
		}
		value = strings.TrimSpace(value)
		if value == "" {
			return
		}
		for _, v := range secretFieldValues(value) {
			if len(v) >= minNamedSecretLen {
				out = appendUnique(out, v)
			}
		}
		if isCookieFieldName(name) {
			out = appendCookieSecrets(out, value)
		}
	}
	for name, value := range s.Env {
		collect(name, value)
	}
	for name, value := range s.Headers {
		collect(name, value)
	}
	return out
}

// ScrubSecrets заменяет переданные секреты в свободном тексте: stderr ребёнка
// и текст ошибки апстрима охотно повторяют ключ, а наружу он уходить не должен.
// Длинные значения (от 8 байт) заменяются в любом месте; короткие — только
// целым токеном с небуквенно-цифровыми границами, чтобы пароль `root` не
// портил `rootfs`. Замена — `***`, без generic-подмены всего текста: её каналы
// решают сами.
func ScrubSecrets(text string, secrets []string) string {
	if len(secrets) == 0 {
		return text
	}
	// Длинные первыми: если короткий секрет — начало длинного, замена короткого
	// оставила бы хвост длинного открытым. Порядок входа (map) не гарантирует
	// ничего, поэтому сортируем копию, не трогая чужой слайс.
	ordered := append([]string(nil), secrets...)
	slices.SortStableFunc(ordered, func(a, b string) int { return len(b) - len(a) })
	for _, secret := range ordered {
		if secret == "" {
			continue
		}
		if len(secret) >= 8 {
			text = strings.ReplaceAll(text, secret, "***")
		} else {
			text = replaceSecretToken(text, secret)
		}
	}
	return text
}

// replaceSecretToken заменяет короткий секрет только как отдельный токен:
// соседние символы слева и справа не должны быть ASCII-буквой или цифрой.
func replaceSecretToken(text, secret string) string {
	if !strings.Contains(text, secret) {
		return text
	}
	var b strings.Builder
	b.Grow(len(text))
	for i := 0; i < len(text); {
		if strings.HasPrefix(text[i:], secret) && tokenBoundary(text, i, len(secret)) {
			b.WriteString("***")
			i += len(secret)
			continue
		}
		b.WriteByte(text[i])
		i++
	}
	return b.String()
}

func tokenBoundary(text string, start, n int) bool {
	if start > 0 && isASCIIAlnum(text[start-1]) {
		return false
	}
	end := start + n
	return end >= len(text) || !isASCIIAlnum(text[end])
}

func isASCIIAlnum(b byte) bool {
	return b >= '0' && b <= '9' || b >= 'A' && b <= 'Z' || b >= 'a' && b <= 'z'
}
