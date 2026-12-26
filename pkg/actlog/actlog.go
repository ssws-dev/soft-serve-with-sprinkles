// Package actlog reads the log nektos/act writes for a workflow run and
// groups it into jobs and steps, with ANSI colours turned into data.
//
// sprinkle-runner renders the result as its run page; the forge serves it
// as JSON for the web UI's log viewer. Both get the same structure.
package actlog

import (
	"bufio"
	"html"
	"html/template"
	"io"
	"regexp"
	"strconv"
	"strings"
)

// ── ANSI → spans ───────────────────────────────────────────────────────────

// Span is a run of text in one style. FG and BG are palette indices 0..15;
// nil means the terminal default.
type Span struct {
	Text string `json:"t"`
	FG   *int   `json:"fg,omitempty"`
	BG   *int   `json:"bg,omitempty"`
	Bold bool   `json:"b,omitempty"`
}

// Line is one line of a log, as styled spans.
type Line []Span

// ansiStyle is the SGR state carried while scanning a line. fg/bg are palette
// indices 0..15, or -1 for the terminal default.
type ansiStyle struct {
	fg, bg int
	bold   bool
}

func defaultStyle() ansiStyle { return ansiStyle{fg: -1, bg: -1} }

func (a *ansiStyle) reset() { a.fg, a.bg, a.bold = -1, -1, false }

// applySGR folds one ESC[...m parameter list into the style.
func (a *ansiStyle) applySGR(params string) {
	if params == "" { // ESC[m is a bare reset
		a.reset()
		return
	}
	parts := strings.Split(params, ";")
	for i := 0; i < len(parts); i++ {
		n, err := strconv.Atoi(parts[i])
		if err != nil {
			continue
		}
		switch {
		case n == 0:
			a.reset()
		case n == 1:
			a.bold = true
		case n == 22:
			a.bold = false
		case n == 39:
			a.fg = -1
		case n == 49:
			a.bg = -1
		case n >= 30 && n <= 37:
			a.fg = n - 30
		case n >= 90 && n <= 97:
			a.fg = n - 90 + 8
		case n >= 40 && n <= 47:
			a.bg = n - 40
		case n >= 100 && n <= 107:
			a.bg = n - 100 + 8
		case n == 38 || n == 48:
			// Extended color: 5;<n> (256) or 2;<r>;<g>;<b> (truecolor).
			// We don't map these; consume their params so the trailing
			// numbers aren't misread as separate SGR codes.
			if i+1 < len(parts) {
				switch parts[i+1] {
				case "5":
					i += 2
				case "2":
					i += 4
				default:
					i++
				}
			}
		}
	}
}

func (a ansiStyle) span(text string) Span {
	s := Span{Text: text, Bold: a.bold}
	if a.fg >= 0 {
		fg := a.fg
		s.FG = &fg
	}
	if a.bg >= 0 {
		bg := a.bg
		s.BG = &bg
	}
	return s
}

// ParseLine turns one log line's ANSI SGR codes into styled spans. Non-SGR
// escapes (cursor moves, OSC) are dropped, as is every other control
// character but the tab, and a carriage return collapses to the text after
// it (so docker-pull progress bars don't spam). What is left is text.
func ParseLine(s string) Line {
	if i := strings.LastIndexByte(s, '\r'); i >= 0 {
		s = s[i+1:]
	}

	var line Line
	cur := defaultStyle()
	writeText := func(t string) {
		t = strings.Map(func(r rune) rune {
			if r == '\t' {
				return r
			}
			if r < 0x20 || (r >= 0x7f && r <= 0x9f) {
				return -1
			}
			return r
		}, t)
		if t == "" {
			return
		}
		if n := len(line); n > 0 && sameStyle(line[n-1], cur) {
			line[n-1].Text += t
			return
		}
		line = append(line, cur.span(t))
	}

	for i := 0; i < len(s); {
		if s[i] != 0x1b {
			j := i
			for j < len(s) && s[j] != 0x1b {
				j++
			}
			writeText(s[i:j])
			i = j
			continue
		}
		// ESC sequence.
		if i+1 >= len(s) {
			break
		}
		switch s[i+1] {
		case '[': // CSI
			j := i + 2
			for j < len(s) && s[j] >= 0x30 && s[j] <= 0x3f {
				j++ // parameter bytes
			}
			for j < len(s) && s[j] >= 0x20 && s[j] <= 0x2f {
				j++ // intermediate bytes
			}
			if j >= len(s) {
				i = len(s) // unterminated; drop the rest
				break
			}
			if s[j] == 'm' {
				cur.applySGR(s[i+2 : j])
			}
			i = j + 1
		case ']': // OSC — skip to BEL or ST (ESC \)
			j := i + 2
			for j < len(s) && s[j] != 0x07 {
				if s[j] == 0x1b && j+1 < len(s) && s[j+1] == '\\' {
					j++
					break
				}
				j++
			}
			if j < len(s) {
				j++ // consume the terminator
			}
			i = j
		default: // two-byte escape
			i += 2
		}
	}
	return line
}

