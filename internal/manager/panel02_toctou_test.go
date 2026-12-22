package manager

import (
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

// PANEL-02: список скиллов набора читается через тот же os.Root, которым
// проверен skills.dir. Раньше root закрывался и LoadSkillsDir открывал
// filepath.Dir(skillsPath) заново: подмена промежуточного каталога (own)
// симлинком наружу между Stat и открытием читала чужой каталог. Гонка
// воспроизводима переключением симлинка: после фикса внешний скилл не
// попадает в ответ никогда, потому что root остаётся на каталоге набора.
func TestSetSkillsDoesNotReopenCheckedPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("симлинки на Windows требуют отдельных прав")
	}
	e := newEnv(t, AuthOptions{Off: true})
	id := e.addSet(t, "sk")
	setDir := filepath.Join(e.dir, "sets", id)
	if err := os.MkdirAll(setDir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeSkillFile(t, filepath.Join(setDir, "in", "skills", "alpha"),
		"---\nname: alpha\ndescription: \"Alpha.\"\n---\n# alpha\n")
	outside := t.TempDir()
	writeSkillFile(t, filepath.Join(outside, "skills", "escaped"),
		"---\nname: escaped\ndescription: \"Escaped.\"\n---\n# escaped\n")

	w := e.do(t, http.MethodPut, "/api/sets/"+id, map[string]any{
		"skills": map[string]any{"enabled": true, "dir": "own/skills"},
	})
	status(t, w, http.StatusOK)

	own := filepath.Join(setDir, "own")
	if err := os.Symlink("in", own); err != nil {
		t.Fatal(err)
	}
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		targets := []string{"in", outside}
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			tmp := filepath.Join(setDir, ".own-next")
			_ = os.Remove(tmp)
			if err := os.Symlink(targets[i%2], tmp); err == nil {
				_ = os.Rename(tmp, own)
			}
		}
	}()
	defer func() {
		close(stop)
		wg.Wait()
	}()

	for i := 0; i < 1500; i++ {
		w := e.do(t, http.MethodGet, "/api/sets/"+id+"/skills", nil)
		if strings.Contains(w.Body.String(), `"name":"escaped"`) {
			t.Fatalf("запрос %d: скилл из-за пределов набора прочитан через подменённый каталог: %s",
				i+1, w.Body.String())
		}
	}
}
