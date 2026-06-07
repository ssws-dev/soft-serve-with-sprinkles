package repo

import (
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/charmbracelet/soft-serve/git"
	"github.com/charmbracelet/soft-serve/pkg/proto"
	"github.com/charmbracelet/soft-serve/pkg/ui/common"
	"github.com/dustin/go-humanize"
)

const (
	statsActivityWeeks = 12
	statsMaxLangs      = 6
)

// langStat is one language's share of the tree, by bytes.
type langStat struct {
	name  string
	bytes int64
}

// StatsMsg carries computed repo statistics to the Stats tab.
type StatsMsg struct {
	langs     []langStat
	totalSize int64
	activity  *git.CommitActivity
}

// Stats is the repo statistics tab: a language breakdown of the tree plus a
// commit-activity sparkline over the recent past.
type Stats struct {
	common    common.Common
	repo      proto.Repository
	ref       *git.Reference
	spinner   spinner.Model
	stats     *StatsMsg
	width     int
	height    int
	isLoading bool
}

// NewStats creates a new stats tab model.
func NewStats(c common.Common) *Stats {
	s := spinner.New(spinner.WithSpinner(spinner.Dot),
		spinner.WithStyle(c.Styles.Spinner))
	return &Stats{common: c, spinner: s, isLoading: true}
}

// Path implements common.TabComponent.
func (s *Stats) Path() string { return "" }

// TabName implements common.TabComponent.
func (s *Stats) TabName() string { return "Stats" }

// SetSize implements common.Component.
func (s *Stats) SetSize(width, height int) {
	s.common.SetSize(width, height)
	s.width, s.height = width, height
}

// ShortHelp implements help.KeyMap.
func (s *Stats) ShortHelp() []key.Binding { return []key.Binding{} }

// FullHelp implements help.KeyMap.
func (s *Stats) FullHelp() [][]key.Binding { return [][]key.Binding{} }

// Init implements tea.Model.
func (s *Stats) Init() tea.Cmd {
	s.isLoading = true
	s.stats = nil
	return tea.Batch(s.spinner.Tick, s.loadStatsCmd)
}

// Update implements tea.Model.
func (s *Stats) Update(msg tea.Msg) (common.Model, tea.Cmd) {
	cmds := make([]tea.Cmd, 0)
	switch msg := msg.(type) {
	case RepoMsg:
		s.repo = msg
	case RefMsg:
		s.ref = msg
		cmds = append(cmds, s.Init())
	case EmptyRepoMsg:
		s.isLoading = false
		s.stats = nil
	case StatsMsg:
		m := msg
		s.stats = &m
		s.isLoading = false
	case tea.WindowSizeMsg:
		s.SetSize(msg.Width, msg.Height)
	case spinner.TickMsg:
		if s.isLoading && s.spinner.ID() == msg.ID {
			sp, cmd := s.spinner.Update(msg)
			s.spinner = sp
			if cmd != nil {
				cmds = append(cmds, cmd)
			}
		}
	}
	return s, tea.Batch(cmds...)
}

// View implements tea.Model.
func (s *Stats) View() string {
	if s.isLoading {
		return renderLoading(s.common, s.spinner)
	}
	if s.stats == nil {
		return lipgloss.NewStyle().
			Foreground(lipgloss.Color("243")).
			Padding(1, 2).
			Render("No stats available.")
	}

	hdr := lipgloss.NewStyle().Foreground(lipgloss.Color("205")).Bold(true)
	dim := lipgloss.NewStyle().Foreground(lipgloss.Color("243"))

	width := s.width
	if width < 24 {
		width = 24
	}
	barWidth := 24
	if w := width / 3; w < barWidth {
		barWidth = w
	}
	if barWidth < 4 {
		barWidth = 4
	}

	var lines []string

	// --- languages ---
	lines = append(lines, hdr.Render("Languages"))
	st := s.stats
	if st.totalSize == 0 || len(st.langs) == 0 {
		lines = append(lines, dim.Render("  no files"))
	} else {
		for i, l := range topLangs(st.langs, statsMaxLangs) {
			pct := float64(l.bytes) / float64(st.totalSize) * 100
			n := int(math.Round(pct / 100 * float64(barWidth)))
			if n < 1 && l.bytes > 0 {
				n = 1
			}
			if n > barWidth {
				n = barWidth
			}
			color := lipgloss.Color(langPalette[i%len(langPalette)])
			bar := lipgloss.NewStyle().Foreground(color).Render(strings.Repeat("█", n))
			bar += strings.Repeat(" ", barWidth-n)
			name := fmt.Sprintf("%-16s", common.TruncateString(l.name, 16))
			lines = append(lines, fmt.Sprintf(" %s  %s %5.1f%%", bar, name, pct))
		}
	}

	// --- commit activity ---
	lines = append(lines, "")
	lines = append(lines, hdr.Render(fmt.Sprintf("Commit activity (last %d weeks)", statsActivityWeeks)))
	act := st.activity
	switch {
	case act == nil || act.Total == 0:
		lines = append(lines, dim.Render("  no commits yet"))
	default:
		spark := lipgloss.NewStyle().Foreground(lipgloss.Color("205")).Render(sparkline(act.Weekly))
		authors := "authors"
		if act.Authors == 1 {
			authors = "author"
		}
		lines = append(lines, fmt.Sprintf(" %s   %s commits · %d %s",
			spark, humanize.Comma(act.Total), act.Authors, authors))
		if !act.Last.IsZero() {
			lines = append(lines, " "+dim.Render("last push "+humanize.Time(act.Last)))
		}
	}

	return lipgloss.NewStyle().Padding(1, 2).Render(strings.Join(lines, "\n"))
}

