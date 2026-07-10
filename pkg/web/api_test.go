package web

import (
	"testing"

	"github.com/charmbracelet/soft-serve/pkg/db/models"
)

func TestOverallState(t *testing.T) {
	mk := func(states ...string) []models.CommitStatus {
		out := make([]models.CommitStatus, len(states))
		for i, s := range states {
			out[i] = models.CommitStatus{State: s}
		}
		return out
	}
	cases := []struct {
		name string
		in   []models.CommitStatus
		want string
	}{
		{"empty", nil, ""},
		{"single success", mk("success"), "success"},
		{"single pending", mk("pending"), "pending"},
		{"pending beats success", mk("success", "pending"), "pending"},
		{"error beats pending", mk("pending", "error", "success"), "error"},
		{"failure beats everything", mk("success", "failure", "error", "pending"), "failure"},
		{"all success", mk("success", "success"), "success"},
	}
	for _, c := range cases {
		if got := models.OverallCommitState(c.in); got != c.want {
			t.Errorf("%s: OverallCommitState = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestCleanRel(t *testing.T) {
	cases := map[string]string{
		"":               "",
		"/":              "",
		".":              "",
		"src":            "src",
		"/src/":          "src",
		"src/main.go":    "src/main.go",
		"../etc/passwd":  "etc/passwd", // traversal neutralized
		"src/../../x":    "x",          // cannot escape root
		"a/b/../c":       "a/c",
		"  spaced.txt  ": "spaced.txt",
	}
	for in, want := range cases {
		if got := cleanRel(in); got != want {
			t.Errorf("cleanRel(%q) = %q, want %q", in, got, want)
		}
	}
}
