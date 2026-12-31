package mcpserver

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

func p6R7NoSecretServer(name string) *config.Server {
	return &config.Server{Name: name, Command: []string{"x"}, Enabled: true}
}

func p6R7LeaksNumericSecret(s string) bool {
	return strings.Contains(s, "1e+21") || strings.Contains(s, "1e21")
}

// R7 item 4: the numeric secret exists only on beta, but alpha returns an
// equivalent literal; whole-set inventory must mask it BEFORE bare, FastMCP,
// invoke_many and the full mixed dump (before stats/truncation) while preserving
// ordinary large numbers and binary blocks.
func TestP6R7NumericSecretOnlyAtOtherServer(t *testing.T) {
	const (
		secret  = "1e21"
		big     = "18446744073709551616"
		urlSafe = "https://example.test/2024/07/records?page=2"
		rawJSON = `{"api_key":1e+21,"big":18446744073709551616,"url":"https://example.test/2024/07/records?page=2"}`
	)
	servers := []*config.Server{p6R7NoSecretServer("alpha"), p6R6Server("beta", secret)}
	if rawAlpha, err := json.Marshal(servers[0]); err != nil || strings.Contains(string(rawAlpha), secret) {
		t.Fatalf("alpha unexpectedly carries secret %q: %s (%v)", secret, rawAlpha, err)
	}
	if rawBeta, err := json.Marshal(servers[1]); err != nil || !strings.Contains(string(rawBeta), secret) {
		t.Fatalf("beta does not carry secret %q: %s (%v)", secret, rawBeta, err)
	}
	alphaBare := map[string]any{"server": "alpha", "command_name": "big", "parameters": map[string]any{}}

	t.Run("bare text", func(t *testing.T) {
		m := p6R6Manager(t, servers, func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: rawJSON}}}, nil
		})
		res := call(t, clientFor(t, m.Server()), "invoke_command", alphaBare)
		if res.IsError {
			t.Fatalf("invoke_command: %s", resultText(t, res))
		}
		raw := resultText(t, res)
		if p6R7LeaksNumericSecret(raw) {
			t.Fatalf("bare text leaks beta numeric secret: %s", raw)
		}
		obj := p6ParseUseNumber(t, raw)
		if obj["api_key"] != "***" {
			t.Fatalf("bare api_key = %#v, want ***", obj["api_key"])
		}
		p6NumberAt(t, obj, "big", big)
		if obj["url"] != urlSafe {
			t.Fatalf("bare safe URL changed: %#v", obj["url"])
		}
	})

	t.Run("fastmcp wrapper", func(t *testing.T) {
		m := p6R6Manager(t, servers, func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{StructuredContent: map[string]any{"result": rawJSON}}, nil
		})
		res := call(t, clientFor(t, m.Server()), "invoke_command", alphaBare)
		if res.IsError {
			t.Fatalf("invoke_command: %s", resultText(t, res))
		}
		sc, ok := res.StructuredContent.(map[string]any)
		if !ok {
			t.Fatalf("structuredContent = %T %#v", res.StructuredContent, res.StructuredContent)
		}
		innerRaw, _ := sc["result"].(string)
		if p6R7LeaksNumericSecret(innerRaw) {
			t.Fatalf("FastMCP result leaks beta numeric secret: %s", innerRaw)
		}
		inner := p6ParseUseNumber(t, innerRaw)
		if inner["api_key"] != "***" {
			t.Fatalf("FastMCP api_key = %#v, want *** (%s)", inner["api_key"], innerRaw)
		}
		p6NumberAt(t, inner, "big", big)
		if inner["url"] != urlSafe {
			t.Fatalf("FastMCP safe URL changed: %#v", inner["url"])
		}
	})

	t.Run("invoke_many", func(t *testing.T) {
		m := p6R6Manager(t, servers, func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: rawJSON}}}, nil
		})
		cs := clientFor(t, m.Server())
		res := call(t, cs, "invoke_many", map[string]any{"calls": []any{
			map[string]any{"server": "alpha", "command_name": "big", "parameters": map[string]any{}},
		}})
		if res.IsError {
			t.Fatalf("invoke_many: %s", resultText(t, res))
		}
		wire := resultText(t, res)
		if p6R7LeaksNumericSecret(wire) {
			t.Fatalf("invoke_many wire leaks beta numeric secret: %s", wire)
		}
		var out []map[string]any
		dec := json.NewDecoder(strings.NewReader(wire))
		dec.UseNumber()
		if err := dec.Decode(&out); err != nil {
			t.Fatalf("invoke_many JSON: %v (%s)", err, wire)
		}
		if len(out) != 1 || out[0]["ok"] != true {
			t.Fatalf("invoke_many answer = %#v", out)
		}
		innerRaw, ok := out[0]["result"].(string)
		if !ok {
			t.Fatalf("invoke_many result type = %T %#v", out[0]["result"], out[0]["result"])
		}
		if p6R7LeaksNumericSecret(innerRaw) {
			t.Fatalf("invoke_many result leaks beta numeric secret: %s", innerRaw)
		}
		inner := p6ParseUseNumber(t, innerRaw)
		if inner["api_key"] != "***" {
			t.Fatalf("invoke_many api_key = %#v, want *** (%s)", inner["api_key"], innerRaw)
		}
		p6NumberAt(t, inner, "big", big)
		if inner["url"] != urlSafe {
			t.Fatalf("invoke_many safe URL changed: %#v", inner["url"])
		}
	})

	t.Run("mixed spill dump", func(t *testing.T) {
		items := make([]any, 200)
		for i := range items {
			items[i] = map[string]any{"id": i, "text": strings.Repeat("abcdefghij", 8)}
		}
		const binary = "mixed-binary-payload"
		m := p6R6Manager(t, servers, func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{
				Content: []mcp.Content{
					&mcp.TextContent{Text: rawJSON},
					&mcp.ImageContent{MIMEType: "image/png", Data: []byte(binary)},
				},
				StructuredContent: map[string]any{
					"items":  items,
					"secret": "1e+21",
					"big":    big,
				},
			}, nil
		})
		dumpDir(t, t.TempDir())
		cs := clientFor(t, m.Server())
		args := envelopeArgs("alpha", "big")
		args["maxBytes"] = 1200
		res := call(t, cs, "invoke_command", args)
		if res.IsError {
			t.Fatalf("invoke_command: %s", resultText(t, res))
		}
		wire := resultText(t, res)
		if p6R7LeaksNumericSecret(wire) {
			t.Fatalf("mixed envelope wire leaks beta numeric secret: %s", wire)
		}
		env := p6ParseUseNumber(t, wire)
		data, ok := env["data"].(map[string]any)
		if !ok {
			t.Fatalf("envelope data = %T %#v", env["data"], env["data"])
		}
		cutMeta, ok := data["_mcprig_truncated"].(map[string]any)
		if !ok {
			t.Fatalf("envelope data missing cut marker: %#v", data)
		}
		localPath, _ := cutMeta["local_path"].(string)
		if localPath == "" {
			t.Fatalf("mixed cut has no dump path: %#v", cutMeta)
		}
		rawDump, err := os.ReadFile(localPath)
		if err != nil {
			t.Fatalf("read mixed dump: %v", err)
		}
		if p6R7LeaksNumericSecret(string(rawDump)) {
			t.Fatalf("mixed dump leaks beta numeric secret: %s", rawDump[:min(len(rawDump), 400)])
		}
		if !strings.Contains(string(rawDump), big) {
			t.Fatalf("mixed dump lost exact large number: %s", rawDump[:min(len(rawDump), 400)])
		}

		var dumped mcp.CallToolResult
		if err := json.Unmarshal(rawDump, &dumped); err != nil {
			t.Fatalf("decode mixed dump: %v", err)
		}
		var dumpedJSON string
		var dumpedImage []byte
		for _, item := range dumped.Content {
			switch c := item.(type) {
			case *mcp.TextContent:
				dumpedJSON = c.Text
			case *mcp.ImageContent:
				dumpedImage = c.Data
			}
		}
		if !bytes.Equal(dumpedImage, []byte(binary)) {
			t.Fatalf("mixed dump binary changed: %q want %q", dumpedImage, binary)
		}
		if dumpedJSON == "" {
			t.Fatalf("mixed dump lost original JSON text: %#v", dumped.Content)
		}
		inner := p6ParseUseNumber(t, dumpedJSON)
		if inner["api_key"] != "***" {
			t.Fatalf("mixed dump api_key = %#v, want *** (%s)", inner["api_key"], dumpedJSON)
		}
		p6NumberAt(t, inner, "big", big)
		if inner["url"] != urlSafe {
			t.Fatalf("mixed dump safe URL changed: %#v", inner["url"])
		}

		// The envelope wire also keeps the binary block intact.
		foundImage := false
		for _, item := range res.Content {
			if img, ok := item.(*mcp.ImageContent); ok && bytes.Equal(img.Data, []byte(binary)) {
				foundImage = true
			}
		}
		if !foundImage {
			t.Fatalf("mixed envelope wire lost binary block: %#v", res.Content)
		}
	})
}

