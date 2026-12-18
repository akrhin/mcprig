package safelog

import (
	"strings"
	"testing"
)

func TestValue(t *testing.T) {
	if got := Value("set\r\nчужой лог\tещё"); got != "setчужой логещё" {
		t.Fatalf("Value вырезал не только управляющие: %q", got)
	}
	if got := Value("набор-1"); got != "набор-1" {
		t.Fatalf("чистое значение изменено: %q", got)
	}
}

func TestTextKeepsTab(t *testing.T) {
	if got := Text("a\tb\x1b[31m"); got != "a\tb[31m" {
		t.Fatalf("Text: %q", got)
	}
	if got := Value("a\tb"); got != "ab" {
		t.Fatalf("Value обязан вырезать табуляцию: %q", got)
	}
}

// Раунд 6 CodeQL: \r, \n, \r\n и ESC вырезаются обоими санитайзерами,
// таб остаётся только у Text, инъекция новой строки схлопывается в одну.
func TestValueAndTextStripLineBreaks(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   string
		val  string
		text string
	}{
		{"lf", "s1\nWARN forged", "s1WARN forged", "s1WARN forged"},
		{"cr", "s1\rWARN forged", "s1WARN forged", "s1WARN forged"},
		{"crlf", "s1\r\nWARN forged", "s1WARN forged", "s1WARN forged"},
		{"esc", "a\x1bb", "ab", "ab"},
		{"tab", "a\tb", "ab", "a\tb"},
		{"controls", "x\x00\x01\x7fy\u0085z", "xyz", "xyz"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := Value(tc.in); got != tc.val {
				t.Fatalf("Value(%q) = %q, want %q", tc.in, got, tc.val)
			}
			if got := Text(tc.in); got != tc.text {
				t.Fatalf("Text(%q) = %q, want %q", tc.in, got, tc.text)
			}
			if strings.ContainsAny(Value(tc.in), "\r\n\t") {
				t.Fatalf("Value(%q) оставил управляющий символ: %q", tc.in, Value(tc.in))
			}
			if strings.ContainsAny(Text(tc.in), "\r\n") {
				t.Fatalf("Text(%q) оставил перевод строки: %q", tc.in, Text(tc.in))
			}
		})
	}

	forged := Value("s1\nWARN forged")
	if forged != "s1WARN forged" || strings.Contains(forged, "\n") || strings.Contains(forged, "\r") {
		t.Fatalf("инъекция не одним безопасным значением: %q", forged)
	}
}
