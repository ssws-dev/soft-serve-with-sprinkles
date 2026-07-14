// Package pipeline reads the forge coding pipeline's repo-native provenance
// straight out of a repository's pipeline refs — read-only, no worktree,
// shelling out to git the way pkg/cinotes and pkg/gitappraise do. It is the
// sprinkles-side reader for the "Repo-Native Provenance" objects the pipeline
// writes INTO target repos as git objects, mirroring the issues/reviews-as-
// git-objects philosophy:
//
//   - Gate verdicts — versioned-JSON git notes under refs/notes/pipeline/gate
//     on an epic tip commit: the robot-reviewer counterpart of a human review.
//   - Leaf provenance — versioned-JSON git notes under
//     refs/notes/pipeline/provenance on every landed machine-written commit.
//   - Epic decision history — an append-only commit chain under
//     refs/pipeline/<epic-slug> snapshotting the pipeline's run dir (one commit
//     per wave), whose journal.jsonl is the wave-by-wave decision log.
//
// All payloads are treated as untrusted input: they are versioned JSON, and a
// note whose schema this reader doesn't recognize (or whose body is not valid
// JSON) is surfaced as its Raw text rather than failing the read, so an
// unknown future format degrades to a raw-JSON view instead of a broken page.
//
// The epics/provenance-set reads are served from a per-repository in-memory
// cache invalidated whenever any pipeline ref changes, so a request after a
// push sees the new data; single-note lookups (Gate/Provenance for one commit)
// are one git call each and are read live.
package pipeline

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	git "github.com/aymanbagabas/git-module"
)

// Note namespaces and the mirror-ref prefix, matching what forge writes.
const (
	gateNoteRef       = "pipeline/gate"
	provenanceNoteRef = "pipeline/provenance"
	pipelineRefPrefix = "refs/pipeline/"
)

// GateSeat is one quorum seat's verdict on an epic gate.
type GateSeat struct {
	Provider string `json:"provider"`
	Approve  *bool  `json:"approve"` // nil: responded with no verdict / no response
	Reason   string `json:"reason,omitempty"`
}

// GateVerdict is a decoded refs/notes/pipeline/gate note (schema 1). When the
// note carries a schema this reader doesn't know, only Schema and Raw are set.
type GateVerdict struct {
	Schema       int        `json:"schema"`
	Commit       string     `json:"commit,omitempty"`
	EpicSlug     string     `json:"epicSlug,omitempty"`
	RestatedGoal string     `json:"restatedGoal,omitempty"`
	Approved     bool       `json:"approved"`
	Strategy     string     `json:"strategy,omitempty"`
	Attempted    int        `json:"attempted"`
	Approvals    int        `json:"approvals"`
	Providers    []string   `json:"providers,omitempty"`
	Blockers     []string   `json:"blockers,omitempty"`
	Reason       string     `json:"reason,omitempty"`
	Seats        []GateSeat `json:"seats,omitempty"`
	Timestamp    string     `json:"timestamp,omitempty"`
	Raw          string     `json:"raw,omitempty"`
}

// Provenance is a decoded refs/notes/pipeline/provenance note (schema 1, kind
// "leaf"): how a landed machine-written commit was produced. Unknown schemas
// set only Schema and Raw.
type LeafProvenance struct {
	Schema        int      `json:"schema"`
	Kind          string   `json:"kind,omitempty"`
	Leaf          string   `json:"leaf,omitempty"`
	Commit        string   `json:"commit,omitempty"` // git sha the note is attached to (set on the timeline join)
	ExternalRef   string   `json:"externalRef,omitempty"`
	Project       string   `json:"project,omitempty"`
	ModelTier     string   `json:"modelTier,omitempty"`
	TaskType      string   `json:"taskType,omitempty"`
	Complexity    string   `json:"complexity,omitempty"`
	RequiresTests string   `json:"requiresTests,omitempty"`
	SpecSHA256    string   `json:"specSha256,omitempty"`
	ChangedFiles  []string `json:"changedFiles,omitempty"`
	DurationS     float64  `json:"durationS,omitempty"`
	Wave          int      `json:"wave"`
	Timestamp     string   `json:"timestamp,omitempty"`
	Raw           string   `json:"raw,omitempty"`
}

