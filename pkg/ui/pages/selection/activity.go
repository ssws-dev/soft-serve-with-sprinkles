package selection

import (
	"fmt"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/soft-serve/pkg/ui/common"
	"github.com/dustin/go-humanize"
)

// activityEntry is one repo's most-recent commit, for the activity feed.
type activityEntry struct {
	repo    string
	summary string
	when    time.Time
	status  string // overall CI state of the commit, "" when none
}

// activityMsg carries the loaded feed to the Selection model.
type activityMsg []activityEntry

// activity renders a "recent pushes across repos" feed for the selection page:
// the latest commit of every visible repo, newest first.
type activity struct {
	common  common.Common
	entries []activityEntry
	width   int
	height  int
	loaded  bool
}

func newActivity(c common.Common) *activity {
	return &activity{common: c}
}

func (a *activity) setSize(w, h int) { a.width, a.height = w, h }

func (a *activity) setEntries(e []activityEntry) {
	a.entries = e
	a.loaded = true
}

// View renders the feed, one line per repo, clamped to the available height
// with a "+N more" footer when it doesn't all fit.
func (a *activity) View() string {
	hdr := lipgloss.NewStyle().Foreground(lipgloss.Color("205")).Bold(true).Render("Recent activity")
	dim := lipgloss.NewStyle().Foreground(lipgloss.Color("243"))

	switch {
	case !a.loaded:
		return lipgloss.JoinVertical(lipgloss.Left, hdr, "", "  "+dim.Render("loading…"))
	case len(a.entries) == 0:
		return lipgloss.JoinVertical(lipgloss.Left, hdr, "", "  "+dim.Render("no activity yet"))
	}

	width := a.width
	if width < 24 {
		width = 24
	}
	innerW := width - 2

	repoW := 0
	for _, e := range a.entries {
		if w := lipgloss.Width(e.repo); w > repoW {
			repoW = w
		}
	}
	if repoW > 28 {
		repoW = 28
	}
	const timeW = 14
	sumW := innerW - 8 - repoW - timeW
	if sumW < 6 {
		sumW = 6
	}

	bulletStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("42"))
	repoStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("39"))

	rows := a.height - 2 // header + blank line
	if rows < 1 {
		rows = 1
	}
	shown := a.entries
	overflow := 0
	if len(shown) > rows {
		overflow = len(shown) - (rows - 1)
		shown = shown[:rows-1]
	}

	lines := []string{hdr, ""}
	for _, e := range shown {
		// repoW is the (capped) max name width, so only over-long names need
		// truncating — passing an exactly-fitting name through TruncateString
		// would still get an unwanted ellipsis.
		name := e.repo
		if lipgloss.Width(name) > repoW {
			name = common.TruncateString(name, repoW)
		}
		repo := repoStyle.Render(fmt.Sprintf("%-*s", repoW, name))
		summary := fmt.Sprintf("%-*s", sumW, common.TruncateString(strings.TrimSpace(e.summary), sumW))
		rel := dim.Render(fmt.Sprintf("%*s", timeW, common.TruncateString(humanize.Time(e.when), timeW)))
		// The bullet doubles as the CI verdict when the commit has one.
		bullet := bulletStyle.Render("●")
		if g := common.CommitStatusGlyph(e.status); g != "" {
			bullet = g
		}
		line := " " + bullet + " " + repo + "  " + summary + "  " + rel
		lines = append(lines, common.TruncateString(line, innerW))
	}
	if overflow > 0 {
		lines = append(lines, "  "+dim.Render(fmt.Sprintf("+%d more", overflow)))
	}
	return strings.Join(lines, "\n")
}
