package web

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"ssws.dev/soft/pkg/cigrant"
	"ssws.dev/soft/pkg/config"
	"ssws.dev/soft/pkg/db"
	"ssws.dev/soft/pkg/store"
)

const grantSHA = "0123456789abcdef0123456789abcdef01234567"

// statusLinks asks for a commit's statuses and returns the link of each
// context, or the HTTP status when the answer is not a status list.
func (f *sameAnswerFixture) statusLinks(t *testing.T, host, caller, repo string) (map[string]string, int) {
	t.Helper()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet,
		"/api/v1/repos/"+repo+"/statuses?sha="+grantSHA, nil)
	if host != "" {
		req.Host = host
	}
	if auth := f.callers[caller](repo); auth != "" {
		req.Header.Set("Authorization", auth)
	}
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		if strings.Contains(w.Body.String(), cigrant.Param+"=") {
			t.Fatalf("a %d answer carries a grant: %s", w.Code, w.Body.String())
		}
		return nil, w.Code
	}
	var body struct {
		Statuses []struct {
			Context   string `json:"context"`
			TargetURL string `json:"targetUrl"`
		} `json:"statuses"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	links := map[string]string{}
	for _, s := range body.Statuses {
		links[s.Context] = s.TargetURL
	}
	return links, w.Code
}

// A status link gets a run grant exactly when the caller may read the
// repository, an anonymous visitor may not, and the link points at the
// configured runner. The grant is for that repository and no other.
func TestStatusLinksCarryRunGrants(t *testing.T) {
	f := newSameAnswerFixture(t)
	cfg := config.FromContext(f.ctx)
	cfg.Statuses.RunnerURL = "https://ci.test"
	cfg.Statuses.GrantSecret = "shared"

	const (
		runnerLink  = "https://ci.test/runs/x/20260101-000000-0123456-0001"
		foreignLink = "https://elsewhere.test/builds/7"
		lookalike   = "https://ci.test.elsewhere.test/runs/x/1"
	)
	owner, err := f.be.User(f.ctx, "owner")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{hiddenName, "other/public"} {
		rp, err := f.be.Repository(f.ctx, name)
		if err != nil {
			t.Fatal(err)
		}
		for ctxName, link := range map[string]string{"runner": runnerLink, "foreign": foreignLink, "lookalike": lookalike} {
			if err := store.FromContext(f.ctx).SetCommitStatus(f.ctx, db.FromContext(f.ctx),
				rp.ID(), grantSHA, ctxName, "success", "", link, owner.ID()); err != nil {
				t.Fatal(err)
			}
		}
	}
	grantFor := func(link string) string {
		u, err := url.Parse(link)
		if err != nil {
			t.Fatal(err)
		}
		return u.Query().Get(cigrant.Param)
	}

	// The owner of the private repository: a grant on the runner's link only.
	for _, host := range []string{"", "tenant.test"} {
		links, code := f.statusLinks(t, host, "owner-token", hiddenName)
		if code != http.StatusOK {
			t.Fatalf("host %q: owner got %d", host, code)
		}
		g := grantFor(links["runner"])
		if _, ok := cigrant.Verify("shared", hiddenName, g, time.Now()); !ok {
			t.Fatalf("host %q: runner link has no valid grant: %s", host, links["runner"])
		}
		if _, ok := cigrant.Verify("shared", "other/public", g, time.Now()); ok {
			t.Fatalf("the grant also opens another repository")
		}
		if exp, _ := cigrant.Verify("shared", hiddenName, g, time.Now()); time.Until(exp) > cigrant.DefaultTTL {
			t.Fatalf("grant lasts until %s", exp)
		}
		if !strings.HasPrefix(links["runner"], runnerLink+"?") {
			t.Fatalf("runner link rewritten beyond its query: %s", links["runner"])
		}
		if links["foreign"] != foreignLink || links["lookalike"] != lookalike {
			t.Fatalf("a link that is not the runner's was changed: %v", links)
		}
	}

	// Callers who may not read it get no status list, and so no grant.
	for _, caller := range []string{"anonymous", "stranger-token", "bad-token"} {
		if _, code := f.statusLinks(t, "", caller, hiddenName); code != http.StatusNotFound {
			t.Fatalf("%s got %d for the private repository", caller, code)
		}
	}

	// A repository anyone can read gets a grant as well, for every caller:
	// a log source that cannot tell public from private may ask for one on
	// each request. It is a grant for that repository and no other.
	for _, caller := range []string{"anonymous", "stranger-token", "owner-token"} {
		links, code := f.statusLinks(t, "", caller, "other/public")
		if code != http.StatusOK {
			t.Fatalf("%s got %d for the public repository", caller, code)
		}
		u, err := url.Parse(links["runner"])
		if err != nil {
			t.Fatal(err)
		}
		g := u.Query().Get(cigrant.Param)
		if _, ok := cigrant.Verify("shared", "other/public", g, time.Now()); !ok {
			t.Fatalf("%s: public repository's link has no valid grant: %s", caller, links["runner"])
		}
		if _, ok := cigrant.Verify("shared", hiddenName, g, time.Now()); ok {
			t.Fatalf("%s: a public repository's grant opens the private one", caller)
		}
	}

	// Without a secret nothing is attached anywhere.
	cfg.Statuses.GrantSecret = ""
	if links, _ := f.statusLinks(t, "", "owner-token", hiddenName); links["runner"] != runnerLink {
		t.Fatalf("grant attached with no secret configured: %s", links["runner"])
	}
}