// Epic is a one-line summary of a refs/pipeline/<slug> decision chain.
type Epic struct {
	Slug         string    `json:"slug"`
	Tip          string    `json:"tip"`
	Waves        int       `json:"waves"`
	UpdatedAt    time.Time `json:"updatedAt"`
	RestatedGoal string    `json:"restatedGoal,omitempty"`
	Approved     *bool     `json:"approved,omitempty"`
}

// Wave is one commit in an epic's decision chain. The chain's first commit is
// the human-authorized framing (Kind "framing"); every later commit is one wave
// checkpoint (Kind "wave", Number 1..N). Report carries the wave's own
// landed/failed/findings tally when the snapshot's wave-NNNN.json is readable.
type Wave struct {
	SHA      string     `json:"sha"`
	ShortSHA string     `json:"shortSha"`
	Message  string     `json:"message"`
	When     time.Time  `json:"when"`
	Kind     string     `json:"kind"` // "framing" | "wave"
	Number   int        `json:"number,omitempty"`
	Report   *WaveStats `json:"report,omitempty"`
}

// WaveStats is the per-wave outcome tally read from the run-dir snapshot's
// wave-NNNN.json (WaveReport): leaves that landed / failed and confirmed review
// findings. It is the sprinkles-side projection of forge's WaveReport.
type WaveStats struct {
	Landed   int `json:"landed"`
	Failed   int `json:"failed"`
	Findings int `json:"findings"`
}

// Timeline is an epic's full decision history: the wave commit chain plus the
// parsed journal.jsonl decision log from the chain tip. Journal events are
// passed through as raw objects (heterogeneous, versionless) so an unknown
// event kind still renders.
type Timeline struct {
	Slug         string           `json:"slug"`
	Tip          string           `json:"tip"`
	RestatedGoal string           `json:"restatedGoal,omitempty"`
	GoalAsStated string           `json:"goalAsStated,omitempty"`
	Rescoped     bool             `json:"rescoped,omitempty"`
	Approved     *bool            `json:"approved,omitempty"`
	Gate         *GateVerdict     `json:"gate,omitempty"`
	Waves        []Wave           `json:"waves"`
	Journal      []map[string]any `json:"journal"`
	// Provenance is the leaf-provenance note for each landed leaf, keyed by the
	// leaf's commit id (as it appears in the journal's leaf_dispatch events), so
	// the decision log can show how each leaf was produced without a per-row
	// round trip.
	Provenance map[string]LeafProvenance `json:"provenance,omitempty"`
}

var (
	cacheMu sync.Mutex
	cache   = map[string]*repoCache{}

	// fullReads counts cache-miss reads of a repo's pipeline-ref summary, so
	// tests can assert that unchanged repos are served from cache.
	fullReads int
)

type repoCache struct {
	mu     sync.Mutex
	loaded bool
	key    string // fingerprint of every pipeline ref at last read
	prov   map[string]bool
	epics  []Epic
}

func cacheFor(path string) *repoCache {
	cacheMu.Lock()
	defer cacheMu.Unlock()
	rc, ok := cache[path]
	if !ok {
		rc = &repoCache{}
		cache[path] = rc
	}
	return rc
}

// run executes git in the bare repo at path and returns trimmed stdout. A
// non-zero exit (e.g. "no note found") is returned as an error the callers
// interpret as "absent".
func run(path string, args ...string) (string, error) {
	out, err := git.NewCommand(args...).RunInDirWithTimeout(0, path)
	return strings.TrimSpace(string(out)), err
}

// validHex reports whether s is a plausible git object id: a non-empty run of
// hex digits. Guards user-supplied commit ids before they reach git notes.
func validHex(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') && (r < 'A' || r > 'F') {
			return false
		}
	}
	return true
}

