// Package safelog готовит значения для журнала: строка из запроса или конфига
// не должна нести перевод строки — иначе ею подделывают запись лога.
package safelog

import (
	"strings"
	"unicode"
)

// Value возвращает s без управляющих символов: \r, \n, \t и прочие C0/C1
// вырезаются, остальной текст остаётся как был.
func Value(s string) string {
	cleaned := strings.Map(func(r rune) rune {
		// \r и \n оставляем именно для финальных ReplaceAll: CodeQL
		// go/log-injection признаёт санитайзером только их результат.
		if r == '\r' || r == '\n' {
			return r
		}
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
	return strings.ReplaceAll(strings.ReplaceAll(cleaned, "\r", ""), "\n", "")
}

// Text — как Value, но оставляет табуляцию: в выводе `mcprig logs` колонки
// держит именно она, а новую строку ею не подделать.
func Text(s string) string {
	cleaned := strings.Map(func(r rune) rune {
		if r == '\t' || r == '\r' || r == '\n' {
			return r
		}
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s)
	// Последний шаг — ReplaceAll по \r и \n: барьер CodeQL go/log-injection.
	return strings.ReplaceAll(strings.ReplaceAll(cleaned, "\r", ""), "\n", "")
}
