package companion

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/http/httputil"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"time"

	"ssws.dev/soft/cmd/sprinkle-jj/internal/pb"
)

type userRepo struct {
	Repo    string `json:"repo"`
	LastOp  string `json:"last_op"`  // operation head last bridged to Git
	LastGit string `json:"last_git"` // forge branches last imported
	// Synced is each forge branch as this repository last agreed with it. A
	// bookmark still at that commit was not moved by the user, so it is
	// never pushed: that is what keeps a branch deleted on the forge from
	// being pushed back out of somebody's stale bookmark.
	Synced map[string]string `json:"synced"`
	fails  int
}

type repoState struct {
	Project string               `json:"project"`
	Users   map[string]*userRepo `json:"users"`
}

type Service struct {
	forge, forgeToken    string
	upstream, upToken    string
	stateDir, jj, public string
	client               *http.Client

	mu    sync.Mutex // state
	repos map[string]*repoState

	work sync.Mutex // mirrors and jj-server writes: one at a time

	cacheMu sync.Mutex
	cache   map[string]cached

	// tokens holds each user's own forge token, as last seen on one of their
	// calls, in memory only. Their bookmarks are pushed with it, so the forge
	// applies that user's permissions and branch rules, not the service's.
	tokenMu sync.Mutex
	tokens  map[string]string
	waiting map[string]bool // only touched by the sync loop

	be  pb.BackendServiceClient
	ops pb.OpStoreServiceClient
	ctx context.Context

	// importer replaces the jj binary's Git import; tests set it.
	importer func(repo, project, jjRepo string) error

	// runner is the sprinkle-runner that runs changes in progress, with its
	// trigger secret; empty means there is none. ci keeps what it reports.
	runner, runnerSecret string
	ci                   *ciStore
	// grantSecret is the secret the runner checks run grants with. With it,
	// the link to a run in the work-in-progress list opens the run page.
	grantSecret string
	// auto is which repositories run their changes in progress without
	// being asked, and tried when each commit was last asked for that way.
	auto  *autoStore
	tried map[string]time.Time // only touched by the sync loop
	// now is the clock, and autoQuiet how long a change has to have been
	// left alone before it is run by itself; tests set both.
	now       func() time.Time
	autoQuiet time.Duration
	proxy     *httputil.ReverseProxy
}

type cached struct {
	val string
	exp time.Time
}

var repoNameRe = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]*(/[A-Za-z0-9_][A-Za-z0-9._-]*)*$`)

func (s *Service) load() error {
	s.repos = map[string]*repoState{}
	data, err := os.ReadFile(filepath.Join(s.stateDir, "state.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(data, &s.repos)
}

// save is called with s.mu held.
func (s *Service) save() {
	data, _ := json.MarshalIndent(s.repos, "", "  ")
	tmp := filepath.Join(s.stateDir, "state.json.tmp")
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		log.Printf("state: %v", err)
		return
	}
	if err := os.Rename(tmp, filepath.Join(s.stateDir, "state.json")); err != nil {
		log.Printf("state: %v", err)
	}
}
