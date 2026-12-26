package web

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	gossh "golang.org/x/crypto/ssh"

	"charm.land/log/v2"
	"github.com/gorilla/mux"
	gitb "ssws.dev/soft/git"
	"ssws.dev/soft/pkg/access"
	"ssws.dev/soft/pkg/actlog"
	"ssws.dev/soft/pkg/backend"
	"ssws.dev/soft/pkg/config"
	"ssws.dev/soft/pkg/db"
	"ssws.dev/soft/pkg/db/models"
	"ssws.dev/soft/pkg/gitappraise"
	"ssws.dev/soft/pkg/gitbug"
	"ssws.dev/soft/pkg/pipeline"
	"ssws.dev/soft/pkg/proto"
	"ssws.dev/soft/pkg/store"
	"ssws.dev/soft/pkg/utils"
)

// APIController registers the JSON API consumed by the web UI.
//
// It is mounted before the web UI and git controllers so that /api/v1 paths are
// never shadowed by the SPA matcher or the greedy git routes. Reads are
// anonymous: an endpoint only returns data for a repository that the server's
// anon-access policy lets an unauthenticated user read (a Bearer access token
// widens that to the token owner's repos). The write endpoints — commit
// statuses and release-asset upload — require a token with write access to
// the repo.
func APIController(_ context.Context, r *mux.Router) {
	s := r.PathPrefix("/api/v1").Subrouter()

	// Who am I (access-token auth) — drives the web UI's sign-in state.
	s.HandleFunc("/user", apiCurrentUser).Methods(http.MethodGet)

	// Instance facts for the web UI chrome (server name from the config).
	s.HandleFunc("/meta", apiMeta).Methods(http.MethodGet)
	s.HandleFunc("/landing", apiLanding).Methods(http.MethodGet)

	// Verb routes are registered before the bare repo route; the repo name is
	// the greedy segment and ref/path/sha travel as query params so they may
	// safely contain slashes.
	s.HandleFunc("/repos", apiListRepos).Methods(http.MethodGet)
	s.HandleFunc("/repos/{repo:.*}/issues/{id:[0-9a-f]+}", apiIssue).Methods(http.MethodGet)
	s.HandleFunc("/repos/{repo:.*}/issues", apiIssues).Methods(http.MethodGet)
	s.HandleFunc("/repos/{repo:.*}/statuses/{sha:[0-9a-fA-F]+}", apiPostStatus).Methods(http.MethodPost)
	s.HandleFunc("/repos/{repo:.*}/statuses/{sha:[0-9a-fA-F]+}/log", apiGetStatusLog).Methods(http.MethodGet)
	s.HandleFunc("/repos/{repo:.*}/statuses/{sha:[0-9a-fA-F]+}/artifacts", apiGetStatusArtifacts).Methods(http.MethodGet)
	s.HandleFunc("/repos/{repo:.*}/statuses/{sha:[0-9a-fA-F]+}/artifacts/{name}", apiGetStatusArtifact).Methods(http.MethodGet)
	s.HandleFunc("/repos/{repo:.*}/statuses", apiGetStatuses).Methods(http.MethodGet)
	s.HandleFunc("/repos/{repo:.*}/checks", apiGetChecks).Methods(http.MethodGet)
	s.HandleFunc("/repos/{repo:.*}/releases/{tag}/assets/{name}", apiUploadAsset).Methods(http.MethodPut)
	s.HandleFunc("/repos/{repo:.*}/releases/{tag}/assets/{name}", apiDownloadAsset).Methods(http.MethodGet)
	s.HandleFunc("/repos/{repo:.*}/releases", apiReleases).Methods(http.MethodGet)
	s.HandleFunc("/repos/{repo:.*}/archive", apiArchive).Methods(http.MethodGet)
	s.HandleFunc("/repos/{repo:.*}/raw", apiRaw).Methods(http.MethodGet)
	s.HandleFunc("/repos/{repo:.*}/readme", apiReadme).Methods(http.MethodGet)
	s.HandleFunc("/repos/{repo:.*}/tree", apiTree).Methods(http.MethodGet)
	s.HandleFunc("/repos/{repo:.*}/blob", apiBlob).Methods(http.MethodGet)
	s.HandleFunc("/repos/{repo:.*}/log", apiLog).Methods(http.MethodGet)
	s.HandleFunc("/repos/{repo:.*}/commit", apiCommit).Methods(http.MethodGet)
	s.HandleFunc("/repos/{repo:.*}/refs", apiRefs).Methods(http.MethodGet)
	s.HandleFunc("/repos/{repo:.*}/compare", apiCompare).Methods(http.MethodGet)
	s.HandleFunc("/repos/{repo:.*}/reviews/{rev:[0-9a-fA-F]+}", apiReview).Methods(http.MethodGet)
	s.HandleFunc("/repos/{repo:.*}/reviews", apiReviews).Methods(http.MethodGet)
	s.HandleFunc("/repos/{repo:.*}/pipeline/epics/{slug:[a-z0-9-]+}", apiEpicTimeline).Methods(http.MethodGet)
	s.HandleFunc("/repos/{repo:.*}/pipeline/epics", apiEpics).Methods(http.MethodGet)
	s.HandleFunc("/repos/{repo:.*}/wiki", apiWiki).Methods(http.MethodGet)
	s.HandleFunc("/repos/{repo:.*}", apiGetRepo).Methods(http.MethodGet)

	s.PathPrefix("/").HandlerFunc(apiNotFound)
}

// --- helpers ---

func apiJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Error("api: failed to encode json", "err", err)
	}
}

func apiError(w http.ResponseWriter, status int, msg string) {
	apiJSON(w, status, map[string]string{"error": msg})
}

func apiNotFound(w http.ResponseWriter, _ *http.Request) {
	apiError(w, http.StatusNotFound, "not found")
}

// apiMeta reports instance-level facts the web UI renders in its chrome —
// the server name from the config, so different instances can be told apart
// at a glance (e.g. a public forge vs an internal one), and the skin (title,
// logo/favicon URLs, light/dark palette) the SPA wears. The production page
// gets the same skin inlined into index.html; this endpoint is what the Vite
// dev server and API clients see.
func apiMeta(w http.ResponseWriter, r *http.Request) {
	cfg := config.FromContext(r.Context())
	out := map[string]any{
		"name": cfg.Name,
		"skin": requestSkin(r),
	}
	// Only present on a white-labeled host, so the SPA can root its folder
	// view at the tenant's prefix.
	if t := requestTenantMeta(r); t != nil {
		out["tenant"] = t
	}
	// Present only when this server fronts a Jujutsu companion service.
	if cfg.JJ.URL != "" {
		out["jj"] = true
	}
	apiJSON(w, http.StatusOK, out)
}

// authedUser returns the user authenticated by the request's access token
// (Authorization: token <PAT>), or nil for anonymous/invalid credentials.
// Browse endpoints treat anonymous and invalid the same — only repos readable
// at that access level are returned.
func authedUser(r *http.Request) proto.User {
	user, _ := authenticate(r, mux.Vars(r)["repo"])
	return user
}

