// Package uitext holds the bounded-text predicates shared by the
// device-service validation boundaries.
package uitext

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// Plain reports whether value is valid UTF-8, at most maximum bytes long,
// and free of control characters.
func Plain(value string, maximum int) bool {
	return utf8.ValidString(value) && len(value) <= maximum && !strings.ContainsFunc(value, unicode.IsControl)
}

// Multiline is Plain but permits tabs and newlines.
func Multiline(value string, maximum int) bool {
	return utf8.ValidString(value) && len(value) <= maximum && !strings.ContainsFunc(value, func(r rune) bool {
		return unicode.IsControl(r) && r != '\n' && r != '\t'
	})
}

// NoNUL reports whether value is valid UTF-8, at most maximum bytes long,
// and free of NUL bytes; other control characters such as newlines pass.
func NoNUL(value string, maximum int) bool {
	return utf8.ValidString(value) && len(value) <= maximum && !strings.ContainsRune(value, '\x00')
}

// Token reports whether value is at most maximum bytes long and uses only
// letters, digits or . _ : - so it is safe to log and compare.
func Token(value string, maximum int) bool {
	return len(value) <= maximum && !strings.ContainsFunc(value, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("._:-", r))
	})
}

// FitInput returns text as a text input holds it after the person types or
// pastes it. A line break ("\r\n", "\r" or "\n") becomes "\n" in a
// multiline field and a space otherwise; a tab stays in a multiline field
// and becomes a space otherwise; other control characters and invalid UTF-8
// are dropped. The result stops before the rune that would pass maxRunes
// runes (when maxRunes >= 0) or maxBytes bytes. Plain and Multiline accept
// every result that fits their maximum. The UIKit, Android, WebView and
// desktop renderers apply the same rules.
func FitInput(text string, multiline bool, maxRunes, maxBytes int) string {
	var out strings.Builder
	count := 0
	for i := 0; i < len(text); {
		r, size := utf8.DecodeRuneInString(text[i:])
		i += size
		switch {
		case r == utf8.RuneError && size == 1:
			continue
		case r == '\r' && i < len(text) && text[i] == '\n':
			// The "\n" that follows stands for the pair.
			continue
		case r == '\r' || r == '\n':
			r = ' '
			if multiline {
				r = '\n'
			}
		case r == '\t':
			if !multiline {
				r = ' '
			}
		case unicode.IsControl(r):
			continue
		}
		if maxRunes >= 0 && count >= maxRunes || out.Len()+utf8.RuneLen(r) > maxBytes {
			break
		}
		out.WriteRune(r)
		count++
	}
	return out.String()
}
