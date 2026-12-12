package passkeys

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

func testChallenge(n int) string {
	return base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{0x5a}, n))
}

func testUserID(raw string) string {
	return base64.RawURLEncoding.EncodeToString([]byte(raw))
}

func validCreateJSON() string {
	return `{"challenge":"` + testChallenge(32) + `","rp":{"id":"example.com","name":"Example"},"user":{"id":"` + testUserID("user-1") + `","name":"alice@example.com","displayName":"Alice"},"pubKeyCredParams":[{"type":"public-key","alg":-7}]}`
}

func validSignInJSON() string {
	return `{"challenge":"` + testChallenge(32) + `","rpId":"auth.example.com","userVerification":"preferred"}`
}

func TestRequestValidation(t *testing.T) {
	for _, valid := range []Request{
		{Operation: Create, RequestJSON: validCreateJSON()},
		{Operation: SignIn, RequestJSON: validSignInJSON()},
		{Operation: SignIn, RequestJSON: `{"challenge":"` + testChallenge(16) + `","rpId":"xn--bcher-kva.example"}`},
	} {
		if err := valid.Validate(); err != nil {
			t.Fatalf("rejected valid %s request: %v", valid.Operation, err)
		}
	}

	shortChallenge := testChallenge(15)
	paddedChallenge := base64.URLEncoding.EncodeToString(bytes.Repeat([]byte{0x5a}, 16))
	stdBase64Challenge := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0xfb}, 16))
	oversized := `{"challenge":"` + testChallenge(32) + `","rpId":"example.com","pad":"` + strings.Repeat("a", MaxRequestJSONBytes) + `"}`
	longUserID := base64.RawURLEncoding.EncodeToString(bytes.Repeat([]byte{'u'}, MaxUserIDBytes+1))

	invalidCases := []struct {
		name string
		req  Request
	}{
		{"empty operation", Request{RequestJSON: validSignInJSON()}},
		{"unknown operation", Request{Operation: "delete", RequestJSON: validSignInJSON()}},
		{"empty JSON", Request{Operation: SignIn, RequestJSON: ""}},
		{"malformed JSON", Request{Operation: SignIn, RequestJSON: `{"challenge":`}},
		{"array JSON", Request{Operation: SignIn, RequestJSON: `[]`}},
		{"null JSON", Request{Operation: SignIn, RequestJSON: `null`}},
		{"trailing JSON", Request{Operation: SignIn, RequestJSON: validSignInJSON() + `{}`}},
		{"NUL byte", Request{Operation: SignIn, RequestJSON: validSignInJSON() + "\x00"}},
		{"invalid UTF-8", Request{Operation: SignIn, RequestJSON: `{"challenge":"` + testChallenge(16) + `","rpId":"example.com","x":"\xff"}`}},
		{"oversized request", Request{Operation: SignIn, RequestJSON: oversized}},
		{"missing challenge", Request{Operation: SignIn, RequestJSON: `{"rpId":"example.com"}`}},
		{"short challenge", Request{Operation: SignIn, RequestJSON: `{"challenge":"` + shortChallenge + `","rpId":"example.com"}`}},
		{"padded challenge", Request{Operation: SignIn, RequestJSON: `{"challenge":"` + paddedChallenge + `","rpId":"example.com"}`}},
		{"non-url base64 challenge", Request{Operation: SignIn, RequestJSON: `{"challenge":"` + stdBase64Challenge + `","rpId":"example.com"}`}},
		{"whitespace in challenge", Request{Operation: SignIn, RequestJSON: `{"challenge":"` + testChallenge(16) + ` ","rpId":"example.com"}`}},
		{"missing rpId on sign-in", Request{Operation: SignIn, RequestJSON: `{"challenge":"` + testChallenge(16) + `"}`}},
		{"scheme in rpId", Request{Operation: SignIn, RequestJSON: `{"challenge":"` + testChallenge(16) + `","rpId":"https://example.com"}`}},
		{"path in rpId", Request{Operation: SignIn, RequestJSON: `{"challenge":"` + testChallenge(16) + `","rpId":"example.com/login"}`}},
		{"port in rpId", Request{Operation: SignIn, RequestJSON: `{"challenge":"` + testChallenge(16) + `","rpId":"example.com:443"}`}},
		{"control char in rpId", Request{Operation: SignIn, RequestJSON: `{"challenge":"` + testChallenge(16) + `","rpId":"example.com\n"}`}},
		{"uppercase rpId", Request{Operation: SignIn, RequestJSON: `{"challenge":"` + testChallenge(16) + `","rpId":"Example.com"}`}},
		{"single label rpId", Request{Operation: SignIn, RequestJSON: `{"challenge":"` + testChallenge(16) + `","rpId":"localhost"}`}},
		{"ip address rpId", Request{Operation: SignIn, RequestJSON: `{"challenge":"` + testChallenge(16) + `","rpId":"127.0.0.1"}`}},
		{"leading dot rpId", Request{Operation: SignIn, RequestJSON: `{"challenge":"` + testChallenge(16) + `","rpId":".example.com"}`}},
		{"trailing dot rpId", Request{Operation: SignIn, RequestJSON: `{"challenge":"` + testChallenge(16) + `","rpId":"example.com."}`}},
		{"leading hyphen label", Request{Operation: SignIn, RequestJSON: `{"challenge":"` + testChallenge(16) + `","rpId":"-example.com"}`}},
		{"create missing rp", Request{Operation: Create, RequestJSON: `{"challenge":"` + testChallenge(16) + `","user":{"id":"` + testUserID("u1") + `","name":"alice"}}`}},
		{"create bad rp.id", Request{Operation: Create, RequestJSON: `{"challenge":"` + testChallenge(16) + `","rp":{"id":"https://example.com"},"user":{"id":"` + testUserID("u1") + `","name":"alice"}}`}},
		{"create missing user", Request{Operation: Create, RequestJSON: `{"challenge":"` + testChallenge(16) + `","rp":{"id":"example.com"}}`}},
		{"create empty user.id", Request{Operation: Create, RequestJSON: `{"challenge":"` + testChallenge(16) + `","rp":{"id":"example.com"},"user":{"id":"","name":"alice"}}`}},
		{"create oversized user.id", Request{Operation: Create, RequestJSON: `{"challenge":"` + testChallenge(16) + `","rp":{"id":"example.com"},"user":{"id":"` + longUserID + `","name":"alice"}}`}},
		{"create empty user.name", Request{Operation: Create, RequestJSON: `{"challenge":"` + testChallenge(16) + `","rp":{"id":"example.com"},"user":{"id":"` + testUserID("u1") + `","name":"   "}}`}},
		{"create control char in user.name", Request{Operation: Create, RequestJSON: `{"challenge":"` + testChallenge(16) + `","rp":{"id":"example.com"},"user":{"id":"` + testUserID("u1") + `","name":"alice\n"}}`}},
		{"sign-in payload sent as create", Request{Operation: Create, RequestJSON: validSignInJSON()}},
		{"create payload sent as sign-in", Request{Operation: SignIn, RequestJSON: validCreateJSON()}},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.req.Validate()
			if err == nil {
				t.Fatalf("accepted invalid request: %+v", tc.req)
			}
			if strings.Contains(err.Error(), "example.com") || strings.Contains(err.Error(), testChallenge(16)) {
				t.Fatalf("error echoed sensitive request data: %v", err)
			}
		})
	}
}