// validSlug guards the epic slug before it is spliced into a ref/pathspec.
// Forge slugs are validated [a-z0-9-]; anything else is rejected rather than
// handed to git.
func validSlug(slug string) bool {
	if slug == "" {
		return false
	}
	for _, r := range slug {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
			return false
		}
	}
	return true
}

// Gate reads the gate verdict note on commit, if any. ok is false when the
// commit carries no gate note. commit must be a hex object id (the note
// subcommand's option parser is less forgiving than rev-parse, so the id is
// validated here rather than fenced with --end-of-options).
func Gate(path, commit string) (GateVerdict, bool, error) {
	if !validHex(commit) {
		return GateVerdict{}, false, nil
	}
	body, err := run(path, "notes", "--ref", gateNoteRef, "show", commit)
	if err != nil || body == "" {
		return GateVerdict{}, false, nil
	}
	v := parseGate(body)
	v.Commit = commit
	return v, true, nil
}

// Provenance reads the leaf provenance note on commit, if any. ok is false
// when the commit carries no provenance note.
func Provenance(path, commit string) (LeafProvenance, bool, error) {
	if !validHex(commit) {
		return LeafProvenance{}, false, nil
	}
	body, err := run(path, "notes", "--ref", provenanceNoteRef, "show", commit)
	if err != nil || body == "" {
		return LeafProvenance{}, false, nil
	}
	return parseProvenance(body), true, nil
}

// ProvenanceCommits returns the set of commit SHAs that carry a leaf
// provenance note — the "which commits were model-written" index that powers
// list badges and the repo-level filter. Served from cache until a pipeline
// ref changes.
func ProvenanceCommits(path string) (map[string]bool, error) {
	rc := cacheFor(path)
	rc.mu.Lock()
	defer rc.mu.Unlock()
	if err := rc.refresh(path); err != nil {
		return nil, err
	}
	return rc.prov, nil
}

// Epics lists the repo's pipeline decision chains, newest-updated first. A
// repo with no refs/pipeline/* yields an empty slice, not an error.
func Epics(path string) ([]Epic, error) {
	rc := cacheFor(path)
	rc.mu.Lock()
	defer rc.mu.Unlock()
	if err := rc.refresh(path); err != nil {
		return nil, err
	}
	return rc.epics, nil
}

// refresh reloads the cached provenance set and epics list when any pipeline
// ref has moved since the last read. Caller holds rc.mu.
func (rc *repoCache) refresh(path string) error {
	key, err := fingerprint(path)
	if err != nil {
		return err
	}
	if rc.loaded && rc.key == key {
		return nil
	}
	fullReads++
	prov, err := readProvenanceSet(path)
	if err != nil {
		return err
	}
	epics, err := readEpics(path)
	if err != nil {
		return err
	}
	rc.prov = prov
	rc.epics = epics
	rc.key = key
	rc.loaded = true
	return nil
}

// fingerprint captures every pipeline-related ref (both the notes refs and the
// mirror chains) so any push that touches provenance invalidates the cache.
func fingerprint(path string) (string, error) {
	out, err := run(path, "for-each-ref", "--format=%(refname) %(objectname)",
		"refs/notes/pipeline/", pipelineRefPrefix)
	if err != nil {
		// A repo that has never seen a pipeline ref reports success with no
		// output on most gits; treat any error here as "no refs".
		return "", nil
	}
	return out, nil
}

func readProvenanceSet(path string) (map[string]bool, error) {
	out, err := run(path, "notes", "--ref", provenanceNoteRef, "list")
	set := map[string]bool{}
	if err != nil {
		// No provenance notes ref yet — an empty set, not an error.
		return set, nil
	}
	for _, line := range strings.Split(out, "\n") {
		// "git notes list" prints "<note-blob> <annotated-object>"; the
		// annotated object is the commit the note is attached to.
		fields := strings.Fields(line)
		if len(fields) == 2 {
			set[fields[1]] = true
		}
	}
	return set, nil
}

