package uni

// prop packs the properties of a code point. The layout matches
// internal/gen.
type prop uint16

type span struct {
	lo, hi rune
	p      prop
}

const (
	gcbOther = iota
	gcbCR
	gcbLF
	gcbControl
	gcbExtend
	gcbZWJ
	gcbRegional
	gcbPrepend
	gcbSpacingMark
	gcbL
	gcbV
	gcbT
	gcbLV
	gcbLVT
)

const (
	incbNone = iota
	incbLinker
	incbConsonant
	incbExtend
)

const (
	propExtPict = 1 << 4
	propEmoji   = 1 << 9
	defaultProp = prop(1 << 7) // Other, width 1
)

func (p prop) gcb() int      { return int(p & 0x0f) }
func (p prop) extPict() bool { return p&propExtPict != 0 }
func (p prop) incb() int     { return int(p>>5) & 3 }
func (p prop) width() int    { return int(p>>7) & 3 }
func (p prop) isEmoji() bool { return p&propEmoji != 0 }
func (p prop) isControl() bool {
	g := p.gcb()
	return g == gcbControl || g == gcbCR || g == gcbLF
}

const propBlockCount = 0x110000 >> 8

// asciiProps covers U+0000..U+007F in a single load; stage1/stage2 cover all
// remaining Unicode scalar values in two loads without binary search.
var (
	asciiProps [128]prop
	stage1     [propBlockCount]uint16
	stage2     [][256]prop
)

func init() {
	var defBlock [256]prop
	for i := range defBlock {
		defBlock[i] = defaultProp
	}
	stage2 = make([][256]prop, 1, 256)
	stage2[0] = defBlock
	seen := make(map[[256]prop]uint16, 256)
	seen[defBlock] = 0

	var block [256]prop
	curBlock := -1
	flush := func() {
		if curBlock < 0 {
			return
		}
		idx, ok := seen[block]
		if !ok {
			idx = uint16(len(stage2))
			stage2 = append(stage2, block)
			seen[block] = idx
		}
		stage1[curBlock] = idx
	}

	for _, s := range table {
		lo, hi := int(s.lo), int(s.hi)
		if lo < 0 {
			lo = 0
		}
		if hi > 0x10FFFF {
			hi = 0x10FFFF
		}
		for b := lo >> 8; b <= hi>>8; b++ {
			if b != curBlock {
				flush()
				block = defBlock
				curBlock = b
			}
			start := max(lo, b<<8) & 0xFF
			end := min(hi, (b<<8)|0xFF) & 0xFF
			for i := start; i <= end; i++ {
				block[i] = s.p
			}
		}
	}
	flush()

	copy(asciiProps[:], stage2[stage1[0]][:128])
}

func lookup(r rune) prop {
	if uint32(r) < 128 {
		return asciiProps[r]
	}
	if uint32(r) <= 0x10FFFF {
		return stage2[stage1[uint32(r)>>8]][uint32(r)&0xFF]
	}
	return defaultProp
}
