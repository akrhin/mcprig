// Package safepath — правила для путей, собранных из значений запроса и
// конфига. Живёт отдельным пакетом, потому что проверять обязаны и реестр, и
// менеджер, и читатель истории, а зависимостей у правила нет: цикла импортов
// не будет ни при каком порядке.
package safepath

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
)

// segment — годное имя набора, сервера или каталога: то же правило, что у
// реестра (`internal/registry/validate.go`).
var segment = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// Name сообщает, годится ли s в один сегмент пути: имя набора, сервера или
// каталога. Всё остальное — включая пустую строку, «/» и «..» — не сегмент.
func Name(s string) bool { return segment.MatchString(s) }

// Join собирает путь из корня и проверенных сегментов. Явный HasPrefix —
// барьер path-injection для CodeQL: Name не даёт сегменту выйти из root,
// а проверка префикса с разделителем подтверждает, что итог остался в корне.
func Join(root string, segments ...string) (string, error) {
	if root == "" {
		return "", fmt.Errorf("пустой корневой каталог")
	}
	cleanRoot := filepath.Clean(root)
	if len(segments) == 0 {
		return cleanRoot, nil
	}
	for _, seg := range segments {
		if !Name(seg) {
			return "", fmt.Errorf("сегмент пути %q вне шаблона", seg)
		}
	}
	full := filepath.Join(append([]string{cleanRoot}, segments...)...)
	sep := string(filepath.Separator)
	prefix := cleanRoot + sep
	if cleanRoot == sep {
		prefix = cleanRoot
	}
	if !strings.HasPrefix(full, prefix) {
		return "", fmt.Errorf("путь %q вне корня %q", full, root)
	}
	return full, nil
}

// Path сообщает, годится ли p как путь чтения: абсолютный, без «..» и без
// управляющих символов. Проверка стоит до filepath.Join: после него Clean уже
// свернул бы обход, и проверять стало бы нечего.
func Path(p string) bool {
	if !filepath.IsAbs(p) {
		return false
	}
	for _, part := range strings.Split(p, string(filepath.Separator)) {
		if part == ".." || strings.ContainsFunc(part, unicode.IsControl) {
			return false
		}
	}
	return true
}
