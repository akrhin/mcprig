package config

import (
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
	"PWD":           true,
	"CREDENTIAL":    true,
	"CREDENTIALS":   true,
	"APIKEY":        true,
	"APIKEYS":       true,
	"PRIVATEKEY":    true,
	"BEARER":        true,
	"KEY":           true,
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
	return false
}

// IsSecretValue сообщает, проходит ли значение порог redaction: от 8 символов
// после trim и снятия "Bearer ". Один предикат с config/secrets.go, чтобы
// панель и прокси не разошлись в том, что считается секретом.
func IsSecretValue(value string) bool {
	_, ok := secretValue(value)
	return ok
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
