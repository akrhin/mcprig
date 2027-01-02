package mcpserver

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

// p6R6Manager serves one in-memory tool "big" on server "alpha" (dial ignores
// the server name) with the given config servers and secret inventory.
func p6R6Manager(t *testing.T, servers []*config.Server, fn func(*mcp.CallToolRequest) (*mcp.CallToolResult, error)) *Manager {
	t.Helper()
	m := New(&config.Config{Servers: servers}, "test", nil)
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) {
		s := mcp.NewServer(&mcp.Implementation{Name: "downstream", Version: "test"}, nil)
		s.AddTool(&mcp.Tool{Name: "big", Description: "big", InputSchema: objectSchema(map[string]any{})},
			func(_ context.Context, req *mcp.CallToolRequest) (*mcp.CallToolResult, error) { return fn(req) })
		st, ct := mcp.NewInMemoryTransports()
		if _, err := s.Connect(context.Background(), st, nil); err != nil {
			return nil, err
		}
		return mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil).
			Connect(context.Background(), ct, nil)
	}
	t.Cleanup(func() { _ = m.Close() })
	return m
}

func p6R6Server(name, secret string) *config.Server {
	return &config.Server{
		Name: name, Command: []string{"x"}, Enabled: true,
		Env: map[string]string{"API_TOKEN": secret},
	}
}

