package pipeline

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// fixture is a git repo seeded with pipeline provenance the same way forge
// writes it: gate/leaf notes under refs/notes/pipeline/*, and an append-only
// decision chain under refs/pipeline/<slug>.
type fixture struct {
	t    *testing.T
	path string
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	path := t.TempDir()
	f := &fixture{t: t, path: path}
	f.git("init", "-b", "main")
	f.git("config", "user.name", "Test")
	f.git("config", "user.email", "test@example.com")
	return f
}

func (f *fixture) git(args ...string) string {
	f.t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = f.path
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com",
		"GIT_AUTHOR_DATE=2026-07-13T00:00:00Z", "GIT_COMMITTER_DATE=2026-07-13T00:00:00Z",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		f.t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

// commit writes name=body and commits it, returning the new commit SHA.
func (f *fixture) commit(name, body, msg string) string {
	f.t.Helper()
	if err := os.WriteFile(filepath.Join(f.path, name), []byte(body), 0o644); err != nil {
		f.t.Fatal(err)
	}
	f.git("add", name)
	f.git("commit", "-m", msg)
	return f.git("rev-parse", "HEAD")
}

func (f *fixture) note(ref, commit, payload string) {
	f.t.Helper()
	f.git("notes", "--ref="+ref, "add", "-f", "-m", payload, commit)
}

// appendChain appends one commit to refs/pipeline/<slug> whose flat tree holds
// the given files, parented on the current tip — the mirror's plumbing path.
func (f *fixture) appendChain(slug, msg string, files map[string]string) {
	f.t.Helper()
	var lines []string
	for name, content := range files {
		p := filepath.Join(f.path, "._chain_"+name)
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			f.t.Fatal(err)
		}
		blob := f.git("hash-object", "-w", "--", p)
		os.Remove(p)
		lines = append(lines, "100644 blob "+blob+"\t"+name)
	}
	ref := "refs/pipeline/" + slug
	tree := f.mktree(strings.Join(lines, "\n") + "\n")
	args := []string{"commit-tree", tree, "-m", msg}
	if parent := f.revParseQuiet(ref); parent != "" {
		args = append(args, "-p", parent)
	}
	commit := f.git(args...)
	f.git("update-ref", ref, commit)
}

func (f *fixture) mktree(stdin string) string {
	f.t.Helper()
	cmd := exec.Command("git", "mktree")
	cmd.Dir = f.path
	cmd.Stdin = strings.NewReader(stdin)
	out, err := cmd.CombinedOutput()
	if err != nil {
		f.t.Fatalf("git mktree: %v\n%s", err, out)
	}
	return strings.TrimSpace(string(out))
}

func (f *fixture) revParseQuiet(ref string) string {
	cmd := exec.Command("git", "rev-parse", "--verify", "--quiet", ref)
	cmd.Dir = f.path
	out, _ := cmd.CombinedOutput()
	return strings.TrimSpace(string(out))
}

const gatePayload = `{"schema":1,"kind":"gate","epic_slug":"demo-epic","framing_epic_slug":"demo-epic",` +
	`"restated_goal":"Render pipeline provenance in sprinkles","approved":true,"strategy":"quorum",` +
	`"attempted":3,"approvals":2,"providers":["anthropic","openai"],"blockers":[],"reason":"2/3 approved",` +
	`"seats":[{"provider":"anthropic","approve":true,"reason":"looks good"},` +
	`{"provider":"openai","approve":true,"reason":"ok"},` +
	`{"provider":"google","approve":false,"reason":"style nit"}],"timestamp":"2026-07-13T00:00:00Z"}`

// requires_tests is a JSON *bool* here, matching what forge actually writes
// (TaskInfo.requires_tests: bool) — the reader must coerce it, not fail.
// The note's `leaf` title matches the journal's leaf_dispatch title — that title
// (not the VCS commit id) is the join key.
const leafPayload = `{"schema":1,"kind":"leaf","leaf":"Task A",` +
	`"external_ref":"provenance:sprinkles-ui","project":"soft-serve-with-sprinkles","model_tier":"auto-full",` +
	`"task_type":"feature","complexity":"novel","requires_tests":true,"spec_sha256":"sha256:abc123",` +
	`"changed_files":["pkg/pipeline/pipeline.go","web/src/x.tsx"],"duration_s":42.5,"wave":1,` +
	`"timestamp":"2026-07-13T00:00:00Z"}`