// apiCurrentUser reports who the caller is, for the web UI's sign-in state.
// It never errors: an invalid token is reported as unauthenticated+invalid.
func apiCurrentUser(w http.ResponseWriter, r *http.Request) {
	user, err := authenticate(r, mux.Vars(r)["repo"])
	switch {
	case user != nil:
		apiJSON(w, http.StatusOK, map[string]any{
			"authenticated": true,
			"username":      user.Username(),
			"admin":         user.IsAdmin(),
		})
	case errors.Is(err, ErrInvalidToken) || errors.Is(err, ErrInvalidPassword):
		apiJSON(w, http.StatusOK, map[string]any{"authenticated": false, "invalid": true})
	default:
		apiJSON(w, http.StatusOK, map[string]any{"authenticated": false})
	}
}

// repoFromRequest looks up the repo named in the route, enforcing anonymous
// read access. On failure it writes a 404 (without revealing whether a
// forbidden/private repo exists) and returns ok=false.
func repoFromRequest(w http.ResponseWriter, r *http.Request) (proto.Repository, bool) {
	ctx := r.Context()
	be := backend.FromContext(ctx)
	name := utils.SanitizeRepo(mux.Vars(r)["repo"])
	// Outside the tenant's prefix the repo does not exist on this host.
	if !tenantAllows(r, name) || be.AccessLevelForUser(ctx, name, authedUser(r)) < access.ReadOnlyAccess {
		apiError(w, http.StatusNotFound, "repository not found")
		return nil, false
	}
	rp, err := be.Repository(ctx, name)
	if err != nil {
		apiError(w, http.StatusNotFound, "repository not found")
		return nil, false
	}
	return rp, true
}

func openRepo(w http.ResponseWriter, rp proto.Repository) (*gitb.Repository, bool) {
	gr, err := rp.Open()
	if err != nil {
		apiError(w, http.StatusInternalServerError, "failed to open repository")
		return nil, false
	}
	return gr, true
}

func resolveRefParam(w http.ResponseWriter, gr *gitb.Repository, r *http.Request) (*gitb.Reference, bool) {
	ref, err := gr.ResolveRef(r.URL.Query().Get("ref"))
	if err != nil {
		apiError(w, http.StatusNotFound, "ref not found")
		return nil, false
	}
	return ref, true
}

// cleanRel normalizes a user-supplied, repo-relative path and neutralizes any
// attempt to escape the repository root ("" is the root).
func cleanRel(p string) string {
	p = path.Clean("/" + strings.TrimSpace(p))
	return strings.TrimPrefix(p, "/")
}

func queryInt(r *http.Request, key string, def int) int {
	if v := r.URL.Query().Get(key); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return def
}

// pageParams reads the shared page/per_page pagination query params.
func pageParams(r *http.Request) (page, perPage int) {
	page = queryInt(r, "page", 1)
	if page < 1 {
		page = 1
	}
	perPage = queryInt(r, "per_page", 30)
	switch {
	case perPage < 1:
		perPage = 1
	case perPage > 100:
		perPage = 100
	}
	return page, perPage
}

// --- shared response types ---

type signature struct {
	Name  string    `json:"name"`
	Email string    `json:"email"`
	When  time.Time `json:"when"`
}

type repoMeta struct {
	Name          string    `json:"name"`
	ProjectName   string    `json:"projectName"`
	Description   string    `json:"description"`
	Private       bool      `json:"private"`
	Mirror        bool      `json:"mirror"`
	UpdatedAt     time.Time `json:"updatedAt"`
	DefaultBranch string    `json:"defaultBranch,omitempty"`
}

func toRepoMeta(rp proto.Repository) repoMeta {
	return repoMeta{
		Name:        rp.Name(),
		ProjectName: rp.ProjectName(),
		Description: rp.Description(),
		Private:     rp.IsPrivate(),
		Mirror:      rp.IsMirror(),
		UpdatedAt:   rp.UpdatedAt(),
	}
}

type commitMeta struct {
	SHA       string         `json:"sha"`
	ShortSHA  string         `json:"shortSha"`
	Author    signature      `json:"author"`
	Committer signature      `json:"committer"`
	Message   string         `json:"message"`
	Summary   string         `json:"summary"`
	When      time.Time      `json:"when"`
	Signature *signatureMeta `json:"signature,omitempty"`
	// MachineWritten is true when the commit carries a forge leaf-provenance
	// note — the "which commits were model-written" flag the log renders as a
	// badge. Omitted (false) for the common, human-written case.
	MachineWritten bool `json:"machineWritten,omitempty"`
	// ChangeID is the Jujutsu change the commit is a version of, when the
	// commit carries jj's change-id header.
	ChangeID string `json:"changeId,omitempty"`
}

// signatureMeta is the wire form of a signature verdict on a commit or tag.
type signatureMeta struct {
	Present  bool   `json:"present"`
	Verified bool   `json:"verified"`
	Signer   string `json:"signer,omitempty"` // Soft Serve user owning the signing key
}

// signerIndex is the generated allowed-signers file plus the fingerprint →
// username map for attributing verified signatures. The identity is the key
// itself (wildcard principals), not the committer-email claim.
type signerIndex struct {
	file    string
	signers map[string]string
}

func (s *signerIndex) close() {
	if s != nil && s.file != "" {
		os.Remove(s.file) //nolint:errcheck
	}
}

func (s *signerIndex) meta(info gitb.SignatureInfo) *signatureMeta {
	if !info.Present {
		return nil
	}
	return &signatureMeta{
		Present:  true,
		Verified: info.Verified,
		Signer:   s.signers[info.Fingerprint],
	}
}

// buildSignerIndex renders every registered user public key into an
// allowed-signers temp file. Callers must close() it.
func buildSignerIndex(ctx context.Context) (*signerIndex, error) {
	be := backend.FromContext(ctx)
	usernames, err := be.Users(ctx)
	if err != nil {
		return nil, err
	}
	var b strings.Builder
	signers := map[string]string{}
	for _, name := range usernames {
		u, err := be.User(ctx, name)
		if err != nil {
			continue
		}
		for _, pk := range u.PublicKeys() {
			b.WriteString("* ")
			b.Write(gossh.MarshalAuthorizedKey(pk)) // includes trailing newline
			signers[gossh.FingerprintSHA256(pk)] = u.Username()
		}
	}
	f, err := os.CreateTemp("", "soft-serve-signers-*")
	if err != nil {
		return nil, err
	}
	if _, err := f.WriteString(b.String()); err != nil {
		f.Close()           //nolint:errcheck
		os.Remove(f.Name()) //nolint:errcheck
		return nil, err
	}
	if err := f.Close(); err != nil {
		os.Remove(f.Name()) //nolint:errcheck
		return nil, err
	}
	return &signerIndex{file: f.Name(), signers: signers}, nil
}

