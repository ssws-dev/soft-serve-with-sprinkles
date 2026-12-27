package companion

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"ssws.dev/soft/pkg/cigrant"
)

// CI for work in progress (an experiment). A change that is on no branch is
// not in the forge's repository, so the forge can neither hand it to a
// runner nor keep a status for it. The service does both: it triggers a
// sprinkle-runner, serves the commit to it as a Git bundle, and keeps the
// result the runner reports, which the work-in-progress list then carries.
//
// Everything here follows the rule of the list itself: the caller holds a
// forge token that may push to the repository. The runner qualifies with the
// token it posts statuses to the forge with.

// TriggerSecretHeader is the header sprinkle-runner reads its trigger
// secret from.
const TriggerSecretHeader = "X-Runner-Secret"

type ciStatus struct {
	State       string `json:"state"` // pending, success, failure or error
	Description string `json:"description,omitempty"`
	TargetURL   string `json:"target_url,omitempty"`
	UpdatedAt   int64  `json:"updated_at"`   // seconds since the epoch
	By          string `json:"by,omitempty"` // who asked for the run; "auto" for a run nobody asked for
	// ChangeID is the change the commit was a version of. A rewritten
	// change is a new commit: this is what ties its earlier runs to it.
	ChangeID string `json:"change_id,omitempty"`
	// Preview is where the runner serves the site this run built, if it
	// built one: an address that opens only with a preview grant after it.
	// It is kept bare and never sent out as it is (see preview.go).
	Preview string `json:"preview,omitempty"`
	// Commit is set, in an answer only, on a result shown for a later
	// version of the change than the one that was run.
	Commit string `json:"commit,omitempty"`
}

// ciKeep is how many results are kept for one forge repository.
const ciKeep = 200

// ciPendingFor is how long a pending run stands in the way of another
// request for the same commit. A runner that died leaves "pending" behind.
const ciPendingFor = 30 * time.Minute

type ciStore struct {
	mu   sync.Mutex
	path string
	m    map[string]map[string]ciStatus // forge repo, then commit
}

func newCIStore(stateDir string) *ciStore {
	c := &ciStore{path: filepath.Join(stateDir, "ci.json"), m: map[string]map[string]ciStatus{}}
	if data, err := os.ReadFile(c.path); err == nil {
		if err := json.Unmarshal(data, &c.m); err != nil {
			log.Printf("ci: %s is unreadable, starting empty: %v", c.path, err)
			c.m = map[string]map[string]ciStatus{}
		}
	}
	return c
}

func (c *ciStore) get(repo, id string) (ciStatus, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	st, ok := c.m[repo][id]
	return st, ok
}

func (c *ciStore) of(repo string) map[string]ciStatus {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make(map[string]ciStatus, len(c.m[repo]))
	for id, st := range c.m[repo] {
		out[id] = st
	}
	return out
}

func (c *ciStore) put(repo, id string, st ciStatus) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m[repo] == nil {
		c.m[repo] = map[string]ciStatus{}
	}
	if old, ok := c.m[repo][id]; ok {
		if st.By == "" {
			st.By = old.By
		}
		if st.ChangeID == "" {
			st.ChangeID = old.ChangeID
		}
	}
	c.m[repo][id] = st
	if len(c.m[repo]) > ciKeep {
		ids := make([]string, 0, len(c.m[repo]))
		for id := range c.m[repo] {
			ids = append(ids, id)
		}
		sort.Slice(ids, func(i, j int) bool { return c.m[repo][ids[i]].UpdatedAt < c.m[repo][ids[j]].UpdatedAt })
		for _, id := range ids[:len(ids)-ciKeep] {
			delete(c.m[repo], id)
		}
	}
	data, _ := json.MarshalIndent(c.m, "", "  ")
	tmp := c.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		log.Printf("ci: %v", err)
		return
	}
	if err := os.Rename(tmp, c.path); err != nil {
		log.Printf("ci: %v", err)
	}
}

