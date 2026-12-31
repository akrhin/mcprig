package mcpserver

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/downstream"
	"github.com/akrhin/mcprig/internal/platform"
)

// p6SecretManager поднимает набор с одним сервером alpha, у которого в
// инвентаре лежит числовой секрет, и инструментом big.
func p6SecretManager(t *testing.T, secret string, fn func(*mcp.CallToolRequest) (*mcp.CallToolResult, error)) *Manager {
	t.Helper()
	m := New(&config.Config{Servers: []*config.Server{{
		Name: "alpha", Command: []string{"x"}, Enabled: true,
		Env: map[string]string{"API_TOKEN": secret},
	}}}, "test", nil)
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

// A1: numeric secret from inventory must not leak as a JSON number in envelope
// data/text, FastMCP wrapper text, or wire response; neighboring large number
// stays exact and the masked JSON remains valid.
func TestP6R4NumericSecretMaskedEverywhere(t *testing.T) {
	const secret = "1e21"
	const big = "18446744073709551616"
	const rawJSON = `{"api_key":` + secret + `,"big":` + big + `}`

	t.Run("envelope text JSON", func(t *testing.T) {
		m := p6SecretManager(t, secret, func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: rawJSON}}}, nil
		})
		res := &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: rawJSON}}}
		out := m.envelopeResult("alpha", "big", time.Now(), res, nil)
		env, _ := out.StructuredContent.(map[string]any)
		data, _ := env["data"].(map[string]any)
		if data["api_key"] != "***" {
			t.Fatalf("env.data.api_key = %T %v, want ***", data["api_key"], data["api_key"])
		}
		p6NumberAt(t, data, "big", big)
		if txt, _ := env["text"].(string); strings.Contains(txt, secret) {
			t.Fatalf("env.text leaks numeric secret: %q", txt)
		}
		wire := resultText(t, out)
		if strings.Contains(wire, secret) {
			t.Fatalf("envelope wire leaks numeric secret: %s", wire)
		}
		if !strings.Contains(wire, big) {
			t.Fatalf("envelope wire rounded big number: %s", wire)
		}
		if data, ok := env["data"].(map[string]any); !ok || data == nil {
			t.Fatalf("env.data missing: %#v", env)
		}
	})

	t.Run("fastmcp wrapper", func(t *testing.T) {
		m := p6SecretManager(t, secret, func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{StructuredContent: map[string]any{"result": rawJSON}}, nil
		})
		res := &mcp.CallToolResult{StructuredContent: map[string]any{"result": rawJSON}}
		out := m.envelopeResult("alpha", "big", time.Now(), res, nil)
		env, _ := out.StructuredContent.(map[string]any)
		data, _ := env["data"].(map[string]any)
		if data["api_key"] != "***" {
			t.Fatalf("fastmcp env.data.api_key = %T %v, want ***", data["api_key"], data["api_key"])
		}
		p6NumberAt(t, data, "big", big)
		wire := resultText(t, out)
		if strings.Contains(wire, secret) {
			t.Fatalf("fastmcp envelope wire leaks numeric secret: %s", wire)
		}
		if !strings.Contains(wire, big) {
			t.Fatalf("fastmcp envelope wire rounded big: %s", wire)
		}
		// scrubSecrets до конверта (ветка callWithRetry) тоже обязана сохранить
		// валидный JSON и маску.
		scr := scrubSecrets(&mcp.CallToolResult{StructuredContent: map[string]any{"result": rawJSON}}, []string{secret})
		var inner map[string]any
		dec := json.NewDecoder(strings.NewReader(scr.StructuredContent.(map[string]any)["result"].(string)))
		dec.UseNumber()
		if err := dec.Decode(&inner); err != nil {
			t.Fatalf("scrubSecrets broke FastMCP JSON: %v (%#v)", err, scr.StructuredContent)
		}
		if inner["api_key"] != "***" {
			t.Fatalf("scrubSecrets api_key = %#v, want ***", inner["api_key"])
		}
		if n, ok := inner["big"].(json.Number); !ok || n.String() != big {
			t.Fatalf("scrubSecrets big = %T %#v, want %s", inner["big"], inner["big"], big)
		}
	})

	t.Run("wire envelope", func(t *testing.T) {
		m := p6SecretManager(t, secret, func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: rawJSON}}}, nil
		})
		cs := clientFor(t, m.Server())
		res := call(t, cs, "invoke_command", envelopeArgs("alpha", "big"))
		if res.IsError {
			t.Fatalf("invoke_command: %s", resultText(t, res))
		}
		wire := resultText(t, res)
		if strings.Contains(wire, secret) {
			t.Fatalf("wire envelope leaks numeric secret: %s", wire)
		}
		if !strings.Contains(wire, big) {
			t.Fatalf("wire envelope rounded big: %s", wire)
		}
		env := p6ParseUseNumber(t, wire)
		data, _ := env["data"].(map[string]any)
		if data["api_key"] != "***" {
			t.Fatalf("wire env.data.api_key = %#v, want ***; wire=%s", data["api_key"], wire)
		}
		p6NumberAt(t, data, "big", big)
	})

	t.Run("wire fastmcp bare", func(t *testing.T) {
		m := p6SecretManager(t, secret, func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{StructuredContent: map[string]any{"result": rawJSON}}, nil
		})
		cs := clientFor(t, m.Server())
		res := call(t, cs, "invoke_command", map[string]any{
			"server": "alpha", "command_name": "big", "parameters": map[string]any{},
		})
		if res.IsError {
			t.Fatalf("invoke_command: %s", resultText(t, res))
		}
		wire := ""
		if len(res.Content) > 0 {
			wire = resultText(t, res)
		}
		sc, _ := res.StructuredContent.(map[string]any)
		rawSer, err := json.Marshal(sc)
		if err != nil {
			t.Fatalf("marshal structured: %v", err)
		}
		for _, got := range []string{wire, string(rawSer)} {
			if got == "" {
				continue
			}
			if strings.Contains(got, secret+"}") || strings.Contains(got, ":"+secret+",") || strings.Contains(got, ":"+secret+"}") {
				t.Fatalf("wire FastMCP result leaks numeric secret: %s", got)
			}
			if !strings.Contains(got, big) {
				t.Fatalf("wire FastMCP result rounded big: %s", got)
			}
		}
	})

	t.Run("invoke_many", func(t *testing.T) {
		m := p6SecretManager(t, secret, func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: rawJSON}}}, nil
		})
		cs := clientFor(t, m.Server())
		res := call(t, cs, "invoke_many", map[string]any{
			"calls": []map[string]any{{"server": "alpha", "command_name": "big", "parameters": map[string]any{}}},
		})
		if res.IsError {
			t.Fatalf("invoke_many: %s", resultText(t, res))
		}
		wire := resultText(t, res)
		if strings.Contains(wire, ":"+secret+",") || strings.Contains(wire, ":"+secret+"}") || strings.Contains(wire, `\"api_key\":`+secret) {
			t.Fatalf("invoke_many leaks numeric secret: %s", wire)
		}
		if !strings.Contains(wire, big) {
			t.Fatalf("invoke_many rounded big: %s", wire)
		}
	})
}