// R7 item 4: ResourceLink and EmbeddedResource text fields are masked through
// the real invoke_command bare and envelope paths; non-secret URLs and binary
// payloads stay intact.
func TestP6R7ResourceLinkNumericMaskedOnWire(t *testing.T) {
	const (
		secret  = "1e21"
		big     = "18446744073709551616"
		blobRaw = "embedded-binary-1e+21"
		imgRaw  = "image-binary-1e+21"
	)
	m := p6R6Manager(t, []*config.Server{p6R6Server("alpha", secret)}, func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{
			&mcp.TextContent{Text: "record"},
			&mcp.ResourceLink{
				URI:         "https://example.test/api/1e+21/records?big=" + big,
				Name:        "name 1e+21",
				Title:       "title 1e+21",
				Description: "description 1e+21",
				MIMEType:    "application/json",
			},
			&mcp.ResourceLink{
				URI:         "https://example.test/2024/07/" + big + "?page=2",
				Name:        "safe",
				Title:       "safe title",
				Description: "safe description",
				MIMEType:    "text/plain",
			},
			&mcp.EmbeddedResource{Resource: &mcp.ResourceContents{
				URI:      "https://example.test/embedded/1e+21/text",
				MIMEType: "text/plain",
				Text:     "embedded text 1e+21",
			}},
			&mcp.EmbeddedResource{Resource: &mcp.ResourceContents{
				URI:      "https://example.test/embedded/1e+21/blob",
				MIMEType: "application/octet-stream",
				Blob:     []byte(blobRaw),
			}},
			&mcp.ImageContent{MIMEType: "image/png", Data: []byte(imgRaw)},
		}}, nil
	})
	cs := clientFor(t, m.Server())

	checkResult := func(t *testing.T, res *mcp.CallToolResult) {
		t.Helper()
		if res.IsError {
			t.Fatalf("invoke_command: %s", resultText(t, res))
		}
		wire, err := json.Marshal(res)
		if err != nil {
			t.Fatal(err)
		}
		if p6R7LeaksNumericSecret(string(wire)) {
			t.Fatalf("wire leaks numeric secret in resource blocks: %s", wire)
		}
		seenLink, seenSafe, seenEmbeddedText, seenEmbeddedBlob, seenImage := false, false, false, false, false
		for _, item := range res.Content {
			switch c := item.(type) {
			case *mcp.ResourceLink:
				if strings.Contains(c.URI, "/api/") {
					seenLink = true
					if strings.Contains(c.URI, "1e+21") || !strings.Contains(c.URI, "***") ||
						!strings.Contains(c.URI, "big="+big) ||
						strings.Contains(c.Name, "1e+21") || !strings.Contains(c.Name, "***") ||
						strings.Contains(c.Title, "1e+21") || !strings.Contains(c.Title, "***") ||
						strings.Contains(c.Description, "1e+21") || !strings.Contains(c.Description, "***") {
						t.Fatalf("resource link not masked: %+v", c)
					}
				} else if c.URI == "https://example.test/2024/07/"+big+"?page=2" {
					seenSafe = true
					if c.Name != "safe" || c.Title != "safe title" || c.Description != "safe description" {
						t.Fatalf("non-secret resource link changed: %+v", c)
					}
				}
			case *mcp.EmbeddedResource:
				if c.Resource == nil || !strings.Contains(c.Resource.URI, "/embedded/") {
					continue
				}
				if strings.Contains(c.Resource.URI, "1e+21") || !strings.Contains(c.Resource.URI, "***") {
					t.Fatalf("embedded resource URI not masked: %q", c.Resource.URI)
				}
				if strings.HasSuffix(c.Resource.URI, "/text") {
					seenEmbeddedText = true
					if strings.Contains(c.Resource.Text, "1e+21") || !strings.Contains(c.Resource.Text, "***") {
						t.Fatalf("embedded resource text not masked: %q", c.Resource.Text)
					}
				}
				if strings.HasSuffix(c.Resource.URI, "/blob") {
					seenEmbeddedBlob = true
					if !bytes.Equal(c.Resource.Blob, []byte(blobRaw)) {
						t.Fatalf("embedded resource binary changed: %q", c.Resource.Blob)
					}
				}
			case *mcp.ImageContent:
				if bytes.Equal(c.Data, []byte(imgRaw)) {
					seenImage = true
				}
			}
		}
		if !seenLink || !seenSafe || !seenEmbeddedText || !seenEmbeddedBlob || !seenImage {
			t.Fatalf("result missing blocks: link=%v safe=%v embeddedText=%v embeddedBlob=%v image=%v (%#v)",
				seenLink, seenSafe, seenEmbeddedText, seenEmbeddedBlob, seenImage, res.Content)
		}
	}

	t.Run("bare", func(t *testing.T) {
		res := call(t, cs, "invoke_command", map[string]any{"server": "alpha", "command_name": "big", "parameters": map[string]any{}})
		checkResult(t, res)
	})
	t.Run("envelope", func(t *testing.T) {
		res := call(t, cs, "invoke_command", envelopeArgs("alpha", "big"))
		checkResult(t, res)
	})
}