// attachSignatures decorates a page of commits with signature verdicts —
// one batched git invocation; failures degrade to unbadged commits.
func attachSignatures(ctx context.Context, gr *gitb.Repository, commits []commitMeta) {
	if len(commits) == 0 {
		return
	}
	si, err := buildSignerIndex(ctx)
	if err != nil {
		log.Error("api: failed to build signer index", "err", err)
		return
	}
	defer si.close()
	shas := make([]string, len(commits))
	for i := range commits {
		shas[i] = commits[i].SHA
	}
	sigs, err := gr.CommitSignatures(si.file, shas)
	if err != nil {
		log.Error("api: failed to verify signatures", "err", err)
		return
	}
	for i := range commits {
		if info, ok := sigs[commits[i].SHA]; ok {
			commits[i].Signature = si.meta(info)
		}
	}
}

// attachProvenanceFlags marks the machine-written commits in a page — one
// git-notes read shared across the page. Failures degrade to no badges.
func attachProvenanceFlags(gr *gitb.Repository, commits []commitMeta) {
	if len(commits) == 0 {
		return
	}
	set, err := pipeline.ProvenanceCommits(gr.Path)
	if err != nil {
		log.Error("api: failed to read provenance notes", "err", err)
		return
	}
	if len(set) == 0 {
		return
	}
	for i := range commits {
		if set[commits[i].SHA] {
			commits[i].MachineWritten = true
		}
	}
}

func toCommitMeta(c *gitb.Commit) commitMeta {
	sha := c.ID.String()
	short := sha
	if len(short) > 7 {
		short = short[:7]
	}
	return commitMeta{
		SHA:       sha,
		ShortSHA:  short,
		Author:    signature{Name: c.Author.Name, Email: c.Author.Email, When: c.Author.When},
		Committer: signature{Name: c.Committer.Name, Email: c.Committer.Email, When: c.Committer.When},
		Message:   c.Message,
		Summary:   c.Summary(),
		When:      c.Committer.When,
	}
}

// --- handlers ---

func apiListRepos(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	be := backend.FromContext(ctx)
	all, err := be.Repositories(ctx)
	if err != nil {
		apiError(w, http.StatusInternalServerError, "failed to list repositories")
		return
	}
	user := authedUser(r)
	out := make([]repoMeta, 0, len(all))
	for _, rp := range all {
		if rp.IsHidden() || !tenantAllows(r, rp.Name()) {
			continue
		}
		if be.AccessLevelForUser(ctx, rp.Name(), user) < access.ReadOnlyAccess {
			continue
		}
		out = append(out, toRepoMeta(rp))
	}
	apiJSON(w, http.StatusOK, map[string]any{"repos": out})
}

func apiGetRepo(w http.ResponseWriter, r *http.Request) {
	rp, ok := repoFromRequest(w, r)
	if !ok {
		return
	}
	m := toRepoMeta(rp)
	if branch, err := proto.RepositoryDefaultBranch(rp); err == nil {
		m.DefaultBranch = branch
	}
	apiJSON(w, http.StatusOK, m)
}

func apiRefs(w http.ResponseWriter, r *http.Request) {
	rp, ok := repoFromRequest(w, r)
	if !ok {
		return
	}
	gr, ok := openRepo(w, rp)
	if !ok {
		return
	}
	refs, err := gr.References()
	if err != nil {
		apiError(w, http.StatusInternalServerError, "failed to read refs")
		return
	}
	type refInfo struct {
		Name string `json:"name"`
		Ref  string `json:"ref"`
		SHA  string `json:"sha"`
	}
	branches := []refInfo{}
	tags := []refInfo{}
	for _, ref := range refs {
		info := refInfo{Name: ref.Name().Short(), Ref: ref.Name().String(), SHA: ref.ID}
		switch {
		case ref.IsBranch():
			branches = append(branches, info)
		case ref.IsTag():
			tags = append(tags, info)
		}
	}
	apiJSON(w, http.StatusOK, map[string]any{"branches": branches, "tags": tags})
}

func apiLog(w http.ResponseWriter, r *http.Request) {
	rp, ok := repoFromRequest(w, r)
	if !ok {
		return
	}
	gr, ok := openRepo(w, rp)
	if !ok {
		return
	}
	ref, ok := resolveRefParam(w, gr, r)
	if !ok {
		return
	}
	page, perPage := pageParams(r)
	total, _ := gr.CountCommits(ref)
	commits, err := gr.CommitsByPage(ref, page, perPage)
	if err != nil {
		apiError(w, http.StatusInternalServerError, "failed to read commits")
		return
	}
	out := make([]commitMeta, len(commits))
	for i, c := range commits {
		out[i] = toCommitMeta(c)
	}
	attachSignatures(r.Context(), gr, out)
	attachProvenanceFlags(gr, out)
	attachChangeIDs(r.Context(), gr.Path, out)
	apiJSON(w, http.StatusOK, map[string]any{
		"ref":     ref.Name().Short(),
		"page":    page,
		"perPage": perPage,
		"total":   total,
		"commits": out,
	})
}

func apiCommit(w http.ResponseWriter, r *http.Request) {
	rp, ok := repoFromRequest(w, r)
	if !ok {
		return
	}
	gr, ok := openRepo(w, rp)
	if !ok {
		return
	}
	sha := strings.TrimSpace(r.URL.Query().Get("sha"))
	if sha == "" {
		apiError(w, http.StatusBadRequest, "missing sha")
		return
	}
	c, err := gr.CatFileCommit(sha)
	if err != nil {
		apiError(w, http.StatusNotFound, "commit not found")
		return
	}
	diff, err := gr.Diff(c)
	if err != nil {
		apiError(w, http.StatusInternalServerError, "failed to compute diff")
		return
	}
	metas := []commitMeta{toCommitMeta(c)}
	attachSignatures(r.Context(), gr, metas)
	attachChangeIDs(r.Context(), gr.Path, metas)
	resp := diffPayload(diff)
	resp["commit"] = metas[0]

	// Forge repo-native provenance: the gate verdict on this commit (if it is
	// an epic tip) and the leaf-provenance note (if it is a machine-written
	// commit). Absent for ordinary commits — the field is then null.
	if v, ok, err := pipeline.Gate(gr.Path, metas[0].SHA); err == nil && ok {
		resp["gate"] = v
	} else {
		resp["gate"] = nil
	}
	if p, ok, err := pipeline.Provenance(gr.Path, metas[0].SHA); err == nil && ok {
		resp["provenance"] = p
	} else {
		resp["provenance"] = nil
	}
	apiJSON(w, http.StatusOK, resp)
}

type diffFileMeta struct {
	Name      string `json:"name"`
	OldName   string `json:"oldName,omitempty"`
	Additions int    `json:"additions"`
	Deletions int    `json:"deletions"`
	Binary    bool   `json:"binary"`
	Status    string `json:"status"`
}