// A11: patternProperties keys declared by the schema must stay in the
// "Вызов:" retry hint instead of being dropped like unknown keys.
func TestP6R4PreflightHintKeepsPatternKeys(t *testing.T) {
	schema := map[string]any{
		"type":                 "object",
		"properties":           map[string]any{"mode": map[string]any{"type": "string"}},
		"patternProperties":    map[string]any{"^x-": map[string]any{"type": "string"}},
		"additionalProperties": false,
		"required":             []string{"mode", "id"},
	}
	err := preflightError("alpha", "typed", schema, json.RawMessage(`{"mode":"fast","x-trace":"abc","x-n":12}`))
	if err == nil {
		t.Fatal("missing required id must be refused")
	}
	msg := err.Error()
	for _, want := range []string{`"x-trace":"abc"`, `"x-n":12`, `"mode":"fast"`} {
		if !strings.Contains(msg, want) {
			t.Errorf("hint lost declared pattern key %s: %s", want, msg)
		}
	}
}

var _ = httptest.NewServer
var _ = sync.Mutex{}
var _ = atomic.Int32{}

// B1: const:null accepts JSON null when the key is present, refuses a missing
// key and a wrong value; type:null and enum:[null] remain accepted.
func TestP6R4PreflightConstNull(t *testing.T) {
	schema := map[string]any{
		"type":                 "object",
		"properties":           map[string]any{"value": map[string]any{"const": nil}},
		"required":             []string{"value"},
		"additionalProperties": false,
	}
	if err := preflightError("fixture", "validate_value", schema, json.RawMessage(`{"value":null}`)); err != nil {
		t.Fatalf("const:null refused valid null: %v", err)
	}
	if err := preflightError("fixture", "validate_value", schema, json.RawMessage(`{}`)); err == nil {
		t.Fatal("missing required const:null value must be refused")
	} else if !strings.Contains(err.Error(), "value") || !strings.Contains(err.Error(), "обязательн") {
		t.Fatalf("missing hint unclear: %v", err)
	}
	if err := preflightError("fixture", "validate_value", schema, json.RawMessage(`{"value":1}`)); err == nil {
		t.Fatal("wrong value for const:null must be refused")
	} else if !strings.Contains(err.Error(), "value") || !strings.Contains(err.Error(), "null") {
		t.Fatalf("wrong-value hint unclear: %v", err)
	}
	for name, prop := range map[string]any{
		"type:null":   map[string]any{"type": "null"},
		"enum:[null]": map[string]any{"enum": []any{nil}},
	} {
		t.Run(name, func(t *testing.T) {
			s := map[string]any{
				"type":       "object",
				"properties": map[string]any{"value": prop},
				"required":   []string{"value"},
			}
			if err := preflightError("fixture", "validate_value", s, json.RawMessage(`{"value":null}`)); err != nil {
				t.Fatalf("%s refused null: %v", name, err)
			}
		})
	}
}