func readEpics(path string) ([]Epic, error) {
	out, err := run(path, "for-each-ref", "--format=%(refname)", pipelineRefPrefix)
	if err != nil || out == "" {
		return []Epic{}, nil
	}
	epics := []Epic{}
	for _, refname := range strings.Split(out, "\n") {
		refname = strings.TrimSpace(refname)
		slug := strings.TrimPrefix(refname, pipelineRefPrefix)
		if slug == "" || !validSlug(slug) {
			continue
		}
		e, ok := readEpic(path, slug)
		if ok {
			epics = append(epics, e)
		}
	}
	sort.Slice(epics, func(i, j int) bool {
		if !epics[i].UpdatedAt.Equal(epics[j].UpdatedAt) {
			return epics[i].UpdatedAt.After(epics[j].UpdatedAt)
		}
		return epics[i].Slug < epics[j].Slug
	})
	return epics, nil
}

func readEpic(path, slug string) (Epic, bool) {
	ref := pipelineRefPrefix + slug
	tip, err := run(path, "rev-parse", "--verify", "--quiet", "--end-of-options", ref)
	if err != nil || tip == "" {
		return Epic{}, false
	}
	e := Epic{Slug: slug, Tip: tip}
	e.Waves = countWaveCommits(path, ref)
	if ts, err := run(path, "log", "-1", "--format=%cI", "--end-of-options", ref); err == nil {
		if t, err := time.Parse(time.RFC3339, ts); err == nil {
			e.UpdatedAt = t
		}
	}
	if f, ok := readFraming(path, ref); ok {
		e.RestatedGoal = f.RestatedGoal
		e.Approved = f.Approved
	}
	return e, true
}

// Timeline reads an epic's full decision history. It returns an error only for
// an invalid slug or a slug with no chain; missing journal/framing/gate data
// degrade to empty fields.
func EpicTimeline(path, slug string) (Timeline, bool, error) {
	if !validSlug(slug) {
		return Timeline{}, false, fmt.Errorf("pipeline: invalid epic slug %q", slug)
	}
	ref := pipelineRefPrefix + slug
	tip, err := run(path, "rev-parse", "--verify", "--quiet", "--end-of-options", ref)
	if err != nil || tip == "" {
		return Timeline{}, false, nil
	}
	tl := Timeline{Slug: slug, Tip: tip, Waves: []Wave{}, Journal: []map[string]any{}}
	if f, ok := readFraming(path, ref); ok {
		tl.RestatedGoal = f.RestatedGoal
		tl.GoalAsStated = f.GoalAsStated
		tl.Rescoped = f.Rescoped
		tl.Approved = f.Approved
	}
	tl.Waves = readWaves(path, ref)
	attachWaveStats(path, ref, tl.Waves)
	tl.Journal = readJournal(path, ref)
	tl.Provenance = readLeafProvenance(path, tl.Journal)
	if g, ok := gateForEpic(path, slug); ok {
		tl.Gate = &g
	}
	return tl, true, nil
}

// readWaves walks the append-only chain newest first: one commit per wave.
func readWaves(path, ref string) []Wave {
	// %H, committer unix time, and the subject, NUL-separated so the subject
	// may contain anything; records split on newline.
	out, err := run(path, "log", "--format=%H%x1f%ct%x1f%s", "--end-of-options", ref)
	if err != nil || out == "" {
		return []Wave{}
	}
	waves := []Wave{}
	for _, line := range strings.Split(out, "\n") {
		parts := strings.SplitN(line, "\x1f", 3)
		if len(parts) != 3 {
			continue
		}
		w := Wave{SHA: parts[0], Message: parts[2]}
		if len(w.SHA) >= 7 {
			w.ShortSHA = w.SHA[:7]
		} else {
			w.ShortSHA = w.SHA
		}
		if secs, err := strconv.ParseInt(strings.TrimSpace(parts[1]), 10, 64); err == nil {
			w.When = time.Unix(secs, 0).UTC()
		}
		w.Kind, w.Number = classifyWave(w.Message)
		waves = append(waves, w)
	}
	return waves
}

