package cmd

import "io"

// termSafe is a writer for text that someone else chose and this user's
// terminal will print, such as a CI log. It passes printable text, newlines,
// tabs and colour changes (SGR sequences), and drops every other control
// character and escape sequence: those can retitle a window, move the
// cursor over earlier output, or on some terminals do worse.
//
// It keeps its place between writes, so a sequence split across two writes
// is still recognised.
type termSafe struct {
	w     io.Writer
	esc   []byte // a control sequence in progress, starting with ESC
	inCSI bool   // past "ESC [", waiting for the sequence's final byte
	plain bool   // the sequence so far could still be a colour change
	c2    bool   // a 0xC2 byte is held back: it may start a C1 control
}

// maxSGR is the longest colour change passed through. A longer sequence
// is dropped like any other.
const maxSGR = 32

func (t *termSafe) Write(p []byte) (int, error) {
	out := make([]byte, 0, len(p)+2)
	for _, b := range p {
		if t.c2 {
			t.c2 = false
			// 0xC2 0x80..0x9F are the C1 controls (U+0080..U+009F) and
			// 0xC2 0xA0..0xBF are ordinary characters. The held byte goes
			// out only as part of one of those; alone it is not text, and
			// letting it through could pair it with a later byte.
			if b >= 0xa0 && b <= 0xbf {
				out = append(out, 0xc2, b)
				continue
			}
			if b >= 0x80 && b <= 0x9f {
				continue
			}
		}
		if t.inCSI {
			switch {
			case b >= 0x20 && b <= 0x3f:
				// Parameter and intermediate bytes. Only digits and ';'
				// belong in a colour change.
				if t.plain && (b == ';' || (b >= '0' && b <= '9')) && len(t.esc) < maxSGR {
					t.esc = append(t.esc, b)
				} else {
					t.plain = false
				}
				continue
			case b >= 0x40 && b <= 0x7e:
				// The final byte ends the sequence, kept only if it is
				// a colour change.
				if t.plain && b == 'm' {
					out = append(append(out, t.esc...), b)
				}
				t.inCSI, t.esc = false, t.esc[:0]
				continue
			}
			// Anything else cuts the sequence short; the byte is then
			// handled like any other.
			t.inCSI, t.esc = false, t.esc[:0]
		} else if len(t.esc) == 1 {
			t.esc = t.esc[:0]
			if b == '[' {
				t.inCSI, t.plain = true, true
				t.esc = append(t.esc, 0x1b, '[')
				continue
			}
			// ESC before anything but '[' is dropped on its own.
		}
		switch {
		case b == 0x1b:
			t.esc = append(t.esc[:0], b)
		case b == 0xc2:
			t.c2 = true
		case b == '\n' || b == '\t':
			out = append(out, b)
		case b < 0x20 || b == 0x7f:
		default:
			out = append(out, b)
		}
	}
	if _, err := t.w.Write(out); err != nil {
		return 0, err
	}
	return len(p), nil
}
