package repo

import (
	"fmt"
	"strings"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/soft-serve/pkg/ui/common"
	"github.com/sahilm/fuzzy"
)

// findFile opens the fuzzy file finder from anywhere in the repo view.
var findFile = key.NewBinding(
	key.WithKeys("ctrl+p"),
	key.WithHelp("ctrl+p", "find file"),
)

// finderFilesMsg carries the recursive file list for the finder.
type finderFilesMsg []string

// OpenFileMsg asks the Files tab to open a file by its full repo-relative path.
type OpenFileMsg string

func openFileMsgCmd(path string) tea.Cmd {
	return func() tea.Msg { return OpenFileMsg(path) }
}

// fileFinder is a modal fuzzy file picker over every file in the repo.
type fileFinder struct {
	common  common.Common
	input   textinput.Model
	files   []string
	matches []string
	cursor  int
	width   int
	height  int
	loading bool
}

func newFileFinder(c common.Common) fileFinder {
	ti := textinput.New()
	ti.Prompt = "> "
	return fileFinder{common: c, input: ti}
}

func (m *fileFinder) setSize(w, h int) { m.width, m.height = w, h }

func (m *fileFinder) reset() {
	m.input.SetValue("")
	m.cursor = 0
}

func (m *fileFinder) setFiles(files []string) {
	m.files = files
	m.loading = false
	m.refilter()
}

func (m *fileFinder) refilter() {
	q := strings.TrimSpace(m.input.Value())
	if q == "" {
		m.matches = m.files
	} else {
		res := fuzzy.Find(q, m.files)
		out := make([]string, len(res))
		for i, r := range res {
			out[i] = r.Str
		}
		m.matches = out
	}
	if m.cursor >= len(m.matches) {
		m.cursor = len(m.matches) - 1
	}
	if m.cursor < 0 {
		m.cursor = 0
	}
}

func (m *fileFinder) update(msg tea.Msg) tea.Cmd {
	if km, ok := msg.(tea.KeyPressMsg); ok {
		switch km.String() {
		case "up", "ctrl+k":
			if m.cursor > 0 {
				m.cursor--
			}
			return nil
		case "down", "ctrl+j":
			if m.cursor < len(m.matches)-1 {
				m.cursor++
			}
			return nil
		}
	}
	var cmd tea.Cmd
	m.input, cmd = m.input.Update(msg)
	m.refilter()
	return cmd
}

func (m *fileFinder) selected() (string, bool) {
	if m.cursor >= 0 && m.cursor < len(m.matches) {
		return m.matches[m.cursor], true
	}
	return "", false
}

func (m fileFinder) view() string {
	c := m.common
	width := m.width
	if width < 24 {
		width = 24
	}
	height := m.height
	if height < 6 {
		height = 6
	}

	st := c.Styles.Tree
	innerWidth := width - 4

	header := lipgloss.NewStyle().Foreground(lipgloss.Color("205")).Bold(true).Render("find file")

	// border(2) + header(1) + input(1) + blank(1) + blank(1) + count(1)
	rows := height - 7
	if rows < 1 {
		rows = 1
	}

	var body strings.Builder
	switch {
	case m.loading:
		body.WriteString(st.Normal.FileName.Render("indexing files…"))
	case len(m.matches) == 0:
		body.WriteString(st.Normal.FileName.Render("no matches"))
	default:
		start := 0
		if m.cursor >= rows {
			start = m.cursor - rows + 1
		}
		end := start + rows
		if end > len(m.matches) {
			end = len(m.matches)
		}
		for i := start; i < end; i++ {
			line := common.TruncateString(m.matches[i], innerWidth-2)
			if i == m.cursor {
				body.WriteString(st.Selector.Render(">") + st.Active.FileName.Render(line))
			} else {
				body.WriteString(" " + st.Normal.FileName.Render(line))
			}
			if i < end-1 {
				body.WriteByte('\n')
			}
		}
	}

	count := ""
	if !m.loading {
		count = st.Normal.FileMode.Render(fmt.Sprintf("%d/%d", min(m.cursor+1, len(m.matches)), len(m.matches)))
	}

	content := lipgloss.JoinVertical(lipgloss.Left, header, m.input.View(), "", body.String(), "", count)
	return lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color("240")).
		Width(width - 2).
		Padding(0, 1).
		Render(content)
}

func finderShortHelp() []key.Binding {
	return []key.Binding{
		key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "open")),
		key.NewBinding(key.WithKeys("esc"), key.WithHelp("esc", "cancel")),
		key.NewBinding(key.WithKeys("up", "down"), key.WithHelp("↑/↓", "navigate")),
	}
}

// --- repo-page glue ---

func (r *Repo) openFinder() (common.Model, tea.Cmd) {
	r.finderOpen = true
	r.finder.reset()
	cmds := []tea.Cmd{r.finder.input.Focus()}
	if r.finderFiles == nil {
		r.finder.loading = true
		cmds = append(cmds, r.loadAllFilesCmd)
	} else {
		r.finder.setFiles(r.finderFiles)
	}
	return r, tea.Batch(cmds...)
}

func (r *Repo) updateFinder(msg tea.KeyPressMsg) (common.Model, tea.Cmd) {
	switch {
	case msg.String() == "esc" || key.Matches(msg, r.common.KeyMap.Back):
		r.finderOpen = false
		return r, nil
	case msg.String() == "enter":
		r.finderOpen = false
		if p, ok := r.finder.selected(); ok {
			return r, tea.Batch(switchTabCmd(&Files{}), openFileMsgCmd(p))
		}
		return r, nil
	default:
		return r, r.finder.update(msg)
	}
}

func (r *Repo) loadAllFilesCmd() tea.Msg {
	if r.ref == nil || r.selectedRepo == nil {
		return finderFilesMsg(nil)
	}
	gr, err := r.selectedRepo.Open()
	if err != nil {
		return common.ErrorMsg(err)
	}
	files, err := gr.AllFiles(r.ref)
	if err != nil {
		return common.ErrorMsg(err)
	}
	return finderFilesMsg(files)
}
