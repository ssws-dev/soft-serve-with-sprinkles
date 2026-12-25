package utils

import (
	"path"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

// nameGen draws repository names the way an attacker would type them: built
// from the pieces that have caused trouble (dot segments, ".git" suffixes,
// empty segments, case and Unicode variants) plus arbitrary text.
func nameGen() *rapid.Generator[string] {
	piece := rapid.OneOf(
		rapid.SampledFrom([]string{
			"", ".", "..", "...", ".git", "..git", "...git", ".GIT", ".git.git",
			"a", "b", "team", "Team", "TEAM", "téam", "te\u0301am", "a.git", "a.git.git",
			"a b", "a\\b", "a%2fb", "\x00", "-", "_", "a.b",
		}),
		rapid.StringMatching(`[a-zA-Z0-9._-]{1,8}`),
		rapid.String(),
	)
	return rapid.Custom(func(t *rapid.T) string {
		return strings.Join(rapid.SliceOfN(piece, 0, 6).Draw(t, "pieces"), "/")
	})
}

// checkCanonical lists what must hold for any name SanitizeRepo returns.
func checkCanonical(t interface{ Fatalf(string, ...any) }, in, out string) {
	if again := SanitizeRepo(out); again != out {
		t.Fatalf("SanitizeRepo is not idempotent: %q -> %q -> %q", in, out, again)
	}
	if out == "" {
		return
	}
	if strings.HasPrefix(out, "/") || strings.HasSuffix(out, "/") || strings.Contains(out, "//") {
		t.Fatalf("SanitizeRepo(%q) = %q has a stray slash", in, out)
	}
	if path.Clean(out) != out {
		t.Fatalf("SanitizeRepo(%q) = %q is not a clean path", in, out)
	}
	segs := strings.Split(out, "/")
	for _, seg := range segs {
		if seg == "." || seg == ".." {
			t.Fatalf("SanitizeRepo(%q) = %q keeps a dot segment", in, out)
		}
	}
	if strings.HasSuffix(segs[len(segs)-1], ".git") {
		t.Fatalf("SanitizeRepo(%q) = %q still ends in .git", in, out)
	}
}

// checkValid lists what ValidateRepo promises about a name it accepts.
func checkValid(t interface{ Fatalf(string, ...any) }, name string) {
	if SanitizeRepo(name) != name {
		t.Fatalf("ValidateRepo accepted %q, which sanitizes to %q", name, SanitizeRepo(name))
	}
	for _, seg := range strings.Split(name, "/") {
		if seg == "" || seg == "." || seg == ".." {
			t.Fatalf("ValidateRepo accepted %q with segment %q", name, seg)
		}
		// Every repository lives in "<name>.git", so a ".git" segment would
		// put one repository inside another's directory.
		if strings.HasSuffix(strings.ToLower(seg), ".git") {
			t.Fatalf("ValidateRepo accepted %q with a .git segment", name)
		}
	}
	if strings.ContainsAny(name, "\\\x00 %") {
		t.Fatalf("ValidateRepo accepted %q with an unsafe character", name)
	}
}

func TestSanitizeRepoProperties(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		in := nameGen().Draw(t, "name")
		out := SanitizeRepo(in)
		checkCanonical(t, in, out)
		if ValidateRepo(in) == nil {
			checkValid(t, in)
		}
		// Whatever comes out is either unusable or a valid name; nothing in
		// between reaches the filesystem.
		if out != "" && ValidateRepo(out) == nil {
			checkValid(t, out)
		}
	})
}

// TestValidReposNeverNest: for two different valid names, neither
// repository directory ("<name>.git") is the other or lies inside it.
func TestValidReposNeverNest(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		a, b := nameGen().Draw(t, "a"), nameGen().Draw(t, "b")
		// Bias towards related names: nesting needs a shared prefix.
		if rapid.Bool().Draw(t, "related") {
			b = a + "/" + b
		}
		if ValidateRepo(a) != nil || ValidateRepo(b) != nil || a == b {
			return
		}
		da, db := a+".git", b+".git"
		if da == db || strings.HasPrefix(db, da+"/") || strings.HasPrefix(da, db+"/") {
			t.Fatalf("repositories %q and %q share a directory: %q, %q", a, b, da, db)
		}
	})
}

func FuzzSanitizeRepo(f *testing.F) {
	for _, s := range []string{"", "a", "a.git", "a.git.git", "..git", "a/..git", "a/x/...git", "../a", "a//b", "/a/", "a/.git/b", "A.GIT"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, in string) {
		out := SanitizeRepo(in)
		checkCanonical(t, in, out)
		if ValidateRepo(in) == nil {
			checkValid(t, in)
		}
	})
}