// withGrant adds a run grant for repo's work in progress to a run link. The
// caller has already been allowed to see that work. The grant lasts an hour
// and opens nothing but the runs of this repository's changes in progress.
func (s *Service) withGrant(target, repo string) string {
	if target == "" || s.grantSecret == "" {
		return target
	}
	u, err := url.Parse(target)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return target
	}
	q := u.Query()
	q.Set(cigrant.Param, cigrant.Mint(s.grantSecret, cigrant.WipScope(repo), time.Now().Add(cigrant.DefaultTTL)))
	u.RawQuery = q.Encode()
	return u.String()
}

var wipAutoPathRe = regexp.MustCompile(`^/jj/v1/repos/(.+)/wip/auto$`)

var wipCIPathRe = regexp.MustCompile(`^/jj/v1/repos/(.+)/wip/([0-9a-f]{40})/(ci|bundle|status)$`)

var ciStates = map[string]bool{"pending": true, "success": true, "failure": true, "error": true}

func notFound(w http.ResponseWriter) {
	http.Error(w, `{"error":"not found"}`, http.StatusNotFound)
}

// hasCommit reports whether the mirror holds id as a commit.
func hasCommit(dir, id string) bool {
	_, err := plainGit(dir, "cat-file", "-e", id+"^{commit}")
	return err == nil
}

// wipCI serves the three calls under a change in progress. Each one starts
// with the work-in-progress rule and gives "not found" for every refusal,
// for a commit the mirror does not hold, and where no runner is configured.
func (s *Service) wipCI(w http.ResponseWriter, r *http.Request, repo, id, what string) {
	if s.runner == "" || !s.maySeeWip(r, repo) || !hasCommit(s.mirror(repo), id) {
		notFound(w)
		return
	}
	switch {
	case what == "ci" && r.Method == http.MethodPost:
		s.ciRun(w, r, repo, id)
	case what == "bundle" && r.Method == http.MethodGet:
		s.ciBundle(w, repo, id)
	case what == "status" && r.Method == http.MethodPost:
		s.ciReport(w, r, repo, id)
	default:
		notFound(w)
	}
}

// ciRef is the branch name a run of a change in progress is given. It
// exists nowhere but in the runner's checkout: a workflow sees a push to it.
func ciRef(dir, id string) string {
	name := id[:12]
	if v := changeIDOf(dir, id); len(v) >= 12 {
		name = v[:12]
	}
	return "refs/heads/wip/" + name
}

