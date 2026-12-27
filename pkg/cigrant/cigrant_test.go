package cigrant

import (
	"net/url"
	"strings"
	"testing"
	"time"

	"pgregory.net/rapid"
)

var now = time.Unix(1_800_000_000, 0)

func TestGrantRoundTrip(t *testing.T) {
	g := Mint("s3cret", "team/app", now.Add(time.Hour))
	exp, ok := Verify("s3cret", "team/app", g, now)
	if !ok || !exp.Equal(now.Add(time.Hour)) {
		t.Fatalf("Verify = %v, %v", exp, ok)
	}
}

func TestGrantIsRefused(t *testing.T) {
	good := Mint("s3cret", "team/app", now.Add(time.Hour))
	expStr, sum, _ := strings.Cut(good, ".")
	later := Mint("s3cret", "team/app", now.Add(2*time.Hour))
	laterExp, _, _ := strings.Cut(later, ".")

	for name, c := range map[string]struct{ secret, repo, grant string }{
		"another repository":      {"s3cret", "team/other", good},
		"a prefix of the name":    {"s3cret", "team/ap", good},
		"another secret":          {"other", "team/app", good},
		"no secret configured":    {"", "team/app", good},
		"empty grant":             {"s3cret", "team/app", ""},
		"no separator":            {"s3cret", "team/app", expStr + sum},
		"expiry pushed out":       {"s3cret", "team/app", laterExp + "." + sum},
		"signature truncated":     {"s3cret", "team/app", expStr + "." + sum[:len(sum)-2]},
		"signature in upper case": {"s3cret", "team/app", expStr + "." + strings.ToUpper(sum)},
		"expired":                 {"s3cret", "team/app", Mint("s3cret", "team/app", now.Add(-time.Second))},
		"expires this second":     {"s3cret", "team/app", Mint("s3cret", "team/app", now)},
		"non-numeric expiry":      {"s3cret", "team/app", "soon." + sum},
	} {
		if _, ok := Verify(c.secret, c.repo, c.grant, now); ok {
			t.Errorf("%s: accepted", name)
		}
	}
	if Mint("", "team/app", now.Add(time.Hour)) != "" {
		t.Error("minted a grant without a secret")
	}
}

// A grant opens exactly the repository it was minted for, until it expires.
func TestGrantOpensOnlyItsRepository(t *testing.T) {
	name := rapid.StringMatching(`[a-z0-9._/\n-]{1,12}`)
	rapid.Check(t, func(t *rapid.T) {
		secret := rapid.StringMatching(`[a-z0-9]{1,16}`).Draw(t, "secret")
		repo, other := name.Draw(t, "repo"), name.Draw(t, "other")
		ttl := time.Duration(rapid.IntRange(-3600, 3600).Draw(t, "ttl")) * time.Second
		g := Mint(secret, repo, now.Add(ttl))

		if _, ok := Verify(secret, repo, g, now); ok != (ttl > 0) {
			t.Fatalf("own repository, ttl %s: ok=%v", ttl, ok)
		}
		if _, ok := Verify(secret, other, g, now); ok && other != repo {
			t.Fatalf("grant for %q opened %q", repo, other)
		}
		if _, ok := Verify(secret+"x", repo, g, now); ok {
			t.Fatalf("grant verified under another secret")
		}
	})
}

func TestUnder(t *testing.T) {
	for _, c := range []struct {
		target, base string
		want         bool
	}{
		{"https://ci.example/runs/a/b", "https://ci.example", true},
		{"https://ci.example/runs/a/b", "https://ci.example/", true},
		{"https://CI.example/runs/a/b?raw=1", "https://ci.example", true},
		{"https://ci.example/ci/runs/a/b", "https://ci.example/ci", true},
		{"https://ci.example/ci", "https://ci.example/ci", true},
		{"https://ci.example/cix/runs", "https://ci.example/ci", false},
		{"http://ci.example/runs/a/b", "https://ci.example", false},
		{"https://ci.example.evil.test/runs/a/b", "https://ci.example", false},
		{"https://ci.example@evil.test/runs/a/b", "https://ci.example", false},
		{"https://user@ci.example/runs/a/b", "https://ci.example", false},
		{"https://ci.example:8443/runs/a/b", "https://ci.example", false},
		{"https://evil.test/?u=https://ci.example/runs", "https://ci.example", false},
		{"https://ci.example/runs/a/b", "", false},
		{"https://ci.example/runs/a/b", "not a url", false},
		{"://bad", "https://ci.example", false},
	} {
		if got := Under(c.target, c.base); got != c.want {
			t.Errorf("Under(%q, %q) = %v, want %v", c.target, c.base, got, c.want)
		}
	}
}

func TestAddToURL(t *testing.T) {
	exp := now.Add(time.Hour)
	got := AddToURL("https://ci.example/runs/a/b?raw=1", "https://ci.example", "s3cret", "team/app", exp)
	u, err := url.Parse(got)
	if err != nil {
		t.Fatal(err)
	}
	if u.Query().Get("raw") != "1" {
		t.Errorf("existing query lost: %s", got)
	}
	if _, ok := Verify("s3cret", "team/app", u.Query().Get(Param), now); !ok {
		t.Errorf("attached grant does not verify: %s", got)
	}

	for name, c := range map[string][3]string{
		"elsewhere":  {"https://evil.test/runs/a/b", "https://ci.example", "s3cret"},
		"no secret":  {"https://ci.example/runs/a/b", "https://ci.example", ""},
		"no runner":  {"https://ci.example/runs/a/b", "", "s3cret"},
		"empty link": {"", "https://ci.example", "s3cret"},
	} {
		if got := AddToURL(c[0], c[1], c[2], "team/app", exp); got != c[0] {
			t.Errorf("%s: link changed to %s", name, got)
		}
	}
}

// A preview grant names something no repository and no work-in-progress
// scope can be called, so neither kind of grant opens a preview.
func TestPreviewScopeIsItsOwnName(t *testing.T) {
	run := "team__site/20261227-000000-aaaaaaaa-0001"
	scope := PreviewScope(run)
	if scope == run || !strings.Contains(scope, "#") || scope == WipScope(run) {
		t.Fatalf("scope %q", scope)
	}
	now := time.Unix(1_700_000_000, 0)
	g := Mint("s", scope, now.Add(time.Hour))
	for _, other := range []string{run, WipScope(run), PreviewScope(run + "x"), "team/site"} {
		if _, ok := Verify("s", other, g, now); ok {
			t.Errorf("a preview grant verifies for %q", other)
		}
	}
	if _, ok := Verify("s", scope, g, now); !ok {
		t.Error("a preview grant does not verify for its own scope")
	}
}
