package companion

import (
	"errors"
	"fmt"
	"log"
	"sort"
	"strings"

	"ssws.dev/soft/cmd/sprinkle-jj/internal/bridge"
)

// Tick runs one round of the sync, for every user of every repository, and
// then starts the runs that repositories have asked to have started for them.
func (s *Service) Tick() {
	s.sync()
	s.autoRun()
}

func (s *Service) sync() {
	s.work.Lock()
	defer s.work.Unlock()
	type job struct {
		repo, project, user string
		ur                  userRepo
	}
	var jobs []job
	s.mu.Lock()
	for name, rs := range s.repos {
		for u, ur := range rs.Users {
			jobs = append(jobs, job{name, rs.Project, u, *ur})
		}
	}
	s.mu.Unlock()
	sort.Slice(jobs, func(i, j int) bool { return jobs[i].repo+jobs[i].user < jobs[j].repo+jobs[j].user })
	fps := map[string]string{}
	for _, j := range jobs {
		fp, seen := fps[j.repo]
		if !seen {
			var err error
			if fp, err = s.fetch(j.repo); err != nil {
				log.Printf("sync %s: %v", j.repo, err)
			}
			fps[j.repo] = fp
		}
		if fp == "" {
			continue
		}
		lastOp, lastGit, fails := j.ur.LastOp, j.ur.LastGit, j.ur.fails
		b := bridge.New(s.ctx, s.be, s.ops, j.project, s.mirror(j.repo))
		op, err := b.OpHead(j.ur.Repo)
		switch {
		case errors.Is(err, bridge.ErrDivergent):
			// A client's next command settles this; until then, wait.
		case err != nil:
			log.Printf("sync %s/%s: %v", j.repo, j.user, err)
		case op != lastOp:
			pushed, perr := s.toGit(b, j.repo, j.user, j.ur.Repo, j.ur.Synced)
			switch {
			case errors.Is(perr, errNoToken):
				if !s.waiting[j.repo+"/"+j.user] {
					log.Printf("sync %s/%s to Git: %v", j.repo, j.user, perr)
				}
				s.waiting[j.repo+"/"+j.user] = true
			case perr != nil:
				log.Printf("sync %s/%s to Git: %v", j.repo, j.user, perr)
				fails++
			}
			if perr == nil {
				delete(s.waiting, j.repo+"/"+j.user)
			}
			if perr == nil || (fails >= 3 && !errors.Is(perr, errNoToken)) {
				lastOp, fails = op, 0
			}
			if pushed {
				if fp, err = s.fetch(j.repo); err == nil {
					fps[j.repo] = fp
				}
			}
		}
		fp = fps[j.repo]
		synced := j.ur.Synced
		if fp != "" && fp != lastGit {
			if err := s.importGit(j.repo, j.project, j.ur.Repo); err != nil {
				log.Printf("sync %s/%s from Git: %v", j.repo, j.user, err)
			} else {
				log.Printf("sync %s/%s: imported forge branches", j.repo, j.user)
				// A branch gone from the forge keeps its last entry, so the
				// bookmark it leaves behind here still counts as unmoved.
				merged := map[string]string{}
				for name, id := range synced {
					merged[name] = id
				}
				for name, id := range s.branches(j.repo) {
					merged[name] = id
				}
				lastGit, synced = fp, merged
			}
		}
		s.mu.Lock()
		if rs := s.repos[j.repo]; rs != nil && rs.Users[j.user] != nil {
			ur := rs.Users[j.user]
			if ur.LastOp != lastOp || ur.LastGit != lastGit {
				ur.LastOp, ur.LastGit, ur.Synced = lastOp, lastGit, synced
				s.save()
			}
			ur.fails = fails
		}
		s.mu.Unlock()
	}
}

// toGit writes a user's jj repository into the mirror and pushes each
// bookmark the user moved, if it is a new branch or a fast-forward of the
// forge's, or a rewrite of a branch nobody else has moved. It never deletes.
func (s *Service) toGit(b *bridge.Bridge, repo, user, jjRepo string, synced map[string]string) (pushed bool, err error) {
	v, err := b.Sync(jjRepo)
	if err != nil {
		return false, err
	}
	for _, n := range v.Notes {
		log.Printf("sync %s/%s: left alone: %s", repo, user, n)
	}
	dir := s.mirror(repo)
	for _, id := range v.Heads {
		_, _ = s.git(dir, "update-ref", "refs/jj/"+user+"/heads/"+id, id)
	}
	var specs, leases []string
	names := make([]string, 0, len(v.Bookmarks))
	for name := range v.Bookmarks {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		target := v.Bookmarks[name]
		if out, err := s.git(dir, "check-ref-format", "refs/heads/"+name); err != nil {
			log.Printf("sync %s/%s: bookmark %q is not a branch name: %s", repo, user, name, out)
			continue
		}
		if synced[name] == target {
			continue // where the forge last had it: not the user's move
		}
		have, err := s.git(dir, "rev-parse", "-q", "--verify", "refs/heads/"+name)
		switch {
		case err != nil: // the forge has no such branch
		case have == target:
			continue
		default:
			_, notFF := s.git(dir, "merge-base", "--is-ancestor", have, target)
			_, notBehind := s.git(dir, "merge-base", "--is-ancestor", target, have)
			switch {
			case notFF == nil: // a fast-forward
			case notBehind == nil:
				continue // behind the forge: the import brings the forge's side
			case synced[name] == have:
				// Rewritten here, and nobody else has moved the branch since
				// this repository last agreed with it: what `jj git push`
				// does too. The forge's own branch rules still apply.
				specs = append(specs, "+"+target+":refs/heads/"+name)
				leases = append(leases, "--force-with-lease=refs/heads/"+name+":"+have)
				continue
			default:
				log.Printf("sync %s/%s: bookmark %s and the forge's branch have diverged; not pushed", repo, user, name)
				continue
			}
		}
		specs = append(specs, target+":refs/heads/"+name)
	}
	if len(specs) == 0 {
		return false, nil
	}
	// As the user, or not at all. A user's token is seen on every call their
	// client makes, so one is at hand whenever they have just moved a
	// bookmark; after a restart the push waits for their next command.
	token := s.tokenOf(user)
	if token == "" || !s.canWrite(token, repo) {
		return false, errNoToken
	}
	args := append([]string{"push", "--porcelain"}, leases...)
	out, err := s.gitAs(token, dir, append(append(args, s.forge+"/"+repo+".git"), specs...)...)
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "*\t") || strings.HasPrefix(line, " \t") || strings.HasPrefix(line, "!\t") || strings.HasPrefix(line, "+\t") {
			log.Printf("sync %s/%s: push %s", repo, user, strings.ReplaceAll(line, "\t", " "))
		}
	}
	if err != nil {
		return true, fmt.Errorf("push: %v: %s", err, lastLine([]byte(out)))
	}
	return true, nil
}

var errNoToken = errors.New("no usable token of the user's yet; waiting for their next command")