// changeIDOf reads the change ID jj wrote into a commit's header, in the
// letters jj shows it in; "" for a commit without one.
func changeIDOf(dir, id string) string {
	out, err := plainGit(dir, "cat-file", "commit", id)
	if err != nil {
		return ""
	}
	head, _, _ := bytes.Cut(out, []byte("\n\n"))
	for _, line := range strings.Split(string(head), "\n") {
		if v, ok := strings.CutPrefix(line, "change-id "); ok {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

// ciRun answers POST …/wip/<commit>/ci: ask the runner to run the commit.
func (s *Service) ciRun(w http.ResponseWriter, r *http.Request, repo, id string) {
	auth := r.Header.Get("Authorization")
	user := s.whoami(strings.TrimPrefix(strings.TrimPrefix(auth, "Bearer "), "token "))
	st, code, msg := s.trigger(r.Context(), repo, id, user)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	switch {
	case code == http.StatusAccepted:
		_ = json.NewEncoder(w).Encode(map[string]any{"ci": st})
	case code == http.StatusConflict:
		_ = json.NewEncoder(w).Encode(map[string]any{"error": msg, "ci": st})
	default:
		_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
	}
}

// trigger asks the runner to run a commit and notes the run as queued. The
// status code says how it went: 202 asked, 409 a run of the commit is
// already under way, 502 the runner could not be asked.
func (s *Service) trigger(ctx context.Context, repo, id, by string) (ciStatus, int, string) {
	if st, ok := s.ci.get(repo, id); ok && st.State == "pending" &&
		s.now().Sub(time.Unix(st.UpdatedAt, 0)) < ciPendingFor {
		return st, http.StatusConflict, "a run of this change is already under way"
	}
	dir := s.mirror(repo)
	body, _ := json.Marshal(map[string]string{
		"repo": repo, "ref": ciRef(dir, id), "sha": id, "source": "jj",
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.runner+"/trigger", bytes.NewReader(body))
	if err != nil {
		return ciStatus{}, http.StatusBadGateway, "the runner address is not usable"
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(TriggerSecretHeader, s.runnerSecret)
	resp, err := s.client.Do(req)
	if err != nil {
		log.Printf("ci: trigger %s %s: %v", repo, id[:8], err)
		return ciStatus{}, http.StatusBadGateway, "the runner could not be reached"
	}
	defer resp.Body.Close() //nolint:errcheck
	if resp.StatusCode >= 300 {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		log.Printf("ci: trigger %s %s: runner said %d: %s", repo, id[:8], resp.StatusCode, bytes.TrimSpace(msg))
		return ciStatus{}, http.StatusBadGateway, "the runner refused the run"
	}
	st := ciStatus{State: "pending", Description: "queued", UpdatedAt: s.now().Unix(), By: by, ChangeID: changeIDOf(dir, id)}
	// The runner may already have reported: do not put "queued" over it.
	if cur, ok := s.ci.get(repo, id); !ok || cur.State != "pending" || cur.Description == "" ||
		s.now().Sub(time.Unix(cur.UpdatedAt, 0)) >= ciPendingFor {
		s.ci.put(repo, id, st)
	}
	st, _ = s.ci.get(repo, id)
	return st, http.StatusAccepted, ""
}

// ciBundle answers GET …/wip/<commit>/bundle with a Git bundle that holds
// the commit and its whole history under one ref, refs/ci/<commit>.
func (s *Service) ciBundle(w http.ResponseWriter, repo, id string) {
	dir := s.mirror(repo)
	ref := "refs/ci/" + id
	// The ref is there only so the bundle has something to name. Two runs of
	// one commit may both make and remove it: the one that finds it gone
	// still holds a complete bundle or fails cleanly.
	if _, err := plainGit(dir, "update-ref", ref, id); err != nil {
		notFound(w)
		return
	}
	defer plainGit(dir, "update-ref", "-d", ref) //nolint:errcheck
	cmd := exec.Command("git", "--git-dir", dir, "bundle", "create", "-", ref)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	// To a file first, so that a failure is an error and not half a bundle.
	tmp, err := os.CreateTemp(s.stateDir, "bundle-")
	if err != nil {
		http.Error(w, `{"error":"no room for the bundle"}`, http.StatusInternalServerError)
		return
	}
	defer os.Remove(tmp.Name()) //nolint:errcheck
	defer tmp.Close()           //nolint:errcheck
	cmd.Stdout = tmp
	if err := cmd.Run(); err != nil {
		log.Printf("ci: bundle %s %s: %v", repo, id[:8], err)
		http.Error(w, `{"error":"the bundle could not be made"}`, http.StatusInternalServerError)
		return
	}
	if _, err := tmp.Seek(0, io.SeekStart); err != nil {
		http.Error(w, `{"error":"the bundle could not be read"}`, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/x-git-bundle")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.Copy(w, tmp)
}

// ciReport answers POST …/wip/<commit>/status: the runner's report, in the
// shape of the forge's commit-status call.
func (s *Service) ciReport(w http.ResponseWriter, r *http.Request, repo, id string) {
	var in struct {
		State       string `json:"state"`
		Description string `json:"description"`
		TargetURL   string `json:"target_url"`
		PreviewURL  string `json:"preview_url"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&in); err != nil || !ciStates[in.State] {
		http.Error(w, `{"error":"state must be pending, success, failure or error"}`, http.StatusBadRequest)
		return
	}
	if u := in.TargetURL; u != "" && !strings.HasPrefix(u, "https://") && !strings.HasPrefix(u, "http://") {
		in.TargetURL = ""
	}
	if _, ok := previewRun(in.PreviewURL); !ok {
		in.PreviewURL = ""
	}
	if len(in.Description) > 200 {
		in.Description = in.Description[:200]
	}
	s.ci.put(repo, id, ciStatus{
		State: in.State, Description: in.Description, TargetURL: in.TargetURL, UpdatedAt: s.now().Unix(),
		Preview: in.PreviewURL, ChangeID: changeIDOf(s.mirror(repo), id),
	})
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_, _ = io.WriteString(w, "{}\n")
}
