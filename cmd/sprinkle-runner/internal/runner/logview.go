package runner

// logview.go renders a run's raw act log as a themed, structured HTML page:
// ANSI colors become CSS spans, act's [workflow/job] line prefixes fold into
// collapsible job/step sections, and in-flight runs get a live-refresh script.
// The raw text stays available via ?raw=1 (handled in server.go).

import (
	"fmt"
	"html"
	"io"
	"net/url"
	"strings"
	"time"

	"ssws.dev/soft/pkg/actlog"
)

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
func renderRunPage(w io.Writer, pd pageData, rl *actlog.Run) {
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
func renderLogBody(w io.Writer, pd pageData, rl *actlog.Run) {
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
		if j.DisplayStatus() == "failure" {
			open = " open"
		}
		fmt.Fprintf(w, `<details class="job"%s><summary>%s<span class="name">%s</span></summary>`,
			open, chip(j.DisplayStatus()), html.EscapeString(j.Workflow+" / "+j.ID))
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

func writePre(w io.Writer, class string, lines []actlog.Line) {
	fmt.Fprintf(w, `<pre class="%s">`, class)
	for i, l := range lines {
		if i > 0 {
			io.WriteString(w, "\n")
		}
		io.WriteString(w, string(l.HTML()))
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
