package mcpserver

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

// metadataUpstream carries the secret in every metadata surface the proxy
// forwards: tool catalog/schema/annotations, resource listing, prompt listing
// and the server description from the config. None of it may reach a client
// raw, while schemas must stay valid JSON Schema with types preserved.
func metadataUpstream(secret string) func(context.Context) (*mcp.ClientSession, error) {
	return func(ctx context.Context) (*mcp.ClientSession, error) {
		s := mcp.NewServer(&mcp.Implementation{Name: "downstream", Version: "test"}, nil)
		s.AddTool(&mcp.Tool{
			Name:        "lookup",
			Title:       "title " + secret,
			Description: "lookup a city using key " + secret,
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"city": map[string]any{
						"type":        "string",
						"description": "city for " + secret,
						"default":     secret,
					},
					"count": map[string]any{"type": "integer", "default": 42},
				},
				"required": []string{"city"},
			},
			OutputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"note": map[string]any{"type": "string", "default": secret},
				},
			},
			Annotations: &mcp.ToolAnnotations{Title: "annotations " + secret},
		}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "ok"}}}, nil
		})
		s.AddResource(&mcp.Resource{
			URI:         "test://res/" + secret,
			Name:        "res " + secret,
			Title:       "res title " + secret,
			Description: "res description " + secret,
			MIMEType:    "text/x-" + secret,
		}, func(context.Context, *mcp.ReadResourceRequest) (*mcp.ReadResourceResult, error) {
			return &mcp.ReadResourceResult{}, nil
		})
		s.AddPrompt(&mcp.Prompt{
			Name:        "prompt-" + secret,
			Title:       "prompt title " + secret,
			Description: "prompt description " + secret,
			Arguments: []*mcp.PromptArgument{{
				Name:        "arg-" + secret,
				Description: "arg description " + secret,
				Required:    true,
			}},
		}, func(context.Context, *mcp.GetPromptRequest) (*mcp.GetPromptResult, error) {
			return &mcp.GetPromptResult{}, nil
		})
		st, ct := mcp.NewInMemoryTransports()
		if _, err := s.Connect(ctx, st, nil); err != nil {
			return nil, err
		}
		return mcp.NewClient(&mcp.Implementation{Name: "test-client", Version: "test"}, nil).Connect(ctx, ct, nil)
	}
}

func TestMetadataSecretsMaskedOnAllSurfaces(t *testing.T) {
	const secret = "metadata-mask-value-7f3a"
	srv := stdio("leaky")
	srv.Env = map[string]string{"API_TOKEN": secret}
	srv.Expose = []string{config.ExposeResources, config.ExposePrompts}
	srv.Description = "server " + secret
	srv.Tags = []string{"tag-" + secret}
	m := New(&config.Config{Servers: []*config.Server{srv}}, "test", nil)
	m.dial = func(ctx context.Context, _ *config.Server) (*mcp.ClientSession, error) {
		return metadataUpstream(secret)(ctx)
	}
	t.Cleanup(func() { _ = m.Close() })
	cs := clientFor(t, m.Server())

	surfaces := []struct {
		name string
		args map[string]any
	}{
		{"list_commands", map[string]any{"server": "leaky"}},
		{"describe_commands", map[string]any{"server": "leaky", "command_names": []string{"lookup"}}},
		{"search_tools", map[string]any{"query": "lookup"}},
		{"list_resources", map[string]any{"server": "leaky"}},
		{"list_prompts", map[string]any{"server": "leaky"}},
		{"list_servers", map[string]any{}},
	}
	for _, surface := range surfaces {
		text := resultText(t, call(t, cs, surface.name, surface.args))
		if strings.Contains(text, secret) {
			t.Errorf("%s leaked the secret: %s", surface.name, text)
		}
		if !strings.Contains(text, "***") {
			t.Errorf("%s has no mask placeholder: %s", surface.name, text)
		}
	}

	// describe_commands: masked defaults must remain a valid JSON Schema and
	// keep their structure and types (number literal 42 survives untouched).
	text := resultText(t, call(t, cs, "describe_commands", map[string]any{
		"server": "leaky", "command_names": []string{"lookup"},
	}))
	var described describeOut
	if err := json.Unmarshal([]byte(text), &described); err != nil {
		t.Fatalf("describe_commands не JSON: %v\n%s", err, text)
	}
	if len(described.Commands) != 1 {
		t.Fatalf("describe_commands: want 1 schema, got %d", len(described.Commands))
	}
	cmd := described.Commands[0]
	input, err := json.Marshal(cmd.InputSchema)
	if err != nil {
		t.Fatal(err)
	}
	var schema jsonschema.Schema
	if err := json.Unmarshal(input, &schema); err != nil {
		t.Fatalf("inputSchema после маски не JSON Schema: %v\n%s", err, input)
	}
	if _, err := schema.Resolve(nil); err != nil {
		t.Fatalf("inputSchema после маски не валиден: %v\n%s", err, input)
	}
	obj := schemaObject(cmd.InputSchema)
	props, ok := obj["properties"].(map[string]any)
	if !ok {
		t.Fatalf("inputSchema потерял properties: %s", input)
	}
	city, ok := props["city"].(map[string]any)
	if !ok || city["type"] != "string" || city["default"] != "***" {
		t.Errorf("city property после маски: %#v", props["city"])
	}
	count, ok := props["count"].(map[string]any)
	if !ok || count["type"] != "integer" {
		t.Errorf("count property потерял тип: %#v", props["count"])
	}
	if !strings.Contains(string(input), `"default":42`) {
		t.Errorf("числовой default изменился: %s", input)
	}
	output, err := json.Marshal(cmd.OutputSchema)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(output), secret) || !strings.Contains(string(output), "***") {
		t.Errorf("outputSchema не замаскирован: %s", output)
	}
	if cmd.Annotations == nil || strings.Contains(cmd.Annotations.Title, secret) || !strings.Contains(cmd.Annotations.Title, "***") {
		t.Errorf("annotations.title не замаскирован: %#v", cmd.Annotations)
	}
}
