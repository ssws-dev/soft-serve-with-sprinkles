package backend

import (
	"context"
	"fmt"
	"os"
	"sort"
	"testing"

	"pgregory.net/rapid"
	"ssws.dev/soft/pkg/access"
	"ssws.dev/soft/pkg/config"
	"ssws.dev/soft/pkg/db"
	"ssws.dev/soft/pkg/db/migrate"
	"ssws.dev/soft/pkg/proto"
	"ssws.dev/soft/pkg/store"
	"ssws.dev/soft/pkg/store/database"
)

// The access matrix as a model. A random sequence of administrative actions
// is applied to a real backend and to the plain-data model below; after
// every action the backend's answer for every (caller, repository) pair must
// equal the model's, and the security rules stated in checkRules must hold
// regardless of what the model says.

type modelRepo struct {
	owner   string
	private bool
	collabs map[string]access.AccessLevel
}

type accessModel struct {
	anon   access.AccessLevel
	admins map[string]bool
	repos  map[string]*modelRepo
}

// level is the specification, written from the documented rules rather than
// from the implementation's control flow:
//
//  1. admins have admin access to everything, existing or not;
//  2. a name with no repository gets the caller's baseline: the anonymous
//     level, raised to read-write for a registered user (who may create it);
//  3. the owner has admin access;
//  4. a collaborator has their collaborator level, and on a public
//     repository never less than the anonymous level;
//  5. everyone else has no access to a private repository;
//  6. on a public one, an anonymous caller has the anonymous level and a
//     registered user has read-only, or the anonymous level if that is
//     higher: signing in never lowers access.
func (m *accessModel) level(user, repo string) access.AccessLevel {
	if user != "" && m.admins[user] {
		return access.AdminAccess
	}
	r, ok := m.repos[repo]
	if !ok {
		if user != "" && m.anon < access.ReadWriteAccess {
			return access.ReadWriteAccess
		}
		return m.anon
	}
	if user != "" && r.owner == user {
		return access.AdminAccess
	}
	if c, ok := r.collabs[user]; ok && user != "" {
		if !r.private && m.anon > c {
			return m.anon
		}
		return c
	}
	if r.private {
		return access.NoAccess
	}
	if user == "" || m.anon > access.ReadOnlyAccess {
		return m.anon
	}
	return access.ReadOnlyAccess
}

var (
	propUsers  = []string{"ann", "bob", "cat"}
	propRepos  = []string{"a", "a/b", "b", "team/x"}
	propLevels = []access.AccessLevel{access.NoAccess, access.ReadOnlyAccess, access.ReadWriteAccess, access.AdminAccess}
)

// testingT is what newPropBackend needs; both *testing.T and *rapid.T have it.
type testingT interface {
	Fatalf(format string, args ...any)
	Cleanup(func())
}

func newPropBackend(t testingT) (*Backend, context.Context) {
	dp, err := os.MkdirTemp("", "access-prop-")
	if err != nil {
		t.Fatalf("tempdir: %v", err)
	}
	t.Cleanup(func() { os.RemoveAll(dp) }) //nolint:errcheck

	cfg := config.DefaultConfig()
	cfg.DataPath = dp
	cfg.DB.Driver = "sqlite"
	cfg.DB.DataSource = dp + "/test.db"
	ctx := config.WithContext(context.Background(), cfg)
	dbx, err := db.Open(ctx, cfg.DB.Driver, cfg.DB.DataSource)
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { dbx.Close() }) //nolint:errcheck
	if err := migrate.Migrate(ctx, dbx); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	ctx = db.WithContext(ctx, dbx)
	st := database.New(ctx, dbx)
	ctx = store.WithContext(ctx, st)
	be := New(ctx, cfg, dbx, st)
	return be, WithContext(ctx, be)
}

