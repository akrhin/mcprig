package manager

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Panel browse must mask every MCP Content type, not only TextContent, and
// must not touch binary payloads. Values here are fake.
func TestBrowsePromptScrubMasksAllContentTypes(t *testing.T) {
	const secret = "browse-mask-value-9c2d"
	blob := []byte("binary-" + secret)
	audio := []byte("audio-" + secret)
	image := []byte("image-" + secret)
	prompt := &mcp.GetPromptResult{
		Description: "prompt desc " + secret,
		Meta:        mcp.Meta{"api_key": secret, "nested": map[string]any{"token": secret}, "keep": "ok"},
		Messages: []*mcp.PromptMessage{
			{Role: "user", Content: &mcp.TextContent{
				Text: "text " + secret,
				Meta: mcp.Meta{"api_key": secret},
			}},
			{Role: "user", Content: &mcp.EmbeddedResource{
				Resource: &mcp.ResourceContents{
					URI:      "file:///" + secret,
					MIMEType: "text/x-" + secret,
					Text:     "body " + secret,
					Blob:     append([]byte(nil), blob...),
					Meta:     mcp.Meta{"api_key": secret},
				},
				Meta: mcp.Meta{"token": secret},
			}},
			{Role: "user", Content: &mcp.ResourceLink{
				URI:         "https://example.test/" + secret,
				Name:        "name " + secret,
				Title:       "title " + secret,
				Description: "desc " + secret,
				MIMEType:    "text/x-" + secret,
				Meta:        mcp.Meta{"token": secret},
			}},
			{Role: "user", Content: &mcp.AudioContent{
				Data:     append([]byte(nil), audio...),
				MIMEType: "audio/x-" + secret,
				Meta:     mcp.Meta{"token": secret},
			}},
			{Role: "user", Content: &mcp.ImageContent{
				Data:     append([]byte(nil), image...),
				MIMEType: "image/x-" + secret,
				Meta:     mcp.Meta{"token": secret},
			}},
			//lint:ignore SA1019 deprecated sampling content is still emitted and must be masked until removed
			{Role: "assistant", Content: &mcp.ToolUseContent{ //nolint:staticcheck // SA1019: deprecated sampling content is still emitted and must be masked until removed
				ID:    "id-" + secret,
				Name:  "name-" + secret,
				Input: map[string]any{"api_key": secret, "keep": "ok"},
				Meta:  mcp.Meta{"token": secret},
			}},
			//lint:ignore SA1019 deprecated sampling content is still emitted and must be masked until removed
			{Role: "user", Content: &mcp.ToolResultContent{ //nolint:staticcheck // SA1019: deprecated sampling content is still emitted and must be masked until removed
				ToolUseID:         "id-" + secret,
				Content:           []mcp.Content{&mcp.TextContent{Text: "nested " + secret}},
				StructuredContent: map[string]any{"token": secret, "keep": "ok"},
				Meta:              mcp.Meta{"token": secret},
			}},
		},
	}
	got := scrubPromptResult(prompt, []string{secret})
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), secret) {
		t.Fatalf("секрет остался в промпте после маски: %s", raw)
	}
	if !strings.Contains(got.Description, "***") || !strings.Contains(got.Description, "prompt desc") {
		t.Errorf("описание промпта не замаскировано: %q", got.Description)
	}
	if got.Meta["api_key"] == secret || got.Meta["keep"] != "ok" {
		t.Errorf("Meta промпта: %#v", got.Meta)
	}
	if len(got.Messages) != 7 {
		t.Fatalf("сообщений %d, ожидалось 7", len(got.Messages))
	}
	text, ok := got.Messages[0].Content.(*mcp.TextContent)
	if !ok || !strings.Contains(text.Text, "text ***") || text.Meta["api_key"] == secret {
		t.Errorf("TextContent: %#v", got.Messages[0].Content)
	}
	embedded, ok := got.Messages[1].Content.(*mcp.EmbeddedResource)
	if !ok || embedded.Resource == nil {
		t.Fatalf("EmbeddedResource тип сменился: %T", got.Messages[1].Content)
	}
	if strings.Contains(embedded.Resource.URI, secret) || strings.Contains(embedded.Resource.MIMEType, secret) ||
		strings.Contains(embedded.Resource.Text, secret) || embedded.Resource.Meta["api_key"] == secret ||
		embedded.Meta["token"] == secret {
		t.Errorf("EmbeddedResource не замаскирован: %#v", embedded)
	}
	if string(embedded.Resource.Blob) != string(blob) {
		t.Errorf("blob EmbeddedResource испорчен: %q", embedded.Resource.Blob)
	}
	link, ok := got.Messages[2].Content.(*mcp.ResourceLink)
	if !ok {
		t.Fatalf("ResourceLink тип сменился: %T", got.Messages[2].Content)
	}
	for label, value := range map[string]string{
		"uri": link.URI, "name": link.Name, "title": link.Title, "desc": link.Description, "mime": link.MIMEType,
	} {
		if strings.Contains(value, secret) || !strings.Contains(value, "***") {
			t.Errorf("ResourceLink.%s = %q", label, value)
		}
	}
	if link.Meta["token"] == secret {
		t.Errorf("ResourceLink.Meta не замаскирован: %#v", link.Meta)
	}
	audioContent, ok := got.Messages[3].Content.(*mcp.AudioContent)
	if !ok || string(audioContent.Data) != string(audio) || strings.Contains(audioContent.MIMEType, secret) || audioContent.Meta["token"] == secret {
		t.Errorf("AudioContent: %#v", got.Messages[3].Content)
	}
	imageContent, ok := got.Messages[4].Content.(*mcp.ImageContent)
	if !ok || string(imageContent.Data) != string(image) || strings.Contains(imageContent.MIMEType, secret) || imageContent.Meta["token"] == secret {
		t.Errorf("ImageContent: %#v", got.Messages[4].Content)
	}
	//lint:ignore SA1019 deprecated sampling content is still emitted and must be masked until removed
	toolUse, ok := got.Messages[5].Content.(*mcp.ToolUseContent) //nolint:staticcheck // SA1019: deprecated sampling content is still emitted and must be masked until removed
	if !ok || strings.Contains(toolUse.ID, secret) || strings.Contains(toolUse.Name, secret) ||
		toolUse.Input["api_key"] != "***" || toolUse.Input["keep"] != "ok" || toolUse.Meta["token"] == secret {
		t.Errorf("ToolUseContent: %#v", got.Messages[5].Content)
	}
	//lint:ignore SA1019 deprecated sampling content is still emitted and must be masked until removed
	toolResult, ok := got.Messages[6].Content.(*mcp.ToolResultContent) //nolint:staticcheck // SA1019: deprecated sampling content is still emitted and must be masked until removed
	if !ok || strings.Contains(toolResult.ToolUseID, secret) || toolResult.StructuredContent.(map[string]any)["token"] != "***" ||
		toolResult.StructuredContent.(map[string]any)["keep"] != "ok" || toolResult.Meta["token"] == secret {
		t.Errorf("ToolResultContent: %#v", got.Messages[6].Content)
	}
	nested, ok := toolResult.Content[0].(*mcp.TextContent)
	if !ok || nested.Text != "nested ***" {
		t.Errorf("вложенный TextContent: %#v", toolResult.Content)
	}

	// Исходное сообщение не изменено на месте.
	orig := prompt.Messages[0].Content.(*mcp.TextContent)
	if !strings.Contains(orig.Text, secret) {
		t.Errorf("исходный TextContent изменён: %q", orig.Text)
	}
}

