package atomicfile

import (
	"os"
	"path/filepath"
	"testing"
)

// Write и WriteNoSync обязаны давать ту же видимую читателю замену файла:
// права 0600, целое содержимое и никаких временных файлов рядом.
func TestWriteReplaces(t *testing.T) {
	for _, tc := range []struct {
		name  string
		write func(path string, data []byte) error
	}{
		{"Write", Write},
		{"WriteNoSync", WriteNoSync},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "nested", "file.json")

			if err := tc.write(path, []byte("one")); err != nil {
				t.Fatalf("%s: %v", tc.name, err)
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if got := info.Mode().Perm(); got != 0o600 {
				t.Errorf("права: want 0600, got %o", got)
			}

			if err := tc.write(path, []byte("two")); err != nil {
				t.Fatalf("%s: %v", tc.name, err)
			}
			body, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if string(body) != "two" {
				t.Errorf("содержимое: want two, got %q", body)
			}

			entries, err := os.ReadDir(filepath.Dir(path))
			if err != nil {
				t.Fatal(err)
			}
			if len(entries) != 1 {
				t.Errorf("после записи остались лишние файлы: %v", entries)
			}
		})
	}
}
