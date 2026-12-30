package mcpserver

import "testing"

// TestTrimPartialSecretSuffix covers secrets of 5+ bytes (scrubbed whole by
// ScrubSecrets, which matches from 4 bytes): a trailing partial prefix must be
// cut before scrubbing, otherwise the rest of the secret survives in the text.
func TestTrimPartialSecretSuffix(t *testing.T) {
	tests := []struct {
		name    string
		s       string
		secrets []string
		want    string
	}{
		{"7-byte secret prefix 4", "pre" + "1234", []string{"1234567"}, "pre"},
		{"5-byte secret prefix 4", "pre" + "1234", []string{"12345"}, "pre"},
		{"6-byte secret prefix 5", "pre" + "12345", []string{"123456"}, "pre"},
		{"prefix shorter than threshold kept", "pre" + "123", []string{"1234567"}, "pre123"},
		{"4-byte secret skipped", "pre" + "123", []string{"1234"}, "pre123"},
		{"full 4-byte secret kept for scrubber", "pre1234", []string{"1234"}, "pre1234"},
		{"full secret kept for scrubber", "pre1234567", []string{"1234567"}, "pre1234567"},
		{"no suffix match untouched", "prefix-other", []string{"1234567"}, "prefix-other"},
		{"empty secret ignored", "prefix", []string{""}, "prefix"},
		{"prefix cut reveals no further 4-byte match", "pre123z123", []string{"1234567", "z12345"}, "pre123"},
		{"suffix longer than string", "1234", []string{"1234567"}, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := trimPartialSecretSuffix(tc.s, tc.secrets); got != tc.want {
				t.Fatalf("trimPartialSecretSuffix(%q, %v) = %q, want %q", tc.s, tc.secrets, got, tc.want)
			}
		})
	}
}
