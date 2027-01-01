package manager

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Огромный SKILL.md без ресурсов отвергается до записи: прежнее содержимое
// скилла остаётся нетронутым.
func TestP6SkillOversizedDocWithoutResources(t *testing.T) {
	if _, err := buildSkillFiles("big", "Big.", strings.Repeat("x", skillMaxTotalSize), nil); err == nil ||
		!strings.Contains(err.Error(), "превышает") {
		t.Fatalf("SKILL.md больше лимита без ресурсов принят: %v", err)
	}

	e := newEnv(t, AuthOptions{Off: true})
	id := e.addSet(t, "skills")
	w := e.do(t, http.MethodPost, "/api/sets/"+id+"/skills", map[string]any{
		"name": "draft", "description": "Draft skill.", "body": "# Small\n",
		"resources": []map[string]any{{"path": "old.txt", "contentBase64": b64("keep")}},
	})
	status(t, w, http.StatusCreated)
	dir := filepath.Join(e.dir, "sets", id, "skills", "draft")
	before, err := os.ReadFile(filepath.Join(dir, "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}

	w = e.do(t, http.MethodPut, "/api/sets/"+id+"/skills/draft",
		`{"description":"Draft skill.","body":"`+strings.Repeat("x", skillMaxTotalSize)+`"}`)
	status(t, w, http.StatusBadRequest)
	if msg := decode[map[string]string](t, w)["error"]; !strings.Contains(msg, "превышает") {
		t.Fatalf("error = %q, ждали превышение лимита", msg)
	}
	after, err := os.ReadFile(filepath.Join(dir, "SKILL.md"))
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(before) {
		t.Fatalf("SKILL.md изменён после отказа: %q → %q", before, after)
	}
	w = e.do(t, http.MethodGet, "/api/sets/"+id+"/skills/draft", nil)
	status(t, w, http.StatusOK)
	got := decode[skillDocResp](t, w)
	if got.Body != "# Small\n" || len(got.Resources) != 1 || got.Resources[0].Path != "old.txt" {
		t.Fatalf("прежний скилл потерян после отказа: %+v", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "old.txt")); err != nil {
		t.Fatalf("прежний ресурс потерян: %v", err)
	}
}

// Замена ресурса файл↔каталог одним сохранением отклоняется понятной ошибкой
// до записи: прежние файлы остаются целы, повтор не помогает.
func TestP6SkillResourceFileDirConflict(t *testing.T) {
	e := newEnv(t, AuthOptions{Off: true})
	id := e.addSet(t, "conv")

	t.Run("file-to-dir", func(t *testing.T) {
		w := e.do(t, http.MethodPost, "/api/sets/"+id+"/skills", map[string]any{
			"name": "ftd", "description": "File to dir.", "body": "# F\n",
			"resources": []map[string]any{{"path": "a", "contentBase64": b64("file-a")}},
		})
		status(t, w, http.StatusCreated)
		dir := filepath.Join(e.dir, "sets", id, "skills", "ftd")
		for i := 0; i < 2; i++ {
			w = e.do(t, http.MethodPut, "/api/sets/"+id+"/skills/ftd", map[string]any{
				"description": "File to dir.", "body": "# changed\n",
				"resources": []map[string]any{{"path": "a/b", "contentBase64": b64("nested")}},
			})
			status(t, w, http.StatusConflict)
			if msg := decode[map[string]string](t, w)["error"]; !strings.Contains(msg, "существующим файлом") {
				t.Fatalf("error = %q, ждали понятную причину конфликта", msg)
			}
		}
		w = e.do(t, http.MethodGet, "/api/sets/"+id+"/skills/ftd", nil)
		status(t, w, http.StatusOK)
		got := decode[skillDocResp](t, w)
		if got.Body != "# F\n" || len(got.Resources) != 1 || got.Resources[0].Path != "a" || got.Resources[0].ContentBase64 != b64("file-a") {
			t.Fatalf("прежний скилл изменён после 409: %+v", got)
		}
		if _, err := os.Stat(filepath.Join(dir, "a", "b")); err == nil {
			t.Fatal("частично записан a/b")
		}
	})

	t.Run("dir-to-file", func(t *testing.T) {
		w := e.do(t, http.MethodPost, "/api/sets/"+id+"/skills", map[string]any{
			"name": "dtf", "description": "Dir to file.", "body": "# D\n",
			"resources": []map[string]any{{"path": "a/b", "contentBase64": b64("nested")}},
		})
		status(t, w, http.StatusCreated)
		dir := filepath.Join(e.dir, "sets", id, "skills", "dtf")
		for i := 0; i < 2; i++ {
			w = e.do(t, http.MethodPut, "/api/sets/"+id+"/skills/dtf", map[string]any{
				"description": "Dir to file.", "body": "# changed\n",
				"resources": []map[string]any{{"path": "a", "contentBase64": b64("file-a")}},
			})
			status(t, w, http.StatusConflict)
			if msg := decode[map[string]string](t, w)["error"]; !strings.Contains(msg, "каталогом") {
				t.Fatalf("error = %q, ждали понятную причину конфликта", msg)
			}
		}
		w = e.do(t, http.MethodGet, "/api/sets/"+id+"/skills/dtf", nil)
		status(t, w, http.StatusOK)
		got := decode[skillDocResp](t, w)
		if got.Body != "# D\n" || len(got.Resources) != 1 || got.Resources[0].Path != "a/b" || got.Resources[0].ContentBase64 != b64("nested") {
			t.Fatalf("прежний скилл изменён после 409: %+v", got)
		}
		if info, err := os.Stat(filepath.Join(dir, "a")); err != nil || !info.IsDir() {
			t.Fatalf("каталог a/b разрушен: info=%v err=%v", info, err)
		}
	})

	t.Run("internal-new-conflict", func(t *testing.T) {
		w := e.do(t, http.MethodPost, "/api/sets/"+id+"/skills", map[string]any{
			"name": "bad", "description": "Bad.", "body": "# B\n",
			"resources": []map[string]any{
				{"path": "a", "contentBase64": b64("file")},
				{"path": "a/b", "contentBase64": b64("nested")},
			},
		})
		status(t, w, http.StatusBadRequest)
		if msg := decode[map[string]string](t, w)["error"]; !strings.Contains(msg, "конфликтует") {
			t.Fatalf("error = %q, ждали конфликт путей", msg)
		}
		if _, err := os.Stat(filepath.Join(e.dir, "sets", id, "skills", "bad")); !os.IsNotExist(err) {
			t.Fatalf("после 400 остался частичный каталог скилла: %v", err)
		}
	})
}