const framingJSON = `{"restated_goal":"Render pipeline provenance in sprinkles",` +
	`"goal_as_stated":"show pipeline stuff in the UI","rescoped":true,` +
	`"epic_slug":"demo-epic","approved":true}`

// wave-NNNN.json snapshots as forge writes them (WaveRecord): landed/failed are
// derived from outcome status, findings from the confirmed-review list.
const waveRecord1 = `{"wave":1,"report":{"wave":1,"outcomes":[` +
	`{"leaf":"Task A","status":"done","commit_id":"aaa111"}],` +
	`"findings":[],"raw_findings":0}}`
const waveRecord2 = `{"wave":2,"report":{"wave":2,"outcomes":[` +
	`{"leaf":"Task A","status":"done","commit_id":"aaa111"},` +
	`{"leaf":"Task B","status":"failed","reason":"tests failed"}],` +
	`"findings":[{"slug":"nit","summary":"x","confirmed":true}]}}`

// commit_id here is a jj-style change id (non-hex) — deliberately NOT a git sha,
// so the provenance join must key on the leaf title, not this id.
const journalWave1 = `{"event":"leaf_context","leaf":"Task A","deps_landed":[],"chars":100}
{"event":"leaf_dispatch","leaf":"Task A","status":"done","commit_id":"rnzkzlwsyunu"}
{"event":"gate_result","gate":"suite","passed":true}`

const journalWave2 = journalWave1 + `
{"event":"replan","action":"add_leaf","leaf":"Task B"}
{"event":"leaf_dispatch","leaf":"Task B","status":"failed","reason":"tests failed","failure_sig":"xyz"}
{"event":"escalation","leaf":"Task B","reason":"attempt cap"}`

// seed builds the canonical demo-epic fixture and returns the epic tip commit
// (with the gate note) and the leaf commit (with the provenance note).
func (f *fixture) seed() (epicTip, leafCommit string) {
	epicTip = f.commit("main.go", "package main", "epic work")
	f.note(gateNoteRef, epicTip, gatePayload)
	leafCommit = f.commit("feature.go", "package feature", "auto: land Task A")
	f.note(provenanceNoteRef, leafCommit, leafPayload)

	// The chain mirrors forge's layout: a framing commit first, then one
	// "wave N: <slug>" checkpoint per wave, each snapshotting wave-NNNN.json. The
	// journal's commit_id is a jj change id (see journalWave1) — the provenance
	// join resolves via the leaf title, matching leafPayload's `leaf`.
	f.appendChain("demo-epic", "epic start: approved framing", map[string]string{
		"framing.json": framingJSON,
	})
	f.appendChain("demo-epic", "wave 1: demo-epic", map[string]string{
		"journal.jsonl": journalWave1, "framing.json": framingJSON,
		"wave-0001.json": waveRecord1,
	})
	f.appendChain("demo-epic", "wave 2: demo-epic", map[string]string{
		"journal.jsonl": journalWave2, "framing.json": framingJSON,
		"wave-0001.json": waveRecord1, "wave-0002.json": waveRecord2,
	})
	return epicTip, leafCommit
}

