package redact

import "testing"

// R13 (P7): malformed '%' in a URI is literal data, so percent-encoded secrets
// in path/query/fragment/userinfo/host still mask; non-secret malformed URIs
// stay byte-for-byte and masking is idempotent.
func TestP6R13MalformedPercentURIMask(t *testing.T) {
	const secret = "red@blue1"
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{
			"path with broken escape",
			"https://example.test/red%40blue1%zz",
			"https://example.test/***%zz",
		},
		{
			"query and userinfo with broken escape",
			"https://user:red%40blue1@app.test/p?x=red%40blue1%zz",
			"https://user:***@app.test/p?x=***%zz",
		},
		{
			"fragment with broken escape",
			"https://example.test/path#red%40blue1%zz",
			"https://example.test/path#***%zz",
		},
		{
			"userinfo with trailing broken escape",
			"https://user:red%40blue1%zz@app.test/p",
			"https://user:***%zz@app.test/p",
		},
		{
			"percent-encoded secret in host",
			"https://red%40blue1.example.test/",
			"https://***.example.test/",
		},
		{
			"percent-encoded secret in host with port and path",
			"https://red%40blue1.example.test:8443/p",
			"https://***.example.test:8443/p",
		},
		{
			"percent-encoded secret in scheme prefix",
			"red%40blue1://example.test/",
			"***://example.test/",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, changed := maskURI(tc.raw, []string{secret})
			if !changed || got != tc.want {
				t.Fatalf("maskURI:\n got  %q\n want %q\n changed=%v", got, tc.want, changed)
			}
			again, changedAgain := maskURI(got, []string{secret})
			if changedAgain || again != got {
				t.Fatalf("second maskURI changed masked URI: %q -> %q (changed=%v)", got, again, changedAgain)
			}
		})
	}

	// Lone '%' and truncated escapes without a secret must not panic and must
	// stay byte-for-byte untouched, including in a host.
	untouched := []string{
		"https://example.test/a%b",
		"https://example.test/a%",
		"https://example.test/a%2",
		"https://example.test/%zz#%",
		"https://example.test/p?x=%&y=red%40blue2%zz",
		"https://%zz.example.test/p",
		"https://user:red%40blue2%zz@app.test/p?q=%",
		"https://example.test/path?q=1",
	}
	for _, raw := range untouched {
		got, changed := maskURI(raw, []string{secret})
		if changed || got != raw {
			t.Fatalf("non-secret malformed URI changed:\n got  %q\n want %q\n changed=%v", got, raw, changed)
		}
	}

	// A regular safe URL stays byte-for-byte as well.
	safe := "https://user%40name:pass%2Bword@example.test/a%2Fb?note=hello+world&safe=red%40blue2&n=1e%2B22#f=red%2Fblue2"
	if got, changed := maskURI(safe, []string{secret, "red/blue1", "1e21"}); changed || got != safe {
		t.Fatalf("non-secret URL changed:\n got  %q\n want %q\n changed=%v", got, safe, changed)
	}
}
