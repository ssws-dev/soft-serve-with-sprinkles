package companion

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"ssws.dev/soft/pkg/cigrant"
)

// Previews and runs nobody asked for (an experiment, on top of CI for work
// in progress).
//
// A workflow that builds a site can upload it as the artifact "preview". The
// runner then says so in its report and serves the files, to whoever comes
// with a preview grant in the address. The service keeps the bare address
// with the result and, for people who may see the work, makes the address
// that opens: that one link is both the preview and what to send somebody.
//
// A repository can also have its changes run without anybody pressing a
// button, so that the preview follows the change. That is off until
// somebody who may push switches it on for the repository.

// previewTTL is how long a preview link works. It is made afresh for every
// answer, so the link somebody copies is good for this long from then.
const previewTTL = 24 * time.Hour

var previewPathRe = regexp.MustCompile(`/preview/([a-zA-Z0-9][a-zA-Z0-9._-]*/[a-zA-Z0-9][a-zA-Z0-9._-]*)$`)

// previewRun takes a runner's preview address apart: it has to be an http(s)
// address ending in /preview/<repo dir>/<run>, and the run is what a grant
// for it names.
func previewRun(base string) (runID string, ok bool) {
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return "", false
	}
	m := previewPathRe.FindStringSubmatch(u.Path)
	if m == nil {
		return "", false
	}
	return m[1], true
}

// previewLink makes the address that opens a preview, and says when it stops
// working. It gives "" when the service holds no grant secret: a bare
// address opens nothing, so there is nothing to hand out.
func (s *Service) previewLink(base string) (string, time.Time) {
	runID, ok := previewRun(base)
	if !ok || s.grantSecret == "" {
		return "", time.Time{}
	}
	exp := s.now().Add(previewTTL)
	return base + "/" + cigrant.Mint(s.grantSecret, cigrant.PreviewScope(runID), exp) + "/", exp
}

type autoSetting struct {
	On bool `json:"on"`
	// Since is when it was switched on: only versions of a change written
	// after that are run, so switching it on does not start a run for
	// everything that has been lying around.
	Since int64  `json:"since,omitempty"`
	By    string `json:"by,omitempty"`
}

type autoStore struct {
	mu   sync.Mutex
	path string
	m    map[string]autoSetting // by forge repo
}

func newAutoStore(stateDir string) *autoStore {
	a := &autoStore{path: filepath.Join(stateDir, "ci-auto.json"), m: map[string]autoSetting{}}
	if data, err := os.ReadFile(a.path); err == nil {
		if err := json.Unmarshal(data, &a.m); err != nil {
			log.Printf("ci: %s is unreadable, starting with nothing switched on: %v", a.path, err)
			a.m = map[string]autoSetting{}
		}
	}
	return a
}

func (a *autoStore) get(repo string) autoSetting {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.m[repo]
}

func (a *autoStore) on() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []string
	for repo, st := range a.m {
		if st.On {
			out = append(out, repo)
		}
	}
	sort.Strings(out)
	return out
}

func (a *autoStore) set(repo string, st autoSetting) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if st.On {
		a.m[repo] = st
	} else {
		delete(a.m, repo)
	}
	data, _ := json.MarshalIndent(a.m, "", "  ")
	tmp := a.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		log.Printf("ci: %v", err)
		return
	}
	if err := os.Rename(tmp, a.path); err != nil {
		log.Printf("ci: %v", err)
	}
}

// wipAuto answers POST …/wip/auto {"on": true|false}: switch running by
// itself on or off for a repository. The rule is the list's own.
func (s *Service) wipAuto(w http.ResponseWriter, r *http.Request, repo string) {
	if s.runner == "" || r.Method != http.MethodPost || !s.maySeeWip(r, repo) {
		notFound(w)
		return
	}
	var in struct {
		On *bool `json:"on"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&in); err != nil || in.On == nil {
		http.Error(w, `{"error":"the body must be {\"on\": true} or {\"on\": false}"}`, http.StatusBadRequest)
		return
	}
	if cur := s.auto.get(repo); cur.On != *in.On {
		auth := r.Header.Get("Authorization")
		user := s.whoami(strings.TrimPrefix(strings.TrimPrefix(auth, "Bearer "), "token "))
		s.auto.set(repo, autoSetting{On: *in.On, Since: s.now().Unix(), By: user})
		log.Printf("ci: %s: running changes by itself switched %s by %s", repo, map[bool]string{true: "on", false: "off"}[*in.On], user)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]bool{"auto": *in.On})
}

const (
	// autoQuietDefault is how long a change has to have been left alone
	// before it is run by itself.
	autoQuietDefault = time.Minute
	// autoRetry is how long a commit the runner could not be asked about
	// waits before it is tried again.
	autoRetry = 5 * time.Minute
	// AutoBy is who a run nobody asked for is put down to.
	AutoBy = "auto"
)

// autoRun starts a run for the newest change of each stack, in the
// repositories that have asked for it, once the change has a description,
// has been left alone for a while and has no run yet. One version is asked
// for once: a failure to reach the runner waits autoRetry.
func (s *Service) autoRun() {
	if s.runner == "" {
		return
	}
	now := s.now()
	for id, at := range s.tried {
		if now.Sub(at) > autoRetry {
			delete(s.tried, id)
		}
	}
	for _, repo := range s.auto.on() {
		since := s.auto.get(repo).Since
		s.mu.Lock()
		rs := s.repos[repo]
		var project string
		users := map[string]string{}
		if rs != nil {
			project = rs.Project
			for u, ur := range rs.Users {
				users[u] = ur.Repo
			}
		}
		s.mu.Unlock()
		if rs == nil {
			continue
		}
		runs := s.ci.of(repo)
		dir := s.mirror(repo)
		for _, u := range s.wipUsers(repo, project, users) {
			for _, st := range u.Stacks {
				c := st.Commits[0]
				if c.Subject == "" || c.Empty || c.Conflict || c.committed < since ||
					now.Sub(time.Unix(c.committed, 0)) < s.autoQuiet {
					continue
				}
				if _, ran := runs[c.ID]; ran {
					continue
				}
				if _, tried := s.tried[repo+"\n"+c.ID]; tried || !hasCommit(dir, c.ID) {
					continue
				}
				s.tried[repo+"\n"+c.ID] = now
				if _, code, msg := s.trigger(context.Background(), repo, c.ID, AutoBy); code != http.StatusAccepted {
					log.Printf("ci: %s %s was not run by itself: %s", repo, c.ID[:8], msg)
				} else {
					log.Printf("ci: %s %s (%s) is being run by itself", repo, c.ID[:8], u.User)
				}
			}
		}
	}
}
