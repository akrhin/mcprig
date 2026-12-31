package mcpserver

import (
	"bytes"
	"encoding/json"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

func p6R8LeaksSecret(s string) bool {
	return strings.Contains(s, "1e%2B21") || strings.Contains(s, "1e+21") || strings.Contains(s, "1e21")
}

func p6R8CheckBlocks(t *testing.T, res *mcp.CallToolResult, wantLink, wantEmbed, wantSafe string, wantBlob, wantImage []byte) {
	t.Helper()
	seenLink, seenEmbed, seenSafe, seenImage := false, false, false, false
	for _, item := range res.Content {
		switch c := item.(type) {
		case *mcp.ResourceLink:
			switch c.Name {
			case "records":
				seenLink = true
				if c.URI != wantLink {
					t.Fatalf("ResourceLink URI = %q, want %q", c.URI, wantLink)
				}
			case "safe":
				seenSafe = true
				if c.URI != wantSafe {
					t.Fatalf("non-secret ResourceLink URI changed: %q, want %q", c.URI, wantSafe)
				}
			}
		case *mcp.EmbeddedResource:
			if c.Resource != nil {
				seenEmbed = true
				if c.Resource.URI != wantEmbed {
					t.Fatalf("EmbeddedResource URI = %q, want %q", c.Resource.URI, wantEmbed)
				}
				if !bytes.Equal(c.Resource.Blob, wantBlob) {
					t.Fatalf("EmbeddedResource binary changed: %q, want %q", c.Resource.Blob, wantBlob)
				}
			}
		case *mcp.ImageContent:
			if bytes.Equal(c.Data, wantImage) {
				seenImage = true
			}
		}
	}
	if !seenLink || !seenEmbed || !seenSafe || !seenImage {
		t.Fatalf("missing blocks: link=%v embed=%v safe=%v image=%v (%#v)",
			seenLink, seenEmbed, seenSafe, seenImage, res.Content)
	}
}

// R8 item 5: standard URL-encoded numeric secrets (query `1e%2B21`, path
// segment `1e%2B21`) are masked in ResourceLink and EmbeddedResource URIs on
// the real wire, envelope and mixed spill dump; safe encoded URLs and binary
// blocks stay byte-for-byte intact.
func TestP6R8URINumericMaskOnWireAndDump(t *testing.T) {
	const (
		secret = "1e21"
		big    = "18446744073709551616"
	)
	query := url.Values{}
	query.Set("token", "1e+21")
	query.Set("note", "hello world")
	query.Set("keep", "a+b")
	query.Set("big", big)
	linkURI := "https://example.test/api/records?" + query.Encode()
	wantLinkURI := strings.Replace(linkURI, "token=1e%2B21", "token=***", 1)
	embedURI := "https://example.test/items/1e%2B21/view?next=" +
		url.QueryEscape("1e+21") + "&keep=" + url.QueryEscape("a+b") + "&big=" + big
	wantEmbedURI := "https://example.test/items/***/view?next=***&keep=" +
		url.QueryEscape("a+b") + "&big=" + big
	safeURI := "https://example.test/keep/a%2Bb?note=hello+world&exp=1e%2B22&big=" + big
	blobRaw := []byte{0x00, 0x01, 0xff, 'b', 'i', 'n'}
	imageRaw := []byte{0x89, 'P', 'N', 'G', 0x00, 0xfe}

	newResult := func(withStructured bool) *mcp.CallToolResult {
		res := &mcp.CallToolResult{Content: []mcp.Content{
			&mcp.TextContent{Text: "record"},
			&mcp.ResourceLink{URI: linkURI, Name: "records", MIMEType: "application/json"},
			&mcp.ResourceLink{URI: safeURI, Name: "safe", MIMEType: "text/plain"},
			&mcp.EmbeddedResource{Resource: &mcp.ResourceContents{
				URI: embedURI, MIMEType: "application/octet-stream", Blob: append([]byte(nil), blobRaw...),
			}},
			&mcp.ImageContent{MIMEType: "image/png", Data: append([]byte(nil), imageRaw...)},
		}}
		if withStructured {
			items := make([]any, 200)
			for i := range items {
				items[i] = map[string]any{"id": i, "text": strings.Repeat("abcdefghij", 8)}
			}
			res.StructuredContent = map[string]any{"items": items}
		}
		return res
	}

	m := p6R6Manager(t, []*config.Server{p6R6Server("alpha", secret)}, func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return newResult(false), nil
	})
	cs := clientFor(t, m.Server())
	bare := call(t, cs, "invoke_command", map[string]any{
		"server": "alpha", "command_name": "big", "parameters": map[string]any{},
	})
	if bare.IsError {
		t.Fatalf("bare invoke_command: %s", resultText(t, bare))
	}
	bareWire, err := json.Marshal(bare)
	if err != nil {
		t.Fatal(err)
	}
	if p6R8LeaksSecret(string(bareWire)) {
		t.Fatalf("bare wire leaks encoded numeric secret: %s", bareWire)
	}
	p6R8CheckBlocks(t, bare, wantLinkURI, wantEmbedURI, safeURI, blobRaw, imageRaw)

	env := call(t, cs, "invoke_command", envelopeArgs("alpha", "big"))
	if env.IsError {
		t.Fatalf("envelope invoke_command: %s", resultText(t, env))
	}
	envWire, err := json.Marshal(env)
	if err != nil {
		t.Fatal(err)
	}
	if p6R8LeaksSecret(string(envWire)) {
		t.Fatalf("envelope wire leaks encoded numeric secret: %s", envWire)
	}
	p6R8CheckBlocks(t, env, wantLinkURI, wantEmbedURI, safeURI, blobRaw, imageRaw)

	t.Run("mixed spill dump", func(t *testing.T) {
		dumpDir(t, t.TempDir())
		dm := p6R6Manager(t, []*config.Server{p6R6Server("alpha", secret)}, func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return newResult(true), nil
		})
		dcs := clientFor(t, dm.Server())
		args := envelopeArgs("alpha", "big")
		args["maxBytes"] = 2000
		res := call(t, dcs, "invoke_command", args)
		if res.IsError {
			t.Fatalf("mixed invoke_command: %s", resultText(t, res))
		}
		wire, err := json.Marshal(res)
		if err != nil {
			t.Fatal(err)
		}
		if p6R8LeaksSecret(string(wire)) {
			t.Fatalf("mixed envelope wire leaks encoded numeric secret: %s", wire)
		}
		envData := p6ParseUseNumber(t, resultText(t, res))
		data, ok := envData["data"].(map[string]any)
		if !ok {
			t.Fatalf("envelope data = %T %#v", envData["data"], envData["data"])
		}
		cutMeta, ok := data["_mcprig_truncated"].(map[string]any)
		if !ok {
			t.Fatalf("mixed cut marker missing: %#v", data)
		}
		localPath, _ := cutMeta["local_path"].(string)
		if localPath == "" {
			t.Fatalf("mixed cut has no dump path: %#v", cutMeta)
		}
		rawDump, err := os.ReadFile(localPath)
		if err != nil {
			t.Fatalf("read mixed dump: %v", err)
		}
		if p6R8LeaksSecret(string(rawDump)) {
			t.Fatalf("mixed dump leaks encoded numeric secret: %s", rawDump[:min(len(rawDump), 500)])
		}
		for _, want := range []string{"token=***", "items/***/view", "next=***", "keep=a%2Bb", "note=hello+world", "1e%2B22", big} {
			if !strings.Contains(string(rawDump), want) {
				t.Fatalf("mixed dump lost %q: %s", want, rawDump[:min(len(rawDump), 500)])
			}
		}
		var dumped mcp.CallToolResult
		if err := json.Unmarshal(rawDump, &dumped); err != nil {
			t.Fatalf("decode mixed dump: %v", err)
		}
		p6R8CheckBlocks(t, &dumped, wantLinkURI, wantEmbedURI, safeURI, blobRaw, imageRaw)
	})
}

