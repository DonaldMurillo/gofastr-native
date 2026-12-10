package dev.gofastr.nativeui;

import android.app.Activity;
import android.content.Intent;
import android.net.Uri;
import android.os.SystemClock;
import android.webkit.ValueCallback;
import android.webkit.WebView;
import androidx.webkit.JavaScriptReplyProxy;
import androidx.webkit.WebMessageCompat;
import androidx.webkit.WebViewCompat;
import androidx.webkit.WebViewFeature;
import java.util.ArrayDeque;
import java.util.Set;
import java.util.regex.Matcher;
import java.util.regex.Pattern;

public final class SnapshotChecks {
    private static final String ORIGIN = "https://appassets.androidplatform.net";
    private final WebView view = new WebView();
    private final Activity context = new Activity();
    private final ArrayDeque<Runnable> workers = new ArrayDeque<>();
    private final JavaScriptReplyProxy reply = new JavaScriptReplyProxy();
    private final WebViewServices bridge;
    private final String token;

    private SnapshotChecks(boolean network) {
        bridge = WebViewServices.attach(view, context, workers::add, ORIGIN, network);
        require(bridge != null && WebViewCompat.origins.equals(Set.of(ORIGIN)), "exact origin registration");
        bridge.resume();
        view.url = ORIGIN + "/";
        bridge.navigationStarted();
        bridge.navigationCommitted(view.url);
        token = token();
    }

    private String token() {
        Matcher match = Pattern.compile("[a-f0-9-]{36}").matcher(view.script);
        require(match.find(), "commit supplies a document token");
        return match.group();
    }

    private static void require(boolean condition, String label) {
        if (!condition) throw new AssertionError(label);
    }

    private static String service(int n) { return String.format("%032x", n); }

    private static String message(String token, int id, String operation, String service) {
        return "[\"" + token + "\"," + id + ",\"" + operation + "\"" +
                (service == null ? "" : ",\"" + service + "\"") + "]";
    }

    private void deliver(String text, String origin, boolean main, JavaScriptReplyProxy sender, boolean ports) {
        WebViewCompat.listener.onPostMessage(view, new WebMessageCompat(text, ports), Uri.parse(origin), main, sender);
    }

    private void send(int id, String operation, String service) {
        deliver(message(token, id, operation, service), ORIGIN, true, reply, false);
    }

    private void admit(String service, String operation) {
        bridge.observeGoReply(JSON.object("document", token(), "serviceId", service, "operation", operation));
    }

    private void result(int id, String fragment) {
        String output = reply.replies.get(reply.replies.size() - 1);
        require(output.contains("id=" + id + ",") && output.contains(fragment), "result for " + id + ": " + output);
    }

    private void providersAndAdmission() {
        String cap = message(token, 1, "capabilities", null);
        deliver(cap, ORIGIN, false, reply, false);
        deliver(cap, ORIGIN, true, reply, true);
        deliver(cap, ORIGIN + ":444", true, reply, false);
        deliver(cap, "https://outside.invalid", true, reply, false);
        deliver(cap, "about:blank", true, reply, false);
        deliver(cap + "[]", ORIGIN, true, reply, false);
        deliver(cap.replace(",1,", ",1.0,"), ORIGIN, true, reply, false);
        require(reply.replies.isEmpty(), "rejected malformed or untrusted discovery");
        send(1, "capabilities", null);
        result(1, "network/v1=[status], deviceinfo/v1=[info, battery]");
        require(context.network.reads == 0 && context.permissionChecks == 0 &&
                context.packages.reads == 0 && context.batteryReads == 0, "discovery reads no snapshots");

        send(2, "network-status", service(1));
        require(view.checks.isEmpty(), "no Go admission");
        admit(service(1), "network-status");
        send(2, "network-status", service(99));
        require(view.checks.isEmpty() && reply.replies.size() == 1, "unissued identity started a provider read");
        send(2, "battery", service(1));
        JavaScriptReplyProxy different = new JavaScriptReplyProxy();
        deliver(message(token, 2, "network-status", service(1)), ORIGIN, true, different, false);
        deliver(message(token, 2, "network-status", service(1)), ORIGIN, false, reply, false);
        require(view.checks.isEmpty(), "different operation, sender or frame");
        send(2, "network-status", service(1));
        send(3, "network-status", service(1));
        require(view.checks.size() == 1, "admitted once");
        view.confirm("true");
        result(2, "network={connected=true, transport=wifi");
        admit(service(1), "network-status");
        send(3, "network-status", service(1));
        require(context.network.reads == 1 && view.checks.isEmpty(), "Go complete cannot reopen consumed identity");

        admit(service(2), "device-info");
        send(3, "device-info", service(2));
        view.confirm("true");
        result(3, "manufacturer=Example, model=Snapshot, osVersion=14, apiLevel=34");
        require(context.packages.reads == 1, "device provider called once");
        admit(service(3), "battery");
        send(4, "battery", service(3));
        view.confirm("true");
        result(4, "level=42, state=charging, powerSource=usb, powerSave=true");
        require(context.batteryReads == 1, "battery provider called once");
        admit(service(4), "network-status");
        context.networkPermission = false;
        send(5, "network-status", service(4));
        view.confirm("true");
        result(5, "result={status=denied}");
        require(context.network.reads == 1, "denial reads no network state");
        admit(service(5), "battery");
        context.power = null;
        send(6, "battery", service(5));
        view.confirm("true");
        result(6, "result={status=unsupported}");
        require(context.batteryReads == 1, "missing provider reads no battery state");
        admit(service(6), "device-info");
        bridge.observeGoReply(JSON.object("document", token, "serviceId", service(6)));
        admit(service(6), "device-info");
        send(7, "device-info", service(6));
        require(view.checks.isEmpty(), "settled unused identity was retired");
        admit(service(7), "device-info");
        send(7, "device-info", service(7));
        view.confirm("false");
        result(7, "status=cancelled");
        require(context.packages.reads == 1, "failed document confirmation reads no device info");
        admit(service(8), "device-info");
        send(8, "device-info", service(8));
        SystemClock.time += 2000;
        view.confirm("true");
        result(8, "status=cancelled");
        require(context.packages.reads == 1, "late confirmation reads no device info");
        bridge.close();
    }

