package winhost

import (
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/DonaldMurillo/gofastr-native/device/sharing"
)

func TestDecodeClipboardText(t *testing.T) {
	for _, text := range []string{"", "café 🎵\r\n\t\ufffd", strings.Repeat("a", sharing.MaxTextBytes), strings.Repeat("🎵", sharing.MaxTextBytes/4)} {
		data := append(utf16.Encode([]rune(text)), 0, 0xffff)
		if got, err := decodeClipboardText(data); got != text || err != nil {
			t.Fatalf("clipboard of %d bytes decoded to %d bytes, %v", len(text), len(got), err)
		}
	}
	for _, test := range []struct {
		data []uint16
		err  error
	}{
		{[]uint16{'a'}, errClipboardInvalid},
		{[]uint16{0xdd1e, 0}, errClipboardInvalid},
		{[]uint16{0xd834, 'a', 0}, errClipboardInvalid},
		{append(utf16.Encode([]rune(strings.Repeat("é", sharing.MaxTextBytes/2+1))), 0), errClipboardTooLong},
		{utf16.Encode([]rune(strings.Repeat("a", sharing.MaxTextBytes+1))), errClipboardTooLong},
	} {
		if got, err := decodeClipboardText(test.data); got != "" || err != test.err {
			t.Fatalf("malformed clipboard of %d units returned %d bytes, %v", len(test.data), len(got), err)
		}
	}
}
