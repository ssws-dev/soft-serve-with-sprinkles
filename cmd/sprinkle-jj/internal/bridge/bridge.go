// Package bridge copies what a jj-server repository can see into a Git
// repository, object for object and under the same IDs.
package bridge

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/hex"
	"fmt"
	"io"
	"os/exec"
	"sort"
	"strings"

	"ssws.dev/soft/cmd/sprinkle-jj/internal/pb"
)

// Bridge writes into one Git directory from one jj-server project.
type Bridge struct {
	ctx     context.Context
	be      pb.BackendServiceClient
	ops     pb.OpStoreServiceClient
	project string
	gitDir  string
	have    map[string]bool
	Stats   struct{ Commits, Trees, Blobs, Skipped int }
}

// New returns a bridge. ctx carries the upstream credentials.
func New(ctx context.Context, be pb.BackendServiceClient, ops pb.OpStoreServiceClient, project, gitDir string) *Bridge {
	return &Bridge{ctx: ctx, be: be, ops: ops, project: project, gitDir: gitDir, have: map[string]bool{}}
}

// View is what a repository shows at its current operation.
type View struct {
	OpHead    string
	Bookmarks map[string]string // clean bookmarks only, name to commit ID
	Heads     []string          // visible heads, bookmarked or not
	Notes     []string          // what was left alone, and why
}

// ErrDivergent means the repository has several operation heads; the bridge
// reads, it does not merge.
var ErrDivergent = fmt.Errorf("repository has several operation heads")

// OpHead returns the repository's single operation head, cheaply.
func (b *Bridge) OpHead(repo string) (string, error) {
	heads, err := b.ops.GetOpHeads(b.ctx, &pb.GetOpHeadsRequest{RepoId: repo})
	if err != nil {
		return "", err
	}
	if len(heads.OpHeadIds) != 1 {
		return "", ErrDivergent
	}
	return hex.EncodeToString(heads.OpHeadIds[0]), nil
}

// Sync writes every object the repository's bookmarks and heads reach into
// Git and returns the view. It sets no refs.
func (b *Bridge) Sync(repo string) (*View, error) {
	heads, err := b.ops.GetOpHeads(b.ctx, &pb.GetOpHeadsRequest{RepoId: repo})
	if err != nil {
		return nil, err
	}
	if len(heads.OpHeadIds) != 1 {
		return nil, ErrDivergent
	}
	op, err := b.ops.ReadOperation(b.ctx, &pb.ReadOperationRequest{RepoId: repo, OperationId: heads.OpHeadIds[0]})
	if err != nil {
		return nil, err
	}
	view, err := b.ops.ReadView(b.ctx, &pb.ReadViewRequest{RepoId: repo, ViewId: op.Operation.ViewId})
	if err != nil {
		return nil, err
	}
	v := &View{OpHead: hex.EncodeToString(heads.OpHeadIds[0]), Bookmarks: map[string]string{}}
	for name, t := range view.View.LocalBookmarks {
		if len(t.Adds) != 1 || len(t.Removes) != 0 {
			v.Notes = append(v.Notes, fmt.Sprintf("bookmark %s is conflicted or deleted", name))
			continue
		}
		id := t.Adds[0].CommitId
		if err := b.commit(id); err != nil {
			v.Notes = append(v.Notes, fmt.Sprintf("bookmark %s: %v", name, err))
			continue
		}
		v.Bookmarks[name] = hex.EncodeToString(id)
	}
	for _, id := range view.View.HeadIds {
		if isZero(id) {
			continue
		}
		if err := b.commit(id); err != nil {
			v.Notes = append(v.Notes, fmt.Sprintf("head %x: %v", id[:6], err))
			continue
		}
		v.Heads = append(v.Heads, hex.EncodeToString(id))
	}
	sort.Strings(v.Notes)
	return v, nil
}

// Git runs git in the bridge's directory.
func (b *Bridge) Git(stdin io.Reader, args ...string) (string, error) { return b.git(stdin, args...) }