// R6 item 2 (A1): numeric secrets must be masked in every text representation
// with the whole set's inventory, equivalent notation (1e+21 vs 1e21) included,
// while ordinary large numbers stay exact.
func TestP6R6NumericSecretMaskedAllTextForms(t *testing.T) {
	const secret = "1e21"
	const big = "18446744073709551616"
	const rawJSON = `{"api_key":1e+21,"big":18446744073709551616}`
	leaks := func(s string) bool {
		return strings.Contains(s, "1e+21") || strings.Contains(s, `"api_key":1e21`)
	}

	t.Run("bare text json", func(t *testing.T) {
		m := p6R6Manager(t, []*config.Server{p6R6Server("alpha", secret)}, func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: rawJSON}}}, nil
		})
		cs := clientFor(t, m.Server())
		res := call(t, cs, "invoke_command", map[string]any{"server": "alpha", "command_name": "big", "parameters": map[string]any{}})
		if res.IsError {
			t.Fatalf("invoke_command: %s", resultText(t, res))
		}
		raw := resultText(t, res)
		if leaks(raw) {
			t.Fatalf("bare text leaks numeric secret: %s", raw)
		}
		obj := p6ParseUseNumber(t, raw)
		if obj["api_key"] != "***" {
			t.Fatalf("api_key = %#v, want *** (raw=%s)", obj["api_key"], raw)
		}
		p6NumberAt(t, obj, "big", big)
	})

	t.Run("fastmcp wrapper", func(t *testing.T) {
		m := p6R6Manager(t, []*config.Server{p6R6Server("alpha", secret)}, func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{StructuredContent: map[string]any{"result": rawJSON}}, nil
		})
		cs := clientFor(t, m.Server())
		res := call(t, cs, "invoke_command", map[string]any{"server": "alpha", "command_name": "big", "parameters": map[string]any{}})
		if res.IsError {
			t.Fatalf("invoke_command: %s", resultText(t, res))
		}
		sc, ok := res.StructuredContent.(map[string]any)
		if !ok {
			t.Fatalf("structuredContent = %T %#v", res.StructuredContent, res.StructuredContent)
		}
		innerRaw, _ := sc["result"].(string)
		if leaks(innerRaw) {
			t.Fatalf("fastmcp result string leaks numeric secret: %s", innerRaw)
		}
		inner := p6ParseUseNumber(t, innerRaw)
		if inner["api_key"] != "***" {
			t.Fatalf("fastmcp api_key = %#v, want *** (%s)", inner["api_key"], innerRaw)
		}
		p6NumberAt(t, inner, "big", big)
	})

	t.Run("envelope data and text", func(t *testing.T) {
		m := p6R6Manager(t, []*config.Server{p6R6Server("alpha", secret)}, func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: rawJSON}}}, nil
		})
		cs := clientFor(t, m.Server())
		res := call(t, cs, "invoke_command", envelopeArgs("alpha", "big"))
		if res.IsError {
			t.Fatalf("invoke_command: %s", resultText(t, res))
		}
		wire := resultText(t, res)
		if leaks(wire) {
			t.Fatalf("envelope wire leaks numeric secret: %s", wire)
		}
		env := p6ParseUseNumber(t, wire)
		text, _ := env["text"].(string)
		if leaks(text) || !strings.Contains(text, `"api_key":"***"`) {
			t.Fatalf("envelope text not masked: %q", text)
		}
		data, _ := env["data"].(map[string]any)
		if data["api_key"] != "***" {
			t.Fatalf("envelope data.api_key = %#v", data["api_key"])
		}
		p6NumberAt(t, data, "big", big)
	})

	t.Run("envelope error json", func(t *testing.T) {
		m := p6R6Manager(t, []*config.Server{p6R6Server("alpha", secret)}, func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: rawJSON}}}, nil
		})
		cs := clientFor(t, m.Server())
		res := call(t, cs, "invoke_command", envelopeArgs("alpha", "big"))
		if !res.IsError {
			t.Fatal("upstream isError must stay isError")
		}
		wire := resultText(t, res)
		if leaks(wire) {
			t.Fatalf("envelope error wire leaks numeric secret: %s", wire)
		}
		env := p6ParseUseNumber(t, wire)
		errText, _ := env["error"].(string)
		if leaks(errText) || !strings.Contains(errText, `"api_key":"***"`) {
			t.Fatalf("envelope error not masked: %q", errText)
		}
		data, _ := env["data"].(map[string]any)
		if data["api_key"] != "***" {
			t.Fatalf("envelope error data.api_key = %#v", data["api_key"])
		}
	})

	t.Run("plain error prose", func(t *testing.T) {
		m := p6R6Manager(t, []*config.Server{p6R6Server("alpha", secret)}, func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: "upstream rejected 1e+21 for api_key"}}}, nil
		})
		cs := clientFor(t, m.Server())
		res := call(t, cs, "invoke_command", envelopeArgs("alpha", "big"))
		wire := resultText(t, res)
		if leaks(wire) {
			t.Fatalf("plain error envelope leaks numeric secret: %s", wire)
		}
		env := p6ParseUseNumber(t, wire)
		errText, _ := env["error"].(string)
		if leaks(errText) || !strings.Contains(errText, "***") {
			t.Fatalf("plain error not masked: %q", errText)
		}
		// Bare path: upstream error text is masked too.
		res = call(t, cs, "invoke_command", map[string]any{"server": "alpha", "command_name": "big", "parameters": map[string]any{}})
		if !res.IsError {
			t.Fatal("bare error must stay isError")
		}
		if got := resultText(t, res); leaks(got) || !strings.Contains(got, "***") {
			t.Fatalf("bare error not masked: %q", got)
		}
	})

	t.Run("other server secret in text and error", func(t *testing.T) {
		servers := []*config.Server{p6R6Server("alpha", secret), p6R6Server("beta", "7e+22")}
		m := p6R6Manager(t, servers, func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: `{"x":7e22,"big":18446744073709551616}`}}}, nil
		})
		cs := clientFor(t, m.Server())
		res := call(t, cs, "invoke_command", envelopeArgs("alpha", "big"))
		if res.IsError {
			t.Fatalf("invoke_command: %s", resultText(t, res))
		}
		wire := resultText(t, res)
		if strings.Contains(wire, "7e22") {
			t.Fatalf("other server numeric secret leaked in text: %s", wire)
		}
		env := p6ParseUseNumber(t, wire)
		data, _ := env["data"].(map[string]any)
		if data["x"] != "***" {
			t.Fatalf("other server secret x = %#v, want ***", data["x"])
		}
		p6NumberAt(t, data, "big", big)

		m2 := p6R6Manager(t, servers, func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: "beta failed with 7e22"}}}, nil
		})
		cs2 := clientFor(t, m2.Server())
		res2 := call(t, cs2, "invoke_command", envelopeArgs("alpha", "big"))
		wire2 := resultText(t, res2)
		if strings.Contains(wire2, "7e22") {
			t.Fatalf("other server numeric secret leaked in error: %s", wire2)
		}
		env2 := p6ParseUseNumber(t, wire2)
		if e, _ := env2["error"].(string); !strings.Contains(e, "***") || strings.Contains(e, "7e22") {
			t.Fatalf("other server error not masked: %q", e)
		}
	})
}