// diffPayload renders a diff in the shape the web UI's diff viewer consumes
// — shared by /commit and /compare so the two stay identical.
func diffPayload(diff *gitb.Diff) map[string]any {
	files := make([]diffFileMeta, 0, len(diff.Files))
	adds, dels := 0, 0
	for _, f := range diff.Files {
		status := "modified"
		oldName := ""
		switch {
		case f.IsCreated():
			status = "added"
		case f.IsDeleted():
			status = "deleted"
		case f.IsRenamed():
			status = "renamed"
			oldName = f.OldName()
		}
		files = append(files, diffFileMeta{
			Name:      f.Name,
			OldName:   oldName,
			Additions: f.NumAdditions(),
			Deletions: f.NumDeletions(),
			Binary:    f.IsBinary(),
			Status:    status,
		})
		adds += f.NumAdditions()
		dels += f.NumDeletions()
	}
	return map[string]any{
		"stats": map[string]int{"files": len(diff.Files), "additions": adds, "deletions": dels},
		"files": files,
		"patch": diff.Patch(),
	}
}

// apiCompare compares two revisions: the commits in from..to plus the diff
// of `to` against the merge base (GitHub-style three-dot compare).
func apiCompare(w http.ResponseWriter, r *http.Request) {
	rp, ok := repoFromRequest(w, r)
	if !ok {
		return
	}
	gr, ok := openRepo(w, rp)
	if !ok {
		return
	}
	fromQ := strings.TrimSpace(r.URL.Query().Get("from"))
	toQ := strings.TrimSpace(r.URL.Query().Get("to"))
	if fromQ == "" || toQ == "" {
		apiError(w, http.StatusBadRequest, "missing from or to")
		return
	}
	// Resolve names to refs, then peel to commits (annotated tags point at
	// tag objects) — Compare wants plain commit SHAs.
	peel := func(rev string) (string, bool) {
		ref, err := gr.ResolveRef(rev)
		if err != nil {
			return "", false
		}
		c, err := gr.CatFileCommit(ref.ID)
		if err != nil {
			return "", false
		}
		return c.ID.String(), true
	}
	fromSHA, ok := peel(fromQ)
	if !ok {
		apiError(w, http.StatusNotFound, "from ref not found")
		return
	}
	toSHA, ok := peel(toQ)
	if !ok {
		apiError(w, http.StatusNotFound, "to ref not found")
		return
	}

	cmp, err := gr.Compare(fromSHA, toSHA)
	if err != nil {
		log.Error("api: failed to compare", "repo", rp.Name(), "from", fromQ, "to", toQ, "err", err)
		apiError(w, http.StatusInternalServerError, "failed to compare")
		return
	}
	commits := make([]commitMeta, len(cmp.Commits))
	for i, c := range cmp.Commits {
		commits[i] = toCommitMeta(c)
	}
	attachSignatures(r.Context(), gr, commits)
	resp := diffPayload(cmp.Diff)
	resp["from"] = map[string]string{"ref": fromQ, "sha": fromSHA}
	resp["to"] = map[string]string{"ref": toQ, "sha": toSHA}
	resp["mergeBase"] = cmp.MergeBase
	resp["totalCommits"] = cmp.TotalCommits
	resp["commits"] = commits
	resp["truncatedCommits"] = cmp.TotalCommits > int64(len(commits))
	resp["truncated"] = cmp.Diff.IsIncomplete()
	apiJSON(w, http.StatusOK, resp)
}

func apiTree(w http.ResponseWriter, r *http.Request) {
	rp, ok := repoFromRequest(w, r)
	if !ok {
		return
	}
	gr, ok := openRepo(w, rp)
	if !ok {
		return
	}
	ref, ok := resolveRefParam(w, gr, r)
	if !ok {
		return
	}
	p := cleanRel(r.URL.Query().Get("path"))
	tree, err := gr.TreePath(ref, p)
	if err != nil {
		apiError(w, http.StatusNotFound, "path not found")
		return
	}
	entries, err := tree.Entries()
	if err != nil {
		apiError(w, http.StatusInternalServerError, "failed to read tree")
		return
	}
	entries.Sort()
	type entryMeta struct {
		Name string `json:"name"`
		Path string `json:"path"`
		Type string `json:"type"`
		Size int64  `json:"size"`
	}
	out := make([]entryMeta, 0, len(entries))
	for _, e := range entries {
		typ := "file"
		switch {
		case e.IsTree():
			typ = "dir"
		case e.IsSymlink():
			typ = "symlink"
		}
		out = append(out, entryMeta{
			Name: e.Name(),
			Path: path.Join(p, e.Name()),
			Type: typ,
			Size: e.Size(),
		})
	}
	apiJSON(w, http.StatusOK, map[string]any{"ref": ref.Name().Short(), "path": p, "entries": out})
}

// apiWiki serves pages from the repo's wiki branch — the Gollum/GitHub
// convention: markdown files on a branch named "wiki", Home.md as the index.
// Repos without a wiki branch 404; writing is a git push to the branch.
func apiWiki(w http.ResponseWriter, r *http.Request) {
	rp, ok := repoFromRequest(w, r)
	if !ok {
		return
	}
	gr, ok := openRepo(w, rp)
	if !ok {
		return
	}
	ref, err := gr.ResolveRef("wiki")
	if err != nil {
		apiError(w, http.StatusNotFound, "repository has no wiki branch")
		return
	}
	tree, err := gr.Tree(ref)
	if err != nil {
		apiError(w, http.StatusInternalServerError, "failed to read wiki tree")
		return
	}
	entries, err := tree.Entries()
	if err != nil {
		apiError(w, http.StatusInternalServerError, "failed to read wiki tree")
		return
	}
	pages := []string{}
	for _, e := range entries {
		if !e.IsTree() && strings.HasSuffix(e.Name(), ".md") {
			pages = append(pages, strings.TrimSuffix(e.Name(), ".md"))
		}
	}
	sort.Strings(pages)

	page := strings.TrimSpace(r.URL.Query().Get("page"))
	explicit := page != ""
	if page == "" {
		page = "Home"
	}
	if !validAssetSegment(page) {
		apiError(w, http.StatusBadRequest, "invalid page name")
		return
	}
	entry, err := tree.TreeEntry(page + ".md")
	if err != nil || entry.IsTree() {
		switch {
		case explicit:
			apiError(w, http.StatusNotFound, "wiki page not found")
			return
		case len(pages) == 0:
			// wiki branch exists but holds no pages yet
			apiJSON(w, http.StatusOK, map[string]any{"pages": pages, "page": "", "markdown": ""})
			return
		default:
			// no Home.md — fall back to the first page
			page = pages[0]
			if entry, err = tree.TreeEntry(page + ".md"); err != nil {
				apiError(w, http.StatusInternalServerError, "failed to read wiki page")
				return
			}
		}
	}
	content, err := entry.File().Contents()
	if err != nil {
		apiError(w, http.StatusInternalServerError, "failed to read wiki page")
		return
	}
	apiJSON(w, http.StatusOK, map[string]any{
		"pages":    pages,
		"page":     page,
		"markdown": string(content),
	})
}

