package settings

import (
	"encoding/json"
	"testing"
)

func TestRequest(t *testing.T) {
	for _, tc := range []struct {
		wire  string
		valid bool
	}{
		{`{"operation":"open-app"}`, true},
		{`{"operation":""}`, false},
		{`{"operation":"status"}`, false},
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
