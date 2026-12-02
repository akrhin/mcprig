package downstream

import (
	"net/http"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/stats"
)

// HTTPTransport — клиент к своему набору: токен набора в Authorization,
// редирект только внутри хоста, без standalone SSE. serviceCaller непустой
// помечает каждый запрос служебным вызовом панели — набор не пишет его ни в
// счётчики, ни в хвост, ни в историю.
func HTTPTransport(endpoint, token, serviceCaller string, timeout time.Duration) *mcp.StreamableClientTransport {
	return &mcp.StreamableClientTransport{
		Endpoint: endpoint,
		HTTPClient: &http.Client{
			Transport:     &bearerRoundTripper{token: token, serviceCaller: serviceCaller},
			Timeout:       timeout,
			CheckRedirect: sameHostRedirect,
		},
		DisableStandaloneSSE: true,
	}
}

// bearerRoundTripper добавляет токен набора к каждому запросу клиента MCP.
type bearerRoundTripper struct {
	token         string
	serviceCaller string
	base          http.RoundTripper
}

func (t *bearerRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	clone := r.Clone(r.Context())
	if t.token != "" {
		clone.Header.Set("Authorization", "Bearer "+t.token)
	}
	if t.serviceCaller != "" {
		clone.Header.Set(stats.ServiceCallHeader, t.serviceCaller)
	}
	base := t.base
	if base == nil {
		base = http.DefaultTransport
	}
	return base.RoundTrip(clone)
}