func TestGateVerdictRoundTrip(t *testing.T) {
	f := newFixture(t)
	tip, _ := f.seed()

	v, ok, err := Gate(f.path, tip)
	if err != nil || !ok {
		t.Fatalf("Gate ok=%v err=%v", ok, err)
	}
	if v.Schema != 1 || !v.Approved {
		t.Fatalf("schema=%d approved=%v", v.Schema, v.Approved)
	}
	if v.EpicSlug != "demo-epic" || v.Strategy != "quorum" {
		t.Errorf("epicSlug=%q strategy=%q", v.EpicSlug, v.Strategy)
	}
	if v.Attempted != 3 || v.Approvals != 2 {
		t.Errorf("attempted=%d approvals=%d", v.Attempted, v.Approvals)
	}
	if len(v.Seats) != 3 {
		t.Fatalf("got %d seats, want 3", len(v.Seats))
	}
	if v.Seats[2].Provider != "google" || v.Seats[2].Approve == nil || *v.Seats[2].Approve {
		t.Errorf("third seat = %+v, want google/false", v.Seats[2])
	}
	if v.Commit != tip {
		t.Errorf("commit = %q, want %q", v.Commit, tip)
	}
	if v.Raw != "" {
		t.Errorf("known schema should not set Raw, got %q", v.Raw)
	}
}

func TestGateAbsentAndBlocked(t *testing.T) {
	f := newFixture(t)
	plain := f.commit("a.txt", "a", "no gate here")
	if _, ok, err := Gate(f.path, plain); ok || err != nil {
		t.Fatalf("expected absent gate, got ok=%v err=%v", ok, err)
	}

	// A blocked verdict is provenance too.
	blocked := f.commit("b.txt", "b", "blocked epic")
	f.note(gateNoteRef, blocked, `{"schema":1,"kind":"gate","epic_slug":"nope","approved":false,`+
		`"blockers":["suite red","review changes requested"],"seats":[]}`)
	v, ok, _ := Gate(f.path, blocked)
	if !ok || v.Approved {
		t.Fatalf("blocked verdict: ok=%v approved=%v", ok, v.Approved)
	}
	if len(v.Blockers) != 2 {
		t.Errorf("blockers = %v, want 2", v.Blockers)
	}
}

func TestProvenanceRoundTrip(t *testing.T) {
	f := newFixture(t)
	_, leaf := f.seed()

	p, ok, err := Provenance(f.path, leaf)
	if err != nil || !ok {
		t.Fatalf("Provenance ok=%v err=%v", ok, err)
	}
	if p.Schema != 1 || p.Kind != "leaf" {
		t.Fatalf("schema=%d kind=%q", p.Schema, p.Kind)
	}
	if p.Leaf != "Task A" || p.ExternalRef != "provenance:sprinkles-ui" {
		t.Errorf("leaf=%q ref=%q", p.Leaf, p.ExternalRef)
	}
	if p.ModelTier != "auto-full" || p.Wave != 1 || p.DurationS != 42.5 {
		t.Errorf("tier=%q wave=%d dur=%v", p.ModelTier, p.Wave, p.DurationS)
	}
	// requires_tests arrived as a JSON bool — must coerce, not degrade to raw.
	if p.RequiresTests != "Yes" {
		t.Errorf("requiresTests = %q, want Yes (coerced from bool true)", p.RequiresTests)
	}
	if len(p.ChangedFiles) != 2 {
		t.Errorf("changedFiles = %v", p.ChangedFiles)
	}
}

func TestProvenanceCommitsSet(t *testing.T) {
	f := newFixture(t)
	_, leaf := f.seed()

	set, err := ProvenanceCommits(f.path)
	if err != nil {
		t.Fatal(err)
	}
	if !set[leaf] {
		t.Fatalf("provenance set %v missing leaf commit %s", set, leaf)
	}
	if len(set) != 1 {
		t.Errorf("set size = %d, want 1", len(set))
	}
}

