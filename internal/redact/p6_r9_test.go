package redact

import (
	"bytes"
	"net/url"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// R9 item 2 + proctor #4: decoded URI components mask literal secrets (not
// just numeric), with the same longest-first and short-token boundary rules as
// config.ScrubSecrets, across query, path and fragment. Non-secret encoded
// bytes stay byte-for-byte and binary blocks are untouched.
func TestP6R9URIDecodedLiteralAndFragmentMask(t *testing.T) {
	const (
		plusSecret  = "red+blue1"
		atSecret    = "red@blue1"
		slashSecret = "red/blue1"
		eqSecret    = "red=blue1"
		safeEncoded = "red+blue2"
		big         = "18446744073709551616"
	)
	secrets := []string{plusSecret, atSecret, slashSecret, eqSecret, "1e21"}

	q := url.Values{}
	q.Set("token", plusSecret)
	q.Set("email", atSecret)
	q.Set("pair", eqSecret)
	q.Set("slash", slashSecret)
	q.Set("note", "hello world")
	q.Set("keep", "a+b")
	q.Set("safe", safeEncoded)
	q.Set("big", big)
	encoded := q.Encode()
	for _, want := range []string{
		"token=red%2Bblue1", "email=red%40blue1", "pair=red%3Dblue1",
		"slash=red%2Fblue1", "note=hello+world", "keep=a%2Bb",
		"safe=red%2Bblue2", "big=" + big,
	} {
		if !strings.Contains(encoded, want) {
			t.Fatalf("test setup: encoded query %q missing %q", encoded, want)
		}
	}
	rawQueryURI := "https://example.test/api/records?" + encoded
	wantQueryURI := rawQueryURI
	for _, pair := range [][2]string{
		{"token=red%2Bblue1", "token=***"},
		{"email=red%40blue1", "email=***"},
		{"pair=red%3Dblue1", "pair=***"},
		{"slash=red%2Fblue1", "slash=***"},
	} {
		wantQueryURI = strings.Replace(wantQueryURI, pair[0], pair[1], 1)
	}

	rawPathURI := "https://example.test/items/red%2Fblue1/view"
	wantPathURI := "https://example.test/items/***/view"

	rawFragURI := "https://example.test/page#token=red%3Dblue1&mail=red%40blue1&path=red%2Fblue1" +
		"&num=1e%2B21&raw=1e+21&safePlus=red%2Bblue2&space=hello+world&exp=1e%2B22"
	wantFragURI := "https://example.test/page#token=***&mail=***&path=***" +
		"&num=***&raw=***&safePlus=red%2Bblue2&space=hello+world&exp=1e%2B22"

	for _, tc := range []struct {
		name string
		raw  string
		want string
	}{
		{"query", rawQueryURI, wantQueryURI},
		{"path", rawPathURI, wantPathURI},
		{"fragment", rawFragURI, wantFragURI},
	} {
		got, changed := maskURI(tc.raw, secrets)
		if !changed || got != tc.want {
			t.Fatalf("%s mask:\n got  %q\n want %q\n changed=%v", tc.name, got, tc.want, changed)
		}
		if strings.Contains(got, "red%2Bblue1") || strings.Contains(got, "red%40blue1") ||
			strings.Contains(got, "red%2Fblue1") || strings.Contains(got, "red%3Dblue1") ||
			strings.Contains(got, "1e%2B21") {
			t.Fatalf("%s leaked encoded secret: %q", tc.name, got)
		}
	}

	// Short literal secrets (4-7 bytes) only match as whole tokens; longer
	// literal secrets match inside surrounding alnum text and win overlaps.
	short := []string{"ab@cd"}
	rawShortURI := "https://example.test/token?exact=ab%40cd&glued=xab%40cd&tail=ab%40cdx&safe=a%2Bb"
	wantShortURI := "https://example.test/token?exact=***&glued=xab%40cd&tail=ab%40cdx&safe=a%2Bb"
	if got, changed := maskURI(rawShortURI, short); !changed || got != wantShortURI {
		t.Fatalf("short token boundaries:\n got  %q\n want %q\n changed=%v", got, wantShortURI, changed)
	}
	rawShortPath := "https://example.test/ab%40cd/xab%40cd/ab%40cdx"
	wantShortPath := "https://example.test/***/xab%40cd/ab%40cdx"
	if got, changed := maskURI(rawShortPath, short); !changed || got != wantShortPath {
		t.Fatalf("short path token boundaries:\n got  %q\n want %q\n changed=%v", got, wantShortPath, changed)
	}
	rawEmbedded := "https://example.test/q?x=prefixred%2Bblue1suffix&keep=ok"
	wantEmbedded := "https://example.test/q?x=prefix***suffix&keep=ok"
	if got, changed := maskURI(rawEmbedded, secrets); !changed || got != wantEmbedded {
		t.Fatalf("long literal inside text:\n got  %q\n want %q\n changed=%v", got, wantEmbedded, changed)
	}
	rawOverlap := "https://example.test/q?x=red%2Bblue1"
	if got, changed := maskURI(rawOverlap, []string{plusSecret, "blue1"}); !changed || got != "https://example.test/q?x=***" {
		t.Fatalf("longest-first overlap mask = %q changed=%v", got, changed)
	}
	// After a long secret becomes ***, an adjacent short secret is a whole
	// token in the resulting text (same sequential rule as ScrubSecrets).
	seqSecrets := []string{"blue+green123", "abcd"}
	for _, tc := range []struct{ raw, want string }{
		{"https://example.test/q?x=blue%2Bgreen123abcd", "https://example.test/q?x=******"},
		{"https://example.test/q?x=abcdblue%2Bgreen123", "https://example.test/q?x=******"},
	} {
		if got, changed := maskURI(tc.raw, seqSecrets); !changed || got != tc.want {
			t.Fatalf("sequential boundary mask %q = %q changed=%v, want %q", tc.raw, got, changed, tc.want)
		}
	}
	// Partially overlapping literal and numeric spans mask their union, so
	// neither secret leaves a tail unmasked.
	if got, changed := maskURI("https://example.test/page#1e+21/abcdef", []string{"1e21", "e+21/abcdef"}); !changed || got != "https://example.test/page#***" {
		t.Fatalf("overlapping literal/numeric union mask = %q changed=%v", got, changed)
	}

	// A non-secret encoded URL stays byte-for-byte unchanged, including safe
	// lookalikes and ordinary large numbers.
	negative := "https://example.test/keep/a%2Bb/red%2Bblue2?note=hello+world&x=red%40blue2&y=red%2Fblue2&z=red%3Dblue2&big=" + big
	if got, changed := maskURI(negative, secrets); changed || got != negative {
		t.Fatalf("non-secret encoded URI changed:\n got  %q\n want %q\n changed=%v", got, negative, changed)
	}

	blob := []byte("binary red+blue1 1e+21 %2B\x00")
	link := &mcp.ResourceLink{URI: rawQueryURI + "#num=1e%2B21&path=red%2Fblue1", Name: "records"}
	emb := &mcp.EmbeddedResource{Resource: &mcp.ResourceContents{
		URI:  rawPathURI + "#mail=red%40blue1",
		Blob: append([]byte(nil), blob...),
	}}
	out, changed := ContentList([]mcp.Content{link, emb}, secrets)
	if !changed || len(out) != 2 {
		t.Fatalf("ContentList changed=%v len=%d", changed, len(out))
	}
	wantLinkURI := wantQueryURI + "#num=***&path=***"
	gotLink, ok := out[0].(*mcp.ResourceLink)
	if !ok || gotLink.URI != wantLinkURI {
		t.Fatalf("ResourceLink URI = %#v, want %q", out[0], wantLinkURI)
	}
	wantEmbURI := wantPathURI + "#mail=***"
	gotEmb, ok := out[1].(*mcp.EmbeddedResource)
	if !ok || gotEmb.Resource == nil || gotEmb.Resource.URI != wantEmbURI {
		t.Fatalf("EmbeddedResource URI = %#v, want %q", out[1], wantEmbURI)
	}
	if !bytes.Equal(gotEmb.Resource.Blob, blob) {
		t.Fatalf("binary blob changed: got %q want %q", gotEmb.Resource.Blob, blob)
	}

	again, changedAgain := ContentList(out, secrets)
	if changedAgain {
		t.Fatal("second ContentList changed already masked URI blocks")
	}
	if again[0].(*mcp.ResourceLink).URI != wantLinkURI ||
		again[1].(*mcp.EmbeddedResource).Resource.URI != wantEmbURI {
		t.Fatalf("second pass changed masked URIs: %#v", again)
	}
}
