package winhost

import (
	"errors"
	"slices"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/DonaldMurillo/gofastr-native/device/sharing"
)

var (
	errClipboardInvalid = errors.New("The clipboard contains invalid text.")
	errClipboardTooLong = errors.New("Clipboard text exceeds 64 KiB.")
)

func decodeClipboardText(data []uint16) (string, error) {
	end := slices.Index(data, 0)
	if end == -1 {
		if len(data) > sharing.MaxTextBytes {
			return "", errClipboardTooLong
		}
		return "", errClipboardInvalid
	}
	text := make([]byte, 0, end)
	for i := 0; i < end; i++ {
		r := rune(data[i])
		if utf16.IsSurrogate(r) {
			if i+1 == end {
				return "", errClipboardInvalid
			}
			i++
			r = utf16.DecodeRune(r, rune(data[i]))
			if r == utf8.RuneError {
				return "", errClipboardInvalid
			}
		}
		text = utf8.AppendRune(text, r)
		if len(text) > sharing.MaxTextBytes {
			return "", errClipboardTooLong
		}
	}
	return string(text), nil
}
