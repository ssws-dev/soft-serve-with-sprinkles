package companion

import (
	"encoding/hex"
	"encoding/json"
	"net/http"
	"sort"
	"strings"

	"ssws.dev/soft/cmd/sprinkle-jj/internal/bridge"
	"ssws.dev/soft/cmd/sprinkle-jj/internal/pb"
)

// Work in progress: what each user of a forge repository has in jj that is
// not on any of the forge's branches yet.

type wipCommit struct {
	ID          string   `json:"id"`
	ChangeID    string   `json:"change_id"`
	Subject     string   `json:"subject"`
	Author      string   `json:"author"`
	When        int64    `json:"when"` // seconds since the epoch
	Conflict    bool     `json:"conflict,omitempty"`
	Empty       bool     `json:"empty,omitempty"`
	WorkingCopy []string `json:"working_copy,omitempty"` // workspaces sitting on it
	Bookmarks   []string `json:"bookmarks,omitempty"`
	// CI is the last run of this commit that was asked for here, if any;
	// failing that, the last run of an earlier version of the change, which
	// then names the commit it ran.
	CI *ciStatus `json:"ci,omitempty"`
	// Preview is the newest site a run of this change built.
	Preview *wipPreview `json:"preview,omitempty"`
	// committed is when this version of the change was written.
	committed int64
}

type wipPreview struct {
	// URL opens the preview for whoever has it, until the grant in it runs
	// out: it is the link to look at and the link to send to somebody.
	URL       string `json:"url"`
	Commit    string `json:"commit"`     // the version that was built
	Current   bool   `json:"current"`    // whether that is this commit
	UpdatedAt int64  `json:"updated_at"` // seconds since the epoch
	Expires   int64  `json:"expires"`    // when the link stops working
}

type wipStack struct {
	// Commits from the newest down to the first one not on the forge.
	Commits []wipCommit `json:"commits"`
	// Base is the commit on the forge the stack grows from, and the forge
	// branches that point at it.
	Base         string   `json:"base,omitempty"`
	BaseBranches []string `json:"base_branches,omitempty"`
	More         bool     `json:"more,omitempty"` // the stack is longer than shown
}

type wipBookmark struct {
	Name   string `json:"name"`
	Target string `json:"target,omitempty"`
	// State: "pushed" (the forge's branch is there too), "new" (no such
	// branch on the forge), "differs", or "conflicted".
	State string `json:"state"`
}

type wipUser struct {
	User string `json:"user"`
	// Settling is true while the repository has several operation heads; the
	// user's next jj command merges them.
	Settling  bool          `json:"settling,omitempty"`
	Stacks    []wipStack    `json:"stacks"`
	Bookmarks []wipBookmark `json:"bookmarks"`
}

const wipStackLimit = 30

