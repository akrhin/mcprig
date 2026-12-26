package mcpserver

import (
	"strings"
	"time"

	"github.com/akrhin/mcprig/internal/config"
)

// Health matrix of list_servers (serverInfo.Healthy, Unknown, State):
//
//	state     healthy  unknown  when
//	ready     true     false    probe passed, disabled server (config valid), or config without error
//	error     false    false    probe failed (dial/init), config rejected (ConfigError)
//	unknown   null     true     probe did not run: probe:false, no free slot, canceled
//	unloaded  null     true     idle sweep closed the session; probe skipped
//
// healthy is JSON null exactly when unknown is true. last_error and
// last_error_at keep the latest call/init/probe failure; a later success does
// not clear them.
const (
	healthReady    = "ready"
	healthError    = "error"
	healthUnknown  = "unknown"
	healthUnloaded = "unloaded"
)

// maxLastErrorLen bounds last_error in list_servers, in runes.
const maxLastErrorLen = 500

// serverLastError is one immutable snapshot of an entry's latest failure.
type serverLastError struct {
	text string
	at   time.Time
}

// noteError remembers the latest call/init/probe failure. A successful call
// does not clear it: list_servers shows the last error that happened.
func (e *entry) noteError(text string) {
	if strings.TrimSpace(text) == "" {
		return
	}
	e.lastErr.Store(&serverLastError{text: text, at: time.Now().UTC()})
}

// noteEntryError scrubs a failure with the set's secrets before storing it: a
// later reload may drop the secret's server from the inventory, and masking
// only when reading would no longer know the secret.
func (m *Manager) noteEntryError(e *entry, text string) {
	e.noteError(config.ScrubSecrets(text, m.allSecrets()))
}

// lastError returns the latest recorded failure text and time.
func (e *entry) lastError() (string, time.Time) {
	rec := e.lastErr.Load()
	if rec == nil {
		return "", time.Time{}
	}
	return rec.text, rec.at
}

// formatLastError puts an error on one line, scrubs it with the set's secrets
// and caps the length without cutting a "***" mask.
func formatLastError(text string, secrets []string) string {
	// Скраб по сырому тексту: многострочный секрет (PEM, JSON в Env/Headers)
	// после замены переводов строк на пробел перестал бы совпадать.
	masked := config.ScrubSecrets(text, secrets)
	one := strings.NewReplacer("\r\n", " ", "\r", " ", "\n", " ").Replace(masked)
	masked2 := config.ScrubSecrets(one, secrets)
	runes := []rune(masked2)
	if len(runes) <= maxLastErrorLen {
		return masked2
	}
	cut := maxLastErrorLen
	for cut > 0 && cut < len(runes) && runes[cut-1] == '*' && runes[cut] == '*' {
		cut--
	}
	if cut == 0 {
		return "***"
	}
	return string(runes[:cut])
}
