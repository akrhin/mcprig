package toollock

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/akrhin/mcprig/internal/atomicfile"
)

// Раунд 3, п.3: committed-ошибка после rename не считается «файл не записан»:
// правка уже на диске, Update/UpdateSkills возвращают nil и пишут Warn с
// durability-причиной, а не ложный отказ карантина.
func TestPhase2UpdateCommittedDurability(t *testing.T) {
	for _, tc := range []struct {
		name    string
		path    func(t *testing.T) string
		update  func(string) error
		entries func(string) map[string]Entry
	}{
		{
			name: "tools",
			path: testPath,
			update: func(path string) error {
				return Update(path, func(f *File) bool {
					f.Tools["a/x"] = Entry{Hash: "h", ApprovedAt: "2026-11-15T00:00:00Z", ApprovedBy: "auto"}
					return true
				})
			},
			entries: func(path string) map[string]Entry { return Read(path).Tools },
		},
		{
			name: "skills",
			path: skillsTestPath,
			update: func(path string) error {
				return UpdateSkills(path, func(f *SkillFile) bool {
					f.Skills["a/s"] = Entry{Hash: "h", ApprovedAt: "2026-11-15T00:00:00Z", ApprovedBy: "auto"}
					return true
				})
			},
			entries: func(path string) map[string]Entry { return ReadSkills(path).Skills },
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			old := slog.Default()
			slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
			t.Cleanup(func() { slog.SetDefault(old) })

			prev := writeAtomic
			writeAtomic = func(path string, body []byte) error {
				if err := atomicfile.WriteNoSync(path, body); err != nil {
					return err
				}
				return &atomicfile.CommittedError{Err: errors.New("fsync каталога: injected")}
			}
			t.Cleanup(func() { writeAtomic = prev })

			path := tc.path(t)
			if err := tc.update(path); err != nil {
				t.Fatalf("committed-ошибка не должна возвращаться как отказ записи: %v", err)
			}
			if len(tc.entries(path)) != 1 {
				t.Fatalf("правка не сохранилась в файл: %+v", tc.entries(path))
			}
			log := buf.String()
			if !strings.Contains(log, "level=WARN") || !strings.Contains(log, "durability") || !strings.Contains(log, "injected") {
				t.Fatalf("в журнале нет Warn о durability: %s", log)
			}
		})
	}
}
