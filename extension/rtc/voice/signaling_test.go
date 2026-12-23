package voice

import "testing"

func TestDecodeSignal(t *testing.T) {
	for _, text := range []string{
		`{`,
		`null`,
		`{"type":"unknown","payload":{}}`,
		`{"type":"roster"}`,
		`{"type":"snapshot","payload":{"self":{}}}`,
		`{"type":"leave","payload":{}}`,
		`{"type":"signal","payload":{"type":"offer"}}`,
	} {
		if decodeSignal(text) != nil {
			t.Errorf("accepted invalid signaling message %s", text)
		}
	}
	for _, text := range []string{
		`{"type":"snapshot","payload":{"self":{"id":"p-ada"},"peers":[]}}`,
		`{"type":"roster","payload":{"peers":[]}}`,
		`{"type":"leave","payload":{"id":"p-ada"}}`,
	} {
		if decodeSignal(text) == nil {
			t.Errorf("rejected valid signaling message %s", text)
		}
	}
}