// R6 item 4 (A6): an expected warm outcome must survive overflow of the outcome
// map before the status is written, so the status cannot stay "warming".
func TestP6R6WarmOutcomeNotEvictedBeforeStatus(t *testing.T) {
	statusPath := filepath.Join(t.TempDir(), "runtime.status")
	for iter := 0; iter < 200; iter++ {
		m := &Manager{StatusFile: statusPath}
		m.warmMu.Lock()
		m.vectors = "warming"
		m.warmWant = "want"
		m.warmMu.Unlock()
		c := &m.searchVecs
		c.mu.Lock()
		c.warming = map[string]bool{"want": true}
		c.mu.Unlock()
		if !m.publishVectors("want", map[string][]float32{"a": {1}}) {
			t.Fatal("publish want failed")
		}
		for i := 0; i < warmOutcomeCap+3; i++ {
			fp := "other-" + string(rune('a'+i))
			c.mu.Lock()
			c.warming[fp] = true
			c.mu.Unlock()
			if !m.publishVectors(fp, map[string][]float32{"b": {1}}) {
				t.Fatalf("publish %s failed", fp)
			}
		}
		m.writeStatus()
		st := readStatus(t, statusPath)
		if st.Search == nil || st.Search.Vectors != "ready" {
			got := ""
			if st.Search != nil {
				got = st.Search.Vectors
			}
			t.Fatalf("iteration %d: vectors = %q, want ready (warm outcome evicted before status)", iter, got)
		}
	}
}

