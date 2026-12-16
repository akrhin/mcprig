package manager

import (
	"net/http"
	"strings"
	"testing"
)

// Удаление набора между изменением ключа (IssueKey/SetKeyNote/RevokeKey) и
// повторным чтением не должно ронять обработчик: все три хендлера проверяют
// nil после m.store.Set и отвечают 404, как на уже удалённый набор.
func TestKeyWriteRaceWithSetDeleteReturnsNotFound(t *testing.T) {
	deleteAfterWrite := func(t *testing.T, e *env, id string) {
		t.Helper()
		prev := keyWriteHook
		t.Cleanup(func() { keyWriteHook = prev })
		keyWriteHook = func(got string) {
			keyWriteHook = nil
			if got != id {
				t.Errorf("хук получил набор %q, ждали %q", got, id)
			}
			if err := e.m.store.DeleteSet(got); err != nil {
				t.Errorf("DeleteSet(%q): %v", got, err)
			}
		}
	}

	t.Run("issue", func(t *testing.T) {
		e := newEnv(t, AuthOptions{Off: true})
		e.addServer(t, "a")
		id := e.addSet(t, "s", "a")
		deleteAfterWrite(t, e, id)

		w := e.do(t, http.MethodPost, "/api/sets/"+id+"/keys", nil)
		status(t, w, http.StatusNotFound)
		if body := w.Body.String(); !strings.Contains(body, "не найден") {
			t.Fatalf("ответ удалённого набора: %s", body)
		}
	})

	t.Run("note", func(t *testing.T) {
		e := newEnv(t, AuthOptions{Off: true})
		e.addServer(t, "a")
		id := e.addSet(t, "s", "a")
		w := e.do(t, http.MethodPost, "/api/sets/"+id+"/keys", nil)
		status(t, w, http.StatusOK)
		keyID := decode[struct {
			Key struct{ ID string } `json:"key"`
		}](t, w).Key.ID
		deleteAfterWrite(t, e, id)

		w = e.do(t, http.MethodPatch, "/api/sets/"+id+"/keys/"+keyID, map[string]any{"note": "ci"})
		status(t, w, http.StatusNotFound)
		if body := w.Body.String(); !strings.Contains(body, "не найден") {
			t.Fatalf("ответ удалённого набора: %s", body)
		}
	})

	t.Run("revoke", func(t *testing.T) {
		e := newEnv(t, AuthOptions{Off: true})
		e.addServer(t, "a")
		id := e.addSet(t, "s", "a")
		w := e.do(t, http.MethodPost, "/api/sets/"+id+"/keys", nil)
		status(t, w, http.StatusOK)
		keyID := decode[struct {
			Key struct{ ID string } `json:"key"`
		}](t, w).Key.ID
		deleteAfterWrite(t, e, id)

		w = e.do(t, http.MethodDelete, "/api/sets/"+id+"/keys/"+keyID, nil)
		status(t, w, http.StatusNotFound)
		if body := w.Body.String(); !strings.Contains(body, "не найден") {
			t.Fatalf("ответ удалённого набора: %s", body)
		}
	})
}
