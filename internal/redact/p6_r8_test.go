package redact

import (
	"bytes"
	"net/url"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// R8 item 5: numeric URI masking decodes standard URL-encoded components, so
// 1e%2B21 (url.Values.Encode of 1e+21) is masked in ResourceLink and embedded
// ResourceContents URIs, while every non-secret byte of the URI stays intact.
func TestP6R8URIDecodedNumericMask(t *testing.T) {
	secrets := []string{"1e21"}
	query := url.Values{}
	query.Set("token", "1e+21")
	query.Set("note", "hello world")
	query.Set("keep", "a+b")
	query.Set("big", "18446744073709551616")
	encodedQuery := query.Encode()
	if !strings.Contains(encodedQuery, "token=1e%2B21") {
		t.Fatalf("test setup: standard query encoding = %q", encodedQuery)
	}
	rawLinkURI := "https://example.test/api/records?" + encodedQuery
	wantLinkURI := strings.Replace(rawLinkURI, "token=1e%2B21", "token=***", 1)

	rawEmbedURI := "https://example.test/items/1e%2B21/view?next=" +
		url.QueryEscape("1e+21") + "&keep=" + url.QueryEscape("a+b") + "&big=18446744073709551616"
	wantEmbedURI := "https://example.test/items/***/view?next=***&keep=" +
		url.QueryEscape("a+b") + "&big=18446744073709551616"

	if got, changed := maskURI(rawLinkURI, secrets); !changed || got != wantLinkURI {
		t.Fatalf("query mask:\n got  %q\n want %q\n changed=%v", got, wantLinkURI, changed)
	}
	if strings.Contains(wantLinkURI, "1e%2B21") || strings.Contains(wantLinkURI, "1e+21") {
		t.Fatalf("test setup: secret leaked in expected URI %q", wantLinkURI)
	}
	if got, changed := maskURI(rawEmbedURI, secrets); !changed || got != wantEmbedURI {
		t.Fatalf("path/query mask:\n got  %q\n want %q\n changed=%v", got, wantEmbedURI, changed)
	}

	// Encoded query parameter name too (not only its value).
	rawNameURI := "https://example.test/q?1e%2B21=value&keep=ok"
	if got, changed := maskURI(rawNameURI, secrets); !changed || got != "https://example.test/q?***=value&keep=ok" {
		t.Fatalf("query name mask = %q changed=%v", got, changed)
	}

	// Non-secret encoded URLs stay byte-for-byte unchanged, including %2B,
	// +, ordinary large numbers, non-matching numeric values and glued tokens.
	negative := "https://example.test/keep/a%2Bb/prefix1e%2B21suffix/1e%2B22?note=hello+world&big=18446744073709551616&exp=1e%2B22"
	if got, changed := maskURI(negative, secrets); changed || got != negative {
		t.Fatalf("non-secret encoded URI changed:\n got  %q\n want %q\n changed=%v", got, negative, changed)
	}
	// Plain non-secret URLs and non-numeric literals keep the existing contract:
	// a literal secret still masks, surrounding encoded bytes stay untouched.
	literalURI := "https://example.test/api?token=literalsecret&keep=hello+world&x=a%2Bb"
	if got, changed := maskURI(literalURI, []string{"literalsecret"}); !changed ||
		got != "https://example.test/api?token=***&keep=hello+world&x=a%2Bb" {
		t.Fatalf("literal non-numeric mask = %q changed=%v", got, changed)
	}

	blob := []byte("binary 1e+21 %2B\x00")
	link := &mcp.ResourceLink{URI: rawLinkURI, Name: "records", MIMEType: "application/json"}
	emb := &mcp.EmbeddedResource{Resource: &mcp.ResourceContents{
		URI:      rawEmbedURI,
		MIMEType: "application/octet-stream",
		Blob:     append([]byte(nil), blob...),
	}}
	out, changed := ContentList([]mcp.Content{link, emb}, secrets)
	if !changed || len(out) != 2 {
		t.Fatalf("ContentList changed=%v len=%d", changed, len(out))
	}
	gotLink, ok := out[0].(*mcp.ResourceLink)
	if !ok || gotLink.URI != wantLinkURI {
		t.Fatalf("ResourceLink URI = %#v, want %q", out[0], wantLinkURI)
	}
	gotEmb, ok := out[1].(*mcp.EmbeddedResource)
	if !ok || gotEmb.Resource == nil || gotEmb.Resource.URI != wantEmbedURI {
		t.Fatalf("EmbeddedResource URI = %#v, want %q", out[1], wantEmbedURI)
	}
	if !bytes.Equal(gotEmb.Resource.Blob, blob) {
		t.Fatalf("binary blob changed: got %q want %q", gotEmb.Resource.Blob, blob)
	}

	again, changedAgain := ContentList(out, secrets)
	if changedAgain {
		t.Fatal("second ContentList changed already masked URI blocks")
	}
	if again[0].(*mcp.ResourceLink).URI != wantLinkURI || again[1].(*mcp.EmbeddedResource).Resource.URI != wantEmbedURI {
		t.Fatalf("second pass changed masked URIs: %#v", again)
	}
}
