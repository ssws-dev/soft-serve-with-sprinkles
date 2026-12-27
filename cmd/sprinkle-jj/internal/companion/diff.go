package companion

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
)

// The diff of one change that is in progress. The commits are in the
// companion's Git mirror of the forge repository (the sync writes every jj
// commit there), so plain git computes it. The answer has the same stats,
// files and patch fields as the forge's own commit API, so the web UI shows
// it with the same viewer.

type diffFile struct {
	Name      string `json:"name"`
	OldName   string `json:"oldName,omitempty"`
	Additions int    `json:"additions"`
	Deletions int    `json:"deletions"`
	Binary    bool   `json:"binary"`
	Status    string `json:"status"`
}

type diffStats struct {
	Files     int `json:"files"`
	Additions int `json:"additions"`
	Deletions int `json:"deletions"`
}

type wipDiff struct {
	ID          string     `json:"id"`
	ChangeID    string     `json:"change_id,omitempty"`
	Description string     `json:"description"`
	Author      string     `json:"author"`
	Email       string     `json:"email,omitempty"`
	When        int64      `json:"when"`
	Parents     []string   `json:"parents"`
	Stats       diffStats  `json:"stats"`
	Files       []diffFile `json:"files"`
	Patch       string     `json:"patch"`
	// Truncated is true when the patch was cut at patchLimit. Stats and
	// files still cover the whole change.
	Truncated bool `json:"truncated,omitempty"`
}

const (
	patchLimit = 1 << 20
	// The tree with nothing in it: what a commit without parents is compared to.
	emptyTree = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"
)

var (
	wipDiffPathRe = regexp.MustCompile(`^/jj/v1/repos/(.+)/wip/([0-9a-f]{40})$`)
	authorRe      = regexp.MustCompile(`^(.*?) ?<([^>]*)> (\d+) [+-]\d{4}$`)
)

// plainGit runs git on a mirror and returns what it printed. It needs no
// forge token: everything it reads is already in the mirror.
func plainGit(dir string, args ...string) ([]byte, error) {
	cmd := exec.Command("git", append([]string{"--git-dir", dir, "-c", "core.quotePath=false"}, args...)...)
	return cmd.Output()
}

// diffOf describes commit id in the Git repository at dir against its first
// parent. ok is false when the repository has no such commit.
func diffOf(dir, id string) (d wipDiff, ok bool) {
	raw, err := plainGit(dir, "cat-file", "commit", id)
	if err != nil {
		return d, false
	}
	d = wipDiff{ID: id, Parents: []string{}, Files: []diffFile{}}
	head, body, _ := bytes.Cut(raw, []byte("\n\n"))
	d.Description = strings.TrimRight(string(body), "\n")
	for _, line := range strings.Split(string(head), "\n") {
		key, val, _ := strings.Cut(line, " ")
		switch key {
		case "parent":
			d.Parents = append(d.Parents, val)
		case "author":
			if m := authorRe.FindStringSubmatch(val); m != nil {
				d.Author, d.Email = m[1], m[2]
				d.When, _ = strconv.ParseInt(m[3], 10, 64)
			}
		case "change-id":
			d.ChangeID = val
		}
	}
	base := emptyTree
	if len(d.Parents) > 0 {
		base = d.Parents[0]
	}

	// Names and what happened to each: "M\0path\0" or "R100\0old\0new\0".
	names, err := plainGit(dir, "diff-tree", "-r", "-M", "--name-status", "-z", base, id)
	if err != nil {
		return d, false
	}
	at := map[string]int{}
	f := strings.Split(strings.TrimRight(string(names), "\x00"), "\x00")
	for i := 0; i+1 < len(f); i += 2 {
		df := diffFile{Name: f[i+1], Status: "modified"}
		switch f[i][0] {
		case 'A':
			df.Status = "added"
		case 'D':
			df.Status = "deleted"
		case 'R', 'C':
			if i+2 >= len(f) {
				continue
			}
			df.Status, df.OldName, df.Name = "renamed", f[i+1], f[i+2]
			i++
		}
		at[df.Name] = len(d.Files)
		d.Files = append(d.Files, df)
	}
	// Line counts: "3\t1\tpath\0", or "3\t1\t\0old\0new\0" for a rename;
	// "-\t-\t" for a binary file.
	counts, err := plainGit(dir, "diff-tree", "-r", "-M", "--numstat", "-z", base, id)
	if err != nil {
		return d, false
	}
	f = strings.Split(strings.TrimRight(string(counts), "\x00"), "\x00")
	for i := 0; i < len(f); i++ {
		p := strings.SplitN(f[i], "\t", 3)
		if len(p) != 3 {
			continue
		}
		name := p[2]
		if name == "" { // a rename: the two names follow
			if i+2 >= len(f) {
				break
			}
			name = f[i+2]
			i += 2
		}
		n, known := at[name]
		if !known {
			continue
		}
		if p[0] == "-" {
			d.Files[n].Binary = true
			continue
		}
		d.Files[n].Additions, _ = strconv.Atoi(p[0])
		d.Files[n].Deletions, _ = strconv.Atoi(p[1])
		d.Stats.Additions += d.Files[n].Additions
		d.Stats.Deletions += d.Files[n].Deletions
	}
	d.Stats.Files = len(d.Files)

	patch, err := plainGit(dir, "diff-tree", "-r", "-M", "-p", "--no-color", "--no-ext-diff", base, id)
	if err != nil {
		return d, false
	}
	if len(patch) > patchLimit {
		patch, d.Truncated = patch[:patchLimit], true
		if nl := bytes.LastIndexByte(patch, '\n'); nl >= 0 {
			patch = patch[:nl+1]
		}
	}
	d.Patch = strings.ToValidUTF8(string(patch), "\uFFFD")
	return d, true
}

// wipDiff answers GET /jj/v1/repos/<forge repo>/wip/<commit>. The rule is
// the one the work-in-progress list uses: the caller may push to the forge
// repository, and the repository is used with jj. Every refusal, and a
// commit the mirror does not have, is the same "not found".
func (s *Service) wipDiff(w http.ResponseWriter, r *http.Request, repo, id string) {
	if !s.maySeeWip(r, repo) {
		http.Error(w, `{"error":"not found"}`, http.StatusNotFound)
		return
	}
	d, ok := diffOf(s.mirror(repo), id)
	if !ok {
		http.Error(w, `{"error":"not found"}`, http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(d)
}

// maySeeWip reports whether the caller may see a forge repository's work in
// progress: a valid token that may push there, and a repository somebody has
// used with jj.
func (s *Service) maySeeWip(r *http.Request, repo string) bool {
	auth := r.Header.Get("Authorization")
	token := strings.TrimPrefix(strings.TrimPrefix(auth, "Bearer "), "token ")
	s.mu.Lock()
	known := s.repos[repo] != nil
	s.mu.Unlock()
	return repoNameRe.MatchString(repo) && s.whoami(token) != "" && s.canWrite(token, repo) && known
}