func p6R9LiteralLeaks(s string) bool {
	for _, form := range []string{
		"red%2Bblue1", "red%40blue1", "red%2Fblue1", "red%3Dblue1",
		"red+blue1", "red@blue1", "red/blue1", "red=blue1",
	} {
		if strings.Contains(s, form) {
			return true
		}
	}
	return p6R8LeaksSecret(s)
}

// R9 item 2 + proctor #4: encoded literal secrets in query/path/fragment and
// numeric secrets (encoded and raw) in fragment are masked on the real wire,
// envelope and mixed spill dump; safe encoded bytes and binary stay intact.
func TestP6R9URIDecodedLiteralMaskOnWireAndDump(t *testing.T) {
	server := p6R6Server("alpha", "1e21")
	server.SetRefSecrets([]string{"red+blue1", "red@blue1", "red/blue1", "red=blue1"})

	q := url.Values{}
	q.Set("token", "red+blue1")
	q.Set("mail", "red@blue1")
	q.Set("note", "hello world")
	q.Set("safe", "red+blue2")
	rawLink := "https://example.test/records/red%2Fblue1?" + q.Encode() +
		"#num=1e%2B21&raw=1e+21&mail=red%40blue1&safe=red%2Bblue2"
	wantQuery := q.Encode()
	wantQuery = strings.Replace(wantQuery, "token=red%2Bblue1", "token=***", 1)
	wantQuery = strings.Replace(wantQuery, "mail=red%40blue1", "mail=***", 1)
	wantLink := "https://example.test/records/***?" + wantQuery +
		"#num=***&raw=***&mail=***&safe=red%2Bblue2"
	rawEmbed := "https://example.test/embed/red%2Fblue1/next?x=red%3Dblue1#frag=red%40blue1"
	wantEmbed := "https://example.test/embed/***/next?x=***#frag=***"
	blob := []byte{0x00, 0x01, 0xff, 'b', 'i', 'n'}

	newResult := func(withStructured bool) *mcp.CallToolResult {
		res := &mcp.CallToolResult{Content: []mcp.Content{
			&mcp.TextContent{Text: "record"},
			&mcp.ResourceLink{URI: rawLink, Name: "literal", MIMEType: "application/json"},
			&mcp.EmbeddedResource{Resource: &mcp.ResourceContents{
				URI: rawEmbed, MIMEType: "application/octet-stream", Blob: append([]byte(nil), blob...),
			}},
		}}
		if withStructured {
			items := make([]any, 200)
			for i := range items {
				items[i] = map[string]any{"id": i, "text": strings.Repeat("abcdefghij", 8)}
			}
			res.StructuredContent = map[string]any{"items": items}
		}
		return res
	}
	check := func(t *testing.T, res *mcp.CallToolResult) {
		t.Helper()
		wire, err := json.Marshal(res)
		if err != nil {
			t.Fatal(err)
		}
		if p6R9LiteralLeaks(string(wire)) {
			t.Fatalf("wire leaks decoded literal/numeric secret: %s", wire)
		}
		seenLink, seenEmbed := false, false
		for _, item := range res.Content {
			switch c := item.(type) {
			case *mcp.ResourceLink:
				if c.Name == "literal" {
					seenLink = true
					if c.URI != wantLink {
						t.Fatalf("ResourceLink URI = %q, want %q", c.URI, wantLink)
					}
				}
			case *mcp.EmbeddedResource:
				if c.Resource != nil {
					seenEmbed = true
					if c.Resource.URI != wantEmbed {
						t.Fatalf("EmbeddedResource URI = %q, want %q", c.Resource.URI, wantEmbed)
					}
					if !bytes.Equal(c.Resource.Blob, blob) {
						t.Fatalf("EmbeddedResource binary changed: %q, want %q", c.Resource.Blob, blob)
					}
				}
			}
		}
		if !seenLink || !seenEmbed {
			t.Fatalf("missing literal/embedded blocks: %#v", res.Content)
		}
	}

	m := p6R6Manager(t, []*config.Server{server}, func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return newResult(false), nil
	})
	cs := clientFor(t, m.Server())
	bare := call(t, cs, "invoke_command", map[string]any{
		"server": "alpha", "command_name": "big", "parameters": map[string]any{},
	})
	if bare.IsError {
		t.Fatalf("bare invoke_command: %s", resultText(t, bare))
	}
	check(t, bare)
	env := call(t, cs, "invoke_command", envelopeArgs("alpha", "big"))
	if env.IsError {
		t.Fatalf("envelope invoke_command: %s", resultText(t, env))
	}
	check(t, env)

	t.Run("mixed spill dump", func(t *testing.T) {
		dumpDir(t, t.TempDir())
		dm := p6R6Manager(t, []*config.Server{server}, func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return newResult(true), nil
		})
		dcs := clientFor(t, dm.Server())
		args := envelopeArgs("alpha", "big")
		args["maxBytes"] = 2000
		res := call(t, dcs, "invoke_command", args)
		if res.IsError {
			t.Fatalf("mixed invoke_command: %s", resultText(t, res))
		}
		check(t, res)
		envData := p6ParseUseNumber(t, resultText(t, res))
		data, ok := envData["data"].(map[string]any)
		if !ok {
			t.Fatalf("envelope data = %T %#v", envData["data"], envData["data"])
		}
		cutMeta, ok := data["_mcprig_truncated"].(map[string]any)
		if !ok {
			t.Fatalf("mixed cut marker missing: %#v", data)
		}
		localPath, _ := cutMeta["local_path"].(string)
		if localPath == "" {
			t.Fatalf("mixed cut has no dump path: %#v", cutMeta)
		}
		rawDump, err := os.ReadFile(localPath)
		if err != nil {
			t.Fatalf("read mixed dump: %v", err)
		}
		if p6R9LiteralLeaks(string(rawDump)) {
			t.Fatalf("mixed dump leaks decoded literal/numeric secret: %s", rawDump[:min(len(rawDump), 500)])
		}
		for _, want := range []string{
			"token=***", "mail=***", "safe=red%2Bblue2", "note=hello+world",
			"records/***", "num=***", "raw=***", "embed/***/next?x=***#frag=***",
		} {
			if !strings.Contains(string(rawDump), want) {
				t.Fatalf("mixed dump lost %q: %s", want, rawDump[:min(len(rawDump), 500)])
			}
		}
		var dumped mcp.CallToolResult
		if err := json.Unmarshal(rawDump, &dumped); err != nil {
			t.Fatalf("decode mixed dump: %v", err)
		}
		check(t, &dumped)
	})
}

