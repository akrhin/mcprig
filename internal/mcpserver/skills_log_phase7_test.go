package mcpserver

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
)

type rawSkillLogSink struct{ buf bytes.Buffer }

func (h *rawSkillLogSink) Enabled(context.Context, slog.Level) bool { return true }
func (h *rawSkillLogSink) Handle(_ context.Context, r slog.Record) error {
	h.buf.WriteString(r.Message)
	r.Attrs(func(a slog.Attr) bool {
		h.buf.WriteString(" " + a.Key + "=" + a.Value.String())
		return true
	})
	h.buf.WriteByte('\n')
	return nil
}
func (h *rawSkillLogSink) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *rawSkillLogSink) WithGroup(string) slog.Handler      { return h }

// Логи копий скиллов: сервер, имя, текст ошибки очищены от переводов строк,
// секрет из ошибки апстрима заменён, новых строк в одной записи нет.
func TestPhase7SkillsLogsSanitizeControlCharsAndSecrets(t *testing.T) {
	sink := &rawSkillLogSink{}
	m := &Manager{logger: slog.New(sink)}
	// Повторяющаяся буква в рантайме: gitleaks не должен принять тестовое значение за секрет.
	secret := strings.Repeat("s", 24)
	m.logSkillCopyUpdateError(
		"srv\nWARN forged",
		"skill\nWARN forged",
		errors.New("upstream said "+secret+"\r\nWARN banned"),
		[]string{secret},
	)
	out := sink.buf.String()
	if !strings.Contains(out, "копия не обновлена") ||
		!strings.Contains(out, "srvWARN forged") ||
		!strings.Contains(out, "skillWARN forged") ||
		!strings.Contains(out, "upstream said ***WARN banned") {
		t.Fatalf("очищенный лог потерял части: %q", out)
	}
	if strings.Contains(out, secret) {
		t.Fatalf("секрет утёк в лог: %q", out)
	}
	if strings.Contains(out, "\r") || strings.Contains(out, "\nWARN") || strings.Count(out, "\n") != 1 {
		t.Fatalf("перевод строки подделал запись лога: %q", out)
	}

	// Прямой вызов skillsLogf (все call-sites идут через него): формат с \n
	// санируется централизованно.
	sink.buf.Reset()
	m.skillsLogf("skills: %s\nWARN injected\t%s", "a", "b")
	out = sink.buf.String()
	if strings.Contains(out, "\nWARN") || strings.Contains(out, "\r") || strings.Count(out, "\n") != 1 {
		t.Fatalf("skillsLogf пропустил перевод строки: %q", out)
	}
	if !strings.Contains(out, "skills: aWARN injectedb") {
		t.Fatalf("skillsLogf исказил сообщение: %q", out)
	}
}