func TestAcceptValidation(t *testing.T) {
	createReq := Request{Operation: Create, RequestJSON: validCreateJSON()}
	signInReq := Request{Operation: SignIn, RequestJSON: validSignInJSON()}
	good := &Result{ResponseJSON: `{"id":"cred-1","type":"public-key","response":{"clientDataJSON":"e30"}}`}

	for _, req := range []Request{createReq, signInReq} {
		if err := req.Accept(good); err != nil {
			t.Fatalf("%s rejected valid result: %v", req.Operation, err)
		}
	}

	if (Request{Operation: "unknown"}).Accept(good) == nil {
		t.Fatal("accepted result for unknown operation")
	}

	oversized := `{"id":"cred-1","blob":"` + strings.Repeat("b", MaxResponseJSONBytes) + `"}`
	for _, invalid := range []*Result{
		nil,
		{ResponseJSON: ""},
		{ResponseJSON: "{}"},
		{ResponseJSON: "[]"},
		{ResponseJSON: "null"},
		{ResponseJSON: `"string"`},
		{ResponseJSON: `{"id":"cred-1"}{}`},
		{ResponseJSON: `{"id":"cred-1"`},
		{ResponseJSON: `{"id":"cred-1"}` + "\x00"},
		{ResponseJSON: string([]byte{'{', '"', 'a', '"', ':', '"', 0xff, '"', '}'})},
		{ResponseJSON: oversized},
	} {
		err := signInReq.Accept(invalid)
		if err == nil {
			t.Errorf("accepted invalid result: %+v", invalid)
		} else if strings.Contains(err.Error(), "cred-1") {
			t.Errorf("error echoed sensitive response data: %v", err)
		}
	}

	decoder := json.NewDecoder(strings.NewReader(`{"responseJSON":"{\"id\":\"c1\"}","extra":true}`))
	decoder.DisallowUnknownFields()
	if decoder.Decode(new(Result)) == nil {
		t.Fatal("accepted unexpected JSON field on Result")
	}
}
