package manager

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
)

// MINOR #3: a loopback peer is not an explicitly configured proxy for the
// proxy-secret limiter, so rotating X-Forwarded-For must not buy fresh buckets.
func TestProxySecretLimitLoopbackIgnoresXFFRotation(t *testing.T) {
	secret := strings.Repeat("s", 32)
	e := newEnv(t, AuthOptions{Password: "pw", ProxySecret: secret})

	for i := 0; i < proxyMaxFails; i++ {
		xff := fmt.Sprintf("198.51.100.%d", i+1)
		status(t, proxySecretReq(t, e, "127.0.0.1:5000", xff, "wrong-guess", "mallory"), http.StatusUnauthorized)
	}
	status(t, proxySecretReq(t, e, "127.0.0.1:5000", "198.51.100.250", secret, "mallory"), http.StatusTooManyRequests)
	status(t, proxySecretReq(t, e, "127.0.0.1:5000", "198.51.100.251", "wrong-guess", "mallory"), http.StatusTooManyRequests)
	// A request without the header stays a normal anonymous request.
	status(t, proxySecretReq(t, e, "127.0.0.1:5000", "198.51.100.252", "", ""), http.StatusUnauthorized)
}

// Explicitly listing a proxy in MCPRIG_TRUSTED_PROXIES keeps per-client
// buckets: the guilty client is locked out, another client behind the same
// proxy still works.
func TestProxySecretLimitExplicitTrustedProxyPerClient(t *testing.T) {
	secret := strings.Repeat("s", 32)
	for _, tc := range []struct {
		name    string
		trusted string
		remote  string
		xffA    string
		xffB    string
	}{
		{"explicit loopback", "127.0.0.1", "127.0.0.1:5000", "203.0.113.10", "203.0.113.11"},
		{"trusted cidr", "10.0.0.0/8", "10.0.0.2:5000", "198.51.100.7, 203.0.113.10, 10.0.0.1", "198.51.100.7, 203.0.113.11, 10.0.0.1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t, AuthOptions{Password: "pw", ProxySecret: secret, TrustedProxies: tc.trusted})
			for i := 0; i < proxyMaxFails; i++ {
				status(t, proxySecretReq(t, e, tc.remote, tc.xffA, "wrong-guess", "mallory"), http.StatusUnauthorized)
			}
			status(t, proxySecretReq(t, e, tc.remote, tc.xffA, secret, "mallory"), http.StatusTooManyRequests)
			status(t, proxySecretReq(t, e, tc.remote, tc.xffB, secret, "alice"), http.StatusOK)
		})
	}
}
