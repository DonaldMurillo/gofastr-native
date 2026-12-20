package android_test

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/extension/blockeditor"
	"github.com/DonaldMurillo/gofastr-native/extension/rtc"
	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

// TestAndroidComponentActionsContracts verifies that GofastrActivity.java
// parses component.actions alongside component.destinations and dispatches
// action-bound component events through the native route action pipeline.
func TestAndroidComponentActionsContracts(t *testing.T) {
	t.Parallel()
	source, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	text := string(source)
	for _, token := range []string{
		`static boolean isSafeComponentToken(String token)`,
		`static String componentEventTarget(JSONObject map, String key)`,
		`static String componentActionTarget(JSONObject actions, String key)`,
		`static String componentDestinationTarget(JSONObject destinations, String key)`,
		`JSONObject componentActions=model.optJSONObject("actions");`,
		`String act=componentActionTarget(componentActions,key);`,
		`if(screen!=null && screen.has("view")) viewAction(this,act,null);`,
		`else action(this,act,null);`,
		`String route=componentDestinationTarget(routes,key);`,
		`if(!route.isEmpty())navigate(route);`,
	} {
		if !strings.Contains(text, token) {
			t.Errorf("GofastrActivity.java lost component actions contract token: %s", token)
		}
	}
	reconcile := javaSectionBetween(t, text, "        void reconcileComponents() {", "        void resumeComponents() {")
	actionIdx := strings.Index(reconcile, `componentActionTarget(componentActions,key)`)
	destIdx := strings.Index(reconcile, `componentDestinationTarget(routes,key)`)
	if actionIdx < 0 || destIdx < 0 || actionIdx >= destIdx {
		t.Errorf("reconcileComponents must check actions before destinations:\n%s", reconcile)
	}
}

// TestAndroidComponentActionsHelpersJVM runs GofastrActivity.java's static
// component event helpers on a JVM against Go-marshaled extension.Component JSON.
func TestAndroidComponentActionsHelpersJVM(t *testing.T) {
	t.Parallel()
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("Java runtime unavailable")
	}
	source, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	helpers := javaSectionBetween(t, string(source), "    static boolean isSafeComponentToken(", "\n    static String composerValueKey(")

	session := rtc.Session{
		ID:          "call-1",
		Room:        "call-1",
		Title:       "Huddle",
		Mode:        rtc.ModeHuddle,
		Kind:        rtc.KindAudio,
		State:       rtc.StateActive,
		LeaveEvent:  "leave_call",
		EndAllEvent: "end_all_call",
	}
	mixed, err := rtc.BlockWithActions("call_stage", session,
		map[string]string{"end_all_call": "/calls/1/end"},
		map[string]string{"leave_call": "leave_huddle"},
	)
	if err != nil {
		t.Fatalf("BlockWithActions: %v", err)
	}
	mixedJSON, err := json.Marshal(mixed)
	if err != nil {
		t.Fatal(err)
	}
	legacy, err := rtc.Block("call_stage", session, map[string]string{
		"leave_call":   "/calls/1/leave",
		"end_all_call": "/calls/1/end",
	})
	if err != nil {
		t.Fatalf("Block: %v", err)
	}
	legacyJSON, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	beComp, err := blockeditor.BlockWithActions("editor", blockeditor.Document{
		ID: "doc-and",
		Triggers: []blockeditor.Trigger{
			{Prefix: ":", Presentation: blockeditor.TriggerPresentationAction, Event: "open_cmd"},
		},
		ToolbarActions: []blockeditor.ToolbarAction{
			{ID: "tb-pub", Label: "Publish", Icon: "doc", Event: "publish_doc"},
		},
	},
		map[string]string{"open_cmd": "/commands"},
		map[string]string{"publish_doc": "run_publish"},
	)
	if err != nil {
		t.Fatalf("blockeditor.BlockWithActions: %v", err)
	}
	beJSON, err := json.Marshal(beComp)
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	fixture := `import java.util.*;

public class ComponentActionsFixture {
` + viewFixtureJSONStubs + `
` + helpers + `
    static void check(boolean ok, String message) {
        if (!ok) throw new AssertionError(message);
    }

    public static void main(String[] args) {
        JSONObject mixed = new JSONObject(` + strconv.Quote(string(mixedJSON)) + `);
        JSONObject mixedActions = mixed.optJSONObject("actions");
        JSONObject mixedDests = mixed.optJSONObject("destinations");
        check("leave_huddle".equals(componentActionTarget(mixedActions, "leave_call")), "leave_call resolves action");
        check("".equals(componentDestinationTarget(mixedDests, "leave_call")), "leave_call has no destination");
        check("".equals(componentActionTarget(mixedActions, "end_all_call")), "end_all_call has no action");
        check("/calls/1/end".equals(componentDestinationTarget(mixedDests, "end_all_call")), "end_all_call falls back to destination");
        check("".equals(componentActionTarget(mixedActions, "unknown")), "unknown key returns empty action");
        check("".equals(componentDestinationTarget(mixedDests, "unknown")), "unknown key returns empty destination");

        JSONObject be = new JSONObject(` + strconv.Quote(string(beJSON)) + `);
        check("run_publish".equals(componentActionTarget(be.optJSONObject("actions"), "publish_doc")), "blockeditor action resolves");
        check("/commands".equals(componentDestinationTarget(be.optJSONObject("destinations"), "open_cmd")), "blockeditor destination resolves");

        JSONObject legacy = new JSONObject(` + strconv.Quote(string(legacyJSON)) + `);
        check(legacy.optJSONObject("actions") == null, "legacy Block omits actions");
        check("".equals(componentActionTarget(legacy.optJSONObject("actions"), "leave_call")), "null actions map returns empty");
        check("/calls/1/leave".equals(componentDestinationTarget(legacy.optJSONObject("destinations"), "leave_call")), "legacy destination resolves");

        JSONObject tampered = new JSONObject("{\"actions\":{\"bad_val\":\"../evil\",\"null_val\":null,\"num_val\":42,\"../bad_key\":\"ok\"},\"destinations\":{\"ok\":\"/good\",\"null_dest\":null}}");
        JSONObject badActions = tampered.optJSONObject("actions");
        JSONObject badDests = tampered.optJSONObject("destinations");
        check("".equals(componentActionTarget(badActions, "bad_val")), "unsafe action token rejected");
        check("".equals(componentActionTarget(badActions, "null_val")), "null action value rejected");
        check("".equals(componentActionTarget(badActions, "num_val")), "non-string action value rejected");
        check("".equals(componentActionTarget(badActions, "../bad_key")), "unsafe event key rejected");
        check("".equals(componentDestinationTarget(badDests, "null_dest")), "null destination rejected");
        check("".equals(componentDestinationTarget(badDests, "../bad_key")), "unsafe destination key rejected");
        check("/good".equals(componentDestinationTarget(badDests, "ok")), "valid destination preserved");
        System.out.println("android component action helpers ok");
    }
}
`
	src := filepath.Join(dir, "ComponentActionsFixture.java")
	if err := os.WriteFile(src, []byte(fixture), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(javac, "-d", dir, src).CombinedOutput(); err != nil {
		t.Fatalf("javac failed: %v\n%s", err, out)
	}
	if out, err := exec.Command(java, "-cp", dir, "ComponentActionsFixture").CombinedOutput(); err != nil {
		t.Fatalf("java fixture failed: %v\n%s", err, out)
	}
}
