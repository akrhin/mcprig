package mcpserver

import (
	"testing"

	"github.com/akrhin/mcprig/internal/config"
)

// Поле не задано — встроенные алиасы работают; задано пустым — выключены.
// Разница важна: агенту, у которого свой словарь, нужен способ убрать наши
// подсказки, не выдумывая замену.
func TestServerAliasesEmptyDisablesBuiltIns(t *testing.T) {
	if got := serverAliases(&config.Server{Name: "gitea"}); len(got) == 0 {
		t.Fatal("без поля встроенные алиасы пропали")
	}
	if got := serverAliases(&config.Server{Name: "gitea", Aliases: []string{"scm"}}); len(got) != 1 || got[0] != "scm" {
		t.Fatalf("свои алиасы не заменили встроенные: %v", got)
	}
	if got := serverAliases(&config.Server{Name: "gitea", Aliases: []string{}}); len(got) != 0 {
		t.Fatalf("пустой массив не выключил встроенные: %v", got)
	}
}
