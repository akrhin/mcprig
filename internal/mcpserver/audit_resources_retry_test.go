package mcpserver

import (
	"context"
	"encoding/json"
	"testing"
)

// A reconnect after a dropped session must rebuild the result from scratch:
// the first attempt's page must not survive beside the full second attempt.
func TestListResourcesRetryDoesNotDuplicate(t *testing.T) {
	m := auditSurfaceManager(t, 2, 0, "resources/list")
	res, err := m.listResources(context.Background(), toolReq("list_resources", `{"server":"alpha"}`))
	if err != nil || res.IsError {
		t.Fatalf("list_resources: %s", auditResultText(t, res, err))
	}
	var listed []resourceInfo
	if err := json.Unmarshal([]byte(resultText(t, res)), &listed); err != nil {
		t.Fatalf("list_resources: %v (%s)", err, resultText(t, res))
	}
	if len(listed) != 2 || listed[0].URI != "test://r/00" || listed[1].URI != "test://r/01" {
		t.Fatalf("list_resources после реконнекта: %+v", listed)
	}
}

func TestListPromptsRetryDoesNotDuplicate(t *testing.T) {
	m := auditSurfaceManager(t, 0, 2, "prompts/list")
	res, err := m.listPrompts(context.Background(), toolReq("list_prompts", `{"server":"alpha"}`))
	if err != nil || res.IsError {
		t.Fatalf("list_prompts: %s", auditResultText(t, res, err))
	}
	var listed []promptInfo
	if err := json.Unmarshal([]byte(resultText(t, res)), &listed); err != nil {
		t.Fatalf("list_prompts: %v (%s)", err, resultText(t, res))
	}
	if len(listed) != 2 || listed[0].Name != "p00" || listed[1].Name != "p01" {
		t.Fatalf("list_prompts после реконнекта: %+v", listed)
	}
}