func TestEpicsAndTimeline(t *testing.T) {
	f := newFixture(t)
	_, leaf := f.seed()

	epics, err := Epics(f.path)
	if err != nil {
		t.Fatal(err)
	}
	if len(epics) != 1 {
		t.Fatalf("got %d epics, want 1", len(epics))
	}
	e := epics[0]
	// Two waves — the framing commit ("epic start:") is NOT a wave.
	if e.Slug != "demo-epic" || e.Waves != 2 {
		t.Errorf("slug=%q waves=%d, want demo-epic/2 (framing excluded)", e.Slug, e.Waves)
	}
	if e.RestatedGoal != "Render pipeline provenance in sprinkles" {
		t.Errorf("restatedGoal = %q", e.RestatedGoal)
	}
	if e.Approved == nil || !*e.Approved {
		t.Errorf("approved = %v, want true", e.Approved)
	}

	tl, ok, err := EpicTimeline(f.path, "demo-epic")
	if err != nil || !ok {
		t.Fatalf("EpicTimeline ok=%v err=%v", ok, err)
	}
	// Framing + 2 waves = 3 chain commits, newest first.
	if len(tl.Waves) != 3 {
		t.Fatalf("got %d chain commits, want 3", len(tl.Waves))
	}
	if tl.Waves[0].Kind != "wave" || tl.Waves[0].Number != 2 {
		t.Errorf("first commit = %+v, want wave #2", tl.Waves[0])
	}
	if tl.Waves[0].When.IsZero() {
		t.Error("wave commit time is zero")
	}
	// The oldest commit is the human-authorized framing, not a wave.
	last := tl.Waves[len(tl.Waves)-1]
	if last.Kind != "framing" {
		t.Errorf("oldest commit kind = %q, want framing", last.Kind)
	}
	if n := countWaveKind(tl.Waves); n != 2 {
		t.Errorf("wave-kind commits = %d, want 2 (framing excluded)", n)
	}
	// Per-wave stats read from wave-NNNN.json: wave 2 landed 1, failed 1, 1 finding.
	if r := tl.Waves[0].Report; r == nil || r.Landed != 1 || r.Failed != 1 || r.Findings != 1 {
		t.Errorf("wave 2 report = %+v, want landed 1 failed 1 findings 1", r)
	}
	if r := tl.Waves[1].Report; r == nil || r.Landed != 1 || r.Failed != 0 || r.Findings != 0 {
		t.Errorf("wave 1 report = %+v, want landed 1 failed 0 findings 0", r)
	}
	if last.Report != nil {
		t.Errorf("framing commit should carry no wave report, got %+v", last.Report)
	}
	// The architect re-scoped the goal — both goals + the flag must surface.
	if !tl.Rescoped {
		t.Error("timeline Rescoped = false, want true")
	}
	if tl.GoalAsStated != "show pipeline stuff in the UI" {
		t.Errorf("goalAsStated = %q", tl.GoalAsStated)
	}
	if tl.RestatedGoal != "Render pipeline provenance in sprinkles" {
		t.Errorf("restatedGoal = %q", tl.RestatedGoal)
	}
	// Provenance is joined by leaf TITLE (the journal's commit_id is a jj change
	// id, not a git sha) and carries the real git commit the note sits on.
	p, ok := tl.Provenance["Task A"]
	if !ok {
		t.Fatalf("provenance map missing leaf \"Task A\": %v", tl.Provenance)
	}
	if p.ModelTier != "auto-full" {
		t.Errorf("joined provenance modelTier = %q, want auto-full", p.ModelTier)
	}
	if p.Commit != leaf {
		t.Errorf("joined provenance commit = %q, want landed leaf sha %q", p.Commit, leaf)
	}
	// journalWave2 has 6 records.
	if len(tl.Journal) != 6 {
		t.Fatalf("got %d journal events, want 6", len(tl.Journal))
	}
	if tl.Journal[0]["event"] != "leaf_context" {
		t.Errorf("first event = %v", tl.Journal[0])
	}
	if tl.Journal[5]["event"] != "escalation" {
		t.Errorf("last event = %v", tl.Journal[5])
	}
	// The gate note names this epic, so the timeline should surface it.
	if tl.Gate == nil || !tl.Gate.Approved {
		t.Errorf("timeline gate = %+v, want approved", tl.Gate)
	}
}

// countWaveKind counts chain commits classified as real waves (not framing).
func countWaveKind(waves []Wave) int {
	n := 0
	for _, w := range waves {
		if w.Kind == "wave" {
			n++
		}
	}
	return n
}

