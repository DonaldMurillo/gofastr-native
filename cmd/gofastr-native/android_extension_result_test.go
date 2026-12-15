package main

import (
	"testing"

	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestAndroidExtensionActivityResultSlot(t *testing.T) {
	source, err := renderandroid.Sources.ReadFile("Services.java")
	if err != nil {
		t.Fatal(err)
	}
	launch := androidJavaSection(t, string(source), "    public void launchForResult(", "    void launchARActivity(")
	dispatch := androidJavaSection(t, string(source), "        if(code!=activityCode || result==null)return;", "        if(code==AR_ACTIVITY){")

	runAndroidJavaFixture(t, "ExtensionResultFixture", `import java.util.function.BiConsumer;

class ExtensionResultFixture {
    static final int CALENDAR = 1, SHARE = 2, EXTENSION_RESULT = 417;
    static class Activity { static final int RESULT_OK = -1; }
    static class Intent {}
    static class CalendarEvents { static Object editorClosed() { return new Object(); } }
    static class Host {
        int launches, code;
        boolean reject;
        void startActivityForResult(Intent intent, int requestCode) {
            if (reject) throw new IllegalStateException("No handler");
            launches++;
            code = requestCode;
        }
    }
    final Host host = new Host();
    Object result, picked;
    int activityCode, failures;
    BiConsumer<Integer,Intent> extensionResult;
    void failed(Exception error) { failures++; }
    void finish(Object outcome) { throw new AssertionError("unexpected non-extension result"); }
    static Object outcome(String status, String detail) { return new Object(); }
`+launch+`
    void activityResult(int code, int status, Intent data) {
`+dispatch+`
        throw new AssertionError("unexpected request code");
    }
    static void check(boolean ok, String description) {
        if (!ok) throw new AssertionError(description);
    }
    static void refuse(Runnable launch, String description) {
        try {
            launch.run();
        } catch (IllegalStateException expected) {
            return;
        }
        throw new AssertionError(description);
    }
    public static void main(String[] args) {
        ExtensionResultFixture services = new ExtensionResultFixture();
        Intent request = new Intent(), reply = new Intent();
        int[] delivered = {0};
        BiConsumer<Integer,Intent> first = (status, data) -> {
            check(status == Activity.RESULT_OK && data == reply, "callback did not receive the result");
            check(services.activityCode == 0 && services.extensionResult == null, "callback observed an occupied slot");
            delivered[0]++;
        };
        refuse(() -> services.launchForResult(request, first), "launch without an active task");
        services.result = new Object();
        services.launchForResult(request, first);
        check(services.host.launches == 1 && services.host.code == EXTENSION_RESULT, "first launch did not reach the host");
        refuse(() -> services.launchForResult(request, (status, data) -> {}), "second launch occupied the same result slot");
        check(services.host.launches == 1 && services.extensionResult == first, "second launch replaced the first callback");

        services.activityResult(SHARE, Activity.RESULT_OK, reply);
        check(delivered[0] == 0 && services.extensionResult == first, "an unrelated result consumed the slot");
        services.activityResult(EXTENSION_RESULT, Activity.RESULT_OK, reply);
        services.activityResult(EXTENSION_RESULT, Activity.RESULT_OK, reply);
        check(delivered[0] == 1 && services.activityCode == 0 && services.extensionResult == null, "result was replayed or did not clear the slot");

        services.host.reject = true;
        services.launchForResult(request, first);
        check(services.failures == 1 && services.activityCode == 0 && services.extensionResult == null, "failed launch left the slot occupied");
        services.host.reject = false;
        services.launchForResult(request, first);
        services.activityResult(EXTENSION_RESULT, Activity.RESULT_OK, reply);
        check(services.host.launches == 2 && delivered[0] == 2, "a completed or failed activity prevented reuse of the slot");
    }
}
`)
}
