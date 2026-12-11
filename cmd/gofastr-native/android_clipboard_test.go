package main

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/DonaldMurillo/gofastr-native/device/sharing"
	"github.com/DonaldMurillo/gofastr-native/nativeui"
	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestAndroidClipboardWiring(t *testing.T) {
	for file, expected := range map[string][]string{
		"GofastrActivity.java": {
			`clipboardModes = services.clipboardOperations()`,
			`operations.put("clipboard/v1", clipboardModes)`,
			`kind.equals("action") ? clipboardOwner(f) : null`,
			`if (!focused && current != null && !current.modal) clipboardGeneration++`,
			`if (!focused && current == frame) clipboardGeneration++`,
			`if(current!=frame)clipboardGeneration++`,
			`applyMutation(f,response,settled,req,actionGeneration,generation,brightnessReceipt!=null,scope,clipboardOwner,orientationLease,orientationReceipt!=null)`,
			`apply(frame, response, reply, actionGeneration, generation, brightnessResult, scope, clipboardOwner, orientationLease, orientationReceipt)`,
			`apply(frame,response,reply,-1,WindowBrightness.INELIGIBLE,false,null,null,ScreenOrientation.INELIGIBLE,false)`,
			`settleService(f,reply.optString("serviceId"),ClipboardAccess.cancelled())`,
			`services.run(service,admittedAction,f==current?f:null,scope,clipboardOwner,lease == null ? ScreenOrientation.INELIGIBLE : lease,actionGeneration,result ->`,
			`mutate(f,"service-result",JSON.object("serviceId",id,"serviceResult",result)`,
		},
		"Services.java": {
			`clipboard=new ClipboardAccess(host)`,
			`return clipboard.operations()`,
			`finish(clipboard.perform(request.getJSONObject("clipboard"),clipboardOwner))`,
		},
	} {
		source, err := renderandroid.Sources.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		for _, value := range expected {
			if !strings.Contains(string(source), value) {
				t.Errorf("%s is missing %q", file, value)
			}
		}
		if file == "GofastrActivity.java" {
			pause := androidJavaSection(t, string(source), "    @Override protected void onPause()", "    @Override protected void onSaveInstanceState(")
			if !strings.Contains(pause, "clipboardGeneration++;") {
				t.Error("pausing must invalidate pending clipboard reads")
			}
		}
	}
	for _, profile := range inspectProfiles() {
		if profile.Name == "android" && !slices.Equal(profile.Operations[string(nativeui.CapabilityClipboard)], []string{sharing.ClipboardRead, sharing.ClipboardWrite}) {
			t.Fatal("the Android inspect profile must advertise text read and write")
		}
	}
}

func TestAndroidClipboardOnJVM(t *testing.T) {
	activity, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	access, err := renderandroid.Sources.ReadFile("ClipboardAccess.java")
	if err != nil {
		t.Fatal(err)
	}
	fixture, err := os.ReadFile("testdata/AndroidClipboardFixture.java")
	if err != nil {
		t.Fatal(err)
	}
	imports := androidJavaSection(t, string(access), "import java.nio.CharBuffer;", "/**")
	_, class, found := strings.Cut(string(access), "final class ClipboardAccess")
	if !found {
		t.Fatal("clipboard adapter missing")
	}
	owner := androidJavaSection(t, string(activity), "    private boolean clipboardWindowFocused(", "    private void mutate(")
	source := strings.Replace(string(fixture), "    // Production clipboard adapter and ownership checks", "    static final class ClipboardAccess"+class+owner, 1)
	runAndroidJavaFixture(t, "AndroidClipboardFixture", imports+source)
}
