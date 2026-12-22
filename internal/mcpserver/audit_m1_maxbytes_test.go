package mcpserver

import (
	"context"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
)

func auditErrMessage(t *testing.T, res *mcp.CallToolResult, err error) string {
	t.Helper()
	if err != nil {
		return err.Error()
	}
	return resultText(t, res)
}

// An explicit negative maxBytes is a rejected value, not "no cap": every
// listing tool resolves it the same way.
func TestListCommandsRejectsNegativeMaxBytes(t *testing.T) {
	m := resourceManager(t, &config.Config{Servers: []*config.Server{stdio("alpha")}})
	res, err := m.listCommands(context.Background(), toolReq("list_commands", `{"server":"alpha","maxBytes":-1}`))
	if err == nil && !res.IsError {
		t.Fatalf("list_commands: отрицательный maxBytes принят: %s", resultText(t, res))
	}
	text := auditErrMessage(t, res, err)
	if !strings.Contains(text, "maxBytes: не может быть отрицательным") {
		t.Fatalf("list_commands: другой текст отказа: %q", text)
	}
}

func TestDescribeCommandsRejectsNegativeMaxBytes(t *testing.T) {
	m := resourceManager(t, &config.Config{Servers: []*config.Server{stdio("alpha")}})
	res, err := m.describeCommands(context.Background(), toolReq("describe_commands", `{"server":"alpha","command_names":["x"],"maxBytes":-1}`))
	if err == nil && !res.IsError {
		t.Fatalf("describe_commands: отрицательный maxBytes принят: %s", resultText(t, res))
	}
	text := auditErrMessage(t, res, err)
	if !strings.Contains(text, "maxBytes: не может быть отрицательным") {
		t.Fatalf("describe_commands: другой текст отказа: %q", text)
	}
}
