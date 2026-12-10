public class AndroidClipboardFixture {
    public static void main(String[] args) {
        new AndroidClipboardFixture().checkClipboard();
    }

    private boolean foreground, destroyed, navigationPending;
    private long clipboardGeneration;
    private boolean finishing;
    private Object presentation;
    private Frame current = new Frame();

    private boolean isFinishing() { return finishing; }

    private void checkClipboard() {
        ClipboardManager manager = new ClipboardManager();
        ClipboardAccess clipboard = new ClipboardAccess(new Context(manager));
        JSONObject read = JSON.object("operation", "read");
        check(ClipboardAccess.isRead(JSON.object("clipboard", read)), "read dispatch");
        check(!ClipboardAccess.isRead(JSON.object("clipboard", JSON.object("text", ""))), "legacy write dispatch");
        check(clipboard.operations().equals(List.of("read", "write")), "discovery");
        check(manager.reads == 0 && manager.writes == 0, "discovery touched contents");
        ClipboardAccess unavailable = new ClipboardAccess(new Context(null));
        check(unavailable.operations().isEmpty(), "missing manager advertised support");
        expect(unavailable.perform(read, () -> true), "unsupported", null);

        String sample = "caf\u00e9\n\ud83d\ude03";
        manager.clip = ClipData.newPlainText("", sample);
        expect(clipboard.perform(read, null), "cancelled", null);
        Frame source = current;
        BooleanSupplier background = clipboardOwner(source);
        foreground = true;
        expect(clipboard.perform(read, background), "cancelled", null);
        source.scroll.focused = false;
        BooleanSupplier unfocused = clipboardOwner(source);
        source.scroll.focused = true;
        expect(clipboard.perform(read, unfocused), "cancelled", null);
        BooleanSupplier focusLost = clipboardOwner(source);
        clipboardGeneration++;
        expect(clipboard.perform(read, focusLost), "cancelled", null);
        BooleanSupplier screenChanged = clipboardOwner(source);
        current = new Frame();
        expect(clipboard.perform(read, screenChanged), "cancelled", null);
        current = source;
        BooleanSupplier instanceChanged = clipboardOwner(source);
        source.instance = "reopened";
        expect(clipboard.perform(read, instanceChanged), "cancelled", null);
        BooleanSupplier covered = clipboardOwner(source);
        presentation = new Object();
        expect(clipboard.perform(read, covered), "cancelled", null);
        presentation = null;
        check(manager.reads == 0, "an unowned action opened the clipboard");

        BooleanSupplier owner = clipboardOwner(source);
        expect(clipboard.perform(read, owner), "completed", sample);
        check(manager.reads == 1, "read did not fetch exactly one clip");
        manager.onRead = () -> clipboardGeneration++;
        expect(clipboard.perform(read, owner), "cancelled", null);
        manager.onRead = () -> {};
        check(manager.reads == 2, "loss of focus caused a retry");

        owner = clipboardOwner(source);
        expect(clipboard.perform(read, owner), "completed", sample);
        verifyClip(clipboard, manager, owner, null, "failed", null);
        verifyClip(clipboard, manager, owner, new ClipData(true), "failed", null);
        verifyClip(clipboard, manager, owner, new ClipData(false, new ClipData.Item("disguised")), "failed", null);
        verifyClip(clipboard, manager, owner, new ClipData(true, new ClipData.Item("first"), new ClipData.Item("second")), "failed", null);
        verifyClip(clipboard, manager, owner, new ClipData(true, new ClipData.Item("external", new Object(), null)), "failed", null);
        verifyClip(clipboard, manager, owner, new ClipData(true, new ClipData.Item("intent", null, new Object())), "failed", null);
        verifyClip(clipboard, manager, owner, new ClipData(true, new ClipData.Item(null)), "failed", null);
        verifyClip(clipboard, manager, owner, ClipData.newPlainText("", ""), "completed", "");
        verifyClip(clipboard, manager, owner, ClipData.newPlainText("", "contains\0NUL"), "failed", null);
        verifyClip(clipboard, manager, owner, ClipData.newPlainText("", "\ud800broken"), "failed", null);
        verifyClip(clipboard, manager, owner, ClipData.newPlainText("", "\udc00"), "failed", null);
        int max = 64 << 10;
        String boundary = "\ud83d\ude03".repeat(max / 4);
        verifyClip(clipboard, manager, owner, ClipData.newPlainText("", boundary), "completed", boundary);
        verifyClip(clipboard, manager, owner, ClipData.newPlainText("", boundary + "x"), "failed", null);
        verifyClip(clipboard, manager, owner, ClipData.newPlainText("", new OversizedText()), "failed", null);
        manager.onRead = () -> { throw new SecurityException("private clipboard data"); };
        expect(clipboard.perform(read, owner), "denied", null);
        manager.onRead = () -> { throw new IllegalStateException("private clipboard data"); };
        expect(clipboard.perform(read, owner), "failed", null);
        manager.onRead = () -> {};

        int reads = manager.reads;
        expect(clipboard.perform(JSON.object("operation", "read-image"), owner), "unsupported", null);
        check(manager.writes == 0 && manager.clears == 0, "unknown operation wrote to clipboard");
        expect(clipboard.perform(JSON.object("text", "legacy copy"), null), "completed", null);
        check(manager.clip.getItemAt(0).getText().equals("legacy copy"), "legacy write");
        expect(clipboard.perform(JSON.object("operation", "write", "text", "explicit copy"), null), "completed", null);
        check(manager.clip.getItemAt(0).getText().equals("explicit copy"), "explicit write");
        Build.VERSION.SDK_INT = 28;
        expect(clipboard.perform(JSON.object("operation", "write", "text", ""), null), "completed", null);
        check(manager.clip == null && manager.clears == 1, "clear on API 28");
        Build.VERSION.SDK_INT = 24;
        expect(clipboard.perform(JSON.object("text", ""), null), "completed", null);
        check(manager.clip.getItemAt(0).getText().equals("") && manager.clears == 1, "clear on API 24");
        check(manager.reads == reads, "write, clear or unsupported operation read the clipboard");
    }

    private static void verifyClip(ClipboardAccess clipboard, ClipboardManager manager, BooleanSupplier owner,
                                   ClipData clip, String status, String text) {
        int reads = manager.reads;
        manager.clip = clip;
        expect(clipboard.perform(JSON.object("operation", "read"), owner), status, text);
        check(manager.reads == reads + 1, "expected one clipboard lookup");
    }

    private static void expect(JSONObject result, String status, String text) {
        check(status.equals(result.optString("status")), "expected " + status + ", got " + result.optString("status"));
        JSONObject content = result.optJSONObject("clipboard");
        if (text == null) check(content == null, "unexpected clipboard result");
        else check(content != null && text.equals(content.values.get("text")), "missing or changed clipboard text");
        check(!result.optString("message").contains("private clipboard data"), "exception text escaped");
    }

    private static void check(boolean condition, String message) {
        if (!condition) throw new AssertionError(message);
    }

    private static final class Frame {
        final Scroll scroll = new Scroll();
        String instance = "opened";
        boolean retired;
    }

    private static final class Scroll {
        boolean focused = true;
        boolean isAttachedToWindow() { return true; }
        boolean hasWindowFocus() { return focused; }
    }

    private static final class Context {
        final ClipboardManager manager;
        Context(ClipboardManager manager) { this.manager = manager; }
        <T> T getSystemService(Class<T> type) { return type.cast(manager); }
    }

    private static final class ClipboardManager {
        int reads, writes, clears;
        ClipData clip;
        Runnable onRead = () -> {};

        ClipData getPrimaryClip() { reads++; onRead.run(); return clip; }
        void setPrimaryClip(ClipData clip) { writes++; this.clip = clip; }
        void clearPrimaryClip() { clears++; clip = null; }
    }

    private static final class ClipDescription {
        static final String MIMETYPE_TEXT_PLAIN = "text/plain";
        final boolean plain;
        ClipDescription(boolean plain) { this.plain = plain; }
        boolean hasMimeType(String type) { return plain && MIMETYPE_TEXT_PLAIN.equals(type); }
    }

    private static final class ClipData {
        final ClipDescription description;
        final Item[] items;
        ClipData(boolean plain, Item... items) { description = new ClipDescription(plain); this.items = items; }
        static ClipData newPlainText(String label, CharSequence text) { return new ClipData(true, new Item(text)); }
        ClipDescription getDescription() { return description; }
        int getItemCount() { return items.length; }
        Item getItemAt(int index) { check(index == 0, "unexpected clip index"); return items[index]; }

        static final class Item {
            final CharSequence text;
            final Object uri, intent;
            Item(CharSequence text) { this(text, null, null); }
            Item(CharSequence text, Object uri, Object intent) { this.text = text; this.uri = uri; this.intent = intent; }
            CharSequence getText() { return text; }
            Object getUri() { return uri; }
            Object getIntent() { return intent; }
        }
    }

    private static final class OversizedText implements CharSequence {
        @Override public int length() { return (64 << 10) + 1; }
        @Override public char charAt(int index) { throw new AssertionError("oversized text inspected"); }
        @Override public CharSequence subSequence(int start, int end) { throw new AssertionError("oversized text sliced"); }
        @Override public String toString() { throw new AssertionError("oversized text copied"); }
    }

    private static final class Build {
        static final class VERSION { static int SDK_INT; }
    }

    private static final class JSONObject {
        final java.util.Map<String, Object> values = new java.util.HashMap<>();
        String optString(String key) { return (String) values.getOrDefault(key, ""); }
        JSONObject optJSONObject(String key) { return (JSONObject) values.get(key); }
    }

    private static final class JSON {
        static JSONObject object(Object... pairs) {
            JSONObject result = new JSONObject();
            for (int i = 0; i < pairs.length; i += 2) result.values.put((String) pairs[i], pairs[i + 1]);
            return result;
        }
    }

    private static final class Services {
        static JSONObject outcome(String status, String message) { return JSON.object("status", status, "message", message); }
    }

    // Production clipboard adapter and ownership checks
}
