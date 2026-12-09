package runner

// logview.go renders a run's raw act log as a themed, structured HTML page:
// ANSI colors become CSS spans, act's [workflow/job] line prefixes fold into
// collapsible job/step sections, and in-flight runs get a live-refresh script.
// The raw text stays available via ?raw=1 (handled in server.go).

import (
	"bufio"
	"fmt"
	"html"
	"html/template"
	"io"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// ── ANSI → HTML ────────────────────────────────────────────────────────────

// ansiStyle is the SGR state carried while scanning a line. fg/bg are palette
// indices 0..15, or -1 for the terminal default.
type ansiStyle struct {
	fg, bg int
	bold   bool
}

func defaultStyle() ansiStyle { return ansiStyle{fg: -1, bg: -1} }

func (a ansiStyle) isDefault() bool { return a.fg < 0 && a.bg < 0 && !a.bold }

func (a *ansiStyle) reset() { a.fg, a.bg, a.bold = -1, -1, false }

func (a ansiStyle) classes() string {
	var cs []string
	if a.bold {
		cs = append(cs, "ab")
	}
	if a.fg >= 0 {
		cs = append(cs, "af"+strconv.Itoa(a.fg))
	}
	if a.bg >= 0 {
		cs = append(cs, "ag"+strconv.Itoa(a.bg))
	}
	return strings.Join(cs, " ")
}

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

// ansiToHTML converts one log line's ANSI SGR codes into styled spans and
// HTML-escapes everything else. Non-SGR escapes (cursor moves, OSC) are
// dropped, and a carriage return collapses to the text after it (so
// docker-pull progress bars don't spam). The result is injection-safe.
func ansiToHTML(s string) template.HTML {
	if i := strings.LastIndexByte(s, '\r'); i >= 0 {
		s = s[i+1:]
	}

	var b strings.Builder
	cur := defaultStyle()
	spanOpen := false
	closeSpan := func() {
		if spanOpen {
			b.WriteString("</span>")
			spanOpen = false
		}
	}
	writeText := func(t string) {
		if t == "" {
			return
		}
		if cur.isDefault() {
			closeSpan()
		} else if !spanOpen {
			b.WriteString(`<span class="` + cur.classes() + `">`)
			spanOpen = true
		}
		b.WriteString(html.EscapeString(t))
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
				closeSpan() // reopened lazily by the next writeText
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
	closeSpan()
	return template.HTML(b.String())
}

var ansiStripRe = regexp.MustCompile("\x1b\\[[0-9;?]*[ -/]*[@-~]|\x1b\\][^\x07]*\x07|\x1b.")

// stripANSI removes escape sequences so line structure can be matched on the
// plain text.
func stripANSI(s string) string { return ansiStripRe.ReplaceAllString(s, "") }

// ── act log parsing ────────────────────────────────────────────────────────

type stepLog struct {
	Name     string
	Status   string // "success" | "failure" | "" (still open / unknown)
	Duration string
	Body     []template.HTML
}

type jobLog struct {
	Workflow string
	ID       string
	Status   string // "success" | "failure" | ""
	Info     []template.HTML
	Steps    []*stepLog
	cur      *stepLog // step currently receiving output
}

type runLog struct {
	Preamble []template.HTML // pre-act lines (git fetch, runner notices)
	Jobs     []*jobLog
	Epilogue []template.HTML // post-job lines with no prefix (e.g. "Error: …")
}

var (
	// First bracket only ([^\]] so a later "[6.2s]" can't be mistaken for the
	// prefix), then remainder. Workflow/job is split off the label afterward.
	prefixRe  = regexp.MustCompile(`^\[([^\]]+)\]\s?(.*)$`)
	actPrefix = regexp.MustCompile(`^(?:\x1b\[[0-9;?]*m)*\[[^\]]*\](?:\x1b\[[0-9;?]*m)*[ ]?`)
	pipeRe    = regexp.MustCompile(`^\s*\|\s?`)
	bracketRe = regexp.MustCompile(`\[([^\]]+)\]\s*$`)
)

// parseActLog groups a run's log into jobs and steps. It never drops a line:
// anything it can't classify lands verbatim in the nearest section's body.
func parseActLog(r io.Reader) *runLog {
	rl := &runLog{}
	jobs := map[string]*jobLog{}
	br := bufio.NewReader(r)
	for {
		line, err := br.ReadString('\n')
		if len(line) > 0 {
			processLine(rl, jobs, strings.TrimRight(line, "\n"))
		}
		if err != nil {
			break
		}
	}
	return rl
}

func processLine(rl *runLog, jobs map[string]*jobLog, raw string) {
	plain := strings.TrimRight(stripANSI(raw), "\r")
	m := prefixRe.FindStringSubmatch(plain)
	if m == nil {
		htmlLine := ansiToHTML(strings.TrimRight(raw, "\r"))
		if len(rl.Jobs) == 0 {
			rl.Preamble = append(rl.Preamble, htmlLine)
		} else {
			rl.Epilogue = append(rl.Epilogue, htmlLine)
		}
		return
	}

	label, remPlain := m[1], m[2]
	wf, id := "", label
	if idx := strings.LastIndex(label, "/"); idx >= 0 {
		wf, id = label[:idx], label[idx+1:]
	}
	key := wf + "\x00" + id
	j := jobs[key]
	if j == nil {
		j = &jobLog{Workflow: wf, ID: id}
		jobs[key] = j
		rl.Jobs = append(rl.Jobs, j)
	}

	t := strings.TrimSpace(remPlain)
	switch {
	case strings.HasPrefix(t, "⭐"):
		name := strings.TrimSpace(strings.TrimPrefix(t, "⭐"))
		name = strings.TrimSpace(strings.TrimPrefix(name, "Run "))
		st := &stepLog{Name: name}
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
		htmlLine := ansiToHTML(disp)
		if j.cur != nil {
			j.cur.Body = append(j.cur.Body, htmlLine)
		} else {
			j.Info = append(j.Info, htmlLine)
		}
	}
}

func trailingBracket(t string) string {
	if m := bracketRe.FindStringSubmatch(t); m != nil {
		return m[1]
	}
	return ""
}

// jobStatus resolves a display status for a job whose 🏁 line was absent by
// inferring from its steps.
func jobStatus(j *jobLog) string {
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

// ── page data ──────────────────────────────────────────────────────────────

type pageData struct {
	RunID    string
	Repo     string
	Ref      string
	SHA      string
	State    string // success | failure | error | running
	Error    string
	ExitCode int
	Started  time.Time
	Finished time.Time
	Running  bool
	// Artifacts are the run's uploaded files, linked from the log body.
	Artifacts []Artifact
}

// buildPageData assembles the header from result.json when the run is done, or
// derives what it can from the run ID while the run is still in flight.
func buildPageData(runID string, res *Result, done bool) pageData {
	pd := pageData{RunID: runID}
	if done && res != nil {
		pd.Repo, pd.Ref, pd.SHA = res.Repo, res.Ref, res.SHA
		pd.State, pd.Error, pd.ExitCode = res.State, res.Error, res.ExitCode
		pd.Started, pd.Finished = res.StartedAt, res.FinishedAt
		if pd.State == "" {
			pd.State = "error"
		}
		return pd
	}
	pd.Running = true
	pd.State = "running"
	pd.Repo, pd.SHA, pd.Started = deriveFromRunID(runID)
	return pd
}

// deriveFromRunID recovers repo, short SHA and start time from a run ID of the
// form "repo__dir/20060102-150405-<sha8>-<seq>".
func deriveFromRunID(runID string) (repo, sha string, started time.Time) {
	parts := strings.SplitN(runID, "/", 2)
	if len(parts) != 2 {
		return
	}
	repo = strings.ReplaceAll(parts[0], "__", "/")
	f := strings.Split(parts[1], "-")
	if len(f) >= 3 {
		sha = f[2]
		if ts, err := time.ParseInLocation("20060102 150405", f[0]+" "+f[1], time.UTC); err == nil {
			started = ts.Local()
		}
	}
	return
}

// ── rendering ──────────────────────────────────────────────────────────────

func shortSHA(s string) string {
	if len(s) > 8 {
		return s[:8]
	}
	return s
}

func shortRef(ref string) string {
	ref = strings.TrimPrefix(ref, "refs/heads/")
	ref = strings.TrimPrefix(ref, "refs/tags/")
	return ref
}

func chip(status string) string {
	switch status {
	case "success":
		return `<span class="chip c-success">pass</span>`
	case "failure":
		return `<span class="chip c-failure">fail</span>`
	default:
		return `<span class="chip c-running">run</span>`
	}
}

// renderRunPage writes the full themed page. The log itself lives inside
// #log so the poll script can swap it while the run is in flight.
func renderRunPage(w io.Writer, pd pageData, rl *runLog) {
	fmt.Fprintf(w, `<!doctype html><html lang="en"><head><meta charset="utf-8">`+
		`<meta name="viewport" content="width=device-width,initial-scale=1">`+
		`<title>%s @ %s · sprinkle-runner</title><style>%s</style></head><body>`,
		html.EscapeString(pd.Repo), html.EscapeString(shortSHA(pd.SHA)), pageCSS)
	renderHeader(w, pd)
	running := "false"
	if pd.Running {
		running = "true"
	}
	fmt.Fprintf(w, `<main id="log" data-running="%s">`, running)
	renderLogBody(w, pd, rl)
	io.WriteString(w, `</main>`)
	io.WriteString(w, pollScript)
	io.WriteString(w, `</body></html>`)
}

func renderHeader(w io.Writer, pd pageData) {
	io.WriteString(w, `<header class="hdr">`)
	fmt.Fprintf(w, `<span class="repo">%s</span>`, html.EscapeString(pd.Repo))
	if pd.Ref != "" {
		fmt.Fprintf(w, `<span class="sep">·</span><span class="dim">%s</span>`, html.EscapeString(shortRef(pd.Ref)))
	}
	if pd.SHA != "" {
		fmt.Fprintf(w, `<span class="sep">·</span><span class="dim" title="%s">%s</span>`,
			html.EscapeString(pd.SHA), html.EscapeString(shortSHA(pd.SHA)))
	}
	fmt.Fprintf(w, `<span id="state" class="badge b-%s">%s</span>`, pd.State, html.EscapeString(pd.State))
	if !pd.Running {
		fmt.Fprintf(w, `<span class="dim">exit %d</span>`, pd.ExitCode)
		if !pd.Started.IsZero() && !pd.Finished.IsZero() {
			fmt.Fprintf(w, `<span class="dim">%s</span>`, pd.Finished.Sub(pd.Started).Round(10*time.Millisecond))
		}
	}
	if !pd.Started.IsZero() {
		fmt.Fprintf(w, `<span class="dim">%s</span>`, pd.Started.Format("2006-01-02 15:04:05"))
	}
	io.WriteString(w, `<span class="grow"></span><a href="?raw=1">view raw</a></header>`)
}

// renderLogBody writes just the #log contents: an error banner (if any), the
// setup preamble, the job/step tree, and any epilogue. Used both inline and
// for ?partial=1 poll responses.
func renderLogBody(w io.Writer, pd pageData, rl *runLog) {
	if pd.Error != "" {
		fmt.Fprintf(w, `<div class="err">%s</div>`, html.EscapeString(pd.Error))
	}
	renderArtifacts(w, pd)
	if len(rl.Preamble) > 0 {
		io.WriteString(w, `<div class="sect-title">setup / fetch</div>`)
		writePre(w, "pre", rl.Preamble)
	}
	for _, j := range rl.Jobs {
		open := ""
		if jobStatus(j) == "failure" {
			open = " open"
		}
		fmt.Fprintf(w, `<details class="job"%s><summary>%s<span class="name">%s</span></summary>`,
			open, chip(jobStatus(j)), html.EscapeString(j.Workflow+" / "+j.ID))
		if len(j.Info) > 0 {
			writePre(w, "body", j.Info)
		}
		for _, s := range j.Steps {
			sopen := ""
			if s.Status == "failure" {
				sopen = " open"
			}
			dur := ""
			if s.Duration != "" {
				dur = fmt.Sprintf(`<span class="dur">%s</span>`, html.EscapeString(s.Duration))
			}
			fmt.Fprintf(w, `<details class="step"%s><summary>%s<span class="name">%s</span>%s</summary>`,
				sopen, chip(s.Status), html.EscapeString(s.Name), dur)
			if len(s.Body) > 0 {
				writePre(w, "body", s.Body)
			} else {
				io.WriteString(w, `<pre class="body dim">(no output)</pre>`)
			}
			io.WriteString(w, `</details>`)
		}
		io.WriteString(w, `</details>`)
	}
	if len(rl.Epilogue) > 0 {
		io.WriteString(w, `<div class="sect-title">summary</div>`)
		writePre(w, "pre", rl.Epilogue)
	}
	if len(rl.Preamble) == 0 && len(rl.Jobs) == 0 && len(rl.Epilogue) == 0 {
		io.WriteString(w, `<pre class="pre dim">(empty log)</pre>`)
	}
}

// renderArtifacts lists the run's downloadable artifacts. It is part of the
// log body, so the in-flight poll shows them as soon as an upload lands.
func renderArtifacts(w io.Writer, pd pageData) {
	if len(pd.Artifacts) == 0 {
		return
	}
	io.WriteString(w, `<div class="sect-title">artifacts</div><ul class="artifacts">`)
	for _, a := range pd.Artifacts {
		fmt.Fprintf(w, `<li><a href="/runs/%s/artifacts/%s" download>%s</a> <span class="dim">%s</span></li>`,
			html.EscapeString(pd.RunID), url.PathEscape(a.Name),
			html.EscapeString(a.Name), humanSize(a.Size))
	}
	io.WriteString(w, `</ul>`)
}

// humanSize renders a byte count the way a download list wants it.
func humanSize(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for m := n / unit; m >= unit; m /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGT"[exp])
}

func writePre(w io.Writer, class string, lines []template.HTML) {
	fmt.Fprintf(w, `<pre class="%s">`, class)
	for i, l := range lines {
		if i > 0 {
			io.WriteString(w, "\n")
		}
		io.WriteString(w, string(l))
	}
	io.WriteString(w, `</pre>`)
}

const pollScript = `<script>
(function(){var m=document.getElementById('log');if(!m||m.dataset.running!=='true')return;
function tick(){fetch(location.pathname+'?partial=1',{cache:'no-store'}).then(function(r){
var st=r.headers.get('X-Run-State')||'running';
return r.text().then(function(t){if(st==='running'){m.innerHTML=t;setTimeout(tick,2000);}else{location.reload();}});
}).catch(function(){setTimeout(tick,4000);});}
setTimeout(tick,2000);})();
</script>`

const pageCSS = `:root{color-scheme:dark}
*{box-sizing:border-box}
body{font:13px/1.55 ui-monospace,SFMono-Regular,Menlo,Consolas,monospace;margin:0;background:#111;color:#ddd}
a{color:#8cf;text-decoration:none}a:hover{text-decoration:underline}
.dim{color:#888}
.grow{flex:1}
.hdr{position:sticky;top:0;background:#181818;border-bottom:1px solid #333;padding:.7rem 1rem;display:flex;flex-wrap:wrap;gap:.4rem .9rem;align-items:center;z-index:5}
.hdr .repo{font-weight:bold;color:#fff}
.hdr .sep{color:#444}
.badge{padding:.05rem .55rem;border-radius:999px;font-size:.75rem;font-weight:bold;text-transform:uppercase;letter-spacing:.04em}
.b-success{background:#0a3d0a;color:#7f7}
.b-failure{background:#4d0a0a;color:#f88}
.b-error{background:#4d3200;color:#fc8}
.b-running{background:#333;color:#fc0}
main{padding:1rem;max-width:1100px;margin:0 auto}
.err{background:#2a0e0e;border:1px solid #a33;color:#f99;padding:.6rem .8rem;border-radius:6px;margin-bottom:1rem;white-space:pre-wrap}
.artifacts{margin:0 0 1rem;padding-left:1.2rem}.artifacts li{margin:.15rem 0}
.sect-title{color:#888;text-transform:uppercase;font-size:.72rem;letter-spacing:.06em;margin:1rem 0 .3rem}
details.job,details.step{border:1px solid #2a2a2a;border-radius:6px;margin:.5rem 0;background:#161616}
details.step{margin:.4rem .55rem;background:#141414}
summary{cursor:pointer;padding:.45rem .7rem;display:flex;align-items:center;gap:.55rem;list-style:none}
summary::-webkit-details-marker{display:none}
summary::before{content:"▸";color:#666}
details[open]>summary::before{content:"▾"}
summary .name{flex:1;white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
summary .dur{color:#888;font-size:.85rem}
.chip{font-size:.7rem;padding:.03rem .4rem;border-radius:4px;font-weight:bold}
.c-success{background:#0a3d0a;color:#7f7}
.c-failure{background:#4d0a0a;color:#f88}
.c-running{background:#333;color:#fc0}
pre{margin:0;overflow-x:auto;white-space:pre-wrap;word-break:break-word}
pre.body{padding:.5rem .8rem;border-top:1px solid #222;color:#cfcfcf}
pre.pre{padding:.6rem .8rem;background:#141414;border:1px solid #2a2a2a;border-radius:6px;color:#cfcfcf}
.ab{font-weight:bold}
.af0{color:#666}.af1{color:#f55}.af2{color:#5f5}.af3{color:#fc0}.af4{color:#6cf}.af5{color:#f6c}.af6{color:#5cc}.af7{color:#ddd}
.af8{color:#888}.af9{color:#f88}.af10{color:#8f8}.af11{color:#ff8}.af12{color:#9cf}.af13{color:#f9d}.af14{color:#8dd}.af15{color:#fff}
.ag0{background:#666}.ag1{background:#a33}.ag2{background:#3a3}.ag3{background:#a83}.ag4{background:#36a}.ag5{background:#a3a}.ag6{background:#3aa}.ag7{background:#aaa}
.ag8{background:#888}.ag9{background:#c55}.ag10{background:#5c5}.ag11{background:#cc5}.ag12{background:#59c}.ag13{background:#c5c}.ag14{background:#5cc}.ag15{background:#eee}`
