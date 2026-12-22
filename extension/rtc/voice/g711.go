package voice

import "math/bits"

const (
	ulawBias = 0x84
	ulawClip = 32635
)

func encodeULaw(s int16) byte {
	v, sign := int(s), 0
	if v < 0 {
		v, sign = -v, 0x80
	}
	v = min(v, ulawClip) + ulawBias
	exponent := bits.Len(uint(v)) - 8
	return ^byte(sign | exponent<<4 | v>>(exponent+3)&0x0F)
}

func decodeULaw(b byte) int16 {
	b = ^b
	v := (int(b&0x0F)<<3+ulawBias)<<(b>>4&7) - ulawBias
	if b&0x80 != 0 {
		v = -v
	}
	return int16(v)
}

func decodeALaw(b byte) int16 {
	b ^= 0x55
	exponent := int(b >> 4 & 7)
	v := int(b&0x0F)<<4 + 8
	if exponent > 0 {
		v = (v + 0x100) << (exponent - 1)
	}
	if b&0x80 == 0 {
		v = -v
	}
	return int16(v)
}