// B2: envelope:true must not turn a non-text-only success into an empty
// success: blocks stay in Content beside the envelope JSON, the envelope counts
// them, and text-only envelopes keep their exact shape.
func TestP6R4EnvelopePreservesNonTextBlocks(t *testing.T) {
	m := New(&config.Config{}, "test", nil)
	t.Cleanup(func() { _ = m.Close() })
	img := &mcp.ImageContent{Data: []byte("pngdata"), MIMEType: "image/png"}

	out := m.envelopeResult("alpha", "shot", time.Now(), &mcp.CallToolResult{
		Content: []mcp.Content{img},
	}, nil)
	env, _ := out.StructuredContent.(map[string]any)
	if env["ok"] != true {
		t.Fatalf("image-only success env ok=%v", env["ok"])
	}
	if env["non_text_blocks"] != 1 {
		t.Fatalf("non_text_blocks = %#v, want 1", env["non_text_blocks"])
	}
	if len(out.Content) != 2 {
		t.Fatalf("content blocks = %d, want envelope text + image", len(out.Content))
	}
	txt, ok := out.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("content[0] is %T, want envelope TextContent", out.Content[0])
	}
	parsed := p6ParseUseNumber(t, txt.Text)
	if parsed["non_text_blocks"] != json.Number("1") && parsed["non_text_blocks"] != float64(1) {
		t.Fatalf("envelope wire lost non_text_blocks: %s", txt.Text)
	}
	gotImg, ok := out.Content[1].(*mcp.ImageContent)
	if !ok || string(gotImg.Data) != "pngdata" || gotImg.MIMEType != "image/png" {
		t.Fatalf("image block not preserved: %#v", out.Content[1])
	}

	// Mixed JSON text + image: data parses and stays exact, image survives.
	mixed := m.envelopeResult("alpha", "shot", time.Now(), &mcp.CallToolResult{
		Content: []mcp.Content{
			&mcp.TextContent{Text: `{"id":9007199254740993}`},
			&mcp.ImageContent{Data: []byte("abc"), MIMEType: "image/png"},
		},
	}, nil)
	menv, _ := mixed.StructuredContent.(map[string]any)
	mdata, _ := menv["data"].(map[string]any)
	p6NumberAt(t, mdata, "id", "9007199254740993")
	if menv["non_text_blocks"] != 1 || len(mixed.Content) != 2 {
		t.Fatalf("mixed envelope lost image: env=%#v content=%d", menv, len(mixed.Content))
	}

	// Text-only envelope: unchanged key set, no non_text_blocks.
	plain := m.envelopeResult("alpha", "txt", time.Now(), &mcp.CallToolResult{
		Content: []mcp.Content{&mcp.TextContent{Text: `{"id":1}`}},
	}, nil)
	penv, _ := plain.StructuredContent.(map[string]any)
	if _, has := penv["non_text_blocks"]; has {
		t.Fatalf("text-only envelope gained non_text_blocks: %#v", penv)
	}
	if len(plain.Content) != 1 {
		t.Fatalf("text-only envelope content blocks=%d, want 1", len(plain.Content))
	}

	// Full wire invoke_command: image-only result keeps its block and count.
	imgManager := p6SecretManager(t, "s3cr3t-value", func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.ImageContent{Data: []byte("wirepng"), MIMEType: "image/png"}}}, nil
	})
	cs := clientFor(t, imgManager.Server())
	res := call(t, cs, "invoke_command", envelopeArgs("alpha", "big"))
	if res.IsError {
		t.Fatalf("invoke_command image: %s", resultText(t, res))
	}
	var haveImage bool
	for _, item := range res.Content {
		if im, ok := item.(*mcp.ImageContent); ok && string(im.Data) == "wirepng" {
			haveImage = true
		}
	}
	if !haveImage {
		t.Fatalf("wire envelope dropped image block: %#v", res.Content)
	}
	wireEnv := p6ParseUseNumber(t, resultText(t, res))
	if n, ok := wireEnv["non_text_blocks"].(json.Number); !ok || n.String() != "1" {
		t.Fatalf("wire envelope non_text_blocks = %#v, want 1", wireEnv["non_text_blocks"])
	}
}

