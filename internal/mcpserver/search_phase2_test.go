package mcpserver

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/akrhin/mcprig/internal/config"
)

// Issue 12: сбой записи/уборки дискового кэша векторов виден на уровне Warn
// (а не только Debug), но не спамит одной и той же ошибкой на каждый прогрев.
func TestPhase2VectorCacheFailureWarnsOnce(t *testing.T) {
	embed := embeddingsUpstream(t)
	// Файл вместо каталога: MkdirAll/ReadDir падают с ENOTDIR даже под root.
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatalf("write blocker: %v", err)
	}
	sc := &config.Search{
		EmbeddingsEndpoint: embed.URL,
		EmbeddingsModel:    "test-embed",
		VectorCache:        filepath.Join(blocker, "cache"),
	}
	var logBuf lockedBuffer
	m := New(&config.Config{Search: sc}, "test", nil)
	m.logger = slog.New(slog.NewTextHandler(&logBuf, nil))
	defer m.Close()

	warm := func(fp string) {
		m.searchVecs.mu.Lock()
		m.searchVecs.warming = map[string]bool{fp: true}
		m.searchVecs.mu.Unlock()
		m.warmCatalogVectors(fp, sc, []string{"alpha/find_symbol"}, []string{"find_symbol"})
	}
	const fp = "0123456789abcdef0123456789abcdef"
	warm(fp)
	got := logBuf.String()
	if !strings.Contains(got, "level=WARN") || !strings.Contains(got, "кэш векторов: запись не удалась") ||
		!strings.Contains(got, "кэш векторов: уборка не удалась") {
		t.Fatalf("нет WARN о сбое дискового кэша: %q", got)
	}
	if n := strings.Count(got, "level=WARN"); n != 2 {
		t.Fatalf("ожидалось 2 WARN (запись и уборка), got %d: %s", n, got)
	}

	// Повторный прогрев с той же ошибкой не дублирует предупреждения.
	warm(fp)
	if n := strings.Count(logBuf.String(), "level=WARN"); n != 2 {
		t.Fatalf("повторный прогрев заспамил WARN (%d): %s", n, logBuf.String())
	}

	// Вызов с выключенным кэшем не считается ошибкой и ничего не логирует.
	m.warnVectorCache("запись не удалась", saveVectors("", fp, nil))
	if n := strings.Count(logBuf.String(), "level=WARN"); n != 2 {
		t.Fatalf("выключенный кэш дал WARN: %s", logBuf.String())
	}
}
