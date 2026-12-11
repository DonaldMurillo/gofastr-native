package handoff

import (
	"strings"
	"testing"
)

func TestRequestValidation(t *testing.T) {
	for _, test := range []struct {
		name string
		req  Request
		ok   bool
	}{
		{"empty email", Request{Operation: Mail}, true},
		{"plus address and literal text", Request{Operation: Mail, Recipient: "first.last+demo@example.invalid", Subject: "Review? x=y & z", Body: strings.Repeat("\u00e9", MaxBodyBytes/2)}, true},
		{"empty SMS", Request{Operation: SMS}, true},
		{"numeric SMS", Request{Operation: SMS, Number: "123", Body: "?body=one#two"}, true},
		{"dial international", Request{Operation: Dial, Number: "+123456789012345"}, true},
		{"unknown", Request{Operation: "call"}, false},
		{"dial without digits", Request{Operation: Dial}, false},
		{"dial code", Request{Operation: Dial, Number: "*21*123456#"}, false},
		{"dial extension", Request{Operation: Dial, Number: "+12025550101;ext=1"}, false},
		{"encoded dial command", Request{Operation: Dial, Number: "123%2A"}, false},
		{"URI in number", Request{Operation: SMS, Number: "smsto:1?body=test"}, false},
		{"international digits", Request{Operation: SMS, Number: "\u0661"}, false},
		{"number too long", Request{Operation: SMS, Number: strings.Repeat("1", 16)}, false},
		{"dial body", Request{Operation: Dial, Number: "123", Body: "hello"}, false},
		{"SMS subject", Request{Operation: SMS, Subject: "subject"}, false},
		{"email number", Request{Operation: Mail, Number: "123"}, false},
		{"mail headers", Request{Operation: Mail, Recipient: "a@example.invalid?bcc=b@example.invalid"}, false},
		{"encoded recipient", Request{Operation: Mail, Recipient: "a%0D@example.invalid"}, false},
		{"multiple recipients", Request{Operation: Mail, Recipient: "a@example.invalid,b@example.invalid"}, false},
		{"display name", Request{Operation: Mail, Recipient: "Name <a@example.invalid>"}, false},
		{"oversized mailbox", Request{Operation: Mail, Recipient: strings.Repeat("a", 65) + "@example.invalid"}, false},
		{"oversized domain", Request{Operation: Mail, Recipient: "a@" + strings.Repeat("a", 64) + ".invalid"}, false},
		{"subject injection", Request{Operation: Mail, Subject: "hello\r\nBcc: a@example.invalid"}, false},
		{"body control", Request{Operation: SMS, Body: "\u0085"}, false},
		{"invalid UTF-8", Request{Operation: Mail, Body: "\xff"}, false},
		{"subject too large", Request{Operation: Mail, Subject: strings.Repeat("a", MaxSubjectBytes+1)}, false},
		{"body too large", Request{Operation: SMS, Body: strings.Repeat("\u00e9", MaxBodyBytes/2+1)}, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if err := test.req.Validate(); (err == nil) != test.ok {
				t.Errorf("Validate() = %v, want success %t", err, test.ok)
			}
		})
	}
}