func TestAccessMatrixMatchesModel(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		be, ctx := newPropBackend(t)
		m := &accessModel{anon: be.AnonAccess(ctx), admins: map[string]bool{}, repos: map[string]*modelRepo{}}
		for _, u := range propUsers {
			if _, err := be.CreateUser(ctx, u, proto.UserOptions{}); err != nil {
				t.Fatalf("create user %s: %v", u, err)
			}
		}
		user := func(name string) proto.User {
			if name == "" {
				return nil
			}
			u, err := be.User(ctx, name)
			if err != nil {
				t.Fatalf("user %s: %v", name, err)
			}
			return u
		}
		// Actions run as an operator who is not one of the callers under
		// test; webhook events need someone to attribute the change to.
		operator, err := be.CreateUser(ctx, "operator", proto.UserOptions{})
		if err != nil {
			t.Fatalf("create operator: %v", err)
		}
		ctx = proto.WithUserContext(ctx, operator)
		must := func(what string, err error) {
			if err != nil {
				t.Fatalf("%s: %v", what, err)
			}
		}

		steps := rapid.IntRange(1, 25).Draw(t, "steps")
		for i := 0; i < steps; i++ {
			repo := rapid.SampledFrom(propRepos).Draw(t, "repo")
			who := rapid.SampledFrom(propUsers).Draw(t, "user")
			r, exists := m.repos[repo]

			switch op := rapid.SampledFrom([]string{
				"create", "create", "delete", "private", "public", "collab", "collab", "uncollab", "anon", "admin",
			}).Draw(t, "op"); op {
			case "create":
				if exists {
					continue
				}
				private := rapid.Bool().Draw(t, "private")
				_, err := be.CreateRepository(ctx, repo, user(who), proto.RepositoryOptions{Private: private})
				must("create "+repo, err)
				m.repos[repo] = &modelRepo{owner: who, private: private, collabs: map[string]access.AccessLevel{}}
			case "delete":
				if !exists {
					continue
				}
				must("delete "+repo, be.DeleteRepository(ctx, repo))
				delete(m.repos, repo)
			case "private", "public":
				if !exists {
					continue
				}
				must(op+" "+repo, be.SetPrivate(ctx, repo, op == "private"))
				r.private = op == "private"
			case "collab":
				if !exists {
					continue
				}
				if _, already := r.collabs[who]; already {
					continue
				}
				lvl := rapid.SampledFrom(propLevels).Draw(t, "level")
				must("collab "+repo, be.AddCollaborator(ctx, repo, who, lvl))
				r.collabs[who] = lvl
			case "uncollab":
				if !exists {
					continue
				}
				if _, is := r.collabs[who]; !is {
					continue
				}
				must("uncollab "+repo, be.RemoveCollaborator(ctx, repo, who))
				delete(r.collabs, who)
			case "anon":
				lvl := rapid.SampledFrom(propLevels).Draw(t, "level")
				must("anon", be.SetAnonAccess(ctx, lvl))
				m.anon = lvl
			case "admin":
				admin := rapid.Bool().Draw(t, "admin")
				must("admin "+who, be.SetAdmin(ctx, who, admin))
				m.admins[who] = admin
			}

			checkMatrix(t, be, ctx, m, user)
		}
	})
}

// checkMatrix compares the backend with the model for every caller and
// repository name, then checks the rules that must hold whatever the model
// says.
func checkMatrix(t *rapid.T, be *Backend, ctx context.Context, m *accessModel, user func(string) proto.User) {
	callers := append([]string{""}, propUsers...)
	names := append([]string{"missing", "missing/too"}, propRepos...)
	sort.Strings(names)

	for _, c := range callers {
		u := user(c)
		label := c
		if label == "" {
			label = "(anonymous)"
		}
		var missingLevels []access.AccessLevel
		for _, name := range names {
			want := m.level(c, name)
			repo, got := be.Readable(ctx, name, u)
			where := fmt.Sprintf("caller %s, repo %q, anon=%s, model=%+v", label, name, m.anon, m.repos[name])

			if got != want {
				t.Fatalf("level = %s, model says %s (%s)", got, want, where)
			}
			if alt := be.AccessLevelForUser(ctx, name, u); alt != got {
				t.Fatalf("AccessLevelForUser = %s but Readable = %s (%s)", alt, got, where)
			}

			// Rule: signing in never lowers access. Whatever an anonymous
			// caller gets for this name, a registered user gets at least that.
			if anonLevel := be.AccessLevelForUser(ctx, name, nil); c != "" && got < anonLevel {
				t.Fatalf("registered user has %s, an anonymous caller has %s (%s)", got, anonLevel, where)
			}

			r, exists := m.repos[name]
			// Readable hands the repository over exactly when it exists
			// and the caller may read it.
			if (repo != nil) != (exists && got >= access.ReadOnlyAccess) {
				t.Fatalf("Readable returned repo=%v at level %s (%s)", repo != nil, got, where)
			}
			if !exists {
				missingLevels = append(missingLevels, got)
				continue
			}

			admin := c != "" && m.admins[c]
			owner := c != "" && r.owner == c
			collab, isCollab := r.collabs[c]
			isCollab = isCollab && c != ""

			// Rule: nobody reads a private repository without a reason.
			if r.private && !admin && !owner && !(isCollab && collab >= access.ReadOnlyAccess) && got != access.NoAccess {
				t.Fatalf("private repository readable without a grant: %s (%s)", got, where)
			}
			// Rule: an anonymous caller never has more than the anonymous
			// level, and never anything on a private repository.
			if c == "" && (got > m.anon || (r.private && got != access.NoAccess)) {
				t.Fatalf("anonymous caller has %s (%s)", got, where)
			}
			// Rule: a no-access collaborator on a private repository stays out.
			if r.private && isCollab && collab == access.NoAccess && !admin && !owner && got != access.NoAccess {
				t.Fatalf("no-access collaborator has %s on a private repository (%s)", got, where)
			}
			// Rule: only admins, owners and admin collaborators administer.
			if got == access.AdminAccess && !admin && !owner && !(isCollab && collab == access.AdminAccess) && m.anon != access.AdminAccess {
				t.Fatalf("admin access without a grant (%s)", where)
			}
			// Rule: write access needs a grant unless anonymous access is
			// itself read-write.
			if got >= access.ReadWriteAccess && !admin && !owner && !(isCollab && collab >= access.ReadWriteAccess) && m.anon < access.ReadWriteAccess {
				t.Fatalf("write access without a grant: %s (%s)", got, where)
			}
		}
		// Rule: a caller's level for a missing name does not depend on the
		// name, so it cannot be used to probe which names exist.
		for _, l := range missingLevels {
			if l != missingLevels[0] {
				t.Fatalf("caller %s: missing names answer differently: %v", label, missingLevels)
			}
		}
	}
}
