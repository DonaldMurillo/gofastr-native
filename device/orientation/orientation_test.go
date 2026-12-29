package orientation

import (
	"encoding/json"
	"testing"
)

func TestRequest(t *testing.T) {
	for _, tc := range []struct {
		wire  string
		valid bool
	}{
		{`{"operation":"portrait"}`, true},
		{`{"operation":"landscape"}`, true},
		{`{"operation":"reset"}`, true},
		{`{"operation":""}`, false},
		{`{"operation":"sensor"}`, false},
	} {
		var req Request
		if err := json.Unmarshal([]byte(tc.wire), &req); err != nil {
			t.Fatal(err)
		}
		if err := req.Validate(); (err == nil) != tc.valid {
			t.Errorf("%s: valid=%v, got %v", tc.wire, tc.valid, err)
		}
	}
}
