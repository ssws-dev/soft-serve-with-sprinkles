package config

import (
	"strings"
	"testing"

	"github.com/charmbracelet/soft-serve/pkg/utils"
	"pgregory.net/rapid"
)

// TestTenantAllowsJudgesTheCanonicalName: a tenant allows a name exactly
// when the repository that name resolves to is inside its prefix. Judging
// the spelling instead let "team/.git/x" pass a "team/" check and resolve
// to the repository "team".
func TestTenantAllowsJudgesTheCanonicalName(t *testing.T) {
	piece := rapid.SampledFrom([]string{
		"team", "teammate", "TEAM", "other", "x", "", ".", "..", ".git", "..git", "...git", "team.git", "x.git",
	})
	rapid.Check(t, func(t *rapid.T) {
		tenant := &TenantConfig{Prefix: rapid.SampledFrom([]string{"team/", "team/sub/", "other/"}).Draw(t, "prefix")}
		name := strings.Join(rapid.SliceOfN(piece, 0, 6).Draw(t, "pieces"), "/")
		canonical := utils.SanitizeRepo(name)

		got := tenant.Allows(name)
		if want := strings.HasPrefix(canonical, tenant.Prefix); got != want {
			t.Fatalf("prefix %q: Allows(%q) = %v, but it resolves to %q", tenant.Prefix, name, got, canonical)
		}
		if got != tenant.Allows(canonical) {
			t.Fatalf("prefix %q: Allows(%q) and Allows(%q) disagree", tenant.Prefix, name, canonical)
		}
		// The prefix itself, without its slash, is never inside the prefix.
		if tenant.Allows(strings.TrimSuffix(tenant.Prefix, "/")) {
			t.Fatalf("prefix %q allows its own bare name", tenant.Prefix)
		}
	})
	var none *TenantConfig
	if !none.Allows("anything") {
		t.Fatal("the bare instance must allow every repository")
	}
}
