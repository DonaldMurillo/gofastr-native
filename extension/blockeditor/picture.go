package blockeditor

import "strings"

// Bounds of a picture block. A picture over one of them stays a paragraph, so
// an editor shows its Markdown as text.
const (
	// MaxPictureAddressBytes bounds the address of a picture.
	MaxPictureAddressBytes = 2048
	// MaxPictureAltBytes bounds the alt text of a picture.
	MaxPictureAltBytes = 1024
	// MaxPictureTitleBytes bounds the title of a picture.
	MaxPictureTitleBytes = 1024
)

// Picture is the parsed form of a picture block's Markdown, with the
// backslash escapes of Markdown removed.
type Picture struct {
	// Alt is the text screen readers get, and what shows when the picture
	// cannot be loaded.
	Alt string
	// Address is what the Markdown names as the picture. A PictureLoader gets
	// it unchanged.
	Address string
	// Title is the optional quoted text after the address.
	Title string
}

// ParsePicture reads the Markdown of a picture that stands alone:
// ![alt](address) or ![alt](address "title"). The alt text may hold escaped
// or paired brackets, the address may stand in angle brackets, and the title
// may use double quotes, single quotes or parentheses. It reports false for
// any other text, for an empty address and for a picture over
// MaxPictureAddressBytes, MaxPictureAltBytes or MaxPictureTitleBytes.
func ParsePicture(text string) (Picture, bool) {
	t := trimBlank(text)
	if !strings.HasPrefix(t, "![") {
		return Picture{}, false
	}
	i, depth := 2, 0
	for ; i < len(t); i++ {
		c := t[i]
		if c == '\\' {
			i++
		} else if c == '[' {
			depth++
		} else if c == ']' {
			if depth == 0 {
				break
			}
			depth--
		} else if c < 0x20 && c != '\t' {
			return Picture{}, false
		}
	}
	if i+1 >= len(t) || t[i+1] != '(' {
		return Picture{}, false
	}
	alt := t[2:i]
	i = skipBlank(t, i+2)
	var address string
	if i < len(t) && t[i] == '<' {
		start := i + 1
		for i = start; i < len(t) && t[i] != '>'; i++ {
			if t[i] == '\\' {
				i++
			} else if t[i] == '<' || t[i] < 0x20 {
				return Picture{}, false
			}
		}
		if i >= len(t) {
			return Picture{}, false
		}
		address = t[start:i]
		i++
	} else {
		start, depth := i, 0
	scan:
		for ; i < len(t); i++ {
			switch c := t[i]; {
			case c == '\\':
				i++
			case c == '(':
				depth++
			case c == ')':
				if depth == 0 {
					break scan
				}
				depth--
			case c == ' ' || c == '\t':
				break scan
			case c < 0x20:
				return Picture{}, false
			}
		}
		address = t[start:min(i, len(t))]
		if depth != 0 {
			return Picture{}, false
		}
	}
	afterAddress := i
	i = skipBlank(t, i)
	var title string
	if i < len(t) && (t[i] == '"' || t[i] == '\'' || t[i] == '(') {
		if i == afterAddress {
			return Picture{}, false
		}
		open, end := t[i], t[i]
		if open == '(' {
			end = ')'
		}
		start := i + 1
		for i = start; i < len(t) && t[i] != end; i++ {
			if t[i] == '\\' {
				i++
			} else if (open == '(' && t[i] == '(') || (t[i] < 0x20 && t[i] != '\t') {
				return Picture{}, false
			}
		}
		if i >= len(t) {
			return Picture{}, false
		}
		title = t[start:i]
		i = skipBlank(t, i+1)
	}
	if i != len(t)-1 || t[i] != ')' {
		return Picture{}, false
	}
	p := Picture{Alt: unescapeMarkdown(alt), Address: unescapeMarkdown(address), Title: unescapeMarkdown(title)}
	if p.Address == "" || len(p.Address) > MaxPictureAddressBytes || len(p.Alt) > MaxPictureAltBytes || len(p.Title) > MaxPictureTitleBytes {
		return Picture{}, false
	}
	return p, true
}

// RenderPicture writes a picture in its clean form. An address with a space, a
// parenthesis or an angle bracket stands in angle brackets, and a title stands
// in double quotes. Line breaks and other control characters become spaces.
func RenderPicture(p Picture) string {
	var b strings.Builder
	b.WriteString("![")
	writeEscaped(&b, p.Alt, `\[]`)
	b.WriteString("](")
	if p.Address == "" || strings.ContainsAny(p.Address, " \t()<>\r\n") {
		b.WriteByte('<')
		writeEscaped(&b, p.Address, `\<>`)
		b.WriteByte('>')
	} else {
		writeEscaped(&b, p.Address, `\`)
	}
	if p.Title != "" {
		b.WriteString(` "`)
		writeEscaped(&b, p.Title, `\"`)
		b.WriteByte('"')
	}
	b.WriteByte(')')
	return b.String()
}

func skipBlank(s string, i int) int {
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	return i
}

// unescapeMarkdown drops the backslash in front of ASCII punctuation.
func unescapeMarkdown(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) && isASCIIPunct(s[i+1]) {
			i++
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func isASCIIPunct(c byte) bool {
	return (c >= '!' && c <= '/') || (c >= ':' && c <= '@') || (c >= '[' && c <= '`') || (c >= '{' && c <= '~')
}

// writeEscaped writes s with a backslash in front of every character of
// special, and a space for every control character.
func writeEscaped(b *strings.Builder, s, special string) {
	for i := range len(s) {
		c := s[i]
		if c < 0x20 || c == 0x7f {
			c = ' '
		}
		if strings.IndexByte(special, c) >= 0 {
			b.WriteByte('\\')
		}
		b.WriteByte(c)
	}
}