// B3: malformed resources/list or prompts/list (nil element or nil prompt
// argument) produces a local error instead of a panic in resourcesOf/promptsOf.
func TestP6R4NilListElementsDoNotPanic(t *testing.T) {
	makeManager := func(t *testing.T, method string, fake mcp.Result) *Manager {
		t.Helper()
		srv := stdio("alpha")
		srv.Expose = []string{config.ExposeResources, config.ExposePrompts}
		m := New(&config.Config{Servers: []*config.Server{srv}}, "test", nil)
		m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) {
			s := mcp.NewServer(&mcp.Implementation{Name: "downstream", Version: "test"}, nil)
			st, ct := mcp.NewInMemoryTransports()
			ss, err := s.Connect(context.Background(), st, nil)
			if err != nil {
				return nil, err
			}
			_ = ss
			client := mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil)
			client.AddSendingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
				return func(ctx context.Context, got string, req mcp.Request) (mcp.Result, error) {
					if got == method {
						return fake, nil
					}
					return next(ctx, got, req)
				}
			})
			return client.Connect(context.Background(), ct, nil)
		}
		t.Cleanup(func() { _ = m.Close() })
		return m
	}

	t.Run("nil resource", func(t *testing.T) {
		m := makeManager(t, "resources/list", &mcp.ListResourcesResult{Resources: []*mcp.Resource{nil}})
		res, err := m.listResources(context.Background(), toolReq("list_resources", `{"server":"alpha"}`))
		if err == nil && (res == nil || !res.IsError) {
			t.Fatalf("nil resource accepted: %v", auditResultText(t, res, err))
		}
		if text := auditResultText(t, res, err); !strings.Contains(text, "пуст") {
			t.Fatalf("nil resource error unclear: %s", text)
		}
	})
	t.Run("nil prompt", func(t *testing.T) {
		m := makeManager(t, "prompts/list", &mcp.ListPromptsResult{Prompts: []*mcp.Prompt{nil}})
		res, err := m.listPrompts(context.Background(), toolReq("list_prompts", `{"server":"alpha"}`))
		if err == nil && (res == nil || !res.IsError) {
			t.Fatalf("nil prompt accepted: %v", auditResultText(t, res, err))
		}
		if text := auditResultText(t, res, err); !strings.Contains(text, "пуст") {
			t.Fatalf("nil prompt error unclear: %s", text)
		}
	})
	t.Run("nil prompt argument", func(t *testing.T) {
		m := makeManager(t, "prompts/list", &mcp.ListPromptsResult{Prompts: []*mcp.Prompt{{
			Name: "p", Arguments: []*mcp.PromptArgument{nil},
		}}})
		res, err := m.listPrompts(context.Background(), toolReq("list_prompts", `{"server":"alpha"}`))
		if err == nil && (res == nil || !res.IsError) {
			t.Fatalf("nil prompt argument accepted: %v", auditResultText(t, res, err))
		}
		if text := auditResultText(t, res, err); !strings.Contains(text, "пуст") {
			t.Fatalf("nil prompt argument error unclear: %s", text)
		}
	})
}

