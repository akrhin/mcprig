package redact

import (
	"bytes"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// R7 item 4: numeric secrets in ResourceLink and EmbeddedResource text fields
// are masked by equivalent decimal value with token boundaries, while
// non-secret URLs, ordinary large numbers and binary payloads stay intact.
func TestP6R7ResourceBlocksNumericMask(t *testing.T) {
	secrets := []string{"1e21"}
	const (
		secret = "1e21"
		equiv  = "1e+21"
		big    = "18446744073709551616"
	)
	blob := []byte("blob-" + equiv + "-binary\x00\xff")
	imageData := []byte("image-" + equiv + "-bytes")

	link := &mcp.ResourceLink{
		URI:         "https://example.test/api/" + equiv + "/records?next=" + equiv + "&big=" + big,
		Name:        "resource " + equiv,
		Title:       "title " + equiv,
		Description: "description " + equiv,
		MIMEType:    "application/json",
		Meta:        mcp.Meta{"note": "meta " + equiv},
	}
	embedded := &mcp.EmbeddedResource{
		Resource: &mcp.ResourceContents{
			URI:      "https://example.test/res/" + equiv + "?x=1",
			MIMEType: "application/octet-stream",
			Text:     "inline " + equiv,
			Blob:     append([]byte(nil), blob...),
			Meta:     mcp.Meta{"inner": "inner " + equiv},
		},
		Meta: mcp.Meta{"outer": "outer " + equiv},
	}
	image := &mcp.ImageContent{MIMEType: "image/png", Data: append([]byte(nil), imageData...)}
	safeLink := &mcp.ResourceLink{
		URI:         "https://example.test/2024/07/" + big + "?page=2",
		Name:        "plain resource",
		Title:       "plain title",
		Description: "plain description",
		MIMEType:    "text/plain",
	}
	// A numeric-looking run glued to letters is not a token: boundaries hold.
	boundaryLink := &mcp.ResourceLink{
		URI:  "https://example.test/prefix" + equiv + "suffix",
		Name: "boundary",
	}

	in := []mcp.Content{link, embedded, image, safeLink, boundaryLink}
	out, changed := ContentList(in, secrets)
	if !changed {
		t.Fatal("ContentList did not report numeric URI/field masking")
	}
	if len(out) != len(in) {
		t.Fatalf("ContentList length = %d, want %d", len(out), len(in))
	}

	gotLink, ok := out[0].(*mcp.ResourceLink)
	if !ok {
		t.Fatalf("out[0] = %T, want *mcp.ResourceLink", out[0])
	}
	if strings.Contains(gotLink.URI, equiv) || strings.Contains(gotLink.URI, secret) ||
		!strings.Contains(gotLink.URI, "***") || !strings.Contains(gotLink.URI, "big="+big) {
		t.Fatalf("ResourceLink.URI not masked with boundaries: %q", gotLink.URI)
	}
	if strings.Contains(gotLink.Name, equiv) || !strings.Contains(gotLink.Name, "***") ||
		strings.Contains(gotLink.Title, equiv) || !strings.Contains(gotLink.Title, "***") ||
		strings.Contains(gotLink.Description, equiv) || !strings.Contains(gotLink.Description, "***") {
		t.Fatalf("ResourceLink text fields not masked: %+v", gotLink)
	}
	if note, _ := gotLink.Meta["note"].(string); strings.Contains(note, equiv) || !strings.Contains(note, "***") {
		t.Fatalf("ResourceLink.Meta not masked: %q", note)
	}

	gotEmb, ok := out[1].(*mcp.EmbeddedResource)
	if !ok || gotEmb.Resource == nil {
		t.Fatalf("out[1] = %T, want *mcp.EmbeddedResource with resource", out[1])
	}
	rc := gotEmb.Resource
	if strings.Contains(rc.URI, equiv) || strings.Contains(rc.URI, secret) || !strings.Contains(rc.URI, "***") {
		t.Fatalf("EmbeddedResource URI not masked: %q", rc.URI)
	}
	if strings.Contains(rc.Text, equiv) || !strings.Contains(rc.Text, "***") {
		t.Fatalf("EmbeddedResource text not masked: %q", rc.Text)
	}
	if !bytes.Equal(rc.Blob, blob) {
		t.Fatalf("EmbeddedResource blob changed: got %q want %q", rc.Blob, blob)
	}
	if inner, _ := rc.Meta["inner"].(string); strings.Contains(inner, equiv) || !strings.Contains(inner, "***") {
		t.Fatalf("EmbeddedResource inner Meta not masked: %q", inner)
	}
	if outer, _ := gotEmb.Meta["outer"].(string); strings.Contains(outer, equiv) || !strings.Contains(outer, "***") {
		t.Fatalf("EmbeddedResource outer Meta not masked: %q", outer)
	}

	gotImg, ok := out[2].(*mcp.ImageContent)
	if !ok || !bytes.Equal(gotImg.Data, imageData) {
		t.Fatalf("ImageContent binary data changed: %#v", out[2])
	}

	gotSafe, ok := out[3].(*mcp.ResourceLink)
	if !ok {
		t.Fatalf("out[3] = %T, want *mcp.ResourceLink", out[3])
	}
	if gotSafe.URI != safeLink.URI || gotSafe.Name != safeLink.Name ||
		gotSafe.Title != safeLink.Title || gotSafe.Description != safeLink.Description ||
		gotSafe.MIMEType != safeLink.MIMEType {
		t.Fatalf("non-secret ResourceLink changed: %+v", gotSafe)
	}

	gotBoundary, ok := out[4].(*mcp.ResourceLink)
	if !ok || gotBoundary.URI != boundaryLink.URI {
		t.Fatalf("URI token boundary changed non-secret prefix/suffix: %#v", out[4])
	}

	// Repeated ContentList over the already-masked list is a no-op (the same
	// path is used both on bare and envelope-appended blocks).
	again, changedAgain := ContentList(out, secrets)
	if changedAgain {
		t.Fatal("second ContentList changed an already masked list")
	}
	for _, item := range again {
		switch c := item.(type) {
		case *mcp.ResourceLink:
			if c.URI == boundaryLink.URI {
				continue // token boundary keeps the non-secret prefix/suffix form
			}
			if strings.Contains(c.URI, equiv) || strings.Contains(c.URI, secret) {
				t.Fatalf("second pass leaked in link URI: %q", c.URI)
			}
		case *mcp.EmbeddedResource:
			if c.Resource != nil && (strings.Contains(c.Resource.URI, equiv) || strings.Contains(c.Resource.URI, secret)) {
				t.Fatalf("second pass leaked in embedded URI: %q", c.Resource.URI)
			}
		}
	}
}
