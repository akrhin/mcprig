package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// updateServer поднимает GitHub API и раздачу файлов релиза: ответ
// releases/latest, архив и checksums.txt.
func updateServer(t *testing.T, tag string, archive, sums []byte) *httptest.Server {
	t.Helper()
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/releases/latest"):
			asset := "mcprig_" + strings.TrimPrefix(tag, "v") + "_" + runtime.GOOS + "_" + runtime.GOARCH + ".tar.gz"
			body := map[string]any{
				"tag_name":   tag,
				"draft":      false,
				"prerelease": false,
				"body":       "заметки",
				"assets": []map[string]string{
					{"name": asset, "browser_download_url": srv.URL + "/a.tgz"},
					{"name": "checksums.txt", "browser_download_url": srv.URL + "/c.txt"},
				},
			}
			if err := json.NewEncoder(w).Encode(body); err != nil {
				t.Errorf("ответ GitHub: %v", err)
			}
		case r.URL.Path == "/a.tgz":
			_, _ = w.Write(archive)
		case r.URL.Path == "/c.txt":
			_, _ = w.Write(sums)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

// tarGz собирает архив с одним обычным файлом name.
func tarGz(t *testing.T, name string, body []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	hdr := &tar.Header{Name: name, Mode: 0o755, Size: int64(len(body)), Typeflag: tar.TypeReg}
	if err := tw.WriteHeader(hdr); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(body); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// sumsFor — checksums.txt с sha256 архива; имя в строке — базовое имя ссылки,
// как его видит Apply.
func sumsFor(archive []byte) []byte {
	sum := sha256.Sum256(archive)
	return []byte(hex.EncodeToString(sum[:]) + "  a.tgz\n")
}

// releaseFixture — архив с новым бинарником, сервер и целевой файл со старым
// содержимым.
func releaseFixture(t *testing.T) (api, target string, want []byte) {
	t.Helper()
	want = []byte("новый бинарник\n")
	archive := tarGz(t, "mcprig", want)
	srv := updateServer(t, "v0.10.0", archive, sumsFor(archive))
	target = filepath.Join(t.TempDir(), "mcprig")
	if err := os.WriteFile(target, []byte("старый бинарник\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return srv.URL, target, want
}

// captureUpdate перехватывает печать update вместе с ошибкой.
func captureUpdate(t *testing.T, fn func() error) (string, error) {
	t.Helper()
	var err error
	out := captureStdout(t, func() { err = fn() })
	return out, err
}

// captureStderr — то же, что captureStdout, но для stderr: вывод --json идёт
// в stdout, а строки о перезапуске — сюда.
func captureStderr(t *testing.T, fn func()) string {
	t.Helper()
	old := os.Stderr
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stderr = w
	done := make(chan string, 1)
	go func() {
		var b strings.Builder
		if _, err := io.Copy(&b, r); err != nil {
			t.Errorf("чтение перехваченного stderr: %v", err)
		}
		done <- b.String()
	}()
	fn()
	w.Close()
	os.Stderr = old
	return <-done
}

func readTarget(t *testing.T, path string) []byte {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func TestUpdateUpToDate(t *testing.T) {
	api, target, _ := releaseFixture(t)
	u := &updateCmd{version: "0.10.0", repo: "o/r", api: api, target: target}
	out, err := captureUpdate(t, func() error { return u.run(context.Background()) })
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if got := strings.TrimSpace(out); got != "Обновлений нет: 0.10.0 — последняя версия" {
		t.Errorf("вывод %q", got)
	}
	if string(readTarget(t, target)) != "старый бинарник\n" {
		t.Error("целевой файл изменён без обновления")
	}
}

func TestUpdateJSON(t *testing.T) {
	api, target, _ := releaseFixture(t)
	u := &updateCmd{version: "0.10.0", repo: "o/r", api: api, target: target, json: true}
	out, err := captureUpdate(t, func() error { return u.run(context.Background()) })
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	var rep updateReport
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &rep); err != nil {
		t.Fatalf("json %q: %v", out, err)
	}
	if rep.Current != "0.10.0" || rep.Latest != "0.10.0" || rep.Available || rep.Updated {
		t.Errorf("отчёт %+v", rep)
	}
}

func TestUpdateCheckAvailable(t *testing.T) {
	api, target, _ := releaseFixture(t)
	u := &updateCmd{version: "0.9.5", repo: "o/r", api: api, target: target, check: true}
	out, err := captureUpdate(t, func() error { return u.run(context.Background()) })
	if !errors.Is(err, errUpdateAvailable) {
		t.Fatalf("ожидалось errUpdateAvailable, получено %v", err)
	}
	if got := strings.TrimSpace(out); got != "Доступна версия 0.10.0 (текущая 0.9.5)" {
		t.Errorf("вывод %q", got)
	}
	if string(readTarget(t, target)) != "старый бинарник\n" {
		t.Error("--check заменил целевой файл")
	}
}

func TestUpdateApply(t *testing.T) {
	api, target, want := releaseFixture(t)
	u := &updateCmd{version: "0.9.5", repo: "o/r", api: api, target: target}
	out, err := captureUpdate(t, func() error { return u.run(context.Background()) })
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if got := readTarget(t, target); !bytes.Equal(got, want) {
		t.Errorf("содержимое %q, ожидалось %q", got, want)
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if perm := info.Mode().Perm(); perm != 0o755 {
		t.Errorf("права %o, ожидались 0755", perm)
	}
	wantLine := "Обновлено 0.9.5 → 0.10.0: " + target
	if got := strings.TrimSpace(out); got != wantLine {
		t.Errorf("вывод %q, ожидалась строка %q", got, wantLine)
	}
}

func TestUpdateForceDev(t *testing.T) {
	api, target, want := releaseFixture(t)
	u := &updateCmd{version: "dev", repo: "o/r", api: api, target: target, force: true}
	if _, err := captureUpdate(t, func() error { return u.run(context.Background()) }); err != nil {
		t.Fatalf("run: %v", err)
	}
	if got := readTarget(t, target); !bytes.Equal(got, want) {
		t.Errorf("содержимое %q, ожидалось %q", got, want)
	}
}

func TestUpdateDevWithoutForce(t *testing.T) {
	api, target, _ := releaseFixture(t)
	u := &updateCmd{version: "dev", repo: "o/r", api: api, target: target}
	_, err := captureUpdate(t, func() error { return u.run(context.Background()) })
	if err == nil || !strings.Contains(err.Error(), "не сравнивается") {
		t.Fatalf("ожидалась ошибка сравнения, получено %v", err)
	}
	if string(readTarget(t, target)) != "старый бинарник\n" {
		t.Error("целевой файл заменён без --force")
	}
}

func TestUpdateChecksumMismatch(t *testing.T) {
	archive := tarGz(t, "mcprig", []byte("новый бинарник\n"))
	bad := []byte(strings.Repeat("0", 64) + "  a.tgz\n")
	srv := updateServer(t, "v0.10.0", archive, bad)
	target := filepath.Join(t.TempDir(), "mcprig")
	if err := os.WriteFile(target, []byte("старый бинарник\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	u := &updateCmd{version: "0.9.5", repo: "o/r", api: srv.URL, target: target}
	_, err := captureUpdate(t, func() error { return u.run(context.Background()) })
	if err == nil || !strings.HasPrefix(err.Error(), "установка:") {
		t.Fatalf("ожидалась ошибка установки, получено %v", err)
	}
	if string(readTarget(t, target)) != "старый бинарник\n" {
		t.Error("целевой файл заменён при неверной сумме")
	}
}

func TestUpdateRestartNoUnits(t *testing.T) {
	api, target, want := releaseFixture(t)
	old := runSystemctl
	runSystemctl = func(context.Context, ...string) error { return errors.New("нет такого юнита") }
	t.Cleanup(func() { runSystemctl = old })

	u := &updateCmd{version: "0.9.5", repo: "o/r", api: api, target: target, restart: true}
	out, err := captureUpdate(t, func() error { return u.run(context.Background()) })
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if got := readTarget(t, target); !bytes.Equal(got, want) {
		t.Errorf("содержимое %q, ожидалось %q", got, want)
	}
	if !strings.Contains(out, "панель не найдена в systemd: перезапустите mcprig вручную") {
		t.Errorf("нет подсказки о перезапуске в выводе %q", out)
	}
}

func TestUpdateRestartUserUnit(t *testing.T) {
	api, target, _ := releaseFixture(t)
	old := runSystemctl
	var calls [][]string
	runSystemctl = func(_ context.Context, args ...string) error {
		calls = append(calls, args)
		return nil
	}
	t.Cleanup(func() { runSystemctl = old })

	u := &updateCmd{version: "0.9.5", repo: "o/r", api: api, target: target, restart: true}
	out, err := captureUpdate(t, func() error { return u.run(context.Background()) })
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if !strings.Contains(out, "Перезапуск: systemctl --user restart mcprig.service") {
		t.Errorf("нет строки перезапуска в выводе %q", out)
	}
	if len(calls) != 2 || strings.Join(calls[1], " ") != "--user restart mcprig.service" {
		t.Errorf("вызовы systemctl: %v", calls)
	}
}

// В режиме --json stdout обязан остаться одной строкой JSON: строка о
// перезапуске уходит в stderr, иначе jq на выводе падает.
func TestUpdateRestartJSONKeepsStdoutClean(t *testing.T) {
	api, target, _ := releaseFixture(t)
	old := runSystemctl
	runSystemctl = func(context.Context, ...string) error { return nil }
	t.Cleanup(func() { runSystemctl = old })

	u := &updateCmd{version: "0.9.5", repo: "o/r", api: api, target: target, restart: true, json: true}
	var runErr error
	var errOut string
	out := captureStdout(t, func() {
		errOut = captureStderr(t, func() { runErr = u.run(context.Background()) })
	})
	if runErr != nil {
		t.Fatalf("run: %v", runErr)
	}
	var rep updateReport
	if err := json.Unmarshal([]byte(strings.TrimSpace(out)), &rep); err != nil {
		t.Fatalf("stdout не JSON (%q): %v", out, err)
	}
	if !rep.Updated || rep.Path != target {
		t.Errorf("отчёт %+v, ожидались updated и path %s", rep, target)
	}
	if !strings.Contains(errOut, "Перезапуск: systemctl --user restart mcprig.service") {
		t.Errorf("нет строки перезапуска в stderr %q", errOut)
	}
	if strings.Contains(out, "Перезапуск:") {
		t.Errorf("stdout испорчен строкой перезапуска: %q", out)
	}
}

func TestUpdateHelp(t *testing.T) {
	if err := runUpdate([]string{"-h"}); !errors.Is(err, flag.ErrHelp) {
		t.Fatalf("ожидался flag.ErrHelp, получено %v", err)
	}
}