func isZero(id []byte) bool {
	for _, c := range id {
		if c != 0 {
			return false
		}
	}
	return true
}

func (b *Bridge) git(stdin io.Reader, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"--git-dir", b.gitDir}, args...)...)
	cmd.Stdin = stdin
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func (b *Bridge) has(id []byte) bool {
	k := hex.EncodeToString(id)
	if b.have[k] {
		return true
	}
	if _, err := b.git(nil, "cat-file", "-e", k); err == nil {
		b.have[k] = true
		return true
	}
	return false
}

// put writes one Git object and insists it lands on the ID jj-server gave.
func (b *Bridge) put(kind string, want []byte, data io.Reader) error {
	got, err := b.git(data, "hash-object", "-t", kind, "-w", "--stdin")
	if err != nil {
		return fmt.Errorf("git hash-object (%s): %v: %s", kind, err, got)
	}
	if got != hex.EncodeToString(want) {
		return fmt.Errorf("%s landed on %s in Git, jj-server calls it %x", kind, got, want)
	}
	b.have[got] = true
	return nil
}

func (b *Bridge) commit(id []byte) error {
	// Iterative: histories are deep.
	stack := [][]byte{id}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		if isZero(cur) || b.has(cur) {
			stack = stack[:len(stack)-1]
			continue
		}
		res, err := b.be.ReadCommit(b.ctx, &pb.ReadCommitRequest{ProjectId: b.project, CommitId: cur})
		if err != nil {
			return err
		}
		c := res.Commit
		var missing [][]byte
		for _, p := range c.ParentCommitIds {
			if !isZero(p) && !b.has(p) {
				missing = append(missing, p)
			}
		}
		if len(missing) > 0 {
			stack = append(stack, missing...)
			continue
		}
		if len(c.RootTreeId) != 1 {
			b.Stats.Skipped++
			return fmt.Errorf("commit %x is conflicted (%d trees); those are not written to Git", cur[:6], len(c.RootTreeId))
		}
		if c.SecureSig != nil {
			b.Stats.Skipped++
			return fmt.Errorf("commit %x is signed; those are not written to Git", cur[:6])
		}
		if err := b.tree(c.RootTreeId[0], ""); err != nil {
			return err
		}
		raw := c.RawGitCommit
		if len(raw) == 0 {
			raw = gitCommit(c)
		}
		if err := b.put("commit", cur, bytes.NewReader(raw)); err != nil {
			return err
		}
		b.Stats.Commits++
		stack = stack[:len(stack)-1]
	}
	return nil
}

// gitCommit rebuilds the Git commit object jj-server hashed: Git's own
// layout with jj's change-id header after the committer.
func gitCommit(c *pb.Commit) []byte {
	var w bytes.Buffer
	fmt.Fprintf(&w, "tree %x\n", c.RootTreeId[0])
	for _, p := range c.ParentCommitIds {
		if !isZero(p) {
			fmt.Fprintf(&w, "parent %x\n", p)
		}
	}
	fmt.Fprintf(&w, "author %s\n", sig(c.Author))
	fmt.Fprintf(&w, "committer %s\n", sig(c.Committer))
	fmt.Fprintf(&w, "change-id %s\n", reverseHex(c.ChangeId))
	w.WriteString("\n")
	w.WriteString(c.Description)
	return w.Bytes()
}

func sig(s *pb.Signature) string {
	ts := s.GetTimestamp()
	off := ts.GetTzOffset()
	sign := '+'
	if off < 0 {
		sign, off = '-', -off
	}
	return fmt.Sprintf("%s <%s> %d %c%02d%02d", s.GetName(), s.GetEmail(), ts.GetMillisSinceEpoch()/1000, sign, off/60, off%60)
}

// ChangeID writes a change ID the way jj shows it.
func ChangeID(id []byte) string { return reverseHex(id) }

// reverseHex is jj's change-ID alphabet: hex digits 0..f written z..k.
func reverseHex(id []byte) string {
	const digits = "zyxwvutsrqponmlk"
	out := make([]byte, 0, len(id)*2)
	for _, c := range id {
		out = append(out, digits[c>>4], digits[c&0xf])
	}
	return string(out)
}