func sameStyle(s Span, a ansiStyle) bool {
	fg, bg := -1, -1
	if s.FG != nil {
		fg = *s.FG
	}
	if s.BG != nil {
		bg = *s.BG
	}
	return fg == a.fg && bg == a.bg && s.Bold == a.bold
}

// HTML renders the line as HTML-escaped text in spans with the classes
// "ab" (bold), "afN" (foreground N) and "agN" (background N). The result is
// injection-safe.
func (l Line) HTML() template.HTML {
	var b strings.Builder
	for _, s := range l {
		var cs []string
		if s.Bold {
			cs = append(cs, "ab")
		}
		if s.FG != nil {
			cs = append(cs, "af"+strconv.Itoa(*s.FG))
		}
		if s.BG != nil {
			cs = append(cs, "ag"+strconv.Itoa(*s.BG))
		}
		if len(cs) == 0 {
			b.WriteString(html.EscapeString(s.Text))
			continue
		}
		b.WriteString(`<span class="` + strings.Join(cs, " ") + `">`)
		b.WriteString(html.EscapeString(s.Text))
		b.WriteString("</span>")
	}
	return template.HTML(b.String()) //nolint:gosec // escaped above; classes are fixed strings
}

// Text returns the line without its styling.
func (l Line) Text() string {
	var b strings.Builder
	for _, s := range l {
		b.WriteString(s.Text)
	}
	return b.String()
}

var ansiStripRe = regexp.MustCompile("\x1b\\[[0-9;?]*[ -/]*[@-~]|\x1b\\][^\x07]*\x07|\x1b.")

// stripANSI removes escape sequences so line structure can be matched on the
// plain text.
func stripANSI(s string) string { return ansiStripRe.ReplaceAllString(s, "") }

// ── act log parsing ────────────────────────────────────────────────────────

// Step is one step of a job.
type Step struct {
	Name     string `json:"name"`
	Status   string `json:"status"` // "success" | "failure" | "" (still open / unknown)
	Duration string `json:"duration,omitempty"`
	Body     []Line `json:"lines"`
}

// Job is one workflow job.
type Job struct {
	Workflow string  `json:"workflow"`
	ID       string  `json:"id"`
	Status   string  `json:"status"` // "success" | "failure" | ""
	Info     []Line  `json:"info"`
	Steps    []*Step `json:"steps"`
	cur      *Step   // step currently receiving output
}

// Run is a whole run's log.
type Run struct {
	Preamble []Line `json:"preamble"` // pre-act lines (git fetch, runner notices)
	Jobs     []*Job `json:"jobs"`
	Epilogue []Line `json:"epilogue"` // post-job lines with no prefix (e.g. "Error: …")
}

var (
	// First bracket only ([^\]] so a later "[6.2s]" can't be mistaken for the
	// prefix), then remainder. Workflow/job is split off the label afterward.
	prefixRe  = regexp.MustCompile(`^\[([^\]]+)\]\s?(.*)$`)
	actPrefix = regexp.MustCompile(`^(?:\x1b\[[0-9;?]*m)*\[[^\]]*\](?:\x1b\[[0-9;?]*m)*[ ]?`)
	pipeRe    = regexp.MustCompile(`^\s*\|\s?`)
	bracketRe = regexp.MustCompile(`\[([^\]]+)\]\s*$`)
)

