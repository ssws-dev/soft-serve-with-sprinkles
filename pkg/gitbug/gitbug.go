// Package gitbug reads git-bug issues (https://github.com/git-bug/git-bug)
// straight out of a repository's refs/bugs/* — read-only, no worktree, and
// none of git-bug's RepoCache layer (so no lock files and no contention
// between concurrent readers). It is shared by the web API and the TUI.
//
// Reads are served from a per-repository in-memory cache invalidated whenever
// the repo's bug refs change, so a request after a push sees the new data.
// Note that git-bug lazily creates lamport clock files under
// <repo>/git-bug/clocks/ on first read; the repository directory must be
// writable.
package gitbug

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/git-bug/git-bug/entities/bug"
	"github.com/git-bug/git-bug/repository"
)

// namespace is where git-bug keeps its local storage inside the git dir —
// the same value the git-bug CLI uses, so server and clients interoperate.
const namespace = "git-bug"

const bugsRefPrefix = "refs/bugs/"

// Comment is one message in an issue thread, oldest first. The issue
// description is the first comment, mirroring git-bug's own model.
type Comment struct {
	Author    string    `json:"author"`
	Body      string    `json:"body"`
	CreatedAt time.Time `json:"createdAt"`
	Edited    bool      `json:"edited"`
}

// Issue is a fully-read git-bug bug. List views should omit Comments.
type Issue struct {
	ID           string    `json:"id"`
	ShortID      string    `json:"shortId"`
	Title        string    `json:"title"`
	State        string    `json:"state"` // "open" or "closed"
	Author       string    `json:"author"`
	Labels       []string  `json:"labels"`
	CreatedAt    time.Time `json:"createdAt"`
	LastEditedAt time.Time `json:"lastEdited"`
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
	mu     sync.Mutex
	loaded bool
	key    string // fingerprint of refs/bugs/* at last read
	issues []Issue
}

// Issues returns every issue in the repository at path (a bare repo dir),
// newest-created first. A repository with no git-bug data yields an empty
// slice, not an error.
func Issues(path string) ([]Issue, error) {
	rc := cacheFor(path)
	rc.mu.Lock()
	defer rc.mu.Unlock()

	repo, err := repository.OpenGoGitRepo(path, namespace, nil)
	if err != nil {
		return nil, fmt.Errorf("gitbug: open %s: %w", path, err)
	}
	defer repo.Close() //nolint:errcheck

	key, err := fingerprint(repo)
	if err != nil {
		return nil, fmt.Errorf("gitbug: list bug refs in %s: %w", path, err)
	}
	if rc.loaded && rc.key == key {
		return rc.issues, nil
	}

	issues, err := readAll(repo)
	if err != nil {
		return nil, fmt.Errorf("gitbug: read bugs in %s: %w", path, err)
	}
	rc.loaded = true
	rc.key = key
	rc.issues = issues
	return issues, nil
}

// Get returns the issue matching id — the full entity id or a unique prefix
// of it. ok is false when nothing (or more than one prefix candidate) matches.
func Get(path, id string) (Issue, bool, error) {
	issues, err := Issues(path)
	if err != nil {
		return Issue{}, false, err
	}
	var found *Issue
	for i := range issues {
		if issues[i].ID == id {
			return issues[i], true, nil
		}
		if strings.HasPrefix(issues[i].ID, id) {
			if found != nil {
				return Issue{}, false, nil // ambiguous prefix
			}
			found = &issues[i]
		}
	}
	if found == nil {
		return Issue{}, false, nil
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

// fingerprint captures the state of every bug ref so any push that creates,
// updates, or deletes a bug changes the key.
func fingerprint(repo *repository.GoGitRepo) (string, error) {
	names, err := repo.ListRefs(bugsRefPrefix)
	if err != nil {
		return "", err
	}
	sort.Strings(names)
	var b strings.Builder
	for _, name := range names {
		hash, err := repo.ResolveRef(name)
		if err != nil {
			return "", err
		}
		b.WriteString(name)
		b.WriteByte(' ')
		b.WriteString(string(hash))
		b.WriteByte('\n')
	}
	return b.String(), nil
}

func readAll(repo *repository.GoGitRepo) ([]Issue, error) {
	fullReads++
	issues := []Issue{}
	for streamed := range bug.ReadAll(repo) {
		if streamed.Err != nil {
			return nil, streamed.Err
		}
		issues = append(issues, toIssue(streamed.Entity.Compile()))
	}
	sort.Slice(issues, func(i, j int) bool {
		if !issues[i].CreatedAt.Equal(issues[j].CreatedAt) {
			return issues[i].CreatedAt.After(issues[j].CreatedAt)
		}
		return issues[i].ID < issues[j].ID
	})
	return issues, nil
}

func toIssue(snap *bug.Snapshot) Issue {
	labels := make([]string, 0, len(snap.Labels))
	for _, l := range snap.Labels {
		labels = append(labels, l.String())
	}
	comments := []Comment{}
	for _, item := range snap.Timeline {
		// Both the bug description (CreateTimelineItem) and follow-up
		// comments (AddCommentTimelineItem) embed CommentTimelineItem.
		var c *bug.CommentTimelineItem
		switch it := item.(type) {
		case *bug.CreateTimelineItem:
			c = &it.CommentTimelineItem
		case *bug.AddCommentTimelineItem:
			c = &it.CommentTimelineItem
		default:
			continue
		}
		comments = append(comments, Comment{
			Author:    c.Author.DisplayName(),
			Body:      c.Message,
			CreatedAt: c.CreatedAt.Time(),
			Edited:    c.Edited(),
		})
	}
	return Issue{
		ID:           snap.Id().String(),
		ShortID:      snap.Id().Human(),
		Title:        snap.Title,
		State:        snap.Status.String(),
		Author:       snap.Author.DisplayName(),
		Labels:       labels,
		CreatedAt:    snap.CreateTime,
		LastEditedAt: snap.EditTime(),
		CommentCount: len(comments),
		Comments:     comments,
	}
}
