//gofastr:test-reads render/webview/webview.js render/android/ViewTree.java render/ios/GofastrViewTreeControls.swift

package nativeui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/DonaldMurillo/gofastr-native/internal/uitext"
)

// textFitFixture is testdata/text_input_fit.json, which the renderer tests
// also run.
type textFitFixture struct {
	MaxBytes int `json:"maxBytes"`
	Cases    []struct {
		Name      string  `json:"name"`
		Existing  [][]any `json:"existing"`
		Insert    [][]any `json:"insert"`
		Multiline bool    `json:"multiline"`
		MaxLength int     `json:"maxLength"`
		Want      [][]any `json:"want"`
	} `json:"cases"`
}

func expandFitText(t *testing.T, pieces [][]any) string {
	t.Helper()
	var out strings.Builder
	for _, piece := range pieces {
		text, ok := piece[0].(string)
		count, okCount := piece[1].(float64)
		if len(piece) != 2 || !ok || !okCount {
			t.Fatalf("bad piece %v", piece)
		}
		out.WriteString(strings.Repeat(text, int(count)))
	}
	return out.String()
}

// TestTextInputFitContract checks that Go and every renderer cap and clean
// text-input text the same way: the shared cases match uitext.FitInput,
// each result passes text-input validation, and each renderer's byte cap
// equals MaxTextInputBytes.
func TestTextInputFitContract(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "text_input_fit.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fixture textFitFixture
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	if fixture.MaxBytes != MaxTextInputBytes || len(fixture.Cases) == 0 {
		t.Fatalf("fixture maxBytes %d, MaxTextInputBytes %d", fixture.MaxBytes, MaxTextInputBytes)
	}
	for _, c := range fixture.Cases {
		existing, insert, want := expandFitText(t, c.Existing), expandFitText(t, c.Insert), expandFitText(t, c.Want)
		maxRunes := -1
		if c.MaxLength > 0 {
			maxRunes = max(0, c.MaxLength-utf8.RuneCountInString(existing))
		}
		if got := existing + uitext.FitInput(insert, c.Multiline, maxRunes, MaxTextInputBytes-len(existing)); got != want {
			t.Errorf("%s: FitInput = %q (%d bytes), want %q (%d bytes)", c.Name, got, len(got), want, len(want))
		}
		node := TextInputNode("Field", want, "", "", nil)
		node.Multiline, node.MaxLength = c.Multiline, c.MaxLength
		if err := validateTextInputNode(&node, nil); err != nil {
			t.Errorf("%s: the fitted text fails validation: %v", c.Name, err)
		}
	}
	// Invalid UTF-8 cannot come from the JSON fixture.
	if got := uitext.FitInput("a\xffb\xc3", false, -1, MaxTextInputBytes); got != "ab" {
		t.Errorf("FitInput kept invalid UTF-8: %q", got)
	}
	for _, source := range []struct{ path, pattern string }{
		{"../render/webview/webview.js", `const viewTextMaxBytes = (\d+);`},
		{"../render/android/ViewTree.java", `static final int VIEW_TEXT_MAX_BYTES = (\d+);`},
		{"../render/ios/GofastrViewTreeControls.swift", `let mobileViewTextMaxBytes = (\d+)`},
	} {
		body, err := os.ReadFile(source.path)
		if err != nil {
			t.Fatal(err)
		}
		match := regexp.MustCompile(source.pattern).FindSubmatch(body)
		if match == nil {
			t.Fatalf("%s does not declare its text-input byte cap", source.path)
		}
		if limit, _ := strconv.Atoi(string(match[1])); limit != MaxTextInputBytes {
			t.Fatalf("%s caps text inputs at %d bytes, Go at %d", source.path, limit, MaxTextInputBytes)
		}
	}
}