// A4: skill quarantine must not hold m.lockMu while waiting for the shared
// skills.lock.json, and a warm invoke_command on an unrelated server must not
// be frozen by that wait (its timeout stays honored).
func TestP6R4SkillsLockWaitDoesNotHoldLockMu(t *testing.T) {
	var calls atomic.Int32
	m := p6SingleToolManager(t, objectSchema(map[string]any{}), func(*mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		calls.Add(1)
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok"}}}, nil
	})
	m.LockPath = filepath.Join(t.TempDir(), "tools.lock.json")
	cs := clientFor(t, m.Server())
	// Warm the catalog before the skills lock is held: the test measures the
	// quarantine lock wait, not first dial.
	if res := call(t, cs, "list_commands", map[string]any{"server": "alpha"}); res.IsError {
		t.Fatalf("warm catalog: %s", resultText(t, res))
	}

	fh, err := os.OpenFile(m.skillsLockPath()+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := platform.LockFile(fh); err != nil {
		_ = fh.Close()
		t.Fatalf("hold skills lock: %v", err)
	}
	released := false
	release := func() {
		if released {
			return
		}
		released = true
		_ = platform.UnlockFile(fh)
		_ = fh.Close()
	}
	t.Cleanup(release)

	man := skillManifest("alpha", "v1")
	ctxSkill, cancelSkill := context.WithCancel(context.Background())
	t.Cleanup(cancelSkill)
	started := make(chan struct{})
	done := make(chan map[string]skillVerdict, 1)
	go func() {
		close(started)
		done <- m.skillQuarantine(ctxSkill, "srv", []downstream.SkillManifest{man})
	}()
	<-started

	// While skillQuarantine waits on the inter-process lock, m.lockMu must stay
	// free. TryLock is a direct invariant: the buggy code held lockMu for the
	// whole wait and would make it fail.
	heldByQuarantine := false
	deadline := time.Now().Add(120 * time.Millisecond)
	for time.Now().Before(deadline) {
		if m.lockMu.TryLock() {
			m.lockMu.Unlock()
			runtime.Gosched()
			continue
		}
		heldByQuarantine = true
		break
	}
	if heldByQuarantine {
		cancelSkill()
		release()
		<-done
		t.Fatal("skillQuarantine holds m.lockMu while waiting for skills.lock.json")
	}

	start := time.Now()
	res := call(t, cs, "invoke_command", map[string]any{
		"server": "alpha", "command_name": "big", "parameters": map[string]any{}, "timeoutMs": 1000,
	})
	elapsed := time.Since(start)
	if res.IsError {
		t.Fatalf("invoke_command blocked by skills lock wait: %s", resultText(t, res))
	}
	if elapsed > 500*time.Millisecond {
		t.Fatalf("invoke_command took %v while skills lock was held (timeoutMs=1000)", elapsed)
	}
	if calls.Load() != 1 {
		t.Fatalf("upstream calls=%d, want 1", calls.Load())
	}

	// Caller cancel ends the skills wait; the verdict is a denial, not allowed.
	cancelSkill()
	select {
	case got := <-done:
		v := got["srv/alpha"]
		if v.allowed {
			t.Fatalf("canceled skills quarantine allowed: %+v", v)
		}
		if v.reason == "" {
			t.Fatal("canceled skills quarantine has no reason")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("skillQuarantine did not return after cancel")
	}
	release()
}

// A4 (proctor): nested invoke_many while tools.lock.json is held by another
// process fails fast with zero child calls; after release the same manager
// succeeds.
func TestP6R4NestedInvokeManyBusyLock(t *testing.T) {
	var calls atomic.Int32
	f := newNestedFixture(t)
	f.tools["lemonade"] = []nestedToolSpec{{
		name: "echo", desc: "Echo text", required: []string{"text"},
		handler: func(req *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			calls.Add(1)
			return nestedText("echoed"), nil
		},
	}}
	inner := newNestedInner(t, []*config.Server{stdio("lemonade")}, f)
	f.sets["infra"] = inner
	outer := newNestedOuter(t, &config.Config{Servers: []*config.Server{stdio("infra")}}, f)
	outer.LockPath = filepath.Join(t.TempDir(), "tools.lock.json")

	ctx := context.Background()
	if _, err := outer.serverTools(ctx, "infra"); err != nil {
		t.Fatalf("prime outer catalog: %v", err)
	}
	if _, _, err := outer.resolveServer(ctx, "infra/lemonade"); err != nil {
		t.Fatalf("prime nested resolution: %v", err)
	}
	if _, err := inner.serverTools(ctx, "lemonade"); err != nil {
		t.Fatalf("prime inner catalog: %v", err)
	}
	if _, err := outer.nestedTool(ctx, outer.find("infra"), "lemonade", "echo"); err != nil {
		t.Fatalf("prime nested descriptor: %v", err)
	}

	fh, err := os.OpenFile(outer.LockPath+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if err := platform.LockFile(fh); err != nil {
		_ = fh.Close()
		t.Fatalf("hold tools lock: %v", err)
	}
	released := false
	release := func() {
		if released {
			return
		}
		released = true
		_ = platform.UnlockFile(fh)
		_ = fh.Close()
	}
	t.Cleanup(release)

	cs := clientFor(t, outer.Server())
	nestedCall := func(timeoutMs int) map[string]any {
		return map[string]any{
			"server": "infra/lemonade", "command_name": "echo",
			"parameters": map[string]any{"text": "hi"}, "timeoutMs": timeoutMs,
		}
	}
	start := time.Now()
	res := call(t, cs, "invoke_many", map[string]any{"calls": []any{nestedCall(1000)}})
	elapsed := time.Since(start)
	ans := manyAnswers(t, res)
	if len(ans) != 1 {
		t.Fatalf("answers=%d, want 1", len(ans))
	}
	if ans[0].OK {
		t.Fatalf("busy lock must fail nested invoke_many: %+v", ans[0])
	}
	if !strings.Contains(ans[0].Error, "таймаут") && !strings.Contains(strings.ToLower(ans[0].Error), "timeout") {
		t.Fatalf("busy lock error is not timeout: %q", ans[0].Error)
	}
	if elapsed > 3*time.Second {
		t.Fatalf("nested invoke_many busy lock wait took %v (timeoutMs=1000)", elapsed)
	}
	if got := calls.Load(); got != 0 {
		t.Fatalf("child called %d times without required lock update", got)
	}

	release()
	res = call(t, cs, "invoke_many", map[string]any{"calls": []any{nestedCall(3000)}})
	ans = manyAnswers(t, res)
	if len(ans) != 1 || !ans[0].OK {
		t.Fatalf("after lock release nested invoke_many failed: %+v (%s)", ans, resultText(t, res))
	}
	if got := calls.Load(); got != 1 {
		t.Fatalf("child calls=%d, want 1", got)
	}
}

// A6: parallel warms A and B must not erase A's outcome before the status is
// read: A timeout ends warming (off, no pause), A success wins over B evicting
// the single docs slot (ready), and both completion orders are covered.
func TestP6R4ParallelWarmOutcomes(t *testing.T) {
	fpA := strings.Repeat("a", 64)
	fpB := strings.Repeat("b", 64)
	keys := []string{"alpha/a"}
	textsA := []string{"A tool alpha/a"}
	textsB := []string{"B tool alpha/b"}
	for _, tc := range []struct {
		name       string
		failA      bool
		order      string
		wantVector string
	}{
		{"A timeout then B success", true, "ab", "off"},
		{"A success then B success", false, "ab", "ready"},
		{"B success then A timeout", true, "ba", "off"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var in struct {
					Input []string `json:"input"`
				}
				if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
					http.Error(w, err.Error(), http.StatusBadRequest)
					return
				}
				if len(in.Input) > 0 && strings.HasPrefix(in.Input[0], "A ") && tc.failA {
					_, _ = io.Copy(io.Discard, r.Body)
					select {
					case <-r.Context().Done():
					case <-time.After(3 * time.Second):
					}
					return
				}
				data := make([]map[string]any, len(in.Input))
				for i := range in.Input {
					data[i] = map[string]any{"index": i, "embedding": []float64{1, 0}}
				}
				_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
			}))
			t.Cleanup(srv.Close)
			swapSearchHTTP(t, &http.Client{Timeout: 120 * time.Millisecond})

			sc := &config.Search{
				EmbeddingsEndpoint: srv.URL,
				EmbeddingsModel:    "test",
				VectorCache:        t.TempDir(),
			}
			m := New(&config.Config{Search: sc}, "test", nil)
			t.Cleanup(func() { _ = m.Close() })
			path := statusFile(t, m)
			m.warmMu.Lock()
			m.vectors = "warming"
			m.warmWant = fpA
			m.warmMu.Unlock()
			c := &m.searchVecs
			c.mu.Lock()
			c.warming = map[string]bool{fpA: true, fpB: true}
			c.mu.Unlock()

			runA := func() { m.warmCatalogVectors(fpA, sc, keys, textsA) }
			runB := func() { m.warmCatalogVectors(fpB, sc, []string{"alpha/b"}, textsB) }
			if tc.order == "ab" {
				runA()
				runB()
			} else {
				runB()
				runA()
			}
			m.writeStatus()
			st := readStatus(t, path)
			if st.Search == nil {
				t.Fatalf("status has no search section: %+v", st)
			}
			if st.Search.Vectors != tc.wantVector {
				t.Fatalf("vectors = %q, want %q (stuck warming/lost outcome)", st.Search.Vectors, tc.wantVector)
			}
			c.mu.Lock()
			attempts, blocked := c.attempts, c.blocked()
			c.mu.Unlock()
			if attempts != 0 || blocked {
				t.Fatalf("parallel warm outcome opened pause: attempts=%d blocked=%v", attempts, blocked)
			}
		})
	}
}

