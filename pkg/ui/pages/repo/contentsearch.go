package repo

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/soft-serve/pkg/ui/common"
)

// searchContent opens the in-repo content search from the repo view.
var searchContent = key.NewBinding(
	key.WithKeys("/"),
	key.WithHelp("/", "search"),
)

type searchResult struct {
	path string
	line int
	text string
}

// searchResultMsg carries grep results, tagged with the query they answer so
// stale (out-of-order) results can be dropped.
type searchResultMsg struct {
	query   string
	results []searchResult
}

// OpenFileAtMsg asks the Files tab to open a file scrolled to a line.
type OpenFileAtMsg struct {
	Path string
	Line int
}

func openFileAtMsgCmd(path string, line int) tea.Cmd {
	return func() tea.Msg { return OpenFileAtMsg{Path: path, Line: line} }
}

// contentSearch is a modal that greps file contents live as you type.
type contentSearch struct {
	common    common.Common
	input     textinput.Model
	results   []searchResult
	cursor    int
	width     int
	height    int
	searching bool
}

func newContentSearch(c common.Common) contentSearch {
	ti := textinput.New()
	ti.Prompt = "/ "
	return contentSearch{common: c, input: ti}
}

func (m *contentSearch) setSize(w, h int) { m.width, m.height = w, h }

func (m *contentSearch) reset() {
	m.input.SetValue("")
	m.results = nil
	m.cursor = 0
	m.searching = false
}

func (m *contentSearch) setResults(res []searchResult) {
	m.results = res
	m.searching = false
	if m.cursor >= len(m.results) {
		m.cursor = len(m.results) - 1
	}
	if m.cursor < 0 {
		m.cursor = 0
	}
}

// update handles cursor movement and text entry; it returns the textinput
// command and whether the query changed (so the caller can re-run the search).
func (m *contentSearch) update(msg tea.Msg) (tea.Cmd, bool) {
	if km, ok := msg.(tea.KeyPressMsg); ok {
		switch km.String() {
		case "up", "ctrl+k":
			if m.cursor > 0 {
				m.cursor--
			}
			return nil, false
		case "down", "ctrl+j":
			if m.cursor < len(m.results)-1 {
				m.cursor++
			}
			return nil, false
		}
	}
	prev := m.input.Value()
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	return cmd, m.input.Value() != prev
}

func (m *contentSearch) selected() (searchResult, bool) {
	if m.cursor >= 0 && m.cursor < len(m.results) {
		return m.results[m.cursor], true
	}
	return searchResult{}, false
}

func (m contentSearch) view() string {
	width := m.width
	if width < 24 {
		width = 24
	}
	height := m.height
	if height < 6 {
		height = 6
	}
	innerWidth := width - 4

	dim := lipgloss.NewStyle().Foreground(lipgloss.Color("243"))
	hi := lipgloss.NewStyle().Foreground(lipgloss.Color("205"))
	bold := lipgloss.NewStyle().Bold(true)
	header := hi.Bold(true).Render("search in files")

	rows := height - 7
	if rows < 1 {
		rows = 1
	}

	q := strings.TrimSpace(m.input.Value())
	var body strings.Builder
	switch {
	case len(q) < 2:
		body.WriteString(dim.Render("type at least 2 characters…"))
	case m.searching && len(m.results) == 0:
		body.WriteString(dim.Render("searching…"))
	case len(m.results) == 0:
		body.WriteString(dim.Render("no matches"))
	default:
		start := 0
		if m.cursor >= rows {
			start = m.cursor - rows + 1
		}
		end := start + rows
		if end > len(m.results) {
			end = len(m.results)
		}
		for i := start; i < end; i++ {
			r := m.results[i]
			// Lay out each row as `<prefix><loc>  <text>`, truncating the text
			// to whatever space is left so nothing wraps inside the box.
			loc := common.TruncateString(fmt.Sprintf("%s:%d", r.path, r.line), innerWidth-6)
			avail := innerWidth - 4 - lipgloss.Width(loc)
			if avail < 1 {
				avail = 1
			}
			text := common.TruncateString(strings.TrimSpace(r.text), avail)
			if i == m.cursor {
				body.WriteString(hi.Render("> ") + hi.Render(loc) + "  " + bold.Render(text))
			} else {
				body.WriteString("  " + dim.Render(loc) + "  " + text)
			}
			if i < end-1 {
				body.WriteByte('\n')
			}
		}
	}

	count := ""
	if len(q) >= 2 && !m.searching {
		count = dim.Render(fmt.Sprintf("%d result%s", len(m.results), plural(len(m.results))))
	}

	content := lipgloss.JoinVertical(lipgloss.Left, header, m.input.View(), "", body.String(), "", count)
	return lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color("240")).
		Width(width-2).
		Padding(0, 1).
		Render(content)
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// --- repo-page glue ---

func (r *Repo) openSearch() (common.Model, tea.Cmd) {
	r.searchOpen = true
	r.search.reset()
	return r, r.search.input.Focus()
}

func (r *Repo) updateSearch(msg tea.KeyPressMsg) (common.Model, tea.Cmd) {
	switch {
	case msg.String() == "esc" || key.Matches(msg, r.common.KeyMap.Back):
		r.searchOpen = false
		return r, nil
	case msg.String() == "enter":
		r.searchOpen = false
		if res, ok := r.search.selected(); ok {
			return r, tea.Batch(switchTabCmd(&Files{}), openFileAtMsgCmd(res.path, res.line))
		}
		return r, nil
	default:
		cmd, changed := r.search.update(msg)
		var searchCmd tea.Cmd
		if changed {
			q := strings.TrimSpace(r.search.input.Value())
			if len(q) >= 2 {
				r.search.searching = true
				searchCmd = r.runSearchCmd(q)
			} else {
				r.search.results = nil
				r.search.searching = false
			}
		}
		return r, tea.Batch(cmd, searchCmd)
	}
}

func (r *Repo) runSearchCmd(query string) tea.Cmd {
	repository := r.selectedRepo
	ref := r.ref
	return func() tea.Msg {
		if repository == nil || ref == nil {
			return searchResultMsg{query: query}
		}
		gr, err := repository.Open()
		if err != nil {
			return common.ErrorMsg(err)
		}
		matches, err := gr.GrepContent(ref, query, 200)
		if err != nil {
			return searchResultMsg{query: query}
		}
		res := make([]searchResult, len(matches))
		for i, m := range matches {
			res[i] = searchResult{path: m.Path, line: m.Line, text: m.Text}
		}
		return searchResultMsg{query: query, results: res}
	}
}
