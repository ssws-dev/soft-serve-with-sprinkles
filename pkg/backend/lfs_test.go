package backend

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"ssws.dev/soft/pkg/lfs"
	"ssws.dev/soft/pkg/proto"
	"ssws.dev/soft/pkg/storage"
)

// fakeLFSClient serves every object it is asked for and records the size of
// each batch request.
type fakeLFSClient struct {
	content map[string][]byte
	batches []int
}

func (c *fakeLFSClient) Download(_ context.Context, objects []lfs.Pointer, callback lfs.DownloadCallback) error {
	c.batches = append(c.batches, len(objects))
	for _, p := range objects {
		body, ok := c.content[p.Oid]
		if !ok {
			return fmt.Errorf("object %s was never committed", p.Oid)
		}
		if err := callback(p, io.NopCloser(bytes.NewReader(body)), nil); err != nil {
			return err
		}
	}
	return nil
}

func (c *fakeLFSClient) Upload(context.Context, []lfs.Pointer, lfs.UploadCallback) error {
	return fmt.Errorf("upload is not part of this test")
}

// commitPointers writes n LFS pointer files into the bare repository with
// git plumbing, so no hooks run, and returns the objects they point at.
func commitPointers(t *testing.T, gitDir string, n int) map[string][]byte {
	t.Helper()
	git := func(stdin string, args ...string) string {
		cmd := exec.Command("git", append([]string{"--git-dir", gitDir}, args...)...)
		cmd.Stdin = strings.NewReader(stdin)
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
			"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}

	content := make(map[string][]byte, n)
	var tree strings.Builder
	for i := 0; i < n; i++ {
		body := []byte(fmt.Sprintf("object number %d", i))
		sum := sha256.Sum256(body)
		oid := hex.EncodeToString(sum[:])
		content[oid] = body
		pointer := fmt.Sprintf("version https://git-lfs.github.com/spec/v1\noid sha256:%s\nsize %d\n", oid, len(body))
		blob := git(pointer, "hash-object", "-w", "--stdin")
		fmt.Fprintf(&tree, "100644 blob %s\tfile-%03d.bin\n", blob, i)
	}
	// A regular file, so even the n=0 repository has a commit to scan.
	fmt.Fprintf(&tree, "100644 blob %s\tREADME.md\n", git("hello\n", "hash-object", "-w", "--stdin"))
	commit := git("", "commit-tree", "-m", "pointers", git(tree.String(), "mktree"))
	git("", "update-ref", "refs/heads/main", commit)
	return content
}

// Every object a repository points at is stored, whatever the count is
// relative to the batch size. The scan used to fetch only full batches, so
// the last len%20 objects were silently skipped (charmbracelet/soft-serve#937).
func TestStoreRepoMissingLFSObjectsFetchesEveryObject(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not found")
	}
	for _, n := range []int{0, 1, lfsBatchSize - 1, lfsBatchSize, lfsBatchSize + 1, 2*lfsBatchSize + 5} {
		t.Run(strconv.Itoa(n), func(t *testing.T) {
			be, ctx := newPropBackend(t)
			owner, err := be.CreateUser(ctx, "owner", proto.UserOptions{})
			if err != nil {
				t.Fatalf("create user: %v", err)
			}
			ctx = proto.WithUserContext(ctx, owner)
			repo, err := be.CreateRepository(ctx, "lfs", owner, proto.RepositoryOptions{})
			if err != nil {
				t.Fatalf("create repo: %v", err)
			}
			r, err := repo.Open()
			if err != nil {
				t.Fatalf("open repo: %v", err)
			}
			client := &fakeLFSClient{content: commitPointers(t, r.Path, n)}
			strg := storage.NewLocalStorage(filepath.Join(be.cfg.DataPath, "lfs", strconv.FormatInt(repo.ID(), 10)))
			objectPath := func(oid string) string {
				return path.Join("objects", lfs.Pointer{Oid: oid}.RelativePath())
			}

			run := func() []int {
				t.Helper()
				client.batches = nil
				if err := StoreRepoMissingLFSObjects(ctx, repo, be.db, be.store, client); err != nil {
					t.Fatalf("StoreRepoMissingLFSObjects: %v", err)
				}
				for oid, body := range client.content {
					f, err := strg.Open(objectPath(oid))
					if err != nil {
						t.Fatalf("object %s is not in storage: %v", oid, err)
					}
					got, _ := io.ReadAll(f)
					f.Close() //nolint:errcheck
					if !bytes.Equal(got, body) {
						t.Fatalf("object %s holds %q, want %q", oid, got, body)
					}
					if obj, err := be.store.GetLFSObjectByOid(ctx, be.db, repo.ID(), oid); err != nil || obj.ID == 0 {
						t.Fatalf("object %s has no row: %v", oid, err)
					}
				}
				objs, err := be.store.GetLFSObjects(ctx, be.db, repo.ID())
				if err != nil {
					t.Fatalf("list objects: %v", err)
				}
				if len(objs) != n {
					t.Fatalf("%d rows, want %d", len(objs), n)
				}
				return client.batches
			}

			total := 0
			for _, size := range run() {
				if size < 1 || size > lfsBatchSize {
					t.Fatalf("batch of %d objects, want 1..%d", size, lfsBatchSize)
				}
				total += size
			}
			if total != n {
				t.Fatalf("fetched %d objects, want %d", total, n)
			}

			// A second run has nothing left to fetch.
			if again := run(); len(again) != 0 {
				t.Fatalf("second run fetched again: batches %v", again)
			}

			// An object whose file went missing is fetched again, alone, and
			// does not get a second row.
			if n > 0 {
				var lost string
				for oid := range client.content {
					lost = oid
					break
				}
				if err := strg.Delete(objectPath(lost)); err != nil {
					t.Fatalf("delete object: %v", err)
				}
				if again := run(); len(again) != 1 || again[0] != 1 {
					t.Fatalf("after losing one file, batches = %v, want [1]", again)
				}
			}
		})
	}
}
