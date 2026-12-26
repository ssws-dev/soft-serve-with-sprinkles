package cmd

import (
	"bytes"
	"regexp"
	"testing"

	"pgregory.net/rapid"
)

func safe(chunks ...string) string {
	var b bytes.Buffer
	t := &termSafe{w: &b}
	for _, c := range chunks {
		t.Write([]byte(c)) //nolint:errcheck,gosec
	}
	return b.String()
}

func TestTermSafe(t *testing.T) {
	for name, c := range map[string]struct{ in, want string }{
		"plain text":               {"build ok\n\tdone ✓ héllo\n", "build ok\n\tdone ✓ héllo\n"},
		"colour kept":              {"\x1b[31mred\x1b[0m \x1b[1;32mgreen\x1b[m", "\x1b[31mred\x1b[0m \x1b[1;32mgreen\x1b[m"},
		"cursor movement":          {"a\x1b[2Jb\x1b[1;1Hc\x1b[2Ad", "abcd"},
		"window title (OSC)":       {"a\x1b]0;pwned\x07b", "a]0;pwnedb"},
		"carriage return, bell":    {"good\rEVIL\x07\x08\x00", "goodEVIL"},
		"private mode":             {"a\x1b[?1049hb", "ab"},
		"bare escape":              {"a\x1bcb", "acb"},
		"escape at the end":        {"a\x1b", "a"},
		"C1 CSI as UTF-8":          {"a\u009b2Jb", "a2Jb"},
		"0xC2 in real text":        {"a\u00a9b", "a\u00a9b"},
		"overlong colour":          {"a\x1b[" + string(bytes.Repeat([]byte("1;"), 40)) + "mb", "ab"},
		"newline inside escape":    {"a\x1b[3\nb", "a\nb"},
		"colour with intermediate": {"a\x1b[3 mb", "ab"},
		"escape inside escape":     {"\x1b[3\x1b[31mx", "\x1b[31mx"},
	} {
		if got := safe(c.in); got != c.want {
			t.Errorf("%s: %q -> %q, want %q", name, c.in, got, c.want)
		}
	}
}

// Whatever goes in, and however it is cut into writes, what comes out is
// the same, and holds no control character except newline, tab, and an
// escape that begins a colour change.
func TestTermSafeProperties(t *testing.T) {
	alphabet := []byte("ab1;m[]?J\n\t\r\x1b\x07\x00\x7f\xc2\x9b\x80\xa9\xe2\x9c\x93")
	sgr := regexp.MustCompile(`\x1b\[[0-9;]*m`)
	rapid.Check(t, func(t *rapid.T) {
		in := rapid.SliceOf(rapid.SampledFrom(alphabet)).Draw(t, "in")
		whole := safe(string(in))

		cut := rapid.IntRange(0, len(in)).Draw(t, "cut")
		cut2 := rapid.IntRange(cut, len(in)).Draw(t, "cut2")
		if parts := safe(string(in[:cut]), string(in[cut:cut2]), string(in[cut2:])); parts != whole {
			t.Fatalf("split writes differ: %q vs %q", parts, whole)
		}

		rest := sgr.ReplaceAllString(whole, "")
		for i := 0; i < len(rest); i++ {
			b := rest[i]
			if (b < 0x20 && b != '\n' && b != '\t') || b == 0x7f {
				t.Fatalf("control byte %#x survived: %q -> %q", b, in, whole)
			}
			if b == 0xc2 && i+1 < len(rest) && rest[i+1] >= 0x80 && rest[i+1] <= 0x9f {
				t.Fatalf("C1 control survived: %q -> %q", in, whole)
			}
		}
	})
}
