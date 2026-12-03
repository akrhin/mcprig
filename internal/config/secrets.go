package config

import (
	"strings"
)

// Secrets собирает значения, которые нельзя выпускать наружу: все env и
// заголовки сервера длиной от 8 символов плюс значения ${VAR}, подставленные
// менеджером в url/command/cwd (SetRefSecrets). Фильтра по имени поля нет
// намеренно: токен под «не секретным» именем утекал, а ${VAR} к этому моменту
// уже развёрнут (expandSecrets в config.go:966), то есть в значении лежит сам
// секрет. Перемаскирование безвредного значения дешевле утёкшего ключа. Значение короче
// 8 символов не маскируется — иначе случайное совпадение испортит обычный текст.
func (s *Server) Secrets() []string {
	out := make([]string, 0, len(s.Env)+len(s.Headers)+len(s.refSecrets))
	for _, value := range s.Env {
		if v, ok := secretValue(value); ok {
			out = append(out, v)
		}
	}
	for _, value := range s.Headers {
		if v, ok := secretValue(value); ok {
			out = append(out, v)
		}
	}
	return append(out, s.refSecrets...)
}

// SetRefSecrets запоминает значения, подставленные менеджером при раскрытии
// сервера в url/command/cwd: они уходят наружу так же, как env и заголовки.
func (s *Server) SetRefSecrets(values []string) {
	s.refSecrets = nil
	for _, value := range values {
		if v, ok := secretValue(value); ok {
			s.refSecrets = append(s.refSecrets, v)
		}
	}
}

// secretValue нормализует значение и отбрасывает то, что короче 8 символов:
// случайное совпадение в обычном тексте испортит его сильнее, чем сократит скраб.
func secretValue(value string) (string, bool) {
	value = strings.TrimSpace(value)
	if low := strings.ToLower(value); strings.HasPrefix(low, "bearer ") {
		value = strings.TrimSpace(value[len("bearer "):])
	}
	return value, len(value) >= 8
}

// explicitSecretName — имя поля обещает секрет: значение под ним отказ, а не
// маска. Без фильтра по имени «Accept: application/json» стоил бы серверу
// каталога скиллов, поэтому отказ дороже только явному секрету.
func explicitSecretName(name string) bool {
	up := strings.ToUpper(name)
	return up == "AUTHORIZATION" || strings.Contains(up, "TOKEN") ||
		strings.Contains(up, "KEY") || strings.Contains(up, "SECRET") ||
		strings.Contains(up, "PASSWORD")
}

// ExplicitSecrets — значения под именами из explicitSecretName. Это предикат
// допуска (совпадение — отказ); Secrets остаётся широким для маскировки вывода.
func (s *Server) ExplicitSecrets() []string {
	out := make([]string, 0, len(s.Env)+len(s.Headers))
	for name, value := range s.Env {
		if v, ok := secretValue(value); ok && explicitSecretName(name) {
			out = append(out, v)
		}
	}
	for name, value := range s.Headers {
		if v, ok := secretValue(value); ok && explicitSecretName(name) {
			out = append(out, v)
		}
	}
	return out
}

// ScrubSecrets заменяет секреты в свободном тексте: stderr ребёнка и текст
// ошибки апстрима охотно повторяют ключ, а наружу он уходить не должен.
func ScrubSecrets(text string, secrets []string) string {
	for _, secret := range secrets {
		if secret != "" {
			text = strings.ReplaceAll(text, secret, "***")
		}
	}
	return text
}
