package web

import (
	"net/http"

	"github.com/charmbracelet/soft-serve/pkg/access"
	"github.com/charmbracelet/soft-serve/pkg/backend"
)

// Tenant landing page: a Markdown file in one of the tenant's own repos that
// the web home page renders at the tenant root (config `tenants[].landing`).
// The content lives in git, so editing it is a push; the server just reads
// the file at request time like the README endpoint does.

// landingMeta is the `landing` object inside GET /api/v1/meta's tenant
// block, present only when the tenant has a landing page configured.
type landingMeta struct {
	HideRepos bool `json:"hide_repos"`
}

// apiLanding returns the tenant's landing page source.
// GET /api/v1/landing — 404 on the bare instance, on a tenant without a
// landing block, and whenever the file cannot be read as the requester
// (missing repo, unreadable repo, missing ref or file, binary file).
func apiLanding(w http.ResponseWriter, r *http.Request) {
	t := tenantFromContext(r.Context())
	if t == nil || t.Landing == nil {
		apiError(w, http.StatusNotFound, "no landing page")
		return
	}
	ctx := r.Context()
	be := backend.FromContext(ctx)
	name := t.Landing.Repo
	if be.AccessLevelForUser(ctx, name, authedUser(r)) < access.ReadOnlyAccess {
		apiError(w, http.StatusNotFound, "no landing page")
		return
	}
	rp, err := be.Repository(ctx, name)
	if err != nil {
		apiError(w, http.StatusNotFound, "no landing page")
		return
	}
	gr, err := rp.Open()
	if err != nil {
		apiError(w, http.StatusInternalServerError, "failed to open repository")
		return
	}
	ref, err := gr.ResolveRef(t.Landing.Ref)
	if err != nil {
		apiError(w, http.StatusNotFound, "no landing page")
		return
	}

	p := t.Landing.Path
	var content string
	if p == "" {
		content, p, err = backend.Readme(rp, ref)
		if err != nil || p == "" {
			apiError(w, http.StatusNotFound, "no landing page")
			return
		}
	} else {
		tree, err := gr.Tree(ref)
		if err != nil {
			apiError(w, http.StatusInternalServerError, "failed to read tree")
			return
		}
		entry, err := tree.TreeEntry(p)
		if err != nil || entry.IsTree() {
			apiError(w, http.StatusNotFound, "no landing page")
			return
		}
		file := entry.File()
		if bin, _ := file.IsBinary(); bin {
			apiError(w, http.StatusNotFound, "no landing page")
			return
		}
		b, err := file.Contents()
		if err != nil {
			apiError(w, http.StatusInternalServerError, "failed to read file")
			return
		}
		content = string(b)
	}
	apiJSON(w, http.StatusOK, map[string]any{
		"repo":    rp.Name(),
		"ref":     ref.Name().Short(),
		"path":    p,
		"content": content,
	})
}