// waveMsgRe matches the wave commit subject forge writes ("wave N: <slug>"),
// capturing the wave number. The chain's first commit ("epic start: approved
// framing") does not match and is classified as framing.
var waveMsgRe = regexp.MustCompile(`^wave (\d+):`)

// classifyWave labels a chain commit from its subject: the human-authorized
// framing commit vs a numbered wave checkpoint. An unrecognized subject is
// treated as a wave with no number, so a wording drift never mislabels a real
// wave as framing (only the exact "epic start:" prefix is framing).
func classifyWave(message string) (kind string, number int) {
	if strings.HasPrefix(message, "epic start:") {
		return "framing", 0
	}
	if m := waveMsgRe.FindStringSubmatch(message); m != nil {
		if n, err := strconv.Atoi(m[1]); err == nil {
			return "wave", n
		}
	}
	return "wave", 0
}

// countWaveCommits counts the numbered wave checkpoints on a chain, excluding
// the human-authorized framing commit, so the epic summary's wave tally matches
// what the timeline shows (forge mirrors the framing as the chain's first commit).
func countWaveCommits(path, ref string) int {
	out, err := run(path, "log", "--format=%s", "--end-of-options", ref)
	if err != nil || out == "" {
		return 0
	}
	n := 0
	for _, subj := range strings.Split(out, "\n") {
		if kind, _ := classifyWave(subj); kind == "wave" {
			n++
		}
	}
	return n
}

// attachWaveStats reads each numbered wave's wave-NNNN.json from the chain-tip
// snapshot and attaches its landed/failed/findings tally to the matching Wave.
// Best-effort: a wave whose snapshot is missing or unparsable simply keeps a nil
// Report (the framing commit and unnumbered waves are skipped).
func attachWaveStats(path, ref string, waves []Wave) {
	for i := range waves {
		if waves[i].Kind != "wave" || waves[i].Number == 0 {
			continue
		}
		file := fmt.Sprintf("wave-%04d.json", waves[i].Number)
		body, err := run(path, "show", "--end-of-options", ref+":"+file)
		if err != nil || body == "" {
			continue
		}
		if s, ok := parseWaveStats(body); ok {
			waves[i].Report = &s
		}
	}
}

// parseWaveStats projects forge's WaveReport out of a wave-NNNN.json body:
// landed/failed are counted from the leaf outcomes' status, findings from the
// confirmed-review list. Untrusted input — a body that isn't the shape we expect
// yields ok=false rather than a misleading zero tally.
func parseWaveStats(body string) (WaveStats, bool) {
	var wr struct {
		Report *struct {
			Outcomes []struct {
				Status string `json:"status"`
			} `json:"outcomes"`
			Findings []any `json:"findings"`
		} `json:"report"`
	}
	if err := json.Unmarshal([]byte(body), &wr); err != nil || wr.Report == nil {
		return WaveStats{}, false
	}
	s := WaveStats{Findings: len(wr.Report.Findings)}
	for _, o := range wr.Report.Outcomes {
		switch o.Status {
		case "done":
			s.Landed++
		case "failed":
			s.Failed++
		}
	}
	return s, true
}

// readLeafProvenance joins each landed leaf named in the journal to its
// provenance note, keyed by LEAF TITLE. The journal's per-event commit_id is the
// VCS's own id — a jj change id in jj repos — which is not a git object and can't
// key a git note; the leaf title, by contrast, is written into both the journal
// event and the provenance note, so it is the stable cross-reference. Each entry
// carries Commit, the git sha the note is attached to, so the UI can link to the
// real commit rather than the unresolvable journal id. The map is nil when the
// journal names no landed leaves or none of them carry a note.
func readLeafProvenance(path string, journal []map[string]any) map[string]LeafProvenance {
	want := map[string]bool{}
	for _, ev := range journal {
		if mStr(ev, "event") == "leaf_dispatch" && mStr(ev, "status") == "done" {
			if leaf := mStr(ev, "leaf"); leaf != "" {
				want[leaf] = true
			}
		}
	}
	if len(want) == 0 {
		return nil
	}
	commits, err := ProvenanceCommits(path)
	if err != nil {
		return nil
	}
	var out map[string]LeafProvenance
	for sha := range commits {
		p, ok, _ := Provenance(path, sha)
		if !ok || p.Leaf == "" || !want[p.Leaf] {
			continue
		}
		p.Commit = sha
		// A leaf title can land more than once (a fixup re-touches it); keep the
		// latest wave so the log reflects the final landing.
		if prev, exists := out[p.Leaf]; exists && prev.Wave > p.Wave {
			continue
		}
		if out == nil {
			out = map[string]LeafProvenance{}
		}
		out[p.Leaf] = p
	}
	return out
}