// M2 (proctor): a delayed describe_commands (active nested enrichment) after
// the catalog is ready must be bounded by the layer budget: search returns
// inside budget, keeps the hit server/command_name and leaves parameters empty.
func TestP6R4ActiveNestedEnrichmentBounded(t *testing.T) {
	old := searchBudget
	searchBudget = 150 * time.Millisecond
	t.Cleanup(func() { searchBudget = old })

	var describeStarted atomic.Bool
	release := make(chan struct{})
	s := mcp.NewServer(&mcp.Implementation{Name: "mcprig", Version: "test"}, nil)
	s.AddTool(&mcp.Tool{
		Name: "list_servers", Description: "list nested servers",
		InputSchema: objectSchema(map[string]any{"probe": map[string]any{"type": "boolean"}}),
	}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return nestedText(`{"servers":[{"name":"lemonade","enabled":true,"kind":"server","healthy":true,"state":"ready","type":"stdio"}]}`), nil
	})
	s.AddTool(&mcp.Tool{
		Name: "list_commands", Description: "list nested commands",
		InputSchema: objectSchema(map[string]any{"servers": map[string]any{"type": "array"}}),
	}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return nestedText(`{"lemonade":[{"name":"echo","command":"echo","description":"Echo the given text back.","annotations":{"readOnlyHint":true}}]}`), nil
	})
	s.AddTool(&mcp.Tool{
		Name: "describe_commands", Description: "describe nested commands",
		InputSchema: objectSchema(map[string]any{"server": map[string]any{"type": "string"}, "command_names": map[string]any{"type": "array"}}),
	}, func(ctx context.Context, _ *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		describeStarted.Store(true)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-release:
		case <-time.After(3 * time.Second):
		}
		return nestedText(`{"commands":[{"name":"echo","description":"Echo the given text back.","inputSchema":{"type":"object","properties":{"text":{"type":"string"}},"required":["text"]}}],"missing":[]}`), nil
	})
	s.AddTool(&mcp.Tool{
		Name: "invoke_command", Description: "invoke nested command",
		InputSchema: objectSchema(map[string]any{"server": map[string]any{"type": "string"}, "command_name": map[string]any{"type": "string"}}),
	}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return nestedText(`{}`), nil
	})
	st, ct := mcp.NewInMemoryTransports()
	ss, err := s.Connect(context.Background(), st, nil)
	if err != nil {
		t.Fatalf("upstream connect: %v", err)
	}
	t.Cleanup(func() { _ = ss.Close() })

	m := New(&config.Config{Servers: []*config.Server{stdio("infra")}}, "test", nil)
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) {
		return mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil).
			Connect(context.Background(), ct, nil)
	}
	t.Cleanup(func() { _ = m.Close() })
	t.Cleanup(func() { close(release) })

	cs := clientFor(t, m.Server())
	started := time.Now()
	res := call(t, cs, "search_tools", map[string]any{"query": "echo"})
	elapsed := time.Since(started)
	if res.IsError {
		t.Fatalf("search_tools: %s", resultText(t, res))
	}
	if elapsed > time.Second {
		t.Fatalf("active nested enrichment blocked search for %v, layer budget is %s", elapsed, searchBudget)
	}
	if !describeStarted.Load() {
		t.Fatal("describe_commands enrichment was never attempted")
	}
	var out searchOutput
	if err := json.Unmarshal([]byte(resultText(t, res)), &out); err != nil {
		t.Fatalf("search answer not JSON: %v", err)
	}
	var found bool
	for _, hit := range out.Results {
		if hit.Server == "infra/lemonade" && hit.CommandName == "echo" {
			found = true
			if len(hit.Call.Parameters) != 0 {
				t.Fatalf("expired enrichment returned partial parameters: %+v", hit.Call.Parameters)
			}
		}
	}
	if !found {
		t.Fatalf("ready nested hit missing after enrichment timeout: %+v", out.Results)
	}
}
