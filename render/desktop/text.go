package desktop

import (
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/go-text/typesetting/segmenter"
)

const textLineHeight = 22

type textBuffer struct {
	value        string
	stops, lines []int
	// soft marks a line that starts where a long line wrapped, rather
	// than after a newline. Only a text area's lines wrap.
	soft      []bool
	multiline bool
	wrapWidth int // the width lines were wrapped to; 0 when not wrapped
	wrapFace  any // the face lines were measured in
	wrapBold  []textRun
	// scrollAt is where the top line in view began before the lines
	// were counted again, so wrapping keeps that text at the top.
	scrollAt            int
	cursor, anchor      int
	scrollX, scrollLine int
	// goalX is the caret's x, in logical pixels from the line's start,
	// that Up and Down aim for while keepGoal is set: moving through a
	// short line does not lose it.
	goalX    float64
	keepGoal bool
}

func cleanInput(value string, multiline bool) string {
	value = strings.ReplaceAll(value, "\r\n", "\n")
	value = strings.ReplaceAll(value, "\r", "\n")
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			if multiline {
				return r
			}
			return ' '
		}
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, value)
}

func (b *textBuffer) sync(value string, multiline bool) {
	if b.stops != nil && b.value == value {
		return
	}
	value = cleanInput(value, multiline)
	b.multiline = multiline
	if b.stops == nil {
		b.cursor, b.anchor = len(value), len(value)
	}
	b.index(value)
}

func (b *textBuffer) index(value string) {
	if b.multiline && b.scrollLine < len(b.lines) {
		b.scrollAt = b.lines[b.scrollLine]
	}
	b.value = value
	b.stops = append(b.stops[:0], 0)
	b.lines = append(b.lines[:0], 0)
	if value != "" {
		var seg segmenter.Segmenter
		_ = seg.InitWithString(value)
		iter := seg.GraphemeIterator()
		offset := 0
		for iter.Next() {
			for _, r := range iter.Grapheme().Text {
				offset += utf8.RuneLen(r)
				if r == '\n' {
					b.lines = append(b.lines, offset)
				}
			}
			b.stops = append(b.stops, offset)
		}
	}
	b.soft = slices.Grow(b.soft[:0], len(b.lines))[:len(b.lines)]
	clear(b.soft)
	b.wrapWidth, b.wrapFace = 0, nil
	b.cursor, b.anchor = b.boundary(b.cursor), b.boundary(b.anchor)
	// A text area keeps its scroll until wrap counts its lines.
	if !b.multiline {
		b.scrollLine = min(b.scrollLine, len(b.lines)-1)
	}
}

// wrap breaks each line wider than width into lines that fit, measured by
// measure, after the last space that fits or, in a word wider than the
// line, between characters. It does nothing when the value, width, face and
// style ranges are those it last wrapped for.
func (b *textBuffer) wrap(width int, face any, bold []textRun, measure func(start, end int) float64) {
	if width <= 0 || (b.wrapWidth == width && b.wrapFace == face && slices.Equal(b.wrapBold, bold)) {
		return
	}
	if b.wrapWidth != 0 && b.scrollLine < len(b.lines) {
		b.scrollAt = b.lines[b.scrollLine]
	}
	hard := b.lines[:0:0]
	for i, start := range b.lines {
		if !b.soft[i] {
			hard = append(hard, start)
		}
	}
	b.lines, b.soft = b.lines[:0], b.soft[:0]
	for i, lo := range hard {
		hi := len(b.value)
		if i+1 < len(hard) {
			hi = hard[i+1] - 1
		}
		b.lines, b.soft = append(b.lines, lo), append(b.soft, false)
		fits := func(stop int) bool { return measure(lo, b.stops[stop]) <= float64(width) }
		for lo < hi {
			// The stops after lo up to hi: the last one that fits ends the
			// line. Probing 1, 2, 4… stops ahead, then searching between
			// the last that fit and the first that did not, measures at
			// most about twice the line, never the rest of a long line.
			first, _ := slices.BinarySearch(b.stops, lo+1)
			last, _ := slices.BinarySearch(b.stops, hi)
			good, bad := first-1, last+1
			for n := 1; ; n *= 2 {
				probe := min(first+n-1, last)
				if !fits(probe) {
					bad = probe
					break
				}
				good = probe
				if probe == last {
					break
				}
			}
			if good == last {
				break // the rest of the line fits
			}
			fit := good + 1 + sort.Search(bad-good-1, func(n int) bool { return !fits(good + 1 + n) }) - 1
			// A character wider than the line still takes one.
			fit = max(fit, first)
			end := b.stops[fit]
			for j := fit; j >= first; j-- {
				if c := b.value[b.stops[j]-1]; c == ' ' || c == '\t' {
					end = b.stops[j]
					break
				}
			}
			lo = end
			b.lines, b.soft = append(b.lines, lo), append(b.soft, true)
		}
	}
	b.wrapWidth, b.wrapFace, b.wrapBold = width, face, bold
	b.cursor, b.anchor = b.boundary(b.cursor), b.boundary(b.anchor)
	b.scrollLine = max(0, b.line(b.boundary(b.scrollAt)))
}

func (b *textBuffer) boundary(pos int) int {
	index, exact := slices.BinarySearch(b.stops, max(0, min(pos, len(b.value))))
	if !exact {
		index--
	}
	return b.stops[index]
}

func (b *textBuffer) step(pos, delta int) int {
	index, _ := slices.BinarySearch(b.stops, pos)
	return b.stops[max(0, min(len(b.stops)-1, index+delta))]
}

func (b *textBuffer) selection() (int, int) {
	return min(b.anchor, b.cursor), max(b.anchor, b.cursor)
}

func (b *textBuffer) move(pos int, extend bool) {
	b.keepGoal = false
	b.cursor = b.boundary(pos)
	if !extend {
		b.anchor = b.cursor
	}
}

// selectAll selects the whole value, caret at its end. Like any move
// that is not Up or Down, it forgets the vertical goal.
func (b *textBuffer) selectAll() {
	b.keepGoal = false
	b.anchor, b.cursor = 0, len(b.value)
}

func (b *textBuffer) replace(start, end int, value string) bool {
	next := b.value[:start] + value + b.value[end:]
	b.keepGoal = false
	b.cursor = start + len(value)
	b.anchor = b.cursor
	if next == b.value {
		return false
	}
	b.index(next)
	// A combining character may join following text. Keep the caret past it.
	if b.cursor < start+len(value) {
		b.move(b.step(b.cursor, 1), false)
	}
	return true
}

func (b *textBuffer) line(pos int) int {
	i, ok := slices.BinarySearch(b.lines, pos)
	if !ok {
		i--
	}
	return i
}

// lineBounds is the text a line draws. A line that wraps ends where the
// next begins; one that ends in a newline ends before it.
func (b *textBuffer) lineBounds(line int) (int, int) {
	start, end := b.lines[line], len(b.value)
	if line+1 < len(b.lines) {
		end = b.lines[line+1]
		if !b.soft[line+1] {
			end--
		}
	}
	return start, end
}

// lineEnd is the last place the caret sits on a line. At a wrap that is
// before the line's last character, since the place after it is the start
// of the next line.
func (b *textBuffer) lineEnd(line int) int {
	_, end := b.lineBounds(line)
	if line+1 < len(b.lines) && b.soft[line+1] {
		end = b.step(end, -1)
	}
	return end
}
