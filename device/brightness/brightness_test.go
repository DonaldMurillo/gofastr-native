package brightness

import (
	"encoding/json"
	"testing"
)

func TestRequest(t *testing.T) {
	for _, test := range []struct {
		wire  string
		valid bool
	}{
		{`{"operation":"set","percent":0}`, true},
		{`{"operation":"set","percent":100}`, true},
		{`{"operation":"reset"}`, true},
		{`{"operation":"set"}`, false},
		{`{"operation":"set","percent":-1}`, false},
		{`{"operation":"set","percent":101}`, false},
		{`{"operation":"set","percent":2.5}`, false},
		{`{"operation":"set","percent":"40"}`, false},
		{`{"operation":"reset","percent":0}`, false},
		{`{"operation":"read"}`, false},
	} {
		var request Request
		err := json.Unmarshal([]byte(test.wire), &request)
		if err == nil {
			err = request.Validate()
		}
		if (err == nil) != test.valid {
			t.Errorf("%s: valid = %v, error = %v", test.wire, test.valid, err)
		}
		if test.valid {
			if encoded, err := json.Marshal(request); err != nil || string(encoded) != test.wire {
				t.Errorf("%s round trip: %s, %v", test.wire, encoded, err)
			}
		}
	}
}
