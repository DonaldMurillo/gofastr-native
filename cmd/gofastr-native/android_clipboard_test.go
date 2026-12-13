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
			`private volatile long clipboardGeneration;`,
			`kind.equals("action") ? clipboardOwner(f) : null`,
			`if (!focused && current != null && !current.modal) clipboardGeneration++`,
			`if (!focused && current == frame) clipboardGeneration++`,
			`if(current!=frame)clipboardGeneration++`,
			`applyMutation(f,response,settled,req,actionGeneration,generation,brightnessReceipt!=null,scope,clipboardOwner,orientationLease,orientationReceipt!=null)`,
			`apply(frame, response, reply, actionGeneration, generation, brightnessResult, scope, clipboardOwner, orientationLease, orientationReceipt)`,
			`apply(frame,response,reply,-1,WindowBrightness.INELIGIBLE,false,null,null,ScreenOrientation.INELIGIBLE,false)`,
			`ClipboardAccess.requiresOwner(service)`,
			`settleService(f,reply.optString("serviceId"),ClipboardAccess.cancelled(service))`,
			`services.run(service,admittedAction,f==current?f:null,scope,clipboardOwner,lease == null ? ScreenOrientation.INELIGIBLE : lease,actionGeneration,result ->`,
			`mutate(f,"service-result",JSON.object("serviceId",id,"serviceResult",result)`,
			`if (operations.containsKey("clipboard/v1")) hello.getJSONObject("operations").put("clipboard/v1", new JSONArray(Arrays.asList("read", "write")));`,
			`omitClipboardOperations(hello, clipboardOps, "read-files", "write-files")`,
		},
		"Services.java": {
			`clipboard=new ClipboardAccess(host,host.workers,host.main::post)`,
			`return clipboard.operations()`,
			`clipboard.perform(request.getJSONObject("clipboard"),clipboardOwner,taskCallback(this::finish))`,
			`clipboard.dispose()`,
		},
		"TransferProvider.java": {
			`static boolean available(Context context)`,
			`static File createClipboard(Context context,String name,String mediaType)`,
			`if(type==null && "png".equals(lower))return "image/png";`,
			`public String[] getStreamTypes(Uri uri,String mimeTypeFilter)`,
			`if(!mode.equals("r") && "clipboard.png".equals(file.getName()))throw new FileNotFoundException();`,
			`if(!mode.equals("r") && file.getParentFile().getName().startsWith(CLIPBOARD_PREFIX))throw new FileNotFoundException();`,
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
			for _, lifecycle := range []struct{ name, start, end string }{
				{"pause", "    @Override protected void onPause()", "    @Override protected void onSaveInstanceState("},
				{"destroy", "    @Override protected void onDestroy()", "    JSONObject command("},
				{"navigation", "    private void open(", "    private void show("},
				{"presentation", "    private void present(", "    private void watch("},
			} {
				section := androidJavaSection(t, string(source), lifecycle.start, lifecycle.end)
				if !strings.Contains(section, "clipboardGeneration++;") {
					t.Errorf("%s must invalidate pending clipboard reads", lifecycle.name)
				}
			}
		}
	}
	wantOps := []string{sharing.ClipboardRead, sharing.ClipboardWrite, sharing.ClipboardReadImage, sharing.ClipboardWriteImage, sharing.ClipboardReadFiles, sharing.ClipboardWriteFiles}
	for _, profile := range inspectProfiles() {
		if profile.Name == "android" && !slices.Equal(profile.Operations[string(nativeui.CapabilityClipboard)], wantOps) {
			t.Fatalf("the Android inspect profile clipboard operations = %v, want %v", profile.Operations[string(nativeui.CapabilityClipboard)], wantOps)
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
	text, err := renderandroid.Sources.ReadFile("ClipboardText.java")
	if err != nil {
		t.Fatal(err)
	}
	bounded, err := renderandroid.Sources.ReadFile("Bounded.java")
	if err != nil {
		t.Fatal(err)
	}
	fixture, err := os.ReadFile("testdata/AndroidClipboardFixture.java")
	if err != nil {
		t.Fatal(err)
	}
	imports := androidJavaSection(t, string(access), "import java.io.ByteArrayOutputStream;", "/**")
	imports += androidJavaSection(t, string(text), "import java.nio.CharBuffer;", "/**")
	_, textClass, found := strings.Cut(string(text), "final class ClipboardText")
	if !found {
		t.Fatal("text clipboard adapter missing")
	}
	_, class, found := strings.Cut(string(access), "final class ClipboardAccess")
	if !found {
		t.Fatal("clipboard adapter missing")
	}
	_, boundedClass, found := strings.Cut(string(bounded), "public final class Bounded")
	if !found {
		t.Fatal("bounded reader missing")
	}
	owner := androidJavaSection(t, string(activity), "    private boolean clipboardWindowFocused(", "    private void mutate(")
	injected := "    static final class Bounded" + boundedClass + "\n    static final class ClipboardText" + textClass + "\n    static final class ClipboardAccess" + class + owner
	source := strings.Replace(string(fixture), "    // Production clipboard adapter and ownership checks", injected, 1)
	runAndroidJavaFixture(t, "AndroidClipboardFixture", imports+source)
}
