package manager

import (
	"context"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/config"
	"github.com/akrhin/mcprig/internal/downstream"
	"github.com/akrhin/mcprig/internal/registry"
)

const probeTimeout = 60 * time.Second

// probeSession — соединение probe; дырка для тестов, как probe у здоровья.
type probeSession func(context.Context, *config.Server) (*mcp.ClientSession, error)

type probeResult struct {
	OK    bool     `json:"ok"`
	Tools []string `json:"tools"`
	Error string   `json:"error,omitempty"`
	MS    int64    `json:"ms"`
}

// probeServer — initialize + tools/list, бюджет 60 с. Ошибка всегда в теле, не
// в статусе: probe не валит API.
func (m *Manager) probeServer(ctx context.Context, srv registry.Server) probeResult {
	start := time.Now()
	out := probeResult{Tools: []string{}}
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()

	expanded := expandServer(srv, m.sec)
	secrets := expanded.Secrets()
	if msg := srv.Check(); msg != "" {
		out.Error = truncate(config.ScrubSecrets(msg, secrets), 800)
		out.MS = time.Since(start).Milliseconds()
		return out
	}
	session, err := m.probeConnect(ctx, expanded)
	if err != nil {
		out.Error = truncate(config.ScrubSecrets(err.Error(), secrets), 800)
		out.MS = time.Since(start).Milliseconds()
		return out
	}
	defer session.Close()

	tools, err := session.ListTools(ctx, nil)
	if err != nil {
		out.Error = truncate(config.ScrubSecrets(err.Error(), secrets), 800)
		out.MS = time.Since(start).Milliseconds()
		return out
	}
	for _, t := range tools.Tools {
		out.Tools = append(out.Tools, t.Name)
	}
	out.OK = true
	out.MS = time.Since(start).Milliseconds()
	return out
}

func (m *Manager) probeConnect(ctx context.Context, srv *config.Server) (*mcp.ClientSession, error) {
	if m.connect != nil {
		return m.connect(ctx, srv)
	}
	return (&downstream.Connector{Version: m.version, Env: managerEnv(m.sec)}).Connect(ctx, srv)
}