// readJournal parses journal.jsonl from the chain tip. Each line is one JSON
// decision record; malformed lines are surfaced as {"raw": "<line>"} rather
// than dropped, so a corrupt record never hides the rest of the log.
func readJournal(path, ref string) []map[string]any {
	body, err := run(path, "show", "--end-of-options", ref+":journal.jsonl")
	events := []map[string]any{}
	if err != nil || body == "" {
		return events
	}
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var rec map[string]any
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			events = append(events, map[string]any{"raw": line})
			continue
		}
		events = append(events, rec)
	}
	return events
}

// framingData is the decoded framing.json: the architect's restatement of the
// human goal, the goal as originally stated, whether the architect re-scoped it,
// and the approval flag. GoalAsStated/Rescoped surface the human-in-the-loop
// push-back a reviewer needs to see.
type framingData struct {
	RestatedGoal string
	GoalAsStated string
	Approved     *bool
	Rescoped     bool
}

// readFraming reads framing.json at ref, if the chain snapshot carries one.
// Best-effort: a missing or unparsable file yields ok=false.
func readFraming(path, ref string) (framingData, bool) {
	body, err := run(path, "show", "--end-of-options", ref+":framing.json")
	if err != nil || body == "" {
		return framingData{}, false
	}
	var f struct {
		RestatedGoal string `json:"restated_goal"`
		GoalAsStated string `json:"goal_as_stated"`
		Approved     *bool  `json:"approved"`
		Rescoped     bool   `json:"rescoped"`
	}
	if err := json.Unmarshal([]byte(body), &f); err != nil {
		return framingData{}, false
	}
	return framingData{
		RestatedGoal: f.RestatedGoal,
		GoalAsStated: f.GoalAsStated,
		Approved:     f.Approved,
		Rescoped:     f.Rescoped,
	}, true
}

// gateForEpic finds the gate verdict note whose payload names this epic slug,
// so the timeline can show the final quorum outcome. Gate notes are attached
// to epic branch tips (not the mirror chain), so we scan the small set of gate
// notes and match on epic_slug.
func gateForEpic(path, slug string) (GateVerdict, bool) {
	out, err := run(path, "notes", "--ref", gateNoteRef, "list")
	if err != nil || out == "" {
		return GateVerdict{}, false
	}
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) != 2 {
			continue
		}
		commit := fields[1]
		v, ok, _ := Gate(path, commit)
		if ok && v.EpicSlug == slug {
			return v, true
		}
	}
	return GateVerdict{}, false
}

// --- payload parsing (untrusted, versioned JSON) ---
//
// Payloads are decoded field-by-field out of a generic map rather than into a
// rigid struct: the forge schema is versioned but its field *types* can still
// surprise us (e.g. requires_tests ships as a JSON bool, not a string), and a
// single type mismatch must not fail the whole decode and drop the note to a
// raw-JSON view. Each accessor coerces what it can and yields a zero value
// otherwise.

func mStr(m map[string]any, k string) string {
	s, _ := m[k].(string)
	return s
}

func mInt(m map[string]any, k string) int {
	switch v := m[k].(type) {
	case float64:
		return int(v)
	case int:
		return v
	}
	return 0
}

