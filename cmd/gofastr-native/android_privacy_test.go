package main

import (
	"strings"
	"testing"

	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestAndroidPrivacyLockDismissesOwnedPresentation(t *testing.T) {
	source, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	activity := string(source)
	pause := androidJavaSection(t, activity, "protected void onPause()", "super.onPause();")
	if !strings.Contains(pause, "lockProtectedFrames();") {
		t.Fatal("pause must lock protected frames")
	}
	fields := androidJavaSection(t, activity, "private AlertDialog presentation;", "private Services services;")
	locking := androidJavaSection(t, activity, "private void lockProtectedFrames()", "private void reopenLocked()")
	present := androidJavaSection(t, activity, "private void present(Frame", "private void stopWatch()")
	cancelPolicy := androidJavaSection(t, present, "dialog.setCancelable(", "Consumer<String> respond=")
	registration := androidJavaSection(t, present, "dialog.setOnCancelListener(", "if(model.optString(\"kind\")")
	runAndroidJavaFixture(t, "PrivacyLock", `
import java.util.*;
import java.util.function.Consumer;
class PrivacyLock {
    `+fields+`
    static class AlertDialog {
        boolean visible, cancelable=true;
        void setCancelable(boolean value) { cancelable=value; }
        void setCanceledOnTouchOutside(boolean value) { if(value) cancelable=true; }
        Consumer<AlertDialog> cancel;
        void setOnCancelListener(Consumer<AlertDialog> listener) { cancel=listener; }
        void show() { visible=true; }
        void dismiss() { visible=false; }
    }
    static class JSONObject {
        JSONObject optJSONObject(String key) { return this; }
        String optString(String key) { return "/locked"; }
        boolean optBoolean(String key) { return false; }
    }
    static class JSON { static JSONObject object(Object... args) { return new JSONObject(); } }
    static class View { void removeAllViews() {} }
    static class EditText extends View { void setText(String value) {} }
    static class Frame {
        boolean retired, updating;
        JSONObject screen=new JSONObject();
        Map<String,View> controls=new HashMap<>(), values=controls, secureValues=controls, secureRevisions=controls;
        Map<String,View> fieldErrors=new HashMap<>();
        List<View> panels=new ArrayList<>();
        Object editor, tableView, deferredResponse, deferredReply, richTextView;
        View content=new View();
        Frame richText=this, listRenderer=this;
        void clear(Object view) {}
        void setInteractive(boolean value) {}
        void syncSliderInteractivity() {}
        void dispose() {}
    }
    Frame current=new Frame();
    Map<String,ArrayList<Frame>> stacks=new HashMap<>();
    PrivacyLock services=this, pdfPreviews=this;
    View viewport=new View();
    String lockedDestination, connection;
    int privacyGeneration, clipboardGeneration, responses;
    boolean navigationPending, privacyLockPending;
    void closeActive() {}
    void cancelOAuth() {}
    void cancelPasskeys() {}
    void cancelDocumentScan() {}
    void cancelContacts() {}
    void cancelPrint() {}
    void cancelStreamShare() {}
    ArrayList<Frame> stack() { return stacks.get("root"); }
    void show(Frame frame) {}
    void shortCall(JSONObject request, Consumer<JSONObject> reply) {}
    boolean error(JSONObject reply, Frame frame) { return false; }
    void cancelOpen() { navigationPending=false; }
    void reopenLocked() {}
    boolean canAct(Frame frame) { return false; }
    void showDialog(Frame f, AlertDialog dialog) {
        JSONObject model=new JSONObject();
        `+cancelPolicy+`
        Consumer<String> respond=choice -> responses++;
        `+registration+`
    }
    `+locking+`
    void check() {
        stacks.put("root",new ArrayList<>(List.of(current)));
        AlertDialog dialog=new AlertDialog();
        showDialog(current,dialog);
        if(!dialog.visible || dialog.cancelable) throw new AssertionError("expected a non-dismissible presentation");
        Consumer<AlertDialog> queued=dialog.cancel;
        stack().set(0,new Frame());
        lockProtectedFrames();
        if(!dialog.visible || presentation!=dialog) throw new AssertionError("dismissed another frame's dialog");
        Frame protectedFrame=current;
        protectedFrame.fieldErrors.put("date",new View());
        protectedFrame.panels.add(new View());
        stack().add(protectedFrame);
        lockProtectedFrames();
        if(dialog.visible || presentation!=null || presentationOwner!=null || current!=null || dialog.cancel!=null) throw new AssertionError("protected dialog survived pause");
        if(!protectedFrame.fieldErrors.isEmpty()) throw new AssertionError("protected field errors survived pause");
        if(!protectedFrame.panels.isEmpty()) throw new AssertionError("protected field panels survived pause");
        queued.accept(dialog);
        if(responses!=0) throw new AssertionError("stale dialog submitted a response");
    }
    public static void main(String[] args) { new PrivacyLock().check(); }
}`)
}
