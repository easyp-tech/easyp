package printer

import (
	"bytes"
	"strings"
)

// writer emits text the way protocompile's dom renderer does for a layout
// that never breaks on width: whitespace is buffered, consecutive spaces and
// consecutive line breaks merge to the larger count, a line break discards
// pending spaces, and indentation is written only before text that follows
// a line break, so blank lines carry no indentation.
type writer struct {
	out              []byte
	spaces, newlines int
	level            int
	// breaks counts line break requests and texts containing a line break;
	// a group that printed one is broken, like dom's layoutFlat.
	breaks int
}

func (w *writer) space() { w.spaces = max(w.spaces, 1) }

func (w *writer) newline(n int) {
	w.newlines = max(w.newlines, n)
	w.breaks++
}

// text writes s after the pending whitespace. Like dom.Text, empty text is
// no tag at all and leaves the whitespace pending.
func (w *writer) text(s []byte) {
	if len(s) == 0 {
		return
	}
	if bytes.IndexByte(s, '\n') >= 0 {
		w.breaks++
	}
	w.flush()
	w.out = append(w.out, s...)
}

func (w *writer) textString(s string) {
	if strings.IndexByte(s, '\n') >= 0 {
		w.breaks++
	}
	w.flush()
	w.out = append(w.out, s...)
}

// flush writes the pending whitespace before the next text.
func (w *writer) flush() {
	if w.newlines > 0 {
		for range w.newlines {
			w.out = append(w.out, '\n')
		}
		for range w.level {
			w.out = append(w.out, indentUnit...)
		}
		w.newlines, w.spaces = 0, 0
	}
	for range w.spaces {
		w.out = append(w.out, ' ')
	}
	w.spaces = 0
}
