package web

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"ssws.dev/soft/pkg/cigrant"
	"ssws.dev/soft/pkg/config"
	"ssws.dev/soft/pkg/db"
	"ssws.dev/soft/pkg/store"
)

type checksReply struct {
	Checks []struct {
		SHA       string `json:"sha"`
		ShortSHA  string `json:"shortSha"`
		Context   string `json:"context"`
		State     string `json:"state"`
		TargetURL string `json:"targetUrl"`
		HasLog    bool   `json:"hasLog"`
		Summary   string `json:"summary"`
	} `json:"checks"`
	Page    int  `json:"page"`
	HasMore bool `json:"hasMore"`
}

func (f *sameAnswerFixture) checks(t *testing.T, caller, repo, query string) (checksReply, int) {
	t.Helper()
	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet,
		"/api/v1/repos/"+repo+"/checks"+query, nil)
	if auth := f.callers[caller](repo); auth != "" {
		req.Header.Set("Authorization", auth)
	}
	w := httptest.NewRecorder()
	f.handler.ServeHTTP(w, req)
	var out checksReply
	if w.Code == http.StatusOK {
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
	} else if strings.Contains(w.Body.String(), "ctx-") {
		t.Fatalf("a %d answer lists checks: %s", w.Code, w.Body.String())
	}
	return out, w.Code
}

// The checks list is a repository's statuses, newest report first, in
// pages, for those who may read the repository and nobody else.
func TestChecksList(t *testing.T) {
	f := newSameAnswerFixture(t)
	cfg := config.FromContext(f.ctx)
	cfg.Statuses.RunnerURL = "https://ci.test"
	cfg.Statuses.GrantSecret = "shared"
	owner, err := f.be.User(f.ctx, "owner")
	if err != nil {
		t.Fatal(err)
	}
	rp, err := f.be.Repository(f.ctx, hiddenName)
	if err != nil {
		t.Fatal(err)
	}
	// Five commits' worth of statuses, reported in order; the first is
	// then reported again, which makes it the newest.
	tick := 0
	sha := func(i int) string { return fmt.Sprintf("%040x", i+1) }
	set := func(i int, state string) {
		t.Helper()
		link := "https://elsewhere.test/b/" + fmt.Sprint(i)
		if i%2 == 0 {
			link = fmt.Sprintf("https://ci.test/runs/team__secret/%d", i)
		}
		if err := store.FromContext(f.ctx).SetCommitStatus(f.ctx, db.FromContext(f.ctx),
			rp.ID(), sha(i), fmt.Sprintf("ctx-%d", i), state, "", link, owner.ID()); err != nil {
			t.Fatal(err)
		}
		// updated_at has one-second resolution; order by it must not
		// depend on that.
		if _, err := db.FromContext(f.ctx).ExecContext(f.ctx,
			db.FromContext(f.ctx).Rebind(`UPDATE commit_statuses SET updated_at = ? WHERE repo_id = ? AND sha = ?`),
			fmt.Sprintf("2026-12-25 00:00:%02d", tick), rp.ID(), sha(i)); err != nil {
			t.Fatal(err)
		}
		tick++
	}
	for i := 0; i < 5; i++ {
		set(i, "pending")
	}
	set(0, "success")

	first, code := f.checks(t, "owner-token", hiddenName, "?per_page=3")
	if code != http.StatusOK || len(first.Checks) != 3 || !first.HasMore || first.Page != 1 {
		t.Fatalf("page 1: %d %+v", code, first)
	}
	var order []string
	for _, c := range first.Checks {
		order = append(order, c.Context+":"+c.State)
	}
	if got := strings.Join(order, " "); got != "ctx-0:success ctx-4:pending ctx-3:pending" {
		t.Fatalf("order = %s", got)
	}
	top := first.Checks[0]
	if top.SHA != sha(0) || top.ShortSHA != sha(0)[:7] || !top.HasLog || !strings.Contains(top.TargetURL, cigrant.Param+"=") {
		t.Fatalf("newest check = %+v", top)
	}
	if elsewhere := first.Checks[2]; elsewhere.HasLog || strings.Contains(elsewhere.TargetURL, cigrant.Param+"=") {
		t.Fatalf("a link outside the runner got a log or a grant: %+v", elsewhere)
	}

	second, code := f.checks(t, "owner-token", hiddenName, "?per_page=3&page=2")
	if code != http.StatusOK || len(second.Checks) != 2 || second.HasMore {
		t.Fatalf("page 2: %d %+v", code, second)
	}
	if past, _ := f.checks(t, "owner-token", hiddenName, "?per_page=3&page=3"); len(past.Checks) != 0 || past.HasMore {
		t.Fatalf("past the end: %+v", past)
	}

	// A repository with no statuses has an empty list, not an error.
	if none, code := f.checks(t, "owner-token", "other/public", ""); code != http.StatusOK || len(none.Checks) != 0 {
		t.Fatalf("no statuses: %d %+v", code, none)
	}
	// Nobody who cannot read the repository sees any of it.
	for _, caller := range []string{"anonymous", "stranger-token", "bad-token"} {
		if _, code := f.checks(t, caller, hiddenName, ""); code != http.StatusNotFound {
			t.Fatalf("%s: %d", caller, code)
		}
	}
}