// TestTimelineJSONShape locks the wire contract the web UI's Zod schema decodes:
// the new fields must serialize under the exact keys the frontend expects.
func TestTimelineJSONShape(t *testing.T) {
	f := newFixture(t)
	_, leaf := f.seed()

	tl, ok, err := EpicTimeline(f.path, "demo-epic")
	if err != nil || !ok {
		t.Fatalf("EpicTimeline ok=%v err=%v", ok, err)
	}
	b, err := json.MarshalIndent(tl, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	js := string(b)
	t.Logf("timeline JSON:\n%s", js)

	for _, key := range []string{
		`"rescoped": true`,
		`"goalAsStated": "show pipeline stuff in the UI"`,
		`"kind": "framing"`,
		`"kind": "wave"`,
		`"number": 2`,
		`"report": {`,
		`"landed": 1`,
		`"findings": 1`,
		`"provenance": {`,
		`"modelTier": "auto-full"`,
		`"Task A": {`,              // provenance keyed by leaf title
		`"commit": "` + leaf + `"`, // ...carrying the real git commit
	} {
		if !strings.Contains(js, key) {
			t.Errorf("timeline JSON missing %s", key)
		}
	}
}

func TestUnknownSchemaDegradesToRaw(t *testing.T) {
	f := newFixture(t)
	c := f.commit("x", "x", "future gate")
	f.note(gateNoteRef, c, `{"schema":999,"whatever":true}`)

	v, ok, _ := Gate(f.path, c)
	if !ok {
		t.Fatal("expected note present")
	}
	if v.Schema != 999 {
		t.Errorf("schema = %d, want 999", v.Schema)
	}
	if !strings.Contains(v.Raw, "999") {
		t.Errorf("raw not preserved: %q", v.Raw)
	}
	if v.EpicSlug != "" {
		t.Errorf("unknown schema should not populate structured fields, got epicSlug=%q", v.EpicSlug)
	}
}

func TestMalformedNoteDegradesToRaw(t *testing.T) {
	f := newFixture(t)
	c := f.commit("x", "x", "corrupt gate")
	f.note(provenanceNoteRef, c, "this is not json{")

	p, ok, _ := Provenance(f.path, c)
	if !ok {
		t.Fatal("expected note present")
	}
	if p.Schema != 0 || p.Raw == "" {
		t.Errorf("malformed note should degrade to raw: schema=%d raw=%q", p.Schema, p.Raw)
	}
}

func TestEmptyRepoIsNotAnError(t *testing.T) {
	f := newFixture(t)
	f.commit("only.txt", "hi", "no pipeline data")

	epics, err := Epics(f.path)
	if err != nil {
		t.Fatalf("Epics on clean repo: %v", err)
	}
	if len(epics) != 0 {
		t.Errorf("got %d epics, want 0", len(epics))
	}
	set, err := ProvenanceCommits(f.path)
	if err != nil {
		t.Fatalf("ProvenanceCommits on clean repo: %v", err)
	}
	if len(set) != 0 {
		t.Errorf("got %d provenance commits, want 0", len(set))
	}
	if _, ok, err := EpicTimeline(f.path, "ghost"); ok || err != nil {
		t.Errorf("timeline for missing epic: ok=%v err=%v", ok, err)
	}
	if _, _, err := EpicTimeline(f.path, "bad slug!"); err == nil {
		t.Error("invalid slug should error")
	}
}

func TestEpicsServedFromCacheUntilRefsChange(t *testing.T) {
	f := newFixture(t)
	f.seed()

	if _, err := Epics(f.path); err != nil {
		t.Fatal(err)
	}
	before := fullReads
	if _, err := Epics(f.path); err != nil {
		t.Fatal(err)
	}
	if _, err := ProvenanceCommits(f.path); err != nil {
		t.Fatal(err)
	}
	if fullReads != before {
		t.Fatalf("unchanged repo triggered a re-read (%d -> %d)", before, fullReads)
	}

	// A new provenance note moves refs/notes/pipeline/* and must invalidate.
	c := f.commit("more.go", "package more", "auto: another leaf")
	f.note(provenanceNoteRef, c, leafPayload)
	if _, err := ProvenanceCommits(f.path); err != nil {
		t.Fatal(err)
	}
	if fullReads != before+1 {
		t.Fatalf("changed repo did not re-read (%d -> %d)", before, fullReads)
	}
}
