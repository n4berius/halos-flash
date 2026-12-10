package main

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
)

// clean keeps text that is safe to draw on root's terminal. Much of it comes from the halogen
// user's side, where a control character could move the cursor, set the clipboard or change the
// title. Tabs become spaces; only graphic characters and the space stay.
func clean(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for len(s) > 0 {
		r, n := utf8.DecodeRuneInString(s)
		s = s[n:]
		switch {
		case r == utf8.RuneError && n <= 1:
		case r == '\t' || r == ' ':
			b.WriteByte(' ')
		case unicode.IsGraphic(r) && !unicode.Is(unicode.Cf, r):
			b.WriteRune(r)
		}
	}
	return b.String()
}

// cut shortens s to at most n terminal cells, ending with "…" when it was cut.
func cut(s string, n int) string {
	if n <= 0 {
		return ""
	}
	return ansi.Truncate(s, n, "…")
}