func (s *Service) wip(w http.ResponseWriter, r *http.Request) {
	repo := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/jj/v1/repos/"), "/wip")
	auth := r.Header.Get("Authorization")
	token := strings.TrimPrefix(strings.TrimPrefix(auth, "Bearer "), "token ")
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
	// The same rule as the front door, and one answer for every refusal,
	// including a repository nobody has used with jj.
	if !repoNameRe.MatchString(repo) || s.whoami(token) == "" || !s.canWrite(token, repo) || rs == nil {
		http.Error(w, `{"error":"not found"}`, http.StatusNotFound)
		return
	}
	out := s.wipUsers(repo, project, users)
	if s.runner != "" {
		s.withRuns(repo, out)
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	// "ci" tells the page whether a change can be run here at all, and
	// "auto" whether this repository's changes are run without being asked.
	_ = json.NewEncoder(w).Encode(map[string]any{"forge_repo": repo, "users": out, "ci": s.runner != "",
		"auto": s.runner != "" && s.auto.get(repo).On})
}

// wipUsers lists the work in progress of every user of a repository.
func (s *Service) wipUsers(repo, project string, users map[string]string) []wipUser {
	forge := s.branches(repo)
	tips := map[string][]string{}
	for name, id := range forge {
		tips[id] = append(tips[id], name)
	}
	names := make([]string, 0, len(users))
	for u := range users {
		names = append(names, u)
	}
	sort.Strings(names)
	out := make([]wipUser, 0, len(names))
	for _, u := range names {
		out = append(out, s.wipOf(repo, project, u, users[u], forge, tips))
	}
	return out
}

// withRuns puts each commit's run and its change's newest preview on the
// list. The caller has been allowed to see the work, so the links carry
// what opens them.
func (s *Service) withRuns(repo string, users []wipUser) {
	runs := s.ci.of(repo)
	type of struct {
		commit string
		st     ciStatus
	}
	latest, built := map[string]of{}, map[string]of{} // by change
	for id, st := range runs {
		if st.ChangeID == "" {
			continue
		}
		if cur, ok := latest[st.ChangeID]; !ok || st.UpdatedAt > cur.st.UpdatedAt {
			latest[st.ChangeID] = of{id, st}
		}
		if st.Preview != "" {
			if cur, ok := built[st.ChangeID]; !ok || st.UpdatedAt > cur.st.UpdatedAt {
				built[st.ChangeID] = of{id, st}
			}
		}
	}
	for i := range users {
		for j := range users[i].Stacks {
			for k := range users[i].Stacks[j].Commits {
				c := &users[i].Stacks[j].Commits[k]
				st, ok := runs[c.ID]
				if !ok {
					var earlier of
					if earlier, ok = latest[c.ChangeID]; ok {
						st = earlier.st
						st.Commit = earlier.commit
					}
				}
				if ok {
					st.TargetURL = s.withGrant(st.TargetURL, repo)
					st.Preview = ""
					c.CI = &st
				}
				// The newest build of the change, and this commit's own when
				// it is no older (two reports can share a second).
				b, ok := built[c.ChangeID]
				if own, ran := runs[c.ID]; ran && own.Preview != "" && (!ok || c.ChangeID == "" || own.UpdatedAt >= b.st.UpdatedAt) {
					b, ok = of{c.ID, own}, true
				} else if c.ChangeID == "" {
					ok = false
				}
				if ok {
					if link, exp := s.previewLink(b.st.Preview); link != "" {
						c.Preview = &wipPreview{URL: link, Commit: b.commit, Current: b.commit == c.ID,
							UpdatedAt: b.st.UpdatedAt, Expires: exp.Unix()}
					}
				}
			}
		}
	}
}

func (s *Service) wipOf(repo, project, user, jjRepo string, forge map[string]string, tips map[string][]string) wipUser {
	res := wipUser{User: user, Stacks: []wipStack{}, Bookmarks: []wipBookmark{}}
	heads, err := s.ops.GetOpHeads(s.ctx, &pb.GetOpHeadsRequest{RepoId: jjRepo})
	if err != nil {
		return res
	}
	if len(heads.OpHeadIds) != 1 {
		res.Settling = true
		return res
	}
	op, err := s.ops.ReadOperation(s.ctx, &pb.ReadOperationRequest{RepoId: jjRepo, OperationId: heads.OpHeadIds[0]})
	if err != nil {
		return res
	}
	vr, err := s.ops.ReadView(s.ctx, &pb.ReadViewRequest{RepoId: jjRepo, ViewId: op.Operation.ViewId})
	if err != nil {
		return res
	}
	view := vr.View

	at := map[string][]string{} // commit -> workspaces
	for ws, id := range view.WcCommitIds {
		at[hex.EncodeToString(id)] = append(at[hex.EncodeToString(id)], ws)
	}
	marks := map[string][]string{} // commit -> bookmarks
	for name, t := range view.LocalBookmarks {
		b := wipBookmark{Name: name}
		switch {
		case len(t.Adds) != 1 || len(t.Removes) != 0:
			b.State = "conflicted"
		default:
			b.Target = hex.EncodeToString(t.Adds[0].CommitId)
			marks[b.Target] = append(marks[b.Target], name)
			switch have, ok := forge[name]; {
			case !ok:
				b.State = "new"
			case have == b.Target:
				b.State = "pushed"
			default:
				b.State = "differs"
			}
		}
		// A bookmark that only mirrors the forge is not news.
		if b.State != "pushed" {
			res.Bookmarks = append(res.Bookmarks, b)
		}
	}
	sort.Slice(res.Bookmarks, func(i, j int) bool { return res.Bookmarks[i].Name < res.Bookmarks[j].Name })

	commits := map[string]*pb.Commit{}
	read := func(id string) *pb.Commit {
		if c, ok := commits[id]; ok {
			return c
		}
		raw, _ := hex.DecodeString(id)
		cr, err := s.be.ReadCommit(s.ctx, &pb.ReadCommitRequest{ProjectId: project, CommitId: raw})
		if err != nil {
			commits[id] = nil
			return nil
		}
		commits[id] = cr.Commit
		return cr.Commit
	}
	not := make([]string, 0, len(forge))
	for _, id := range forge {
		not = append(not, "^"+id)
	}
	sort.Strings(not)
	dir := s.mirror(repo)
	seen := map[string]bool{}
	for _, h := range view.HeadIds {
		head := hex.EncodeToString(h)
		if strings.Trim(head, "0") == "" {
			continue
		}
		// What this head has that no forge branch has, newest first. The
		// mirror holds the head's commits from the last sync; a head too new
		// for that, or one the bridge cannot write, is shown alone.
		ids := []string{head}
		if out, err := s.git(dir, append([]string{"rev-list", "--topo-order", "--max-count", "31", head}, not...)...); err == nil {
			ids = strings.Fields(out)
		} else if _, onForge := tips[head]; onForge {
			ids = nil
		}
		st := wipStack{}
		if len(ids) > wipStackLimit {
			ids, st.More = ids[:wipStackLimit], true
		}
		for _, id := range ids {
			c := read(id)
			if c == nil {
				continue
			}
			wc := wipCommit{ID: id, ChangeID: bridge.ChangeID(c.ChangeId), Author: c.GetAuthor().GetName(),
				When: c.GetAuthor().GetTimestamp().GetMillisSinceEpoch() / 1000, Conflict: len(c.RootTreeId) > 1,
				WorkingCopy: at[id], Bookmarks: marks[id],
				committed: c.GetCommitter().GetTimestamp().GetMillisSinceEpoch() / 1000}
			wc.Subject, _, _ = strings.Cut(c.Description, "\n")
			if len(c.RootTreeId) == 1 && len(c.ParentCommitIds) == 1 {
				if p := read(hex.EncodeToString(c.ParentCommitIds[0])); p != nil && len(p.RootTreeId) == 1 {
					wc.Empty = string(p.RootTreeId[0]) == string(c.RootTreeId[0])
				}
			}
			sort.Strings(wc.WorkingCopy)
			sort.Strings(wc.Bookmarks)
			st.Commits = append(st.Commits, wc)
		}
		// The fresh, empty, undescribed commit jj keeps on top is not work.
		for len(st.Commits) > 0 && st.Commits[0].Empty && st.Commits[0].Subject == "" && len(st.Commits[0].Bookmarks) == 0 {
			st.Commits = st.Commits[1:]
		}
		if len(st.Commits) == 0 || seen[st.Commits[0].ID] {
			continue
		}
		seen[st.Commits[0].ID] = true
		if !st.More {
			if c := read(st.Commits[len(st.Commits)-1].ID); c != nil && len(c.ParentCommitIds) > 0 {
				st.Base = hex.EncodeToString(c.ParentCommitIds[0])
				st.BaseBranches = append([]string{}, tips[st.Base]...)
				sort.Strings(st.BaseBranches)
			}
		}
		res.Stacks = append(res.Stacks, st)
	}
	sort.Slice(res.Stacks, func(i, j int) bool { return res.Stacks[i].Commits[0].When > res.Stacks[j].Commits[0].When })
	return res
}