func mFloat(m map[string]any, k string) float64 {
	if v, ok := m[k].(float64); ok {
		return v
	}
	return 0
}

func mBool(m map[string]any, k string) bool {
	b, _ := m[k].(bool)
	return b
}

func mStrs(m map[string]any, k string) []string {
	arr, ok := m[k].([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, e := range arr {
		if s, ok := e.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// mFlexStr renders a field that may arrive as a string, bool, or number as a
// display string — forge sends requires_tests as a bool but older/other
// payloads may use "Yes"/"No".
func mFlexStr(m map[string]any, k string) string {
	switch v := m[k].(type) {
	case string:
		return v
	case bool:
		if v {
			return "Yes"
		}
		return "No"
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64)
	}
	return ""
}

// decodeVersioned parses body into a map and returns it when the schema is the
// one we know how to read. Otherwise it returns ok=false plus the schema number
// and raw text (compacted when parseable) so the caller renders it verbatim.
func decodeVersioned(body string) (m map[string]any, ok bool, rawSchema int, rawBody string) {
	if err := json.Unmarshal([]byte(body), &m); err != nil {
		return nil, false, 0, body
	}
	if s := mInt(m, "schema"); s != 1 {
		return nil, false, s, compact(body)
	}
	return m, true, 0, ""
}

// parseGate decodes a gate note body. A body that is not valid JSON, or whose
// schema is not 1, is returned with only Schema and Raw set so the caller can
// render it verbatim.
func parseGate(body string) GateVerdict {
	m, ok, rawSchema, raw := decodeVersioned(body)
	if !ok {
		return GateVerdict{Schema: rawSchema, Raw: raw}
	}
	v := GateVerdict{
		Schema:       1,
		EpicSlug:     mStr(m, "epic_slug"),
		RestatedGoal: mStr(m, "restated_goal"),
		Approved:     mBool(m, "approved"),
		Strategy:     mStr(m, "strategy"),
		Attempted:    mInt(m, "attempted"),
		Approvals:    mInt(m, "approvals"),
		Providers:    mStrs(m, "providers"),
		Blockers:     mStrs(m, "blockers"),
		Reason:       mStr(m, "reason"),
		Timestamp:    mStr(m, "timestamp"),
	}
	if seats, ok := m["seats"].([]any); ok {
		for _, e := range seats {
			sm, ok := e.(map[string]any)
			if !ok {
				continue
			}
			seat := GateSeat{Provider: mStr(sm, "provider"), Reason: mStr(sm, "reason")}
			if b, ok := sm["approve"].(bool); ok {
				seat.Approve = &b
			}
			v.Seats = append(v.Seats, seat)
		}
	}
	return v
}

// parseProvenance decodes a leaf note body, degrading to Raw on unknown schema
// or invalid JSON.
func parseProvenance(body string) LeafProvenance {
	m, ok, rawSchema, raw := decodeVersioned(body)
	if !ok {
		return LeafProvenance{Schema: rawSchema, Raw: raw}
	}
	return LeafProvenance{
		Schema:        1,
		Kind:          mStr(m, "kind"),
		Leaf:          mStr(m, "leaf"),
		ExternalRef:   mStr(m, "external_ref"),
		Project:       mStr(m, "project"),
		ModelTier:     mStr(m, "model_tier"),
		TaskType:      mStr(m, "task_type"),
		Complexity:    mStr(m, "complexity"),
		RequiresTests: mFlexStr(m, "requires_tests"),
		SpecSHA256:    mStr(m, "spec_sha256"),
		ChangedFiles:  mStrs(m, "changed_files"),
		DurationS:     mFloat(m, "duration_s"),
		Wave:          mInt(m, "wave"),
		Timestamp:     mStr(m, "timestamp"),
	}
}

// compact re-serializes a JSON body to a single line for the Raw view; on any
// error the original text is returned unchanged.
func compact(body string) string {
	var v any
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		return body
	}
	b, err := json.Marshal(v)
	if err != nil {
		return body
	}
	return string(b)
}
