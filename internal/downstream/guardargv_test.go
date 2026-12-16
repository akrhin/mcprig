package downstream

import (
	"os"
	"reflect"
	"strconv"
	"testing"
)

// Замена бинарника переименованием ломала запуск серверов: /proc/self/exe
// кончается на « (deleted)». Сторож обязан уступать место самому серверу.
func TestGuardArgvFallsBackWithoutExecutable(t *testing.T) {
	server := []string{"npx", "-y", "pkg"}
	if got := guardArgv(server, ""); !reflect.DeepEqual(got, server) {
		t.Fatalf("без сторожа ждали %v, получили %v", server, got)
	}
	got := guardArgv(server, "/usr/bin/mcprig")
	// --ppid обязателен: в контейнере набор сам PID 1, и сторож не должен
	// принимать живого родителя за умершего.
	want := []string{"/usr/bin/mcprig", "child-guard", "--ppid", strconv.Itoa(os.Getpid()), "--", "npx", "-y", "pkg"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("со сторожем ждали %v, получили %v", want, got)
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if !fileExists(exe) || fileExists(exe+"-deleted") {
		t.Fatal("fileExists врёт про существование пути")
	}
}
