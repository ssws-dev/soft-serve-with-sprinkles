package git

import "github.com/aymanbagabas/git-module"

// ResolveRef resolves a revision to a *Reference usable with Tree, TreePath,
// CommitsByPage, CountCommits and Diff. rev may be a branch or tag (short or
// full name), or any commit-ish such as a SHA. An empty rev (or "HEAD")
// resolves to the repository's HEAD.
//
// Named refs are matched first so the resulting Reference keeps a proper
// refspec (e.g. refs/heads/main); otherwise the revision is resolved to a
// commit and a detached Reference pointing at it is returned.
func (r *Repository) ResolveRef(rev string) (*Reference, error) {
	if rev == "" || rev == HEAD {
		return r.HEAD()
	}
	if refs, err := r.References(); err == nil {
		for _, ref := range refs {
			if ref.Name().Short() == rev || ref.Name().String() == rev {
				return ref, nil
			}
		}
	}
	c, err := r.CatFileCommit(rev)
	if err != nil {
		return nil, err
	}
	return &Reference{
		Reference: &git.Reference{ID: c.ID.String(), Refspec: rev},
		path:      r.Path,
	}, nil
}
