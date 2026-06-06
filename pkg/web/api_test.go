package web

import "testing"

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
