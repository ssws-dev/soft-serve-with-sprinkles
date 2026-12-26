package web

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"os/exec"
	"regexp"
	"strconv"
	"strings"

	"charm.land/log/v2"
)

// Jujutsu writes the ID of the change a commit belongs to into a `change-id`
// header of the Git commit object. A change keeps that ID when it is
// rewritten, so it names the piece of work where the commit ID names one
// version of it. The header is there whenever the commit was made with jj and
// pushed by any means; nothing else has to be installed to show it.

// changeIDRe is jj's own alphabet for change IDs: the 16 letters z down to k
// standing for the hex digits, 32 of them for jj's 16 bytes.
var changeIDRe = regexp.MustCompile(`^[k-z]{32}$`)

// parseChangeID returns the change ID in a raw commit object, or "". Only
// the headers are read: the same text in a commit message is not a header.
func parseChangeID(raw []byte) string {
	headers, _, _ := bytes.Cut(raw, []byte("\n\n"))
	for _, line := range bytes.Split(headers, []byte("\n")) {
		if v, ok := bytes.CutPrefix(line, []byte("change-id ")); ok {
			if id := string(v); changeIDRe.MatchString(id) {
				return id
			}
			return ""
		}
	}
	return ""
}

// changeIDs reads the change IDs of a page of commits with one git process.
// Commits without the header are absent from the result.
func changeIDs(ctx context.Context, repoPath string, shas []string) (map[string]string, error) {
	cmd := exec.CommandContext(ctx, "git", "--git-dir", repoPath, "cat-file", "--batch")
	cmd.Stdin = strings.NewReader(strings.Join(shas, "\n") + "\n")
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	ids := map[string]string{}
	r := bufio.NewReader(bytes.NewReader(out))
	for {
		head, err := r.ReadString('\n')
		if err != nil {
			return ids, nil
		}
		// "<sha> commit <size>", or "<name> missing".
		f := strings.Fields(head)
		if len(f) != 3 {
			continue
		}
		size, err := strconv.Atoi(f[2])
		if err != nil || size < 0 {
			return ids, nil
		}
		body := make([]byte, size+1) // the object, then a newline
		if _, err := io.ReadFull(r, body); err != nil {
			return ids, nil
		}
		if f[1] != "commit" {
			continue
		}
		if id := parseChangeID(body[:size]); id != "" {
			ids[f[0]] = id
		}
	}
}

// attachChangeIDs fills in the jj change ID of each commit that has one.
// Failures degrade to none shown.
func attachChangeIDs(ctx context.Context, repoPath string, commits []commitMeta) {
	if len(commits) == 0 {
		return
	}
	shas := make([]string, len(commits))
	for i := range commits {
		shas[i] = commits[i].SHA
	}
	ids, err := changeIDs(ctx, repoPath, shas)
	if err != nil {
		log.Error("api: failed to read change ids", "err", err)
		return
	}
	for i := range commits {
		commits[i].ChangeID = ids[commits[i].SHA]
	}
}