func p6R10Leaks(s string) bool {
	for _, form := range []string{
		"red%40blue1", "red%2Fblue1", "red%3Dblue1", "red%2Bblue1",
		"red@blue1", "red/blue1", "red=blue1", "red+blue1",
		"red+blue%31", "red+bl%75e1",
	} {
		if strings.Contains(s, form) {
			return true
		}
	}
	return p6R8LeaksSecret(s)
}

// R10 item 1(b,c): encoded literal secrets in userinfo, both query '+'
// semantics, and numeric fragments are masked on the real wire, envelope and
// mixed spill dump; safe userinfo/encoded URLs and binary blocks stay intact.
func TestP6R10URIUserinfoAndQueryPlusOnWireAndDump(t *testing.T) {
	server := p6R6Server("alpha", "1e21")
	server.SetRefSecrets([]string{"red@blue1", "red/blue1", "red=blue1", "red+blue1"})
	rawLink := "https://red%2Fblue1:red%40blue1@example.test/records?token=red+blue%31" +
		"&note=hello+world&safe=red%2Bblue2#enc=1e%2B21&raw=1e+21&safe=1e%2B22"
	wantLink := "https://***:***@example.test/records?token=***" +
		"&note=hello+world&safe=red%2Bblue2#enc=***&raw=***&safe=1e%2B22"
	rawEmbed := "https://user:red%3Dblue1@example.test/embed/red%2Fblue1" +
		"?x=red%2Bblue1&y=red+blue%31#frag=red%40blue1"
	wantEmbed := "https://user:***@example.test/embed/***?x=***&y=***#frag=***"
	rawSafe := "https://user:pass@example.test/a%2Fb?note=hello+world&safe=red%2Bblue2&n=1e%2B22#f=red%2Fblue2"
	blob := []byte{0x00, 0x01, 0xff, 'b', 'i', 'n'}
	newResult := func(withStructured bool) *mcp.CallToolResult {
		res := &mcp.CallToolResult{Content: []mcp.Content{
			&mcp.TextContent{Text: "record"},
			&mcp.ResourceLink{URI: rawLink, Name: "literal", MIMEType: "application/json"},
			&mcp.ResourceLink{URI: rawSafe, Name: "safe", MIMEType: "application/json"},
			&mcp.EmbeddedResource{Resource: &mcp.ResourceContents{
				URI: rawEmbed, MIMEType: "application/octet-stream", Blob: append([]byte(nil), blob...),
			}},
		}}
		if withStructured {
			items := make([]any, 200)
			for i := range items {
				items[i] = map[string]any{"id": i, "text": strings.Repeat("abcdefghij", 8)}
			}
			res.StructuredContent = map[string]any{"items": items}
		}
		return res
	}
	check := func(t *testing.T, res *mcp.CallToolResult) {
		t.Helper()
		wire, err := json.Marshal(res)
		if err != nil {
			t.Fatal(err)
		}
		if p6R10Leaks(string(wire)) {
			t.Fatalf("wire leaks R10 URI secret: %s", wire)
		}
		for _, want := range []string{
			"https://***:***@example.test/records", "token=***", "note=hello+world",
			"safe=red%2Bblue2", "enc=***", "raw=***", "safe=1e%2B22",
			"https://user:***@example.test/embed/***", "x=***", "y=***", "frag=***",
		} {
			if !strings.Contains(string(wire), want) {
				t.Fatalf("wire missing %q: %s", want, wire)
			}
		}
		seenLiteral, seenSafe, seenEmbed := false, false, false
		for _, item := range res.Content {
			switch c := item.(type) {
			case *mcp.ResourceLink:
				switch c.Name {
				case "literal":
					seenLiteral = true
					if c.URI != wantLink {
						t.Fatalf("literal ResourceLink URI = %q, want %q", c.URI, wantLink)
					}
				case "safe":
					seenSafe = true
					if c.URI != rawSafe {
						t.Fatalf("safe ResourceLink URI changed: %q, want %q", c.URI, rawSafe)
					}
				}
			case *mcp.EmbeddedResource:
				if c.Resource != nil {
					seenEmbed = true
					if c.Resource.URI != wantEmbed {
						t.Fatalf("EmbeddedResource URI = %q, want %q", c.Resource.URI, wantEmbed)
					}
					if !bytes.Equal(c.Resource.Blob, blob) {
						t.Fatalf("EmbeddedResource binary changed: %q, want %q", c.Resource.Blob, blob)
					}
				}
			}
		}
		if !seenLiteral || !seenSafe || !seenEmbed {
			t.Fatalf("missing blocks: literal=%v safe=%v embed=%v (%#v)", seenLiteral, seenSafe, seenEmbed, res.Content)
		}
	}

	m := p6R6Manager(t, []*config.Server{server}, func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return newResult(false), nil
	})
	cs := clientFor(t, m.Server())
	bare := call(t, cs, "invoke_command", map[string]any{
		"server": "alpha", "command_name": "big", "parameters": map[string]any{},
	})
	if bare.IsError {
		t.Fatalf("bare invoke_command: %s", resultText(t, bare))
	}
	check(t, bare)
	env := call(t, cs, "invoke_command", envelopeArgs("alpha", "big"))
	if env.IsError {
		t.Fatalf("envelope invoke_command: %s", resultText(t, env))
	}
	check(t, env)

	t.Run("mixed spill dump", func(t *testing.T) {
		dumpDir(t, t.TempDir())
		dm := p6R6Manager(t, []*config.Server{server}, func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return newResult(true), nil
		})
		dcs := clientFor(t, dm.Server())
		args := envelopeArgs("alpha", "big")
		args["maxBytes"] = 2000
		res := call(t, dcs, "invoke_command", args)
		if res.IsError {
			t.Fatalf("mixed invoke_command: %s", resultText(t, res))
		}
		check(t, res)
		envData := p6ParseUseNumber(t, resultText(t, res))
		data, ok := envData["data"].(map[string]any)
		if !ok {
			t.Fatalf("envelope data = %T %#v", envData["data"], envData["data"])
		}
		cutMeta, ok := data["_mcprig_truncated"].(map[string]any)
		if !ok {
			t.Fatalf("mixed cut marker missing: %#v", data)
		}
		localPath, _ := cutMeta["local_path"].(string)
		if localPath == "" {
			t.Fatalf("mixed cut has no dump path: %#v", cutMeta)
		}
		rawDump, err := os.ReadFile(localPath)
		if err != nil {
			t.Fatalf("read mixed dump: %v", err)
		}
		if p6R10Leaks(string(rawDump)) {
			t.Fatalf("mixed dump leaks R10 URI secret: %s", rawDump[:min(len(rawDump), 500)])
		}
		for _, want := range []string{
			"https://***:***@example.test/records", "token=***", "note=hello+world",
			"safe=red%2Bblue2", "enc=***", "raw=***", "safe=1e%2B22",
			"https://user:***@example.test/embed/***", "x=***", "y=***", "frag=***",
		} {
			if !strings.Contains(string(rawDump), want) {
				t.Fatalf("mixed dump missing %q: %s", want, rawDump[:min(len(rawDump), 500)])
			}
		}
		var dumped mcp.CallToolResult
		if err := json.Unmarshal(rawDump, &dumped); err != nil {
			t.Fatalf("decode mixed dump: %v", err)
		}
		check(t, &dumped)
	})
}
