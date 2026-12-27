package companion

import (
	"net/http"
	"testing"
)

func TestProvisionRefusals(t *testing.T) {
	w := newWorld(t)
	for _, c := range []struct{ name, method, token, path string }{
		{"no token", http.MethodPost, "", "/jj/v1/repos/" + appRepo},
		{"a token the forge does not know", http.MethodPost, "tok-nobody", "/jj/v1/repos/" + appRepo},
		{"someone who may only read", http.MethodPost, carolToken, "/jj/v1/repos/" + appRepo},
		{"the service's own token", http.MethodPost, svcToken, "/jj/v1/repos/" + appRepo},
		{"a repository the caller may not push to", http.MethodPost, aliceToken, "/jj/v1/repos/team/other"},
		{"a repository that does not exist", http.MethodPost, aliceToken, "/jj/v1/repos/team/nope"},
		{"a name that climbs out", http.MethodPost, aliceToken, "/jj/v1/repos/team/../app"},
		{"a name that is an option", http.MethodPost, aliceToken, "/jj/v1/repos/--upload-pack=x"},
		{"not a POST", http.MethodGet, aliceToken, "/jj/v1/repos/" + appRepo},
		{"a DELETE", http.MethodDelete, aliceToken, "/jj/v1/repos/" + appRepo},
	} {
		a := w.call(c.method, c.token, c.path)
		// One answer for every refusal, so it tells nothing about which
		// repositories exist.
		if a.Code != http.StatusNotFound || a.Raw != `{"error":"not found"}` {
			t.Errorf("%s: %d %s", c.name, a.Code, a.Raw)
		}
	}
	if len(w.imports) != 0 || len(w.svc.repos) != 0 {
		t.Errorf("a refused call left something behind: imports %v, repos %v", w.imports, w.svc.repos)
	}
}

func TestProvisionGivesEachUserTheirOwnRepository(t *testing.T) {
	w := newWorld(t)
	a := w.call(http.MethodPost, aliceToken, "/jj/v1/repos/"+appRepo)
	if a.Code != http.StatusOK || a.Body["created"] != true || a.Body["user"] != "alice" || a.Body["server"] != "https://jj.example" {
		t.Fatalf("first call: %d %s", a.Code, a.Raw)
	}
	alice := provisioned{a.Body["project_id"].(string), a.Body["repo_id"].(string)}
	if alice.Project == "" || alice.Repo == "" || alice.Project == alice.Repo {
		t.Fatalf("ids: %+v", alice)
	}
	// The forge's history was imported into it, once.
	if w.importsInto(alice.Repo) != 1 || w.bookmarks(alice.Repo)["main"][0] != w.base {
		t.Errorf("imports %v, bookmarks %v", w.imports, w.bookmarks(alice.Repo))
	}

	// Asking again gives the same repository and imports nothing.
	again := w.call(http.MethodPost, aliceToken, "/jj/v1/repos/"+appRepo)
	if again.Body["created"] != false || again.Body["repo_id"] != alice.Repo || again.Body["project_id"] != alice.Project {
		t.Errorf("second call: %s", again.Raw)
	}
	if w.importsInto(alice.Repo) != 1 {
		t.Errorf("the second call imported again")
	}

	// Another user of the same forge repository gets their own repository in
	// the same project.
	bob := w.provision(bobToken)
	if bob.Project != alice.Project || bob.Repo == alice.Repo {
		t.Errorf("bob %+v, alice %+v", bob, alice)
	}

	// All of it survives a restart.
	w.start()
	if got := w.provision(aliceToken); got != alice {
		t.Errorf("after a restart alice has %+v, had %+v", got, alice)
	}
	if got := w.provision(bobToken); got != bob {
		t.Errorf("after a restart bob has %+v, had %+v", got, bob)
	}
}

func TestProvisionThatFailsLeavesNothing(t *testing.T) {
	w := newWorld(t)
	w.importErr = errImport
	a := w.call(http.MethodPost, aliceToken, "/jj/v1/repos/"+appRepo)
	if a.Code != http.StatusBadGateway {
		t.Fatalf("%d %s", a.Code, a.Raw)
	}
	if len(w.svc.repos) != 0 {
		t.Errorf("a failed import was recorded: %v", w.svc.repos)
	}
	// It works once the importer does.
	w.importErr = nil
	if p := w.provision(aliceToken); p.Repo == "" {
		t.Error("no repository after the importer recovered")
	}
}

func TestHealthAndUnknownPaths(t *testing.T) {
	w := newWorld(t)
	if a := w.call(http.MethodGet, "", "/jj/v1/health"); a.Code != http.StatusOK || a.Raw != "ok" {
		t.Errorf("health: %d %q", a.Code, a.Raw)
	}
	for _, p := range []string{"/", "/jj/v1/", "/jj/v2/health", "/api/v1/user"} {
		if a := w.call(http.MethodGet, aliceToken, p); a.Code != http.StatusNotFound {
			t.Errorf("%s: %d", p, a.Code)
		}
	}
}
