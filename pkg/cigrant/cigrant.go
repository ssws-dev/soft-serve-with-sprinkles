// Package cigrant mints and verifies run grants: short-lived proofs, issued
// by the forge, that their bearer may read one repository's CI runs.
//
// The forge and the runner share a secret. When the forge hands a commit
// status to a caller who may read the repository, it appends a grant to the
// status link; the runner verifies the grant instead of ever seeing the
// caller's own credentials. A grant names one repository and an expiry and
// nothing else, so it is useless for any other repository and for anything
// but reading runs.
package cigrant

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Param is the query parameter a grant travels in.
const Param = "grant"

// DefaultTTL is how long a freshly minted grant lasts.
const DefaultTTL = time.Hour

func mac(secret, repo string, exp int64) string {
	h := hmac.New(sha256.New, []byte(secret))
	// The repository name is length-prefixed so no name can be read as the
	// tail of another message.
	h.Write([]byte("sprinkle-run-grant/v1\n" + strconv.Itoa(len(repo)) + "\n" + repo + "\n" + strconv.FormatInt(exp, 10)))
	return hex.EncodeToString(h.Sum(nil))
}

// WipScope is the name grants carry for the runs of a repository's changes in
// progress: work that is on no branch, which only people who may push to
// the repository see. A grant for the repository itself, which every reader
// can get, does not open those runs. No repository has a "#" in its name.
func WipScope(repo string) string {
	return repo + "#wip"
}

// PreviewScope is the name grants carry for the preview of one run: the site
// its workflows built, which the runner serves as pages. Such a grant opens
// that preview and nothing else, so it can be sent to somebody who has no
// account on the forge. runID is the runner's "<repo dir>/<run>".
func PreviewScope(runID string) string {
	return runID + "#preview"
}

// Mint returns a grant for repo that expires at exp. It returns "" when no
// secret is configured, which is how grants are switched off.
func Mint(secret, repo string, exp time.Time) string {
	if secret == "" || repo == "" {
		return ""
	}
	return strconv.FormatInt(exp.Unix(), 10) + "." + mac(secret, repo, exp.Unix())
}

// Verify reports whether grant is a genuine, unexpired grant for repo, and
// when it expires.
func Verify(secret, repo, grant string, now time.Time) (time.Time, bool) {
	if secret == "" || repo == "" {
		return time.Time{}, false
	}
	expStr, sum, ok := strings.Cut(grant, ".")
	if !ok {
		return time.Time{}, false
	}
	exp, err := strconv.ParseInt(expStr, 10, 64)
	if err != nil || exp <= now.Unix() {
		return time.Time{}, false
	}
	if !hmac.Equal([]byte(sum), []byte(mac(secret, repo, exp))) {
		return time.Time{}, false
	}
	return time.Unix(exp, 0), true
}

// Under reports whether target is a URL at or below base: same scheme and
// host, and a path inside base's. Grants are only ever attached to links
// that point at the configured runner, so they are not handed to whatever
// address a status happens to carry.
func Under(target, base string) bool {
	if base == "" {
		return false
	}
	t, err := url.Parse(target)
	if err != nil {
		return false
	}
	b, err := url.Parse(base)
	if err != nil || b.Host == "" {
		return false
	}
	if !strings.EqualFold(t.Scheme, b.Scheme) || !strings.EqualFold(t.Host, b.Host) || t.User != nil {
		return false
	}
	bp := strings.TrimSuffix(b.Path, "/")
	return t.Path == bp || strings.HasPrefix(t.Path, bp+"/")
}

// AddToURL returns target with a grant for repo attached, or target
// unchanged when it does not point at the runner or no secret is set.
func AddToURL(target, runnerURL, secret, repo string, exp time.Time) string {
	g := Mint(secret, repo, exp)
	if g == "" || !Under(target, runnerURL) {
		return target
	}
	u, err := url.Parse(target)
	if err != nil {
		return target
	}
	q := u.Query()
	q.Set(Param, g)
	u.RawQuery = q.Encode()
	return u.String()
}