// R6 item 6 (B2 mixed): a small image beside a huge structuredContent survives
// the cut on the wire and the full raw response is available in the dump; the
// envelope counts and preserves the non-text block.
func TestP6R6MixedAttachmentCutAndDump(t *testing.T) {
	items := make([]any, 200)
	for i := range items {
		items[i] = map[string]any{"id": i, "text": strings.Repeat("abcdefghij", 8)}
	}
	structured := map[string]any{"items": items}
	mixed := func() *mcp.CallToolResult {
		return &mcp.CallToolResult{
			Content: []mcp.Content{
				&mcp.ImageContent{MIMEType: "image/png", Data: []byte("pngdata")},
			},
			StructuredContent: structured,
		}
	}
	const maxBytes = 1200

	dir := t.TempDir()
	dumpDir(t, dir)
	out, err := (&Manager{}).truncateResult(context.Background(), mixed(), maxBytes)
	if err != nil {
		t.Fatalf("truncateResult: %v", err)
	}
	root, ok := out.StructuredContent.(map[string]any)
	if !ok {
		t.Fatalf("structuredContent = %T %#v", out.StructuredContent, out.StructuredContent)
	}
	meta, ok := root["_mcprig_truncated"].(map[string]any)
	if !ok {
		t.Fatalf("root missing cut marker: %#v", root)
	}
	text := resultText(t, out)
	if len(text) > maxBytes || !json.Valid([]byte(text)) || !strings.Contains(text, "_mcprig_truncated") {
		t.Fatalf("cut text not marked valid JSON within cap: %d bytes %q", len(text), text)
	}
	if len(out.Content) != 2 {
		t.Fatalf("cut result lost attachment: %d content items", len(out.Content))
	}
	img, ok := out.Content[1].(*mcp.ImageContent)
	if !ok || img.MIMEType != "image/png" || string(img.Data) != "pngdata" {
		t.Fatalf("attachment changed or missing: %#v", out.Content[1])
	}
	_ = meta
	localPath, _ := meta["local_path"].(string)
	if localPath == "" {
		t.Fatalf("cut marker has no local_path: %#v", meta)
	}
	raw, err := os.ReadFile(localPath)
	if err != nil {
		t.Fatalf("read dump: %v", err)
	}
	var dumped mcp.CallToolResult
	if err := json.Unmarshal(raw, &dumped); err != nil {
		t.Fatalf("dump is not a full raw CallToolResult: %v (%s)", err, raw[:min(len(raw), 200)])
	}
	foundImg := false
	for _, item := range dumped.Content {
		if im, ok := item.(*mcp.ImageContent); ok && im.MIMEType == "image/png" && string(im.Data) == "pngdata" {
			foundImg = true
		}
	}
	if !foundImg {
		t.Fatalf("dump lost ImageContent: %s", raw[:min(len(raw), 300)])
	}
	dumpedStruct, _ := dumped.StructuredContent.(map[string]any)
	dumpedItems, _ := dumpedStruct["items"].([]any)
	if len(dumpedItems) != len(items) {
		t.Fatalf("dump structuredContent truncated: %d items, want %d", len(dumpedItems), len(items))
	}

	// Envelope keeps the attachment and counts it (B2).
	envRes := (&Manager{}).envelopeResult("alpha", "big", time.Now(), out, nil)
	env, _ := envRes.StructuredContent.(map[string]any)
	if env["non_text_blocks"] != 1 || env["truncated"] != true {
		t.Fatalf("envelope lost mixed attachment: non_text_blocks=%v truncated=%v", env["non_text_blocks"], env["truncated"])
	}
	if len(envRes.Content) != 2 {
		t.Fatalf("envelope content = %d items, want 2", len(envRes.Content))
	}
	if im, ok := envRes.Content[1].(*mcp.ImageContent); !ok || string(im.Data) != "pngdata" {
		t.Fatalf("envelope lost image: %#v", envRes.Content[1])
	}

	// Wire: invoke_command with envelope over a real client sees the image and
	// the dump is reachable from the payload.
	wireDir := t.TempDir()
	dumpDir(t, wireDir)
	m := p6R6Manager(t, []*config.Server{p6R6Server("alpha", "unused-secret")}, func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return mixed(), nil
	})
	cs := clientFor(t, m.Server())
	wireArgs := envelopeArgs("alpha", "big")
	wireArgs["maxBytes"] = maxBytes
	wireRes := call(t, cs, "invoke_command", wireArgs)
	if wireRes.IsError {
		t.Fatalf("invoke_command: %s", resultText(t, wireRes))
	}
	wireEnv := p6ParseUseNumber(t, resultText(t, wireRes))
	if wireEnv["non_text_blocks"] != json.Number("1") && wireEnv["non_text_blocks"] != float64(1) && wireEnv["non_text_blocks"] != int(1) {
		// UseNumber parse yields json.Number; tolerate other decoders.
		if wireEnv["non_text_blocks"] != 1 {
			t.Fatalf("wire envelope non_text_blocks = %#v", wireEnv["non_text_blocks"])
		}
	}
	if len(wireRes.Content) != 2 {
		t.Fatalf("wire content = %d items, want envelope text + image", len(wireRes.Content))
	}
	if im, ok := wireRes.Content[1].(*mcp.ImageContent); !ok || string(im.Data) != "pngdata" {
		t.Fatalf("wire lost image: %#v", wireRes.Content[1])
	}
	wireData, _ := wireEnv["data"].(map[string]any)
	wireMeta, _ := wireData["_mcprig_truncated"].(map[string]any)
	wirePath, _ := wireMeta["local_path"].(string)
	if wirePath == "" {
		t.Fatalf("wire envelope data has no local_path: %#v", wireData)
	}
	if raw, err := os.ReadFile(wirePath); err != nil || !strings.Contains(string(raw), `"pngdata"`) && !strings.Contains(string(raw), "cG5nZGF0YQ==") {
		// image data is base64 in raw JSON; raw response also keeps structure
		if err != nil {
			t.Fatalf("wire dump unreadable: %v", err)
		}
		t.Fatalf("wire dump lost attachment or structure: %s", raw[:min(len(raw), 200)])
	}
}

