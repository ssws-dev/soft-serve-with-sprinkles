// Package gitappraise reads git-appraise code reviews
// (https://github.com/google/git-appraise) straight out of a repository's
// refs/notes/devtools/* — read-only, via the git-appraise library, which
// shells out to git and never writes (no lock files, no local state). It is
// shaped after pkg/gitbug and shared by the web API.
//
// Reads are served from a per-repository in-memory cache invalidated
// whenever the review notes refs change, so a request after a push sees the
// new data.
package gitappraise

import (
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/git-appraise/repository"
	"github.com/google/git-appraise/review"
)

// The notes refs git-appraise stores review data under.
const (
	ReviewsRef = "refs/notes/devtools/reviews"
	DiscussRef = "refs/notes/devtools/discuss"
)

// Comment is one message in a review thread, oldest first, flattened
// depth-first: replies carry a larger Depth than their parent.
type Comment struct {
	Author    string    `json:"author"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"createdAt"`
	Depth     int       `json:"depth"`
	// Location is "path" or "path:line" for comments left on a specific
	// place in the diff; empty for review-wide comments.
	Location string `json:"location,omitempty"`
	Resolved *bool  `json:"resolved,omitempty"`
}

// Review is a fully-read git-appraise review. List views should omit
// Comments.
type Review struct {
	Revision     string    `json:"revision"` // the reviewed commit
	ShortRev     string    `json:"shortRevision"`
	Summary      string    `json:"summary"` // first line of the request description
	Description  string    `json:"description"`
	Requester    string    `json:"requester"`
	Reviewers    []string  `json:"reviewers,omitempty"`
	ReviewRef    string    `json:"reviewRef"`
	TargetRef    string    `json:"targetRef"`
	State        string    `json:"state"`   // "open" or "submitted"
	Verdict      string    `json:"verdict"` // "approved", "rejected", or ""
	CreatedAt    time.Time `json:"createdAt"`
	CommentCount int       `json:"commentCount"`
	Comments     []Comment `json:"comments,omitempty"`
}

var (
	cacheMu sync.Mutex
	cache   = map[string]*repoCache{}

	// fullReads counts cache-miss reads of whole repositories, so tests can
	// assert that unchanged repos are served from cache.
	fullReads int
)

type repoCache struct {
	mu      sync.Mutex
	loaded  bool
	key     string // fingerprint of the review notes refs at last read
	reviews []Review
}

// Reviews returns every review in the repository at path (a bare repo dir),
// newest-requested first. A repository with no git-appraise data yields an
// empty slice, not an error.
func Reviews(path string) ([]Review, error) {
	rc := cacheFor(path)
	rc.mu.Lock()
	defer rc.mu.Unlock()

	repo, err := repository.NewGitRepo(path)
	if err != nil {
		return nil, fmt.Errorf("gitappraise: open %s: %w", path, err)
	}

	key, err := fingerprint(repo)
	if err != nil {
		return nil, fmt.Errorf("gitappraise: fingerprint %s: %w", path, err)
	}
	if rc.loaded && rc.key == key {
		return rc.reviews, nil
	}

	reviews := readAll(repo)
	rc.loaded = true
	rc.key = key
	rc.reviews = reviews
	return reviews, nil
}

// Get returns the review matching revision — the full reviewed-commit SHA or
// a unique prefix of it. ok is false when nothing (or more than one prefix
// candidate) matches.
func Get(path, revision string) (Review, bool, error) {
	reviews, err := Reviews(path)
	if err != nil {
		return Review{}, false, err
	}
	var found *Review
	for i := range reviews {
		if reviews[i].Revision == revision {
			return reviews[i], true, nil
		}
		if strings.HasPrefix(reviews[i].Revision, revision) {
			if found != nil {
				return Review{}, false, nil // ambiguous prefix
			}
			found = &reviews[i]
		}
	}
	if found == nil {
		return Review{}, false, nil
	}
	return *found, true, nil
}

func cacheFor(path string) *repoCache {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	rc, ok := cache[path]
	if !ok {
		rc = &repoCache{}
		cache[path] = rc
	}
	return rc
}

// fingerprint captures the state of the review notes refs so any push that
// adds a review or comment changes the key. Missing refs hash as empty.
func fingerprint(repo *repository.GitRepo) (string, error) {
	var b strings.Builder
	for _, ref := range []string{ReviewsRef, DiscussRef} {
		has, err := repo.HasRef(ref)
		if err != nil {
			return "", err
		}
		b.WriteString(ref)
		b.WriteByte(' ')
		if has {
			hash, err := repo.GetCommitHash(ref)
			if err != nil {
				return "", err
			}
			b.WriteString(hash)
		}
		b.WriteByte('\n')
	}
	return b.String(), nil
}

func readAll(repo *repository.GitRepo) []Review {
	fullReads++
	// ListAll returns newest-requested first already.
	sums := review.ListAll(repo)
	reviews := make([]Review, 0, len(sums))
	for _, s := range sums {
		reviews = append(reviews, toReview(s))
	}
	return reviews
}

func toReview(s review.Summary) Review {
	r := Review{
		Revision:    s.Revision,
		ShortRev:    shortRev(s.Revision),
		Summary:     firstLine(s.Request.Description),
		Description: s.Request.Description,
		Requester:   s.Request.Requester,
		Reviewers:   s.Request.Reviewers,
		ReviewRef:   s.Request.ReviewRef,
		TargetRef:   s.Request.TargetRef,
		State:       "open",
		CreatedAt:   parseTimestamp(s.Request.Timestamp),
	}
	if s.Submitted {
		r.State = "submitted"
	}
	if s.Resolved != nil {
		if *s.Resolved {
			r.Verdict = "approved"
		} else {
			r.Verdict = "rejected"
		}
	}
	r.Comments = flattenThreads(s.Comments, 0)
	r.CommentCount = len(r.Comments)
	return r
}

func flattenThreads(threads []review.CommentThread, depth int) []Comment {
	out := []Comment{}
	for _, th := range threads {
		c := Comment{
			Author:    th.Comment.Author,
			Body:      th.Comment.Description,
			CreatedAt: parseTimestamp(th.Comment.Timestamp),
			Depth:     depth,
			Resolved:  th.Comment.Resolved,
		}
		if loc := th.Comment.Location; loc != nil && loc.Path != "" {
			c.Location = loc.Path
			if loc.Range != nil && loc.Range.StartLine > 0 {
				c.Location = fmt.Sprintf("%s:%d", loc.Path, loc.Range.StartLine)
			}
		}
		out = append(out, c)
		out = append(out, flattenThreads(th.Children, depth+1)...)
	}
	return out
}

// parseTimestamp reads git-appraise's stringified unix-seconds timestamps;
// the zero time stands in for anything unparsable.
func parseTimestamp(ts string) time.Time {
	n, err := strconv.ParseInt(ts, 10, 64)
	if err != nil || n <= 0 {
		return time.Time{}
	}
	return time.Unix(n, 0).UTC()
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return strings.TrimSpace(s[:i])
	}
	return strings.TrimSpace(s)
}

func shortRev(rev string) string {
	if len(rev) > 12 {
		return rev[:12]
	}
	return rev
}
