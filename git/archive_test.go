package git_test

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"io"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/soft-serve/git"
)

func TestWriteArchive(t *testing.T) {
	dir := t.TempDir()
	runGitAt(t, dir, "2026-01-01T10:00:00Z", "init", "-b", "main")
	mustWrite(t, filepath.Join(dir, "hello.txt"), "hi\n")
	runGitAt(t, dir, "2026-01-01T10:00:00Z", "add", ".")
	runGitAt(t, dir, "2026-01-01T10:00:00Z", "commit", "-m", "initial")

	repo, err := git.Open(dir)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	head, err := repo.ResolveRef("")
	if err != nil {
		t.Fatalf("resolve: %v", err)
	}

	t.Run("tar.gz", func(t *testing.T) {
		var buf bytes.Buffer
		if err := repo.WriteArchive(&buf, "tar.gz", head.ID); err != nil {
			t.Fatal(err)
		}
		gz, err := gzip.NewReader(&buf)
		if err != nil {
			t.Fatalf("not gzip: %v", err)
		}
		var names []string
		tr := tar.NewReader(gz)
		for {
			hdr, err := tr.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			names = append(names, hdr.Name)
		}
		if !contains(names, "hello.txt") {
			t.Errorf("tar entries %v missing hello.txt", names)
		}
	})

	t.Run("zip", func(t *testing.T) {
		var buf bytes.Buffer
		if err := repo.WriteArchive(&buf, "zip", head.ID); err != nil {
			t.Fatal(err)
		}
		zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
		if err != nil {
			t.Fatalf("not zip: %v", err)
		}
		var names []string
		for _, f := range zr.File {
			names = append(names, f.Name)
		}
		if !contains(names, "hello.txt") {
			t.Errorf("zip entries %v missing hello.txt", names)
		}
	})

	t.Run("bad format", func(t *testing.T) {
		var buf bytes.Buffer
		err := repo.WriteArchive(&buf, "rar", head.ID)
		if err == nil || !strings.Contains(err.Error(), "unsupported") {
			t.Fatalf("err = %v, want unsupported-format error", err)
		}
		if buf.Len() != 0 {
			t.Error("bad format should write nothing")
		}
	})
}

func contains(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}