    private void refusesOverlappingReads() {
        send(1, "capabilities", null);
        admit(service(1), "battery");
        send(2, "battery", service(1));
        require(view.checks.size() == 1, "first admission scheduled one read");

        admit(service(2), "battery");
        send(3, "battery", service(2));
        require(view.checks.size() == 1 && reply.replies.size() == 2 && context.batteryReads == 0,
                "second admission replaced the pending read");
        result(3, "status=failed");

        view.confirm("true");
        result(2, "status=completed");
        require(context.batteryReads == 1 && reply.replies.size() == 3, "first read did not settle after the refusal");
        bridge.close();
    }

    private void lifecycle() {
        context.packages = null;
        send(1, "capabilities", null);
        result(1, "network/v1=[], deviceinfo/v1=[battery]");
        admit(service(1), "battery");
        send(2, "battery", service(1));
        bridge.pause();
        result(2, "status=cancelled");
        view.confirm("true");
        require(context.batteryReads == 0 && reply.replies.size() == 2, "pause fenced the queued read");
        admit(service(9), "battery");
        send(3, "battery", service(9));
        result(3, "status=cancelled");
        require(view.checks.isEmpty() && context.batteryReads == 0, "a background admission started a read");
        bridge.resume();
        admit(service(2), "battery");
        send(4, "battery", service(2));
        bridge.navigationStarted();
        bridge.navigationCommitted(view.url);
        String replacement = token();
        require(!replacement.equals(token), "same URL with a new generation");
        view.confirm("true");
        require(context.batteryReads == 0 && reply.replies.size() == 3, "no late read or reply after navigation");

        JavaScriptReplyProxy fresh = new JavaScriptReplyProxy();
        deliver(message(token, 5, "capabilities", null), ORIGIN, true, reply, false);
        deliver(message(replacement, 1, "capabilities", null), ORIGIN, true, fresh, false);
        require(reply.replies.size() == 3 && fresh.replies.size() == 1, "only the current document discovers");
        bridge.observeGoReply(JSON.object("document", token, "serviceId", service(3), "operation", "battery"));
        deliver(message(replacement, 2, "battery", service(3)), ORIGIN, true, fresh, false);
        require(view.checks.isEmpty(), "obsolete Go callback cannot admit the new document");
        admit(service(3), "battery");
        deliver(message(replacement, 2, "battery", service(3)), ORIGIN, true, fresh, false);
        require(view.checks.size() == 1, "replacement document can admit its own reads");
        WebViewCompat.WebMessageListener late = WebViewCompat.listener;
        bridge.close();
        late.onPostMessage(view, new WebMessageCompat(message(replacement, 3, "capabilities", null), false), Uri.parse(ORIGIN), true, fresh);
        view.confirm("true");
        require(WebViewCompat.listener == null && context.batteryReads == 0 && fresh.replies.size() == 1, "destroy fenced work and replies");
    }

