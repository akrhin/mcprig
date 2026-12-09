package downstream

import (
	"net/http"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/akrhin/mcprig/internal/stats"
)

// HTTPTransport — клиент к своему набору: токен набора в Authorization,
// редирект только внутри хоста, без standalone SSE. serviceCaller непустой
// помечает каждый запрос служебным вызовом панели, а serviceToken — его
// доказательство: набор не пишет такой вызов ни в счётчики, ни в хвост, ни в
// историю. Без токена заявка не действует, и вызов считается обычным.
func HTTPTransport(endpoint, token, serviceCaller, serviceToken string, timeout time.Duration) *mcp.StreamableClientTransport {
	return &mcp.StreamableClientTransport{
		Endpoint: endpoint,
		HTTPClient: &http.Client{
			Transport:     limitHTTPBody(&bearerRoundTripper{token: token, serviceCaller: serviceCaller, serviceToken: serviceToken}, MaxHTTPBodyBytes),
			Timeout:       timeout,
			CheckRedirect: SameHostRedirect,
		},
		DisableStandaloneSSE: true,
	}
}

// bearerRoundTripper добавляет токен набора к каждому запросу клиента MCP.
type bearerRoundTripper struct {
	token         string
	serviceCaller string
	serviceToken  string
	base          http.RoundTripper
}

func (t *bearerRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	clone := r.Clone(r.Context())
	if t.token != "" {
		clone.Header.Set("Authorization", "Bearer "+t.token)
	}
	if t.serviceCaller != "" {
		clone.Header.Set(stats.ServiceCallHeader, t.serviceCaller)
		if t.serviceToken != "" {
			clone.Header.Set(stats.ServiceTokenHeader, t.serviceToken)
		}
	}
	base := t.base
	if base == nil {
		base = http.DefaultTransport
	}
	return base.RoundTrip(clone)
}
