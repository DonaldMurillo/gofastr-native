// Package handoff describes requests to open a system composer or dialer.
package handoff

import (
	"errors"
	"regexp"
	"strings"

	"github.com/DonaldMurillo/gofastr-native/internal/uitext"
)

type Operation string

const (
	Mail Operation = "mail"
	SMS  Operation = "sms"
	Dial Operation = "dial"

	MaxRecipientBytes = 254
	MaxSubjectBytes   = 256
	MaxBodyBytes      = 4096
)

// Request opens a composer or dialer for user review. Completion confirms the
// OS accepted the launch. It carries no information about sending or calling.
//
// Mail accepts one optional mailbox, a subject, and a body. SMS accepts an
// optional number and body. Dial requires a number. Numbers contain up to 15
// ASCII digits and may start with +.
type Request struct {
	Operation Operation `json:"operation"`
	Recipient string    `json:"recipient,omitempty"`
	Number    string    `json:"number,omitempty"`
	Subject   string    `json:"subject,omitempty"`
	Body      string    `json:"body,omitempty"`
}

var (
	mailbox = regexp.MustCompile(`^[a-zA-Z0-9_+-]+(\.[a-zA-Z0-9_+-]+)*@([a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?\.)+[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?$`)
	number  = regexp.MustCompile(`^\+?[0-9]{1,15}$`)
)

func (request Request) Validate() error {
	if !uitext.Plain(request.Subject, MaxSubjectBytes) || !uitext.Plain(request.Body, MaxBodyBytes) {
		return errors.New("handoff: subject or body contains control characters or exceeds its size limit")
	}
	switch request.Operation {
	case Mail:
		if request.Number != "" {
			return errors.New("handoff: a mail composer does not accept a phone number")
		}
		if request.Recipient != "" && (len(request.Recipient) > MaxRecipientBytes ||
			strings.IndexByte(request.Recipient, '@') > 64 || !mailbox.MatchString(request.Recipient)) {
			return errors.New("handoff: expected one plain ASCII mailbox")
		}
	case SMS, Dial:
		if request.Recipient != "" || request.Subject != "" || (request.Operation == Dial && request.Body != "") {
			return errors.New("handoff: unexpected fields for a phone operation")
		}
		if (request.Number != "" || request.Operation == Dial) && !number.MatchString(request.Number) {
			return errors.New("handoff: expected a phone number of up to 15 digits with an optional leading +")
		}
	default:
		return errors.New("handoff: unknown operation")
	}
	return nil
}
