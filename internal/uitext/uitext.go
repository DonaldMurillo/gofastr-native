// Package uitext holds the bounded-text predicates shared by the
// device-service validation boundaries.
package uitext

import (
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"
)

// LocalRoute checks the destination a widget or shortcut hands to a native host.
func LocalRoute(route string) bool {
	parsed, err := url.ParseRequestURI(route)
	if err != nil || !Plain(route, 2048) || strings.ContainsFunc(route, unicode.IsSpace) || !strings.HasPrefix(route, "/") || strings.HasPrefix(route, "//") || strings.ContainsAny(route, "#\\") || parsed.IsAbs() || parsed.Host != "" {
		return false
	}
	// A single decoded path must not introduce authority, backslashes, controls,
	// or traversal that changes the destination after native URL parsing.
	decoded, decodeErr := url.PathUnescape(route)
	if decodeErr != nil || strings.Contains(strings.ToLower(parsed.RawPath), "%2f") || strings.Contains(parsed.Path, "//") || strings.ContainsAny(parsed.Path, "\\?#") || !Plain(decoded, 2048) {
		return false
	}
	for _, part := range strings.Split(parsed.Path, "/") {
		if part == "." || part == ".." {
			return false
		}
	}
	return true
}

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