// Resource results carry URI, MIME type, Text and recursive Meta in each
// content item; Blob must stay byte for byte.
func TestBrowseResourceResultScrubMasksAllFields(t *testing.T) {
	const secret = "browse-resource-value-4e8b"
	blob := []byte("blob-" + secret)
	res := &mcp.ReadResourceResult{
		Meta: mcp.Meta{"api_key": secret, "nested": map[string]any{"token": secret}, "keep": "ok"},
		Contents: []*mcp.ResourceContents{
			{
				URI:      "file:///" + secret,
				MIMEType: "text/x-" + secret,
				Text:     "resource text " + secret,
				Meta:     mcp.Meta{"api_key": secret, "nested": map[string]any{"token": secret}},
			},
			{
				URI:      "file:///blob",
				MIMEType: "application/octet-stream",
				Blob:     append([]byte(nil), blob...),
				Meta:     mcp.Meta{"token": secret},
			},
		},
	}
	got := scrubResourceResult(res, []string{secret})
	if got == nil || len(got.Contents) != 2 {
		t.Fatalf("описание результата ресурса потеряно: %#v", got)
	}
	if got.Meta["api_key"] == secret || got.Meta["nested"].(map[string]any)["token"] == secret || got.Meta["keep"] != "ok" {
		t.Errorf("Meta результата: %#v", got.Meta)
	}
	first := got.Contents[0]
	if strings.Contains(first.URI, secret) || strings.Contains(first.MIMEType, secret) ||
		strings.Contains(first.Text, secret) || first.Meta["api_key"] == secret ||
		first.Meta["nested"].(map[string]any)["token"] == secret {
		t.Errorf("ресурс не замаскирован: %#v", first)
	}
	if !strings.Contains(first.Text, "***") || !strings.Contains(first.URI, "***") {
		t.Errorf("нет маски в ресурсе: %#v", first)
	}
	second := got.Contents[1]
	if string(second.Blob) != string(blob) {
		t.Errorf("blob ресурса испорчен: %q", second.Blob)
	}
	if second.Meta["token"] == secret {
		t.Errorf("Meta blob-ресурса не замаскирован: %#v", second.Meta)
	}
	// Исходный текст не изменён на месте.
	if !strings.Contains(res.Contents[0].Text, secret) {
		t.Errorf("исходный ресурс изменён: %q", res.Contents[0].Text)
	}
}