func apiBlob(w http.ResponseWriter, r *http.Request) {
	rp, ok := repoFromRequest(w, r)
	if !ok {
		return
	}
	gr, ok := openRepo(w, rp)
	if !ok {
		return
	}
	ref, ok := resolveRefParam(w, gr, r)
	if !ok {
		return
	}
	p := cleanRel(r.URL.Query().Get("path"))
	if p == "" {
		apiError(w, http.StatusBadRequest, "missing path")
		return
	}
	tree, err := gr.Tree(ref)
	if err != nil {
		apiError(w, http.StatusInternalServerError, "failed to read tree")
		return
	}
	entry, err := tree.TreeEntry(p)
	if err != nil {
		apiError(w, http.StatusNotFound, "file not found")
		return
	}
	if entry.IsTree() {
		apiError(w, http.StatusBadRequest, "path is a directory")
		return
	}
	file := entry.File()
	bin, _ := file.IsBinary()
	resp := map[string]any{
		"ref":    ref.Name().Short(),
		"path":   p,
		"name":   entry.Name(),
		"size":   entry.Size(),
		"binary": bin,
	}
	if !bin {
		content, err := file.Contents()
		if err != nil {
			apiError(w, http.StatusInternalServerError, "failed to read file")
			return
		}
		resp["content"] = string(content)
	}
	apiJSON(w, http.StatusOK, resp)
}

// --- commit statuses (forge-parity.md § CI/CD v1) ---

var validStatusStates = map[string]bool{
	"pending": true, "success": true, "failure": true, "error": true,
}

type commitStatusMeta struct {
	Context     string `json:"context"`
	State       string `json:"state"`
	Description string `json:"description"`
	TargetURL   string `json:"targetUrl"`
	// HasLog says this server can fetch the status's run log: see
	// apiGetStatusLog.
	HasLog    bool      `json:"hasLog"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// runLinker returns the function that turns a stored status link into the
// one this caller is given. The caller has already been allowed to read
// repo. Where an anonymous visitor could not, the runner has no way to tell
// that this caller may see the run, so links that point at the configured
// runner get a short-lived grant for the repository attached. Links to
// anywhere else, and links for repositories anyone can read, are untouched.
func runLinker(r *http.Request, repo string) func(string) string {
	ctx := r.Context()
	return backend.FromContext(ctx).RunLinker(ctx, repo)
}

// apiGetStatuses returns every context's latest status for a commit plus
// the computed overall state ("" when no statuses exist).
func apiGetStatuses(w http.ResponseWriter, r *http.Request) {
	rp, ok := repoFromRequest(w, r)
	if !ok {
		return
	}
	sha := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("sha")))
	if sha == "" {
		apiError(w, http.StatusBadRequest, "missing sha")
		return
	}
	ctx := r.Context()
	statuses, err := store.FromContext(ctx).GetCommitStatuses(ctx, db.FromContext(ctx), rp.ID(), sha)
	if err != nil {
		log.Error("api: failed to read statuses", "repo", rp.Name(), "err", err)
		apiError(w, http.StatusInternalServerError, "failed to read statuses")
		return
	}
	link := runLinker(r, rp.Name())
	be := backend.FromContext(ctx)
	out := make([]commitStatusMeta, 0, len(statuses))
	for _, s := range statuses {
		out = append(out, commitStatusMeta{
			Context:     s.Context,
			State:       s.State,
			Description: s.Description,
			TargetURL:   link(s.TargetURL),
			HasLog:      be.HasRunLog(ctx, s.TargetURL),
			CreatedAt:   s.CreatedAt,
			UpdatedAt:   s.UpdatedAt,
		})
	}
	apiJSON(w, http.StatusOK, map[string]any{
		"sha":      sha,
		"overall":  models.OverallCommitState(statuses),
		"statuses": out,
	})
}

// apiGetStatusLog relays the log of the CI run behind one of a commit's
// statuses, as plain text. The server fetches it from the runner, so the
// caller needs nothing but read access here and never talks to the runner.
//
// ?format=steps returns the log as JSON instead, grouped into jobs and
// steps with colours as data, which is what the web UI's viewer reads.
//
// ?context= names the status when several have a log. ?offset= skips that
// many bytes, for polling a run in flight: X-Status-State is the status's
// state as of this response, and a client keeps asking, from the number of
// bytes it has, until that is no longer "pending".
// runStatusFromRequest finds the status whose run a log or artifact
// request is about, answering the request itself when there is none.
func runStatusFromRequest(w http.ResponseWriter, r *http.Request, rp proto.Repository) (models.CommitStatus, bool) {
	ctx := r.Context()
	st, err := backend.FromContext(ctx).RunStatus(ctx, rp.ID(),
		strings.ToLower(mux.Vars(r)["sha"]), r.URL.Query().Get("context"))
	switch {
	case errors.Is(err, backend.ErrNoRunLog):
		apiError(w, http.StatusNotFound, "no run log for this commit")
	case errors.Is(err, backend.ErrAmbiguousRunLog):
		apiError(w, http.StatusBadRequest, "several statuses have a run log; pass context")
	case err != nil:
		log.Error("api: failed to read statuses", "repo", rp.Name(), "err", err)
		apiError(w, http.StatusInternalServerError, "failed to read statuses")
	default:
		return st, true
	}
	return st, false
}

// runFetchError answers a request whose fetch from the runner failed.
func runFetchError(w http.ResponseWriter, err error) {
	if errors.Is(err, backend.ErrNoRunLog) {
		apiError(w, http.StatusNotFound, "no run log for this commit")
		return
	}
	apiError(w, http.StatusBadGateway, "the runner did not answer")
}

// apiGetStatusArtifacts lists the files the CI run behind a status
// uploaded. Like the log, the list is fetched from the runner by this
// server for a caller who may read the repository.
func apiGetStatusArtifacts(w http.ResponseWriter, r *http.Request) {
	rp, ok := repoFromRequest(w, r)
	if !ok {
		return
	}
	st, ok := runStatusFromRequest(w, r, rp)
	if !ok {
		return
	}
	ctx := r.Context()
	artifacts, err := backend.FromContext(ctx).RunArtifacts(ctx, rp.Name(), st.TargetURL)
	if err != nil {
		runFetchError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	apiJSON(w, http.StatusOK, map[string]any{"context": st.Context, "artifacts": artifacts})
}

// apiGetStatusArtifact relays one artifact as a download. An artifact is
// whatever a workflow uploaded, so it is never shown inline: attachment
// disposition and nosniff keep an uploaded HTML file from running here.
func apiGetStatusArtifact(w http.ResponseWriter, r *http.Request) {
	rp, ok := repoFromRequest(w, r)
	if !ok {
		return
	}
	st, ok := runStatusFromRequest(w, r, rp)
	if !ok {
		return
	}
	ctx := r.Context()
	name := mux.Vars(r)["name"]
	body, size, err := backend.FromContext(ctx).RunArtifact(ctx, rp.Name(), st.TargetURL, name)
	if err != nil {
		runFetchError(w, err)
		return
	}
	defer body.Close() //nolint:errcheck
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`"`)
	w.Header().Set("Cache-Control", "no-store")
	if size >= 0 {
		w.Header().Set("Content-Length", strconv.FormatInt(size, 10))
	}
	w.WriteHeader(http.StatusOK)
	io.Copy(w, body) //nolint:errcheck,gosec
}

