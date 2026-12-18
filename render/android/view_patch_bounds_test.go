package android_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

// TestAndroidViewPatchRejectsMalformedOps runs ViewTree.applyPatchToNode on a
// JVM. Each case follows a valid op with a malformed one; the whole patch must
// be refused (null) so the renderer asks for a full screen instead of drawing
// a tree Go never sent.
func TestAndroidViewPatchRejectsMalformedOps(t *testing.T) {
	t.Parallel()
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("Java runtime unavailable")
	}
	body, err := renderandroid.Sources.ReadFile("ViewTree.java")
	if err != nil {
		t.Fatal(err)
	}
	pure := javaSectionBetween(t, string(body), "    static double applyRubberBand(", "\n}")

	node := `{"kind":"text","text":"New"}`
	cases := map[string]string{
		"null op":              `1`,
		"replace missing node": `{"op":"replace","path":[0]}`,
		"replace past end":     `{"op":"replace","path":[2],"node":` + node + `}`,
		"replace negative":     `{"op":"replace","path":[-1],"node":` + node + `}`,
		"remove missing index": `{"op":"remove","path":[]}`,
		"remove past end":      `{"op":"remove","path":[],"index":2}`,
		"remove negative":      `{"op":"remove","path":[],"index":-1}`,
		"insert missing index": `{"op":"insert","path":[],"node":` + node + `}`,
		"insert past end":      `{"op":"insert","path":[],"index":3,"node":` + node + `}`,
		"insert negative":      `{"op":"insert","path":[],"index":-1,"node":` + node + `}`,
		"insert missing node":  `{"op":"insert","path":[],"index":0}`,
		"reorder short":        `{"op":"reorder","path":[],"order":[1]}`,
		"reorder long":         `{"op":"reorder","path":[],"order":[1,0,1]}`,
		"reorder duplicate":    `{"op":"reorder","path":[],"order":[0,0]}`,
		"reorder out of range": `{"op":"reorder","path":[],"order":[0,2]}`,
		"unknown op":           `{"op":"set-everything","path":[0]}`,
		"checked missing":      `{"op":"set-checked","path":[0]}`,
		"disabled missing":     `{"op":"set-disabled","path":[0]}`,
		"path past end":        `{"op":"set-text","path":[2],"text":"Outside"}`,
	}
	var checks strings.Builder
	for name, op := range cases {
		patch := `{"ops":[{"op":"set-text","path":[0],"text":"Changed"},` + op + `]}`
		checks.WriteString("        reject(" + strconv.Quote(name) + ", " + strconv.Quote(patch) + ");\n")
	}

	fixture := `import java.util.*;

class ViewPatchBoundsFixture {
` + viewFixtureJSONStubs + `
    static final String BASE = "{\"kind\":\"vstack\",\"id\":\"root\",\"children\":[{\"kind\":\"text\",\"text\":\"First\"},{\"kind\":\"text\",\"text\":\"Second\"}]}";

    static void reject(String name, String patch) {
        JSONObject out = applyPatchToNode(new JSONObject(BASE), new JSONObject(patch));
        if (out != null) throw new AssertionError(name + " was applied: " + out);
    }

    public static void main(String[] args) {
        JSONObject valid = applyPatchToNode(new JSONObject(BASE), new JSONObject(
            "{\"ops\":[{\"op\":\"set-text\",\"path\":[0],\"text\":\"Changed\"},{\"op\":\"reorder\",\"path\":[],\"order\":[1,0]},{\"op\":\"insert\",\"path\":[],\"index\":2,\"node\":` + strings.ReplaceAll(node, `"`, `\"`) + `}]}"));
        if (valid == null || valid.optJSONArray("children").length() != 3
            || !"Changed".equals(valid.optJSONArray("children").optJSONObject(1).optString("text", ""))) {
            throw new AssertionError("valid patch failed: " + valid);
        }
` + checks.String() + `        System.out.println("PASS");
    }
` + pure + "\n}\n"
	path := filepath.Join(t.TempDir(), "ViewPatchBoundsFixture.java")
	if err := os.WriteFile(path, []byte(fixture), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(java, path).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "PASS") {
		t.Fatalf("view patch bounds fixture failed: %v\n%s", err, out)
	}
}
