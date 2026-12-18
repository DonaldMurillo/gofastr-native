//gofastr:test-reads nativeui/testdata/text_input_fit.json

package android_test

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/DonaldMurillo/gofastr-native/nativeui"
	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

// javaString quotes s as a Java string literal, escaping every character
// outside printable ASCII so Java's early \u translation never applies.
func javaString(s string) string {
	var out strings.Builder
	out.WriteByte('"')
	for _, unit := range utf16.Encode([]rune(s)) {
		switch {
		case unit == '"' || unit == '\\':
			out.WriteByte('\\')
			out.WriteByte(byte(unit))
		case unit < 0x20:
			fmt.Fprintf(&out, "\\%03o", unit)
		case unit < 0x7f:
			out.WriteByte(byte(unit))
		default:
			fmt.Fprintf(&out, "\\u%04x", unit)
		}
	}
	out.WriteByte('"')
	return out.String()
}

// javaPieces turns fixture [text, repeat] pairs into a Java expression.
func javaPieces(t *testing.T, pieces [][]any) string {
	t.Helper()
	parts := []string{`""`}
	for _, piece := range pieces {
		parts = append(parts, fmt.Sprintf("%s.repeat(%d)", javaString(piece[0].(string)), int(piece[1].(float64))))
	}
	return strings.Join(parts, " + ")
}

// TestAndroidViewTextFilterFitsTheSharedCases runs ViewTree.java's text-input
// filter on a JVM against nativeui's shared cases: typed text at the end of
// the field, one paste into an empty field, and an insertion in the middle.
func TestAndroidViewTextFilterFitsTheSharedCases(t *testing.T) {
	t.Parallel()
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("Java runtime unavailable")
	}
	body, err := renderandroid.Sources.ReadFile("ViewTree.java")
	if err != nil {
		t.Fatal(err)
	}
	pure := javaSectionBetween(t, string(body), "    /** Go's cap on a text input's value", "    static double applyRubberBand(")
	raw, err := os.ReadFile(filepath.Join("..", "..", "nativeui", "testdata", "text_input_fit.json"))
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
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
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	if fixture.MaxBytes != nativeui.MaxTextInputBytes {
		t.Fatalf("fixture caps at %d bytes, nativeui at %d", fixture.MaxBytes, nativeui.MaxTextInputBytes)
	}
	var cases strings.Builder
	for _, c := range fixture.Cases {
		fmt.Fprintf(&cases, "        fit(%s, %s, %s, %t, %d, %s);\n", javaString(c.Name), javaPieces(t, c.Existing),
			javaPieces(t, c.Insert), c.Multiline, c.MaxLength, javaPieces(t, c.Want))
	}
	program := `class ViewTextFixture {
    static void check(boolean ok, String msg) {
        if (!ok) throw new AssertionError(msg);
    }

    /** Applies the filter as an EditText does and returns the field's text. */
    static String edit(String dest, int dstart, int dend, String source, boolean multiline, int maxLength) {
        CharSequence out = filterViewText(source, 0, source.length(), dest, dstart, dend, multiline, maxLength);
        return dest.substring(0, dstart) + (out == null ? source : out) + dest.substring(dend);
    }

    static void fit(String name, String existing, String insert, boolean multiline, int maxLength, String want) {
        String typed = edit(existing, existing.length(), existing.length(), insert, multiline, maxLength);
        check(typed.equals(want), name + ": typed " + typed.length() + " chars, want " + want.length());
        String pasted = edit("", 0, 0, existing + insert, multiline, maxLength);
        check(pasted.equals(want), name + ": pasted " + pasted.length() + " chars, want " + want.length());
    }

    public static void main(String[] args) {
` + cases.String() + `
        check(VIEW_TEXT_MAX_BYTES == ` + fmt.Sprint(nativeui.MaxTextInputBytes) + `, "byte cap");
        // A fitting insertion keeps its spans: the filter returns null.
        check(filterViewText("abc", 0, 3, "xy", 2, 2, false, 5) == null, "a fitting insertion must pass unchanged");
        // An insertion in the middle is cut, not the text after it.
        check(edit("abcd", 1, 1, "xyz", false, 5).equals("axbcd"), "middle insertion");
        // Replacing a selection frees its room first.
        check(edit("abcde", 1, 4, "xyz", false, 5).equals("axyze"), "replacement");
        // Lone surrogates never reach Go, which would turn them into U+FFFD.
        check(fitViewText("a\ud800b\udc00c\ud83d\ude00", false, -1, 8192).equals("abc\ud83d\ude00"), "lone surrogates");
        System.out.println("PASS");
    }

` + pure + "\n}\n"
	dir := t.TempDir()
	path := filepath.Join(dir, "ViewTextFixture.java")
	if err := os.WriteFile(path, []byte(program), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(java, path).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "PASS") {
		t.Fatalf("text filter fixture failed: %v\n%s", err, out)
	}
	if src := string(body); !strings.Contains(src, `edit.setFilters(new InputFilter[] { new ViewTextFilter(multiline, Math.max(0, max)) });`) {
		t.Fatal("every Android text input must install ViewTextFilter, with or without maxLength")
	}
	if src := string(body); !strings.Contains(src, `if (secure) ime |= EditorInfo.IME_FLAG_NO_PERSONALIZED_LEARNING;`) {
		t.Fatal("a secure Android text input must keep its value out of the keyboard's learning")
	}
}