// checkMeta is one status in a repository's history of checks: the status
// itself plus enough of its commit to say what was checked.
type checkMeta struct {
	commitStatusMeta
	SHA      string `json:"sha"`
	ShortSHA string `json:"shortSha"`
	// Summary is the commit's subject line; empty when the commit is no
	// longer in the repository.
	Summary string `json:"summary"`
}

// apiGetChecks lists a repository's statuses across all of its commits,
// most recently reported first: the history behind the web UI's CI tab.
// It comes from the statuses this server stores, so it needs no runner.
func apiGetChecks(w http.ResponseWriter, r *http.Request) {
	rp, ok := repoFromRequest(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	page, perPage := pageParams(r)
	// One more than a page, to know whether there is another.
	statuses, err := store.FromContext(ctx).ListCommitStatuses(ctx, db.FromContext(ctx),
		rp.ID(), perPage+1, (page-1)*perPage)
	if err != nil {
		log.Error("api: failed to list statuses", "repo", rp.Name(), "err", err)
		apiError(w, http.StatusInternalServerError, "failed to read statuses")
		return
	}
	hasMore := len(statuses) > perPage
	if hasMore {
		statuses = statuses[:perPage]
	}
	be := backend.FromContext(ctx)
	link := runLinker(r, rp.Name())
	// Subjects are a nicety: a repository that will not open still lists
	// its checks.
	gr, _ := rp.Open()
	subjects := map[string]string{}
	out := make([]checkMeta, 0, len(statuses))
	for _, s := range statuses {
		summary, seen := subjects[s.SHA]
		if !seen && gr != nil {
			if c, err := gr.CatFileCommit(s.SHA); err == nil {
				summary = c.Summary()
			}
			subjects[s.SHA] = summary
		}
		short := s.SHA
		if len(short) > 7 {
			short = short[:7]
		}
		out = append(out, checkMeta{
			commitStatusMeta: commitStatusMeta{
				Context:     s.Context,
				State:       s.State,
				Description: s.Description,
				TargetURL:   link(s.TargetURL),
				HasLog:      be.HasRunLog(ctx, s.TargetURL),
				CreatedAt:   s.CreatedAt,
				UpdatedAt:   s.UpdatedAt,
			},
			SHA:      s.SHA,
			ShortSHA: short,
			Summary:  summary,
		})
	}
	apiJSON(w, http.StatusOK, map[string]any{
		"checks":  out,
		"page":    page,
		"hasMore": hasMore,
	})
}

// maxStepsLogBytes bounds the log read for the grouped view; a longer log
// is cut there and marked truncated. The plain view has no such cut.
const maxStepsLogBytes = 8 << 20

func apiGetStatusLog(w http.ResponseWriter, r *http.Request) {
	rp, ok := repoFromRequest(w, r)
	if !ok {
		return
	}
	ctx := r.Context()
	q := r.URL.Query()
	var offset int64
	if v := q.Get("offset"); v != "" {
		n, err := strconv.ParseInt(v, 10, 64)
		if err != nil || n < 0 {
			apiError(w, http.StatusBadRequest, "offset must be a non-negative number")
			return
		}
		offset = n
	}
	st, ok := runStatusFromRequest(w, r, rp)
	if !ok {
		return
	}
	body, err := backend.FromContext(ctx).RunLog(ctx, rp.Name(), st.TargetURL, offset)
	if err != nil {
		runFetchError(w, err)
		return
	}
	defer body.Close() //nolint:errcheck
	w.Header().Set("Cache-Control", "no-store")
	if q.Get("format") == "steps" {
		// The log grouped into jobs and steps, for the web UI's viewer.
		// It is always the whole log: the grouping needs every line.
		limited := &io.LimitedReader{R: body, N: maxStepsLogBytes + 1}
		run := actlog.Parse(limited)
		for _, j := range run.Jobs {
			j.Status = j.DisplayStatus()
		}
		apiJSON(w, http.StatusOK, map[string]any{
			"context":   st.Context,
			"state":     st.State,
			"updatedAt": st.UpdatedAt,
			"truncated": limited.N <= 0,
			"log":       run,
		})
		return
	}
	// A log is whatever a workflow printed: plain text, never sniffed.
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Status-State", st.State)
	w.Header().Set("X-Status-Context", st.Context)
	w.WriteHeader(http.StatusOK)
	io.Copy(w, body) //nolint:errcheck,gosec
}

// apiPostStatus upserts a commit status — the API's one write endpoint.
// Requires an access token whose user has write access to the repository.
func apiPostStatus(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	user, _ := authenticate(r, mux.Vars(r)["repo"])
	if user == nil {
		apiError(w, http.StatusUnauthorized, "authentication required")
		return
	}
	be := backend.FromContext(ctx)
	name := utils.SanitizeRepo(mux.Vars(r)["repo"])
	al := be.AccessLevelForUser(ctx, name, user)
	// Below read access the repo's existence stays hidden, like every
	// other endpoint; readers get an honest 403.
	if !tenantAllows(r, name) || al < access.ReadOnlyAccess {
		apiError(w, http.StatusNotFound, "repository not found")
		return
	}
	rp, err := be.Repository(ctx, name)
	if err != nil {
		apiError(w, http.StatusNotFound, "repository not found")
		return
	}
	if al < access.ReadWriteAccess {
		apiError(w, http.StatusForbidden, "write access required")
		return
	}

	sha := strings.ToLower(mux.Vars(r)["sha"])
	if len(sha) != 40 && len(sha) != 64 {
		apiError(w, http.StatusBadRequest, "sha must be a full 40- or 64-char commit hash")
		return
	}
	gr, ok := openRepo(w, rp)
	if !ok {
		return
	}
	if _, err := gr.CatFileCommit(sha); err != nil {
		apiError(w, http.StatusUnprocessableEntity, "unknown commit")
		return
	}

	var body struct {
		State       string `json:"state"`
		Context     string `json:"context"`
		Description string `json:"description"`
		TargetURL   string `json:"target_url"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&body); err != nil {
		apiError(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	if !validStatusStates[body.State] {
		apiError(w, http.StatusBadRequest, "state must be pending, success, failure, or error")
		return
	}
	if body.Context == "" {
		body.Context = "default"
	}
	if len(body.Context) > 255 || len(body.Description) > 1024 || len(body.TargetURL) > 2048 {
		apiError(w, http.StatusBadRequest, "context, description, or target_url too long")
		return
	}
	if body.TargetURL != "" {
		u, err := url.Parse(body.TargetURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
			apiError(w, http.StatusBadRequest, "target_url must be an http(s) URL")
			return
		}
	}

	err = store.FromContext(ctx).SetCommitStatus(ctx, db.FromContext(ctx),
		rp.ID(), sha, body.Context, body.State, body.Description, body.TargetURL, user.ID())
	if err != nil {
		log.Error("api: failed to set status", "repo", rp.Name(), "err", err)
		apiError(w, http.StatusInternalServerError, "failed to set status")
		return
	}

	// Mirror the final verdict into the repo's git-appraise CI notes so it
	// travels with clones (best-effort — never fails the status write).
	if body.State != "pending" && config.FromContext(ctx).Statuses.MirrorCINotes {
		if err := mirrorCINote(gr.Path, sha, body.Context, body.State, body.TargetURL); err != nil {
			log.Error("api: failed to mirror ci note", "repo", rp.Name(), "sha", sha, "err", err)
		}
	}
	apiJSON(w, http.StatusCreated, map[string]any{
		"sha":       sha,
		"context":   body.Context,
		"state":     body.State,
		"targetUrl": body.TargetURL,
		"creator":   user.Username(),
	})
}

// releaseMeta is a release derived from a git tag (forge-parity.md §
// Releases v1): annotated tags carry notes (the tag message, raw markdown)
// and their tagger; lightweight tags have null notes and fall back to the
// target commit's author and date.
type releaseMeta struct {
	Tag       string         `json:"tag"`
	Name      string         `json:"name"`
	Notes     *string        `json:"notes"`
	Annotated bool           `json:"annotated"`
	Tagger    *signature     `json:"tagger,omitempty"`
	Date      time.Time      `json:"date"`
	TargetSHA string         `json:"targetSha"`
	Assets    []assetMeta    `json:"assets"`
	Signature *signatureMeta `json:"signature,omitempty"`
}

// apiReleases lists the repo's tags as releases, newest first.
func apiReleases(w http.ResponseWriter, r *http.Request) {
	rp, ok := repoFromRequest(w, r)
	if !ok {
		return
	}
	gr, ok := openRepo(w, rp)
	if !ok {
		return
	}
	page, perPage := pageParams(r)
	tags, total, err := gr.ReleaseTags(page, perPage)
	if err != nil {
		log.Error("api: failed to read tags", "repo", rp.Name(), "err", err)
		apiError(w, http.StatusInternalServerError, "failed to read tags")
		return
	}
	dataPath := config.FromContext(r.Context()).DataPath
	var si *signerIndex
	if len(tags) > 0 {
		if si, err = buildSignerIndex(r.Context()); err != nil {
			log.Error("api: failed to build signer index", "err", err)
			si = nil
		}
		defer si.close()
	}
	out := make([]releaseMeta, 0, len(tags))
	for _, t := range tags {
		m := releaseMeta{
			Tag:       t.Name,
			Name:      t.Name,
			Annotated: t.Annotated,
			Date:      t.When,
			TargetSHA: t.TargetSHA,
			Assets:    listAssets(dataPath, rp.Name(), t.Name),
		}
		if si != nil && t.Annotated {
			if sig, err := gr.TagSignature(si.file, t.Name); err == nil {
				m.Signature = si.meta(sig)
			}
		}
		if t.Annotated {
			notes := t.Message
			m.Notes = &notes
		}
		if t.Tagger != nil {
			m.Tagger = &signature{Name: t.Tagger.Name, Email: t.Tagger.Email, When: t.Tagger.When}
		}
		out = append(out, m)
	}
	apiJSON(w, http.StatusOK, map[string]any{
		"page":     page,
		"perPage":  perPage,
		"total":    total,
		"releases": out,
	})
}

// filenameSafe reduces a ref or repo name to characters safe inside a
// Content-Disposition filename.
func filenameSafe(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9',
			r == '.', r == '_', r == '-':
			return r
		default:
			return '-'
		}
	}, s)
}

// apiArchive streams a `git archive` of the requested ref ("Download
// source"), honoring the same visibility rules as every other endpoint.
func apiArchive(w http.ResponseWriter, r *http.Request) {
	rp, ok := repoFromRequest(w, r)
	if !ok {
		return
	}
	gr, ok := openRepo(w, rp)
	if !ok {
		return
	}
	format := r.URL.Query().Get("format")
	if format == "" {
		format = "tar.gz"
	}
	contentType, formatOK := gitb.ArchiveFormats[format]
	if !formatOK {
		apiError(w, http.StatusBadRequest, "format must be tar.gz or zip")
		return
	}
	ref, ok := resolveRefParam(w, gr, r)
	if !ok {
		return
	}
	name := filenameSafe(path.Base(rp.Name())) + "-" + filenameSafe(ref.Name().Short())
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Disposition", `attachment; filename="`+name+`.`+format+`"`)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	// The ref is resolved to a SHA before the first byte is written; from
	// here on, failures can only be logged, not turned into an error status.
	if err := gr.WriteArchive(w, format, ref.ID); err != nil {
		log.Error("api: archive failed", "repo", rp.Name(), "ref", ref.ID, "err", err)
	}
}

// rawImageTypes are the only sniff-free content types raw serving hands to
// browsers; anything else is text/plain or a download. Notably absent: SVG,
// which can carry scripts.
var rawImageTypes = map[string]string{
	".png":  "image/png",
	".jpg":  "image/jpeg",
	".jpeg": "image/jpeg",
	".gif":  "image/gif",
	".webp": "image/webp",
}

// apiRaw streams a file's bytes directly (curl a script, hotlink a README
// image). It never serves text/html — raw content must not become a stored
// XSS vector.
func apiRaw(w http.ResponseWriter, r *http.Request) {
	rp, ok := repoFromRequest(w, r)
	if !ok {
		return
	}
	gr, ok := openRepo(w, rp)
	if !ok {
		return
	}
	ref, ok := resolveRefParam(w, gr, r)
	if !ok {
		return
	}
	p := cleanRel(r.URL.Query().Get("path"))
	if p == "" {
		apiError(w, http.StatusBadRequest, "missing path")
		return
	}
	tree, err := gr.Tree(ref)
	if err != nil {
		apiError(w, http.StatusInternalServerError, "failed to read tree")
		return
	}
	entry, err := tree.TreeEntry(p)
	if err != nil {
		apiError(w, http.StatusNotFound, "file not found")
		return
	}
	if entry.IsTree() {
		apiError(w, http.StatusBadRequest, "path is a directory")
		return
	}
	file := entry.File()
	contentType := "text/plain; charset=utf-8"
	if t, ok := rawImageTypes[strings.ToLower(path.Ext(p))]; ok {
		contentType = t
	} else if bin, _ := file.IsBinary(); bin {
		contentType = "application/octet-stream"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Content-Length", strconv.FormatInt(entry.Size(), 10))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if err := file.Pipeline(w, io.Discard); err != nil {
		log.Error("api: raw stream failed", "repo", rp.Name(), "path", p, "err", err)
	}
}

// issueListItem is the list view of a git-bug issue — the thread endpoint
// returns the full gitbug.Issue including comments.
type issueListItem struct {
	ID           string    `json:"id"`
	ShortID      string    `json:"shortId"`
	Title        string    `json:"title"`
	State        string    `json:"state"`
	Author       string    `json:"author"`
	Labels       []string  `json:"labels"`
	CreatedAt    time.Time `json:"createdAt"`
	LastEditedAt time.Time `json:"lastEdited"`
	CommentCount int       `json:"commentCount"`
}

// apiReviews lists the repo's git-appraise code reviews (read from
// refs/notes/devtools/*). A repo without review data returns an empty list,
// not an error.
func apiReviews(w http.ResponseWriter, r *http.Request) {
	rp, ok := repoFromRequest(w, r)
	if !ok {
		return
	}
	gr, ok := openRepo(w, rp)
	if !ok {
		return
	}
	state := r.URL.Query().Get("state")
	if state == "" {
		state = "open"
	}
	if state != "open" && state != "submitted" && state != "all" {
		apiError(w, http.StatusBadRequest, "state must be open, submitted, or all")
		return
	}
	reviews, err := gitappraise.Reviews(gr.Path)
	if err != nil {
		log.Error("api: failed to read git-appraise reviews", "repo", rp.Name(), "err", err)
		apiError(w, http.StatusInternalServerError, "failed to read reviews")
		return
	}
	open, submitted := 0, 0
	out := []gitappraise.Review{}
	for _, rv := range reviews {
		if rv.State == "submitted" {
			submitted++
		} else {
			open++
		}
		if state != "all" && rv.State != state {
			continue
		}
		rv.Comments = nil // list view carries counts, not threads
		out = append(out, rv)
	}
	apiJSON(w, http.StatusOK, map[string]any{
		"state":     state,
		"open":      open,
		"submitted": submitted,
		"reviews":   out,
	})
}

// apiReview returns one review thread by reviewed-commit SHA or unique
// prefix.
func apiReview(w http.ResponseWriter, r *http.Request) {
	rp, ok := repoFromRequest(w, r)
	if !ok {
		return
	}
	gr, ok := openRepo(w, rp)
	if !ok {
		return
	}
	rv, found, err := gitappraise.Get(gr.Path, strings.ToLower(mux.Vars(r)["rev"]))
	if err != nil {
		log.Error("api: failed to read git-appraise review", "repo", rp.Name(), "err", err)
		apiError(w, http.StatusInternalServerError, "failed to read review")
		return
	}
	if !found {
		apiError(w, http.StatusNotFound, "review not found")
		return
	}
	apiJSON(w, http.StatusOK, rv)
}

// apiEpics lists the repo's forge pipeline decision chains (read from
// refs/pipeline/*). A repo the pipeline never touched returns an empty list,
// not an error.
func apiEpics(w http.ResponseWriter, r *http.Request) {
	rp, ok := repoFromRequest(w, r)
	if !ok {
		return
	}
	gr, ok := openRepo(w, rp)
	if !ok {
		return
	}
	epics, err := pipeline.Epics(gr.Path)
	if err != nil {
		log.Error("api: failed to read pipeline epics", "repo", rp.Name(), "err", err)
		apiError(w, http.StatusInternalServerError, "failed to read epics")
		return
	}
	apiJSON(w, http.StatusOK, map[string]any{"epics": epics})
}

// apiEpicTimeline returns one epic's full decision history (wave chain +
// journal + gate verdict). An unknown slug 404s.
func apiEpicTimeline(w http.ResponseWriter, r *http.Request) {
	rp, ok := repoFromRequest(w, r)
	if !ok {
		return
	}
	gr, ok := openRepo(w, rp)
	if !ok {
		return
	}
	tl, found, err := pipeline.EpicTimeline(gr.Path, mux.Vars(r)["slug"])
	if err != nil {
		apiError(w, http.StatusBadRequest, "invalid epic")
		return
	}
	if !found {
		apiError(w, http.StatusNotFound, "epic not found")
		return
	}
	apiJSON(w, http.StatusOK, tl)
}

// apiIssues lists the repo's git-bug issues (read from refs/bugs/*). A repo
// that doesn't use git-bug returns an empty list, not an error.
func apiIssues(w http.ResponseWriter, r *http.Request) {
	rp, ok := repoFromRequest(w, r)
	if !ok {
		return
	}
	gr, ok := openRepo(w, rp)
	if !ok {
		return
	}
	state := r.URL.Query().Get("state")
	if state == "" {
		state = "open"
	}
	if state != "open" && state != "closed" && state != "all" {
		apiError(w, http.StatusBadRequest, "state must be open, closed, or all")
		return
	}
	issues, err := gitbug.Issues(gr.Path)
	if err != nil {
		log.Error("api: failed to read git-bug issues", "repo", rp.Name(), "err", err)
		apiError(w, http.StatusInternalServerError, "failed to read issues")
		return
	}
	open, closed := 0, 0
	out := []issueListItem{}
	for _, is := range issues {
		if is.State == "closed" {
			closed++
		} else {
			open++
		}
		if state != "all" && is.State != state {
			continue
		}
		out = append(out, issueListItem{
			ID:           is.ID,
			ShortID:      is.ShortID,
			Title:        is.Title,
			State:        is.State,
			Author:       is.Author,
			Labels:       is.Labels,
			CreatedAt:    is.CreatedAt,
			LastEditedAt: is.LastEditedAt,
			CommentCount: is.CommentCount,
		})
	}
	apiJSON(w, http.StatusOK, map[string]any{
		"state":  state,
		"open":   open,
		"closed": closed,
		"issues": out,
	})
}

// apiIssue returns one issue thread by full id or unique id prefix.
func apiIssue(w http.ResponseWriter, r *http.Request) {
	rp, ok := repoFromRequest(w, r)
	if !ok {
		return
	}
	gr, ok := openRepo(w, rp)
	if !ok {
		return
	}
	issue, found, err := gitbug.Get(gr.Path, mux.Vars(r)["id"])
	if err != nil {
		log.Error("api: failed to read git-bug issue", "repo", rp.Name(), "err", err)
		apiError(w, http.StatusInternalServerError, "failed to read issue")
		return
	}
	if !found {
		apiError(w, http.StatusNotFound, "issue not found")
		return
	}
	apiJSON(w, http.StatusOK, issue)
}

func apiReadme(w http.ResponseWriter, r *http.Request) {
	rp, ok := repoFromRequest(w, r)
	if !ok {
		return
	}
	gr, ok := openRepo(w, rp)
	if !ok {
		return
	}
	ref, ok := resolveRefParam(w, gr, r)
	if !ok {
		return
	}
	content, p, err := backend.Readme(rp, ref)
	if err != nil || p == "" {
		apiError(w, http.StatusNotFound, "no readme")
		return
	}
	apiJSON(w, http.StatusOK, map[string]any{"path": p, "content": content})
}
