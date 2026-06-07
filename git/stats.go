package git

import (
	"bufio"
	"bytes"
	"strconv"
	"strings"
	"time"

	"github.com/aymanbagabas/git-module"
)

// BlobSize is the path and byte size of a single blob in a tree.
type BlobSize struct {
	Path string
	Size int64
}

// BlobSizes returns the path and size of every blob in the repository at ref,
// recursively, via a single `git ls-tree -r -l` call. Non-blob entries (e.g.
// submodule commits, whose size is reported as "-") are skipped.
func (r *Repository) BlobSizes(ref *Reference) ([]BlobSize, error) {
	out, err := git.NewCommand("ls-tree", "-r", "-l", "-z").
		AddArgs(ref.ID).
		RunInDirWithTimeout(0, r.Path)
	if err != nil {
		return nil, err
	}

	var sizes []BlobSize
	for _, rec := range strings.Split(strings.Trim(string(out), "\x00"), "\x00") {
		if rec == "" {
			continue
		}
		// "<mode> <type> <object> <size>\t<path>" — size is space-padded.
		tab := strings.IndexByte(rec, '\t')
		if tab < 0 {
			continue
		}
		fields := strings.Fields(rec[:tab])
		if len(fields) < 4 || fields[1] != "blob" {
			continue
		}
		n, err := strconv.ParseInt(fields[3], 10, 64)
		if err != nil {
			continue
		}
		sizes = append(sizes, BlobSize{Path: rec[tab+1:], Size: n})
	}
	return sizes, nil
}

// CommitActivity summarizes a repository's commit history: a per-week commit
// count for the last N weeks (oldest bucket first), the all-time commit count,
// the number of distinct authors, and the time of the most recent commit.
type CommitActivity struct {
	Weekly  []int
	Total   int64
	Authors int
	Last    time.Time
}

// commitScanCap bounds how many commits we read for the author/activity scan so
// a pathologically large history can't make the stats panel hang. The all-time
// commit count comes separately from `rev-list --count`, which is cheap.
const commitScanCap = 50000

// CommitActivity computes commit activity for ref over the last `weeks` weeks
// relative to now. Merge commits are excluded from the weekly buckets and the
// author count; Total is the all-time commit count (merges included).
func (r *Repository) CommitActivity(ref *Reference, weeks int, now time.Time) (*CommitActivity, error) {
	if weeks < 1 {
		weeks = 1
	}

	out, err := git.NewCommand("log", "--no-merges", "--format=%ct%x1f%ae", "-n", strconv.Itoa(commitScanCap)).
		AddArgs(ref.ID).
		RunInDirWithTimeout(0, r.Path)
	if err != nil {
		return nil, err
	}

	act := &CommitActivity{Weekly: make([]int, weeks)}
	authors := make(map[string]struct{})
	const weekSecs = int64(7 * 24 * 60 * 60)
	start := now.Add(-time.Duration(weeks) * 7 * 24 * time.Hour).Unix()
	nowUnix := now.Unix()

	var scanned int64
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := sc.Text()
		sep := strings.IndexByte(line, '\x1f')
		if sep < 0 {
			continue
		}
		ts, err := strconv.ParseInt(line[:sep], 10, 64)
		if err != nil {
			continue
		}
		scanned++
		authors[line[sep+1:]] = struct{}{}
		if t := time.Unix(ts, 0); t.After(act.Last) {
			act.Last = t
		}
		if ts >= start && ts <= nowUnix {
			if b := int((ts - start) / weekSecs); b >= 0 && b < weeks {
				act.Weekly[b]++
			}
		}
	}
	act.Authors = len(authors)

	if total, err := r.CountCommits(ref); err == nil {
		act.Total = total
	} else {
		act.Total = scanned
	}
	return act, nil
}
