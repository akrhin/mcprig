package manager

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Мутация скилла, начатая до удаления набора и дождавшаяся замка после DELETE,
// получает 404 и не воскрешает удалённый каталог sets/<id>; для PUT/DELETE
// каталог набора ещё лежит на диске — 404 возможен только из-за перечитывания
// набора под замком.
func TestPhase2SkillMutationAfterSetDelete(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
		t.Run(method, func(t *testing.T) {
			id := e.addSet(t, "gone-"+strings.ToLower(method))
			w := e.do(t, http.MethodPost, "/api/sets/"+id+"/skills", map[string]any{
				"name": "draft", "description": "Draft.", "body": "# Draft\n",
			})
			status(t, w, http.StatusCreated)
			setDir := filepath.Join(e.dir, "sets", id)
			draftDir := filepath.Join(setDir, "skills", "draft")

			var path string
			var body any
			switch method {
			case http.MethodPost:
				path = "/api/sets/" + id + "/skills"
				body = map[string]any{"name": "second", "description": "Second.", "body": "# Second\n"}
			case http.MethodPut:
				path = "/api/sets/" + id + "/skills/draft"
				body = map[string]any{"description": "Edited.", "body": "# Edited\n"}
			case http.MethodDelete:
				path = "/api/sets/" + id + "/skills/draft"
			}

			entered := make(chan struct{}, 1)
			prevHook := skillMutationHook
			skillMutationHook = func(string) { entered <- struct{}{} }
			t.Cleanup(func() { skillMutationHook = prevHook })

			l := e.m.rt.SetLock(id)
			l.Lock()
			codeCh := make(chan int, 1)
			go func() {
				// Набор в реестре ещё есть: проверка до замка пройдёт, а в
				// skillMutation запрос встанет за удалением.
				w := e.do(t, method, path, body)
				codeCh <- w.Code
			}()
			select {
			case <-entered:
			case <-time.After(5 * time.Second):
				l.Unlock()
				t.Fatal("запрос не дошёл до skillMutation")
			}
			if err := e.m.store.DeleteSet(id); err != nil {
				l.Unlock()
				t.Fatalf("DeleteSet: %v", err)
			}
			if method == http.MethodPost {
				// Создание обязано не пересоздать удалённый каталог набора.
				if err := os.RemoveAll(setDir); err != nil {
					l.Unlock()
					t.Fatalf("RemoveAll: %v", err)
				}
			}
			l.Unlock()

			select {
			case code := <-codeCh:
				if code != http.StatusNotFound {
					t.Fatalf("статус после удаления набора = %d, ожидался 404", code)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("мутация скилла зависла на замке")
			}
			switch method {
			case http.MethodPost:
				if _, err := os.Stat(setDir); !os.IsNotExist(err) {
					t.Fatalf("каталог удалённого набора пересоздан: %v", err)
				}
			case http.MethodPut:
				doc, err := os.ReadFile(filepath.Join(draftDir, "SKILL.md"))
				if err != nil || !strings.Contains(string(doc), "Draft.") || strings.Contains(string(doc), "Edited.") {
					t.Fatalf("PUT изменил скилл удалённого набора: %q, %v", doc, err)
				}
			case http.MethodDelete:
				if _, err := os.Stat(draftDir); err != nil {
					t.Fatalf("DELETE тронул скилл удалённого набора: %v", err)
				}
			}
		})
	}
}

// GET скилла на живом наборе без каталога на диске отвечает 404, а не создаёт
// пустой каталог набора.
func TestPhase2SkillGetDoesNotCreateSetDir(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	id := e.addSet(t, "empty")
	setDir := filepath.Join(e.dir, "sets", id)
	if err := os.RemoveAll(setDir); err != nil {
		t.Fatal(err)
	}
	w := e.do(t, http.MethodGet, "/api/sets/"+id+"/skills/draft", nil)
	status(t, w, http.StatusNotFound)
	if _, err := os.Stat(setDir); !os.IsNotExist(err) {
		t.Fatalf("GET скилла создал каталог набора: %v", err)
	}
}

// Отсутствие sets/<id> и отсутствие подкаталога скиллов различаются текстом:
// живой набор без каталога скиллов не выглядит пропавшим набором.
func TestPhase2SkillGetDistinguishesMissingSetDirAndSkillsDir(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	id := e.addSet(t, "noskills")
	setDir := filepath.Join(e.dir, "sets", id)
	if err := os.RemoveAll(setDir); err != nil {
		t.Fatal(err)
	}

	w := e.do(t, http.MethodGet, "/api/sets/"+id+"/skills/draft", nil)
	status(t, w, http.StatusNotFound)
	if body := w.Body.String(); !strings.Contains(body, "каталог набора") {
		t.Fatalf("без sets/<id> ждали текст про каталог набора: %s", body)
	}
	if _, err := os.Stat(setDir); !os.IsNotExist(err) {
		t.Fatalf("GET скилла создал каталог набора: %v", err)
	}

	// Набор существует (каталог на диске есть), подкаталога skills ещё нет.
	if err := os.MkdirAll(setDir, 0o700); err != nil {
		t.Fatal(err)
	}
	w = e.do(t, http.MethodGet, "/api/sets/"+id+"/skills/draft", nil)
	status(t, w, http.StatusNotFound)
	body := w.Body.String()
	if strings.Contains(body, "каталог набора") {
		t.Fatalf("набор есть, а ответ говорит о пропавшем каталоге набора: %s", body)
	}
	if !strings.Contains(body, "каталог скиллов") {
		t.Fatalf("ответ не различает отсутствие каталога скиллов отдельным текстом: %s", body)
	}
	if _, err := os.Stat(filepath.Join(setDir, "skills")); !os.IsNotExist(err) {
		t.Fatalf("GET скилла создал каталог скиллов: %v", err)
	}
}
