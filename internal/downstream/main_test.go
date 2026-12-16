package downstream

import (
	"os"
	"testing"
)

// TestMain перехватывает скрытый режим child-guard: набор спавнит сторожем
// os.Executable(), а в тестах это тестовый бинарник. Режимы helper — для
// тестов дерева процессов без shell (в том числе на Windows).
func TestMain(m *testing.M) {
	RunChildGuardMode(os.Args)
	if mode := os.Getenv(testHelperEnv); mode != "" {
		os.Exit(testHelperMain(mode))
	}
	os.Exit(m.Run())
}
