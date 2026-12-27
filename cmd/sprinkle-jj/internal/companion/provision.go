package companion

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"path/filepath"
	"strings"
)

func (s *Service) provision(w http.ResponseWriter, r *http.Request) {
	repo := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/jj/v1/repos/"), "/")
	auth := r.Header.Get("Authorization")
	token := strings.TrimPrefix(strings.TrimPrefix(auth, "Bearer "), "token ")
	user := s.whoami(token)
	if r.Method != http.MethodPost || !repoNameRe.MatchString(repo) || strings.Contains(repo, "..") ||
		user == "" || !s.canWrite(token, repo) {
		// One answer for every refusal.
		http.Error(w, `{"error":"not found"}`, http.StatusNotFound)
		return
	}
	s.sawToken(user, token)
	s.work.Lock()
	defer s.work.Unlock()
	s.mu.Lock()
	rs := s.repos[repo]
	if rs == nil {
		rs = &repoState{Project: uuid(), Users: map[string]*userRepo{}}
	}
	ur := rs.Users[user]
	s.mu.Unlock()
	created := false
	if ur == nil {
		fp, err := s.fetch(repo)
		if err == nil {
			ur = &userRepo{Repo: uuid(), LastGit: fp, Synced: s.branches(repo)}
			err = s.importGit(repo, rs.Project, ur.Repo)
		}
		if err != nil {
			log.Printf("provision %s for %s: %v", repo, user, err)
			http.Error(w, `{"error":"could not create the repository"}`, http.StatusBadGateway)
			return
		}
		s.mu.Lock()
		rs.Users[user] = ur
		s.repos[repo] = rs
		s.save()
		s.mu.Unlock()
		created = true
		log.Printf("provisioned %s for %s: project %s repo %s", repo, user, rs.Project, ur.Repo)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"forge_repo": repo, "user": user, "created": created,
		"server": s.public, "project_id": rs.Project, "repo_id": ur.Repo,
		"clone": fmt.Sprintf("jj server clone --server %s %s %s", s.public, ur.Repo, filepath.Base(repo)),
	})
}