// R6 item 6 (B2 scrub): non-text blocks added to the envelope are scrubbed with
// the whole set's inventory; binary image data stays untouched.
func TestP6R6EnvelopeScrubsNonTextBlocks(t *testing.T) {
	const secret = "other-server-secret-123"
	m := New(&config.Config{Servers: []*config.Server{p6R6Server("alpha", secret)}}, "test", nil)
	t.Cleanup(func() { _ = m.Close() })
	img := &mcp.ImageContent{
		MIMEType: "image/png", Data: []byte("binary-payload-unchanged"),
		Meta: mcp.Meta{"note": "token " + secret + " here"},
	}
	link := &mcp.ResourceLink{
		URI: "https://example.test/" + secret, Name: "name " + secret,
		Title: "title " + secret, Description: "desc " + secret,
		MIMEType: "text/plain", Meta: mcp.Meta{"auth": secret},
	}
	res := &mcp.CallToolResult{Content: []mcp.Content{img, link}}
	out := m.envelopeResult("alpha", "big", time.Now(), res, nil)
	env, _ := out.StructuredContent.(map[string]any)
	if env["non_text_blocks"] != 2 {
		t.Fatalf("non_text_blocks = %v, want 2", env["non_text_blocks"])
	}
	if len(out.Content) != 3 {
		t.Fatalf("content = %d items, want envelope + 2 blocks", len(out.Content))
	}
	gotImg, ok := out.Content[1].(*mcp.ImageContent)
	if !ok {
		t.Fatalf("image block type %T", out.Content[1])
	}
	if string(gotImg.Data) != "binary-payload-unchanged" {
		t.Fatalf("binary data changed: %q", gotImg.Data)
	}
	if note, _ := gotImg.Meta["note"].(string); strings.Contains(note, secret) {
		t.Fatalf("image metadata not scrubbed: %q", note)
	}
	gotLink, ok := out.Content[2].(*mcp.ResourceLink)
	if !ok {
		t.Fatalf("link block type %T", out.Content[2])
	}
	if strings.Contains(gotLink.URI, secret) || strings.Contains(gotLink.Name, secret) ||
		strings.Contains(gotLink.Title, secret) || strings.Contains(gotLink.Description, secret) {
		t.Fatalf("resource link not scrubbed: %+v", gotLink)
	}
	if v, _ := gotLink.Meta["auth"].(string); strings.Contains(v, secret) {
		t.Fatalf("resource link meta not scrubbed: %q", v)
	}
	wire, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(wire), secret) {
		t.Fatalf("wire leaks secret in non-text blocks: %s", wire)
	}
}

// R6 item 8: the invoke_command description reflects patternProperties hints,
// const:null, the optional non_text_blocks and the stage fields in the
// envelope (success 9 base keys, failure 10 with error).
func TestP6R6InvokeCommandDescriptionAccurate(t *testing.T) {
	m := New(&config.Config{}, "test", nil)
	t.Cleanup(func() { _ = m.Close() })
	cs := clientFor(t, m.Server())
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var desc string
	for _, tool := range res.Tools {
		if tool.Name == "invoke_command" {
			desc = tool.Description
		}
	}
	if desc == "" {
		t.Fatal("invoke_command missing")
	}
	for _, bad := range []string{"patternProperties ignored", "(7 keys)", "(ok:false, 8 keys)", "8-key envelope", "7 base keys", "8 base keys"} {
		if strings.Contains(desc, bad) {
			t.Errorf("description still carries false claim %q", bad)
		}
	}
	for _, want := range []string{"patternProperties", "const:null", "non_text_blocks", "9 base keys", "10 base keys"} {
		if !strings.Contains(desc, want) {
			t.Errorf("description missing %q", want)
		}
	}
}
