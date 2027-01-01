package redact

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

// R6 item 2: equivalent decimal notation matches without expanding powers;
// ordinary large numbers stay exact.
func TestP6R6NumericNormalizationAndExactness(t *testing.T) {
	secrets := []string{"1e21", "-9.007199254740993e15", "7e+22"}
	got, changed := Structured(map[string]any{
		"a":   json.Number("1e+21"),
		"b":   json.Number("1000000000000000000000"),
		"c":   json.Number("-9007199254740993"),
		"d":   json.Number("7e22"),
		"big": json.Number("18446744073709551616"),
		"neg": json.Number("-9007199254740995"),
	}, secrets)
	if !changed {
		t.Fatal("expected numeric secrets to change")
	}
	m := got.(map[string]any)
	for _, key := range []string{"a", "b", "c", "d"} {
		if m[key] != "***" {
			t.Errorf("%s = %#v, want ***", key, m[key])
		}
	}
	if n, ok := m["big"].(json.Number); !ok || string(n) != "18446744073709551616" {
		t.Errorf("big changed: %T %#v", m["big"], m["big"])
	}
	if n, ok := m["neg"].(json.Number); !ok || string(n) != "-9007199254740995" {
		t.Errorf("neg changed: %T %#v", m["neg"], m["neg"])
	}

	text, changed := Text(`{"a":1e+21,"big":18446744073709551616}`, []string{"1e21"})
	if !changed || strings.Contains(text, "1e+21") || !strings.Contains(text, `"a":"***"`) || !strings.Contains(text, "18446744073709551616") {
		t.Fatalf("Text json = %q changed=%v", text, changed)
	}
	var parsed map[string]any
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	if err := dec.Decode(&parsed); err != nil {
		t.Fatalf("Text broke JSON: %v (%q)", err, text)
	}
	if n, ok := parsed["big"].(json.Number); !ok || string(n) != "18446744073709551616" {
		t.Fatalf("Text big = %T %#v", parsed["big"], parsed["big"])
	}

	plain, changed := Text("upstream rejected 1e+21 for key", []string{"1e21"})
	if !changed || strings.Contains(plain, "1e+21") || !strings.Contains(plain, "***") || !strings.Contains(plain, "upstream rejected") {
		t.Fatalf("plain text = %q changed=%v", plain, changed)
	}
}

// R6 item 2: absurd exponents must be skipped without computing huge powers.
// The old big.Rat path spent ~60ms per 1e1000000 number; 100 of them blow the
// 2s bound, while normalized mantissa/exponent comparison is instant.
func TestP6R6NumericScrubNoPowerBlowup(t *testing.T) {
	in := `{"huge":1e100000000,"big":18446744073709551616}`
	done := make(chan string, 1)
	go func() {
		out, changed := Text(in, []string{"1e21"})
		if changed {
			done <- "CHANGED:" + out
			return
		}
		done <- out
	}()
	select {
	case out := <-done:
		if strings.HasPrefix(out, "CHANGED:") || out != in {
			t.Fatalf("absurd exponent altered output: %q", out)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("numeric scrub did not finish within 2s: big.Rat power blowup")
	}

	many := make(map[string]any, 100)
	for i := 0; i < 100; i++ {
		many[fmt.Sprintf("n%d", i)] = json.Number("1e1000000")
	}
	doneMany := make(chan string, 1)
	go func() {
		if _, changed := Structured(many, []string{"1e21"}); changed {
			doneMany <- "CHANGED"
			return
		}
		doneMany <- "ok"
	}()
	select {
	case out := <-doneMany:
		if out != "ok" {
			t.Fatalf("absurd exponents altered output: %s", out)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("structured numeric scrub did not finish within 2s: big.Rat power blowup")
	}
}
