package repo

import (
	"testing"

	"github.com/charmbracelet/soft-serve/pkg/ui/common"
)

func TestFileFinder(t *testing.T) {
	f := newFileFinder(common.Common{})
	files := []string{
		"pkg/web/api.go",
		"pkg/web/auth.go",
		"pkg/ui/pages/repo/files.go",
		"README.md",
	}
	f.setFiles(files)
	if len(f.matches) != len(files) {
		t.Fatalf("empty query: want %d matches, got %d", len(files), len(f.matches))
	}

	// Case-insensitive fuzzy match.
	f.input.SetValue("readme")
	f.refilter()
	if len(f.matches) == 0 || f.matches[0] != "README.md" {
		t.Fatalf("readme: want README.md first, got %v", f.matches)
	}
	if p, ok := f.selected(); !ok || p != "README.md" {
		t.Fatalf("selected = %q, %v", p, ok)
	}

	// Subsequence across path separators.
	f.input.SetValue("webapi")
	f.refilter()
	if len(f.matches) == 0 || f.matches[0] != "pkg/web/api.go" {
		t.Fatalf("webapi: want api.go first, got %v", f.matches)
	}

	// No matches clears the selection.
	f.input.SetValue("zzqqxx")
	f.refilter()
	if len(f.matches) != 0 {
		t.Fatalf("want 0 matches, got %v", f.matches)
	}
	if _, ok := f.selected(); ok {
		t.Fatal("want no selection when there are no matches")
	}
}
