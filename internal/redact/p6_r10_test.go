package redact

import (
	"bytes"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// R10 item 1(b,c): decoded URI scrub covers userinfo and both query '+'
// semantics (space and literal plus), while safe encoded URLs and binary
// blocks stay byte-for-byte untouched.
func TestP6R10URIScrubUserinfoAndQueryPlus(t *testing.T) {
	const (
		atSecret    = "red@blue1"
		slashSecret = "red/blue1"
		eqSecret    = "red=blue1"
		plusSecret  = "red+blue1"
		spaceSecret = "red blue1"
	)
	cases := []struct {
		name    string
		raw     string
		secrets []string
		want    string
	}{
		{
			"userinfo encoded @ in password",
			"https://user:red%40blue1@example.test/path",
			[]string{atSecret},
			"https://user:***@example.test/path",
		},
		{
			"userinfo encoded / in username",
			"https://red%2Fblue1@example.test/path",
			[]string{slashSecret},
			"https://***@example.test/path",
		},
		{
			"userinfo encoded = in password with safe query",
			"https://user:red%3Dblue1@example.test/path?x=1&keep=a%2Bb",
			[]string{eqSecret},
			"https://user:***@example.test/path?x=1&keep=a%2Bb",
		},
		{
			"userinfo encoded + at authority without path",
			"https://user:red%2Bblue1@example.test",
			[]string{plusSecret},
			"https://user:***@example.test",
		},
		{
			"userinfo combined encoded / and @",
			"https://red%2Fblue1:red%40blue1@example.test/p#frag=1",
			[]string{slashSecret, atSecret},
			"https://***:***@example.test/p#frag=1",
		},
		{
			"userinfo longest-first overlap",
			"https://user:red%40blue1@example.test/p",
			[]string{atSecret, "blue1"},
			"https://user:***@example.test/p",
		},
		{
			"query literal plus with partial percent encoding",
			"https://example.test/api?token=red+blue%31&note=hello+world&safe=red%2Bblue2",
			[]string{plusSecret},
			"https://example.test/api?token=***&note=hello+world&safe=red%2Bblue2",
		},
		{
			"query space semantics from plus with partial percent encoding",
			"https://example.test/api?token=red+blue%31&note=hello+world&safe=red%2Bblue2",
			[]string{spaceSecret},
			"https://example.test/api?token=***&note=hello+world&safe=red%2Bblue2",
		},
		{
			"query literal plus with other encoded chars",
			"https://example.test/api?token=red+bl%75e1&ok=2",
			[]string{plusSecret},
			"https://example.test/api?token=***&ok=2",
		},
		{
			"query name partial plus",
			"https://example.test/api?red+blue%31=1&ok=2",
			[]string{plusSecret},
			"https://example.test/api?***=1&ok=2",
		},
		{
			"userinfo numeric encoded",
			"https://user:1e%2B21@example.test/p",
			[]string{"1e21"},
			"https://user:***@example.test/p",
		},
		{
			"fragment numeric encoded and raw",
			"https://example.test/page#enc=1e%2B21&raw=1e+21&safe=1e%2B22",
			[]string{"1e21"},
			"https://example.test/page#enc=***&raw=***&safe=1e%2B22",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, changed := maskURI(tc.raw, tc.secrets)
			if !changed || got != tc.want {
				t.Fatalf("maskURI:\n got  %q\n want %q\n changed=%v", got, tc.want, changed)
			}
		})
	}

	safe := "https://user%40name:pass%2Bword@example.test/a%2Fb?note=hello+world&safe=red%2Bblue2" +
		"&x=red%40blue2&n=1e%2B22#f=red%2Fblue2"
	allSecrets := []string{atSecret, slashSecret, eqSecret, plusSecret, spaceSecret, "1e21"}
	if got, changed := maskURI(safe, allSecrets); changed || got != safe {
		t.Fatalf("non-secret URI changed:\n got  %q\n want %q\n changed=%v", got, safe, changed)
	}

	blob := []byte("binary red@blue1 red+blue%31 %40")
	link := &mcp.ResourceLink{
		URI:  "https://user:red%40blue1@example.test/p?token=red+blue%31&safe=red%2Bblue2",
		Name: "userinfo",
	}
	emb := &mcp.EmbeddedResource{Resource: &mcp.ResourceContents{
		URI:  "https://red%2Fblue1:red%3Dblue1@example.test/e",
		Blob: append([]byte(nil), blob...),
	}}
	wantLinkURI := "https://user:***@example.test/p?token=***&safe=red%2Bblue2"
	wantEmbURI := "https://***:***@example.test/e"
	out, changed := ContentList([]mcp.Content{link, emb}, allSecrets)
	if !changed || len(out) != 2 {
		t.Fatalf("ContentList changed=%v len=%d", changed, len(out))
	}
	gotLink, ok := out[0].(*mcp.ResourceLink)
	if !ok || gotLink.URI != wantLinkURI {
		t.Fatalf("ResourceLink URI = %#v, want %q", out[0], wantLinkURI)
	}
	gotEmb, ok := out[1].(*mcp.EmbeddedResource)
	if !ok || gotEmb.Resource == nil || gotEmb.Resource.URI != wantEmbURI {
		t.Fatalf("EmbeddedResource URI = %#v, want %q", out[1], wantEmbURI)
	}
	if !bytes.Equal(gotEmb.Resource.Blob, blob) {
		t.Fatalf("binary blob changed: got %q want %q", gotEmb.Resource.Blob, blob)
	}
	again, changedAgain := ContentList(out, allSecrets)
	if changedAgain {
		t.Fatal("second ContentList changed already masked userinfo/query blocks")
	}
	if again[0].(*mcp.ResourceLink).URI != wantLinkURI ||
		again[1].(*mcp.EmbeddedResource).Resource.URI != wantEmbURI {
		t.Fatalf("second pass changed masked URIs: %#v", again)
	}
}

// R10 item 1(a): repeated occurrences of one secret must not scan all earlier
// spans per match. The deterministic hook counts entries inspected by
// spansOverlap, so a quadratic regression fails without wall-clock timing.
func TestP6R10LiteralMaskSpansLinear(t *testing.T) {
	const repeats = 5000
	s := strings.Repeat("red+blue1", repeats)
	var inspected int
	literalSpanProbe = func(checked int) { inspected += checked }
	defer func() { literalSpanProbe = nil }()

	spans := literalMaskSpans(s, []string{"red+blue1"})
	if len(spans) != repeats {
		t.Fatalf("got %d spans, want %d", len(spans), repeats)
	}
	if spans[0].start != 0 || spans[len(spans)-1].end != len(s) {
		t.Fatalf("span bounds = [%d,%d], want [0,%d]", spans[0].start, spans[len(spans)-1].end, len(s))
	}
	if inspected > 20*repeats {
		t.Fatalf("literal span scan inspected %d span entries for %d occurrences; quadratic regression", inspected, repeats)
	}
}