    private void startPick(int id) {
        admit(service(id), "contact-phone");
        send(id, "contact-phone", service(id));
        ValueCallback<String> first = view.checks.element();
        view.confirm("true");
        int replies = reply.replies.size();
        first.onReceiveValue("true");
        require(reply.replies.size() == replies, "duplicate confirmation cannot restart the picker");
        result(id, "started=true");
    }

    private void contactPicker() {
        send(1, "capabilities", null);
        result(1, "contacts/v1=[]");
        context.phonePicker = true;
        send(2, "capabilities", null);
        result(2, "contacts/v1=[single-phone]");
        send(3, "contact-phone", service(3));
        require(view.checks.isEmpty() && context.pickerLaunches == 0, "discovery cannot start a picker");
        admit(service(3), "contact-phone");
        deliver(message(token, 3, "contact-phone", service(3)), ORIGIN, false, reply, false);
        require(view.checks.isEmpty(), "subframe cannot start a picker");
        send(3, "contact-phone", service(3));
        bridge.pause();
        view.confirm("true");
        result(3, "status=cancelled");
        require(context.pickerLaunches == 0, "prelaunch pause fences the picker");
        bridge.resume();

        startPick(4);
        bridge.pause();
        int cancelledCode = context.pickerCode;
        require(bridge.activityResult(cancelledCode, Activity.RESULT_CANCELED, null), "picker cancellation routed");
        context.callbacks.remove().run();
        require(view.checks.isEmpty(), "picker return waits for resume");
        bridge.resume();
        view.confirm("true");
        result(4, "status=cancelled");
        require(!bridge.activityResult(cancelledCode, Activity.RESULT_CANCELED, null), "duplicate callback ignored");
        admit(service(4), "contact-phone");
        send(5, "contact-phone", service(4));
        require(context.pickerLaunches == 1 && view.checks.isEmpty(), "settled picker cannot reopen");

        startPick(5);
        require(!bridge.activityResult(cancelledCode, Activity.RESULT_CANCELED, null), "stale code cannot settle a new picker");
        Intent returned = new Intent();
        returned.pickerResult = JSON.object("status", "denied");
        require(bridge.activityResult(context.pickerCode, Activity.RESULT_OK, returned), "picker result routed");
        workers.remove().run();
        context.callbacks.remove().run();
        view.confirm("true");
        result(5, "status=denied");

        context.phonePicker = false;
        startPick(6);
        context.callbacks.remove().run();
        view.confirm("true");
        result(6, "status=unsupported");
        require(context.pickerLaunches == 2, "provider disappeared before launch");
        context.phonePicker = true;

        returned.pickerResult = JSON.object("status", "completed", "contacts", JSON.object("selected", "Ada"));
        startPick(7);
        require(bridge.activityResult(context.pickerCode, Activity.RESULT_OK, returned), "selected contact routed");
        workers.remove().run();
        context.callbacks.remove().run();
        view.confirm("true");
        result(7, "contacts={selected=Ada}");

        startPick(8);
        bridge.pause();
        require(bridge.activityResult(context.pickerCode, Activity.RESULT_OK, returned), "picker result arrived before resume");
        workers.remove().run();
        context.callbacks.remove().run();
        require(view.checks.isEmpty(), "picker result does not query the paused document");
        bridge.resume();
        require(view.checks.size() == 1, "picker return rechecks the document");
        int beforeRejectedDocument = reply.replies.size();
        view.confirm("false");
        require(reply.replies.size() == beforeRejectedDocument, "document that failed confirmation receives no contact");

        startPick(9);
        require(bridge.activityResult(context.pickerCode, Activity.RESULT_OK, returned), "selected contact queued");
        workers.remove().run();
        context.callbacks.remove().run();
        int replies = reply.replies.size();
        bridge.navigationStarted();
        bridge.navigationCommitted(view.url);
        view.confirm("true");
        require(reply.replies.size() == replies, "queued contact not sent after same-URL document replacement");
        require(!bridge.activityResult(context.pickerCode, Activity.RESULT_OK, returned), "stale result cannot enter the new document");
        bridge.close();
    }

    public static void main(String[] args) {
        require(WebViewServices.attach(new WebView(), new Activity(), Runnable::run, ORIGIN, true) == null &&
                WebViewCompat.listener == null, "unsupported engine has no listener");
        WebViewFeature.supported = true;
        new SnapshotChecks(true).providersAndAdmission();
        new SnapshotChecks(true).refusesOverlappingReads();
        new SnapshotChecks(false).lifecycle();
        new SnapshotChecks(true).contactPicker();
    }
}
