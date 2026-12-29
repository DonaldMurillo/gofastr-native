package rtc

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"strings"
	"time"

	"github.com/DonaldMurillo/gofastr-native/behavior"
	"github.com/DonaldMurillo/gofastr-native/internal/actionorigin"
)

// joinTokenLife is the time a stage has to appear after the person's tap.
const joinTokenLife = 2 * time.Minute

// joinKey is new in each process, so a route the system restores after a
// restart cannot join by itself.
var joinKey = func() (key [32]byte) {
	_, _ = rand.Read(key[:]) // never fails
	return key
}()

// NewJoinToken lets the stage of the call with this Session.ID join once
// without a tap. Call it in the action handler of the button the person used to
// start, answer or join the call, never in a Screen function: Go renders a
// screen again before each of its actions. Pass the token as Session.JoinToken
// each time you render the call. Call synchronously. If the renderer action
// cannot be identified uniquely, the empty token leaves Join to the person.
//
// The token works for two minutes, in this process, and once on a device. The
// stage uses it up when it first sees it, also when it can't join then because
// the app is in the background.
func NewJoinToken(sessionID string) string {
	id := actionorigin.Current()
	if !behavior.SafeToken(id) || len(id) > 63 || strings.Contains(id, ".") {
		return ""
	}
	return id + "." + newJoinToken(id+"."+sessionID, time.Now())
}

func newJoinToken(sessionID string, now time.Time) string {
	token := make([]byte, 16, 16+sha256.Size)
	binary.BigEndian.PutUint64(token, uint64(now.UnixNano()))
	_, _ = rand.Read(token[8:])
	return base64.RawURLEncoding.EncodeToString(append(token, joinTokenSum(token, sessionID)...))
}

func joinTokenValid(token, sessionID string, now time.Time) bool {
	id, token, ok := strings.Cut(token, ".")
	if !ok || id == "" {
		return false
	}
	sessionID = id + "." + sessionID
	raw, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(raw) != 16+sha256.Size || !hmac.Equal(raw[16:], joinTokenSum(raw[:16], sessionID)) {
		return false
	}
	age := now.Sub(time.Unix(0, int64(binary.BigEndian.Uint64(raw))))
	return age >= 0 && age < joinTokenLife
}

func joinTokenSum(head []byte, sessionID string) []byte {
	sum := hmac.New(sha256.New, joinKey[:])
	sum.Write(head)
	sum.Write([]byte(sessionID))
	return sum.Sum(nil)
}
