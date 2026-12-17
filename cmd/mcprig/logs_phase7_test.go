package main

import (
	"testing"
)

// Вывод сервера в `mcprig logs` проходит safelog.Text: CR/LF/ESC не
// подделывают строку терминала, табуляция сохраняется.
func TestPhase7PrintLogsSanitizesServerText(t *testing.T) {
	lines := []logLine{{Line: "safe\r\nWARN\tline\x1b[31m"}}
	var out string
	var err error
	out = captureStdout(t, func() {
		err = printLogs(&logsConfig{Set: "main"}, lines)
	})
	if err != nil {
		t.Fatalf("printLogs: %v", err)
	}
	if out != "safeWARN\tline[31m\n" {
		t.Fatalf("вывод logs = %q", out)
	}
}