// Parse groups a run's log into jobs and steps. It never drops a line:
// anything it can't classify lands in the nearest section's body.
//
// A log that is not act's output (a deploy script's, say) comes back with
// every line in Preamble and no jobs. Such logs often start their lines with
// a bracket too, "[12:00:01] building", which reads exactly like act's
// "[workflow/job] ..." prefix, so a bracket alone does not make a job: the
// log has to show one of act's own markers somewhere.
func Parse(r io.Reader) *Run {
	rl := &Run{}
	jobs := map[string]*Job{}
	// Until act shows itself the raw lines are kept, to fall back on.
	var raw []string
	isAct := false
	br := bufio.NewReader(r)
	for {
		line, err := br.ReadString('\n')
		if len(line) > 0 {
			line = strings.TrimRight(line, "\n")
			if processLine(rl, jobs, line) {
				isAct, raw = true, nil
			}
			if !isAct {
				raw = append(raw, line)
			}
		}
		if err != nil {
			break
		}
	}
	if !isAct && len(rl.Jobs) > 0 {
		plain := &Run{Preamble: make([]Line, 0, len(raw))}
		for _, line := range raw {
			plain.Preamble = append(plain.Preamble, ParseLine(strings.TrimRight(line, "\r")))
		}
		return plain
	}
	return rl
}

// actMarkers open the lines act writes about a job's progress: starting its
// container, running a step, and each verdict.
var actMarkers = []string{"⭐", "✅", "❌", "🏁", "🚀", "🐳"}

// processLine files one line and reports whether it was one of act's own.
func processLine(rl *Run, jobs map[string]*Job, raw string) bool {
	plain := strings.TrimRight(stripANSI(raw), "\r")
	m := prefixRe.FindStringSubmatch(plain)
	if m == nil {
		line := ParseLine(strings.TrimRight(raw, "\r"))
		if len(rl.Jobs) == 0 {
			rl.Preamble = append(rl.Preamble, line)
		} else {
			rl.Epilogue = append(rl.Epilogue, line)
		}
		return false
	}

	label, remPlain := m[1], m[2]
	wf, id := "", label
	if idx := strings.LastIndex(label, "/"); idx >= 0 {
		wf, id = label[:idx], label[idx+1:]
	}
	// act pads job names so its prefixes line up.
	wf, id = strings.TrimSpace(wf), strings.TrimSpace(id)
	key := wf + "\x00" + id
	j := jobs[key]
	if j == nil {
		j = &Job{Workflow: wf, ID: id}
		jobs[key] = j
		rl.Jobs = append(rl.Jobs, j)
	}

	t := strings.TrimSpace(remPlain)
	marked := false
	for _, m := range actMarkers {
		if strings.HasPrefix(t, m) {
			marked = true
			break
		}
	}
	switch {
	case strings.HasPrefix(t, "⭐"):
		name := strings.TrimSpace(strings.TrimPrefix(t, "⭐"))
		name = strings.TrimSpace(strings.TrimPrefix(name, "Run "))
		st := &Step{Name: name}
		j.Steps = append(j.Steps, st)
		j.cur = st
	case strings.HasPrefix(t, "✅") || strings.Contains(t, "Success -"):
		if j.cur != nil {
			j.cur.Status = "success"
			j.cur.Duration = trailingBracket(t)
		}
		j.cur = nil
	case strings.HasPrefix(t, "❌") || strings.Contains(t, "Failure -"):
		if j.cur != nil {
			j.cur.Status = "failure"
			j.cur.Duration = trailingBracket(t)
		}
		j.cur = nil
	case strings.HasPrefix(t, "🏁"):
		if strings.Contains(t, "succeeded") {
			j.Status = "success"
		} else if strings.Contains(t, "failed") {
			j.Status = "failure"
		}
	default:
		disp := actPrefix.ReplaceAllString(raw, "")
		if strings.HasPrefix(t, "|") {
			disp = pipeRe.ReplaceAllString(disp, "")
		}
		line := ParseLine(disp)
		if j.cur != nil {
			j.cur.Body = append(j.cur.Body, line)
		} else {
			j.Info = append(j.Info, line)
		}
	}
	return marked
}

func trailingBracket(t string) string {
	if m := bracketRe.FindStringSubmatch(t); m != nil {
		return m[1]
	}
	return ""
}

// DisplayStatus is the job's status, inferred from its steps when the log
// has no closing line for the job.
func (j *Job) DisplayStatus() string {
	if j.Status != "" {
		return j.Status
	}
	allSuccess := len(j.Steps) > 0
	for _, s := range j.Steps {
		if s.Status == "failure" {
			return "failure"
		}
		if s.Status != "success" {
			allSuccess = false
		}
	}
	if allSuccess {
		return "success"
	}
	return ""
}