type gitEntry struct {
	mode, name string
	id         []byte
	isTree     bool
}

func (b *Bridge) tree(id []byte, path string) error {
	if b.has(id) {
		return nil
	}
	var entries []gitEntry
	token := ""
	for {
		res, err := b.be.ReadTree(b.ctx, &pb.ReadTreeRequest{ProjectId: b.project, TreeId: id, Path: path, PageToken: token})
		if err != nil {
			return err
		}
		for _, e := range res.Entries {
			sub := e.Name
			if path != "" {
				sub = path + "/" + e.Name
			}
			var ge gitEntry
			ge.name = e.Name
			switch v := e.Value.GetValue().(type) {
			case *pb.TreeValue_File:
				ge.mode, ge.id = "100644", v.File.Id
				if v.File.Executable {
					ge.mode = "100755"
				}
				if err := b.file(v.File.Id, sub); err != nil {
					return err
				}
			case *pb.TreeValue_SymlinkId:
				ge.mode, ge.id = "120000", v.SymlinkId
				if err := b.symlink(v.SymlinkId, sub); err != nil {
					return err
				}
			case *pb.TreeValue_TreeId:
				ge.mode, ge.id, ge.isTree = "40000", v.TreeId, true
				if err := b.tree(v.TreeId, sub); err != nil {
					return err
				}
			case *pb.TreeValue_GitSubmoduleId:
				ge.mode, ge.id = "160000", v.GitSubmoduleId
			default:
				return fmt.Errorf("tree %x: entry %q has a kind that is not written to Git", id[:6], e.Name)
			}
			if e.RawGitMode != nil {
				ge.mode = *e.RawGitMode
			}
			entries = append(entries, ge)
		}
		if token = res.NextPageToken; token == "" {
			break
		}
	}
	// Git orders tree entries by name, with a directory compared as if its
	// name ended in "/".
	key := func(e gitEntry) string {
		if e.isTree {
			return e.name + "/"
		}
		return e.name
	}
	sort.Slice(entries, func(i, j int) bool { return key(entries[i]) < key(entries[j]) })
	var w bytes.Buffer
	for _, e := range entries {
		fmt.Fprintf(&w, "%s %s\x00", e.mode, e.name)
		w.Write(e.id)
	}
	if sum := sha1.Sum(append([]byte(fmt.Sprintf("tree %d\x00", w.Len())), w.Bytes()...)); !bytes.Equal(sum[:], id) {
		return fmt.Errorf("tree %x rebuilt from its entries hashes to %x", id[:6], sum[:6])
	}
	if err := b.put("tree", id, &w); err != nil {
		return err
	}
	b.Stats.Trees++
	return nil
}

func (b *Bridge) file(id []byte, path string) error {
	if b.has(id) {
		return nil
	}
	stream, err := b.be.ReadFile(b.ctx, &pb.ReadFileRequest{ProjectId: b.project, FileId: id, Path: path})
	if err != nil {
		return err
	}
	pr, pw := io.Pipe()
	go func() {
		for {
			msg, err := stream.Recv()
			if err == io.EOF {
				pw.Close() //nolint:errcheck
				return
			}
			if err != nil {
				pw.CloseWithError(err) //nolint:errcheck
				return
			}
			if _, err := pw.Write(msg.Chunk); err != nil {
				return
			}
		}
	}()
	if err := b.put("blob", id, pr); err != nil {
		return err
	}
	b.Stats.Blobs++
	return nil
}

func (b *Bridge) symlink(id []byte, path string) error {
	if b.has(id) {
		return nil
	}
	res, err := b.be.ReadSymlink(b.ctx, &pb.ReadSymlinkRequest{ProjectId: b.project, SymlinkId: id, Path: path})
	if err != nil {
		return err
	}
	if err := b.put("blob", id, strings.NewReader(res.Target)); err != nil {
		return err
	}
	b.Stats.Blobs++
	return nil
}