// SpinnerID implements common.TabComponent.
func (s *Stats) SpinnerID() int { return s.spinner.ID() }

// StatusBarValue implements statusbar.StatusBar.
func (s *Stats) StatusBarValue() string { return " " }

// StatusBarInfo implements statusbar.StatusBar.
func (s *Stats) StatusBarInfo() string {
	if s.stats != nil && s.stats.activity != nil {
		return fmt.Sprintf("%s commits", humanize.Comma(s.stats.activity.Total))
	}
	return ""
}

func (s *Stats) loadStatsCmd() tea.Msg {
	if s.repo == nil || s.ref == nil {
		return nil
	}
	gr, err := s.repo.Open()
	if err != nil {
		return common.ErrorMsg(err)
	}

	blobs, err := gr.BlobSizes(s.ref)
	if err != nil {
		return common.ErrorMsg(err)
	}
	byLang := make(map[string]int64)
	var total int64
	for _, b := range blobs {
		total += b.Size
		byLang[languageOf(b.Path)] += b.Size
	}
	langs := make([]langStat, 0, len(byLang))
	for name, bytes := range byLang {
		langs = append(langs, langStat{name: name, bytes: bytes})
	}
	sort.Slice(langs, func(i, j int) bool {
		if langs[i].bytes != langs[j].bytes {
			return langs[i].bytes > langs[j].bytes
		}
		return langs[i].name < langs[j].name
	})

	act, err := gr.CommitActivity(s.ref, statsActivityWeeks, time.Now())
	if err != nil {
		return common.ErrorMsg(err)
	}

	return StatsMsg{langs: langs, totalSize: total, activity: act}
}

// langPalette gives each ranked language a distinct color (cycled if needed).
var langPalette = []string{"39", "213", "148", "214", "203", "45", "170"}

// languageOf maps a file path to a language name via chroma's lexer matching,
// falling back to "Other" for anything unrecognized (data files, licenses, …).
func languageOf(path string) string {
	lexer := lexers.Match(path)
	if lexer == nil {
		return "Other"
	}
	if cfg := lexer.Config(); cfg != nil && cfg.Name != "" {
		return cfg.Name
	}
	return "Other"
}

// topLangs returns the largest `max` languages by bytes, collapsing the rest
// (and any explicit "Other") into a single trailing "Other" row.
func topLangs(langs []langStat, max int) []langStat {
	if len(langs) <= max {
		return langs
	}
	shown := make([]langStat, 0, max+1)
	shown = append(shown, langs[:max]...)
	var tail int64
	for _, l := range langs[max:] {
		tail += l.bytes
	}
	if tail > 0 {
		merged := false
		for i := range shown {
			if shown[i].name == "Other" {
				shown[i].bytes += tail
				merged = true
				break
			}
		}
		if !merged {
			shown = append(shown, langStat{name: "Other", bytes: tail})
		}
		// Absorbing the tail can change ranking, so re-sort by size.
		sort.Slice(shown, func(i, j int) bool {
			if shown[i].bytes != shown[j].bytes {
				return shown[i].bytes > shown[j].bytes
			}
			return shown[i].name < shown[j].name
		})
	}
	return shown
}

// sparkline renders weekly counts as a row of block glyphs, scaled to the max.
func sparkline(counts []int) string {
	bars := []rune("▁▂▃▄▅▆▇█")
	maxN := 0
	for _, c := range counts {
		if c > maxN {
			maxN = c
		}
	}
	var sb strings.Builder
	for _, c := range counts {
		if maxN == 0 {
			sb.WriteRune(bars[0])
			continue
		}
		idx := (c * (len(bars) - 1)) / maxN
		sb.WriteRune(bars[idx])
	}
	return sb.String()
}
