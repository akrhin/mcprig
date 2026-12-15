package downstream

import (
	"sync"
	"testing"

	"github.com/akrhin/mcprig/internal/config"
)

// SetOAuth обновляет set-wide OAuth-блок атомарно: параллельные dial читают
// либо прежний, либо новый снимок, но не смесь полей, и новые dial видят новый.
func TestConnectorSetOAuthAtomicSnapshot(t *testing.T) {
	const initial, alpha, beta = "secret-initial-gen", "secret-alpha-gen", "secret-beta-gen"
	c := &Connector{OAuth: &config.OAuth{ClientID: "cid", ClientSecret: initial}}
	srv := &config.Server{Name: "s", URL: "https://s.example/mcp"}

	if got := c.oauthBlock(srv); got.ClientSecret != initial {
		t.Fatalf("начальный блок = %q, want %q", got.ClientSecret, initial)
	}

	cfgA := &config.OAuth{ClientID: "cid-a", ClientSecret: alpha}
	cfgB := &config.OAuth{ClientID: "cid-b", ClientSecret: beta}

	var wg sync.WaitGroup
	stop := make(chan struct{})
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; ; i++ {
				select {
				case <-stop:
					return
				default:
				}
				if i%2 == 0 {
					c.SetOAuth(cfgA)
				} else {
					c.SetOAuth(cfgB)
				}
			}
		}()
	}
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				got := c.oauthBlock(srv)
				// Пара clientID/clientSecret должна целиком принадлежать одному снимку.
				switch got.ClientSecret {
				case initial:
					if got.ClientID != "cid" {
						t.Errorf("смешанный снимок: %+v", got)
						return
					}
				case alpha:
					if got.ClientID != "cid-a" {
						t.Errorf("смешанный снимок: %+v", got)
						return
					}
				case beta:
					if got.ClientID != "cid-b" {
						t.Errorf("смешанный снимок: %+v", got)
						return
					}
				default:
					t.Errorf("неизвестный clientSecret в снимке: %+v", got)
					return
				}
			}
		}()
	}
	// Даём читателям и писателям поработать, затем останавливаем писателей и
	// ставим финальный снимок уже после их ожидания, иначе последняя запись
	// писателя могла бы перекрыть проверяемый cfgB.
	close(stop)
	wg.Wait()
	c.SetOAuth(cfgB)

	if got := c.oauthBlock(srv); got.ClientID != "cid-b" || got.ClientSecret != beta {
		t.Fatalf("после SetOAuth блок = %+v, want cid-b/%s", got, beta)
	}
}
