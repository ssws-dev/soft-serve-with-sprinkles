package repo

import (
	"context"
	"strings"
	"testing"

	"ssws.dev/soft/git"
	"ssws.dev/soft/pkg/config"
	"ssws.dev/soft/pkg/proto"
	"ssws.dev/soft/pkg/ui/common"
)

// emptyRepo is a repository with a name and nothing else.
type emptyRepo struct{ proto.Repository }

func (emptyRepo) Name() string { return "team/empty" }

// An empty repository sends EmptyRepoMsg and never a ref. A tab that only
// stopped its spinner when its content arrived kept "loading…" for good.
func TestEmptyRepositoryStopsLoading(t *testing.T) {
	ctx := config.WithContext(context.Background(), config.DefaultConfig())
	c := common.NewCommon(ctx, 100, 30)
	tabs := map[string]common.TabComponent{
		"Readme":   NewReadme(c),
		"Branches": NewRefs(c, git.RefsHeads),
		"Tags":     NewRefs(c, git.RefsTags),
		"Stats":    NewStats(c),
	}
	for name, tab := range tabs {
		tab.SetSize(100, 30)
		m, _ := tab.Update(RepoMsg(emptyRepo{}))
		if !strings.Contains(m.(common.TabComponent).View(), "loading") {
			t.Errorf("%s: expected to start out loading", name)
		}
		m, _ = m.Update(EmptyRepoMsg{})
		if view := m.(common.TabComponent).View(); strings.Contains(view, "loading") {
			t.Errorf("%s: still loading after EmptyRepoMsg:\n%s", name, view)
		}
	}
}
