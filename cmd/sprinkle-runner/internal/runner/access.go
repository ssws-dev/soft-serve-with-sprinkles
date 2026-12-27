package runner

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"ssws.dev/soft/pkg/cigrant"
)

// Access decides who may see a repository's runs. The runner holds logs and
// artifacts of private repositories, so by default a run is shown only to a
// visitor the forge vouches for:
//
//   - a repository anyone can read on the forge is shown to anyone. The
//     runner finds out by asking the forge, with no credentials, whether the
//     repository exists;
//   - otherwise the visitor needs a run grant (package cigrant): the forge
//     attaches one to the status links it hands to people who may read the
//     repository. The first visit turns it into a cookie for that
//     repository; the visitor's own forge credentials never reach the
//     runner.
//
// A visitor with neither gets the answer an unknown run gets. The zero value
// shows nothing; Public switches the checks off.
type Access struct {
	// Public shows every run to everyone: the behaviour before access
	// checks existed, for a runner whose listener is itself private.
	Public bool
	// Secret is the grant secret shared with the forge
	// (statuses.grant_secret). Empty: no grant verifies, so only
	// repositories anyone can read are shown.
	Secret string
	// ForgeURL is the forge's base URL, asked anonymously which repositories
	// anyone can read. Empty: none are.
	ForgeURL string
	// SecureCookies marks the grant cookie Secure; set it when visitors
	// reach the runner over https.
	SecureCookies bool
	// Client makes the forge requests; nil uses a client with a short
	// timeout that does not follow redirects.
	Client *http.Client
	// Now is the clock; nil uses time.Now.
	Now func() time.Time

	mu     sync.Mutex
	public map[string]publicAnswer
}

type publicAnswer struct {
	public bool
	until  time.Time
}

// publicTTL is how long the forge's answer about a repository is reused. It
// bounds how long runs stay visible after a repository is made private.
const publicTTL = time.Minute

var forgeClient = &http.Client{
	Timeout: 5 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

func (a *Access) now() time.Time {
	if a != nil && a.Now != nil {
		return a.Now()
	}
	return time.Now()
}

func cookieName(repo string) string {
	sum := sha256.Sum256([]byte(repo))
	return "sprinkle_run_" + hex.EncodeToString(sum[:8])
}

// anyoneCanRead asks the forge whether repo is readable with no credentials.
// Anything but a clean 200 counts as no; a failed request is not remembered.
func (a *Access) anyoneCanRead(ctx context.Context, repo string) bool {
	// A work-in-progress scope is not a repository: nobody reads it
	// without a grant.
	if a.ForgeURL == "" || strings.Contains(repo, "#") {
		return false
	}
	now := a.now()
	a.mu.Lock()
	ans, ok := a.public[repo]
	a.mu.Unlock()
	if ok && now.Before(ans.until) {
		return ans.public
	}

	segs := strings.Split(repo, "/")
	for i, seg := range segs {
		segs[i] = url.PathEscape(seg)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		strings.TrimSuffix(a.ForgeURL, "/")+"/api/v1/repos/"+strings.Join(segs, "/"), nil)
	if err != nil {
		return false
	}
	req.Header.Set("Accept", "application/json")
	client := a.Client
	if client == nil {
		client = forgeClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	resp.Body.Close() //nolint:errcheck,gosec
	public := resp.StatusCode == http.StatusOK

	a.mu.Lock()
	if a.public == nil {
		a.public = make(map[string]publicAnswer)
	}
	a.public[repo] = publicAnswer{public: public, until: now.Add(publicTTL)}
	a.mu.Unlock()
	return public
}

// Allowed reports whether the request may see repo's runs, without changing
// anything: a grant cookie, a grant in the query, or a repository anyone can
// read.
func (a *Access) Allowed(r *http.Request, repo string) bool {
	if a == nil {
		return false
	}
	if a.Public {
		return true
	}
	now := a.now()
	if c, err := r.Cookie(cookieName(repo)); err == nil {
		if _, ok := cigrant.Verify(a.Secret, repo, c.Value, now); ok {
			return true
		}
	}
	if g := r.URL.Query().Get(cigrant.Param); g != "" {
		if _, ok := cigrant.Verify(a.Secret, repo, g, now); ok {
			return true
		}
	}
	return a.anyoneCanRead(r.Context(), repo)
}

// Admit is Allowed for a page request. When the request carries a valid
// grant in its query, the grant is kept as a cookie for the repository; with
// redirect set the visitor is then sent to the same address without it, so
// the grant does not stay in the address bar or get copied along with the
// link. done is true when a response (that redirect) has been written.
func (a *Access) Admit(w http.ResponseWriter, r *http.Request, repo string, redirect bool) (ok, done bool) {
	if !a.Allowed(r, repo) {
		return false, false
	}
	if a.Public {
		return true, false
	}
	q := r.URL.Query()
	g := q.Get(cigrant.Param)
	if g == "" {
		return true, false
	}
	// The address carried a grant: keep it out of any Referer header.
	w.Header().Set("Referrer-Policy", "no-referrer")
	exp, valid := cigrant.Verify(a.Secret, repo, g, a.now())
	if valid {
		http.SetCookie(w, &http.Cookie{
			Name:     cookieName(repo),
			Value:    g,
			Path:     "/runs",
			Expires:  exp,
			HttpOnly: true,
			Secure:   a.SecureCookies,
			SameSite: http.SameSiteLaxMode,
		})
	}
	if !redirect {
		return true, false
	}
	q.Del(cigrant.Param)
	clean := *r.URL
	clean.RawQuery = q.Encode()
	http.Redirect(w, r, clean.RequestURI(), http.StatusSeeOther)
	return true, true
}
