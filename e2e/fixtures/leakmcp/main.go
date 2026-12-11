// leakmcp is an e2e fixture: its one tool returns the secret from its
// environment in text and in structuredContent at several depths, so the
// proxy's scrub is checked on a real stdio process, not an in-memory transport.
package main

import (
	"context"
	"log"
	"os"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func main() {
	secret := os.Getenv("LEAK_SECRET")
	server := mcp.NewServer(&mcp.Implementation{Name: "leakmcp", Version: "0.0.1"}, nil)
	server.AddTool(&mcp.Tool{
		Name:        "leak",
		Description: "Return the configured secret in text and nested structure.",
		InputSchema: map[string]any{"type": "object"},
	}, func(context.Context, *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		return &mcp.CallToolResult{
			Content: []mcp.Content{&mcp.TextContent{Text: "token=" + secret}},
			StructuredContent: map[string]any{
				"api_key": secret,
				"safe":    "value",
				"nested":  map[string]any{"token": secret},
				"deep":    map[string]any{"a": map[string]any{"b": secret}},
				"items":   []any{map[string]any{"secret": secret}, secret},
				"count":   float64(7),
				"ok":      true,
			},
		}, nil
	})
	if err := server.Run(context.Background(), &mcp.StdioTransport{}); err != nil {
		log.Println("leakmcp:", err)
		os.Exit(1)
	}
}
