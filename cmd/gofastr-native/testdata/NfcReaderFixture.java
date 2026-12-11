import java.util.concurrent.CompletableFuture;
import java.util.concurrent.TimeUnit;

public class NfcReaderFixture {
    private static final byte[] RAW_UID = new byte[]{0x04, (byte) 0xA1, (byte) 0xB2, (byte) 0xC3, (byte) 0xD4, (byte) 0xE5, (byte) 0xF6};
    private final GofastrActivity host = new GofastrActivity();
    private final NfcReader reader = new NfcReader(host, () -> host.foreground);
    private final List<JSONObject> outcomes = new ArrayList<>();
    private final Object owner = new Object();

    public static void main(String[] args) {
        switch (args[0]) {
            case "provider":
                new NfcReaderFixture().availabilityAndBounds();
                new NfcReaderFixture().decodeRecords();
                new NfcReaderFixture().rejectMalformedAndOversized();
                new NfcReaderFixture().ioErrorsAndNonNdef();
                break;
            case "lifecycle":
                new NfcReaderFixture().lifecycleAndCleanup();
                break;
            case "cancel-during-connect":
                new NfcReaderFixture().cancelDuringConnect();
                break;
            case "cancel-before-connect":
                new NfcReaderFixture().cancelBeforeIO(false);
                break;
            case "cancel-before-read":
                new NfcReaderFixture().cancelBeforeIO(true);
                break;
            default:
                throw new AssertionError("Unknown NFC test group: " + args[0]);
        }
    }

    private void availabilityAndBounds() {
        NfcAdapter adapter = new NfcAdapter();
        adapter.enabled = true;
        NfcAdapter.defaultAdapter = adapter;

        host.enabled = false;
        host.packages.nfc = true;
        require(!NfcReader.available(host), "disabled build advertised NFC");
        reader.perform(request(), true, owner, outcomes::add);
        expect("unsupported");
        require(adapter.enables == 0 && adapter.disables == 0, "disabled build enabled reader mode");

        host.enabled = true;
        host.packages.nfc = false;
        require(!NfcReader.available(host), "missing NFC feature advertised NFC");
        reader.perform(request(), true, owner, outcomes::add);
        expect("unsupported");
        require(adapter.enables == 0 && adapter.disables == 0, "missing NFC feature enabled reader mode");

        host.packages.nfc = true;
        NfcAdapter.defaultAdapter = null;
        require(!NfcReader.available(host), "null default adapter advertised NFC");
        reader.perform(request(), true, owner, outcomes::add);
        expect("unsupported");

        NfcAdapter.defaultAdapter = adapter;
        adapter.enabled = false;
        require(NfcReader.available(host), "disabled NFC setting hid hardware availability");
        reader.perform(request(), true, owner, outcomes::add);
        require(expect("failed").opt("message").toString().toLowerCase().contains("disabled"), "disabled NFC message missing");
        require(adapter.enables == 0 && adapter.disables == 0, "disabled NFC enabled reader mode");

        adapter.enabled = true;
        reader.perform(request(), false, owner, outcomes::add);
        expect("cancelled");
        reader.perform(request(), true, null, outcomes::add);
        expect("cancelled");
        host.foreground = false;
        reader.perform(request(), true, owner, outcomes::add);
        expect("cancelled");
        host.foreground = true;
        require(adapter.enables == 0, "ineligible action enabled reader mode");

        for (JSONObject bad : List.of(
                JSON.object("operation", "write-ndef"),
                request().put("timeoutMillis", -1),
                request().put("timeoutMillis", 30001),
                request().put("maxRecords", -1),
                request().put("maxRecords", 17),
                request().put("maxRecordBytes", -1),
                request().put("maxRecordBytes", 4097))) {
            reader.perform(bad, true, owner, outcomes::add);
            expect("failed");
        }
        require(adapter.enables == 0, "invalid request enabled reader mode");

        // Concurrent session refusal.
        reader.perform(request(), true, owner, outcomes::add);
        require(adapter.enables == 1 && host.dialog.showing, "first read did not start");
        List<JSONObject> concurrent = new ArrayList<>();
        reader.perform(request(), true, owner, concurrent::add);
        require(concurrent.size() == 1 && "failed".equals(concurrent.get(0).opt("status")), "concurrent NFC read was not refused");
        require(adapter.enables == 1 && adapter.disables == 0, "concurrent refusal disturbed active reader");
        require(reader.cancel(), "active read did not cancel");
        expect("cancelled");
        require(adapter.disables == 1 && !host.dialog.showing, "cancel did not disable reader mode");
    }

    private void decodeRecords() {
        NfcAdapter adapter = new NfcAdapter();
        NfcAdapter.defaultAdapter = adapter;

        // 1. Text (UTF-8, UTF-16BE no BOM, UTF-16BE BOM, UTF-16LE BOM), URIs, MIME, External, Unknown, Empty.
        NdefRecord empty = new NdefRecord(NdefRecord.TNF_EMPTY, new byte[0], new byte[0]);
        NdefRecord utf8Text = textRecord(false, "en-US", "Hello\nNFC ✓".getBytes(StandardCharsets.UTF_8));
        NdefRecord utf16BeNoBom = textRecord(true, "fr", "Café".getBytes(StandardCharsets.UTF_16BE));
        byte[] bomBe = concat(new byte[]{(byte) 0xFE, (byte) 0xFF}, "Hi".getBytes(StandardCharsets.UTF_16BE));
        NdefRecord utf16BeBom = textRecord(true, "de", bomBe);
        byte[] bomLe = concat(new byte[]{(byte) 0xFF, (byte) 0xFE}, "LE!".getBytes(StandardCharsets.UTF_16LE));
        NdefRecord utf16LeBom = textRecord(true, "", bomLe);
        NdefRecord uriHttps = uriRecord(0x04, "example.com/tag?x=1");
        NdefRecord uriHttpsWww = uriRecord(0x02, "example.org");
        NdefRecord uriTel = uriRecord(0x05, "+15550100");
        NdefRecord uriNfc = uriRecord(0x23, "wkt:badge");
        NdefRecord uriNone = uriRecord(0x00, "custom://demo");
        NdefRecord absUri = new NdefRecord(NdefRecord.TNF_ABSOLUTE_URI, "https://abs.example/item".getBytes(StandardCharsets.UTF_8), new byte[0]);
        NdefRecord mime = new NdefRecord(NdefRecord.TNF_MIME_MEDIA, "application/json".getBytes(StandardCharsets.US_ASCII), "{\"a\":1}".getBytes(StandardCharsets.UTF_8));
        NdefRecord external = new NdefRecord(NdefRecord.TNF_EXTERNAL_TYPE, "example.com:badge".getBytes(StandardCharsets.UTF_8), new byte[]{1, 2, 3});
        NdefRecord unknown = new NdefRecord(NdefRecord.TNF_UNKNOWN, new byte[0], new byte[]{0x0A, 0x0B});

        NdefMessage message = new NdefMessage(new NdefRecord[]{
                empty, utf8Text, utf16BeNoBom, utf16BeBom, utf16LeBom,
                uriHttps, uriHttpsWww, uriTel, uriNfc, uriNone, absUri,
                mime, external, unknown
        });

        reader.perform(request(), true, owner, outcomes::add);
        require(adapter.flags == (NfcAdapter.FLAG_READER_NFC_A | NfcAdapter.FLAG_READER_NFC_B
                | NfcAdapter.FLAG_READER_NFC_F | NfcAdapter.FLAG_READER_NFC_V
                | NfcAdapter.FLAG_READER_NFC_BARCODE), "unexpected NFC reader flags");
        require(host.main.delay == 10000, "default timeout was not 10000ms");

        Tag tag = new Tag(RAW_UID, new Ndef(message));
        NfcAdapter.ReaderCallback callback = adapter.callback;
        // Deliver twice to verify only the first callback is processed.
        callback.onTagDiscovered(tag);
        callback.onTagDiscovered(tag);
        host.main.drainPosts();

        JSONObject outcome = expect("completed");
        require(adapter.disables == 1 && host.main.deadline == null && !host.dialog.showing, "completion did not release reader mode");
        deliverTag(callback, tag.ndef);
        require(tag.ndef.connects == 1 && tag.ndef.reads == 1 && tag.ndef.closes == 1, "completed request accessed the tag again");
        require(host.main.posted.isEmpty(), "completed request posted another outcome");

        JSONObject nfc = (JSONObject) outcome.opt("nfc");
        String firstTagId = (String) nfc.opt("tagId");
        require(firstTagId != null && firstTagId.matches("nfc-[0-9a-f]{32}"), "invalid opaque tagId: " + firstTagId);
        require(!outcome.toString().toLowerCase().contains("a1b2c3"), "raw UID leaked into outcome");

        JSONArray records = nfc.optJSONArray("records");
        require(records.length() == 13, "expected 13 non-empty records, got " + records.length());
        checkRecord(records, 0, "text", "text", "Hello\nNFC ✓");
        require("en-US".equals(((JSONObject) records.opt(0)).opt("language")), "missing UTF-8 text language");
        checkRecord(records, 1, "text", "text", "Café");
        checkRecord(records, 2, "text", "text", "Hi");
        checkRecord(records, 3, "text", "text", "LE!");
        require(((JSONObject) records.opt(3)).opt("language") == null, "empty language should be omitted");
        checkRecord(records, 4, "uri", "uri", "https://example.com/tag?x=1");
        checkRecord(records, 5, "uri", "uri", "https://www.example.org");
        checkRecord(records, 6, "uri", "uri", "tel:+15550100");
        checkRecord(records, 7, "uri", "uri", "urn:nfc:wkt:badge");
        checkRecord(records, 8, "uri", "uri", "custom://demo");
        checkRecord(records, 9, "uri", "uri", "https://abs.example/item");
        checkRecord(records, 10, "mime", "mimeType", "application/json");
        require("eyJhIjoxfQ==".equals(((JSONObject) records.opt(10)).opt("payload")), "wrong MIME base64 payload");
        checkRecord(records, 11, "external", "external", "example.com:badge");
        require("AQID".equals(((JSONObject) records.opt(11)).opt("payload")), "wrong external base64 payload");
        require("unknown".equals(((JSONObject) records.opt(12)).opt("kind")) && "Cgs=".equals(((JSONObject) records.opt(12)).opt("payload")), "wrong unknown record");

        // Second read of same tag gets same process-scoped opaque tagId; empty message yields empty records.
        reader.perform(JSON.object("operation", "read-ndef", "timeoutMillis", 2500), true, owner, outcomes::add);
        require(host.main.delay == 2500, "custom timeout ignored");
        adapter.callback.onTagDiscovered(new Tag(RAW_UID, new Ndef(null)));
        host.main.drainPosts();
        JSONObject second = (JSONObject) expect("completed").opt("nfc");
        require(firstTagId.equals(second.opt("tagId")), "opaque tagId was not stable within process");
        require(second.optJSONArray("records").length() == 0, "null NdefMessage should yield empty records");

        // Tag without UID bytes omits tagId.
        reader.perform(request(), true, owner, outcomes::add);
        adapter.callback.onTagDiscovered(new Tag(new byte[0], new Ndef(new NdefMessage(new NdefRecord[]{empty}))));
        host.main.drainPosts();
        JSONObject third = (JSONObject) expect("completed").opt("nfc");
        require(third.opt("tagId") == null && third.optJSONArray("records").length() == 0, "empty tag should omit tagId");
    }

    private void rejectMalformedAndOversized() {
        NfcAdapter adapter = new NfcAdapter();
        NfcAdapter.defaultAdapter = adapter;

        NdefRecord okText = textRecord(false, "en", "ok".getBytes(StandardCharsets.UTF_8));
        byte[] fourKiB = new byte[4096];
        Arrays.fill(fourKiB, (byte) 'a');

        List<NdefMessage> malformedMessages = List.of(
                // Truncated text record (empty payload).
                new NdefMessage(new NdefRecord[]{new NdefRecord(NdefRecord.TNF_WELL_KNOWN, NdefRecord.RTD_TEXT, new byte[0])}),
                // Reserved status bit 6 set.
                new NdefMessage(new NdefRecord[]{new NdefRecord(NdefRecord.TNF_WELL_KNOWN, NdefRecord.RTD_TEXT, new byte[]{0x40})}),
                // Truncated language length.
                new NdefMessage(new NdefRecord[]{new NdefRecord(NdefRecord.TNF_WELL_KNOWN, NdefRecord.RTD_TEXT, new byte[]{0x05, 'e', 'n'})}),
                // Odd byte count in UTF-16 text.
                new NdefMessage(new NdefRecord[]{new NdefRecord(NdefRecord.TNF_WELL_KNOWN, NdefRecord.RTD_TEXT, new byte[]{(byte) 0x82, 'e', 'n', 0x00, 0x41, 0x00})}),
                // Invalid UTF-8 bytes in text.
                new NdefMessage(new NdefRecord[]{textRecord(false, "en", new byte[]{(byte) 0xFF, (byte) 0xFE})}),
                // NUL byte in text.
                new NdefMessage(new NdefRecord[]{textRecord(false, "en", new byte[]{'a', 0, 'b'})}),
                // Truncated URI record.
                new NdefMessage(new NdefRecord[]{new NdefRecord(NdefRecord.TNF_WELL_KNOWN, NdefRecord.RTD_URI, new byte[0])}),
                // Unknown URI prefix code 0x24.
                new NdefMessage(new NdefRecord[]{uriRecord(0x24, "example.com")}),
                // URI with control character (under default 4096-byte limit so control-char guard runs).
                new NdefMessage(new NdefRecord[]{uriRecord(0x04, "example.com/\n")}),
                // Malformed MIME type.
                new NdefMessage(new NdefRecord[]{new NdefRecord(NdefRecord.TNF_MIME_MEDIA, "not-a-mime".getBytes(StandardCharsets.US_ASCII), new byte[]{1})}),
                // Valid MIME type exceeding 256-byte MAX_TYPE_BYTES cap.
                new NdefMessage(new NdefRecord[]{new NdefRecord(NdefRecord.TNF_MIME_MEDIA, ("application/x-" + "a".repeat(250)).getBytes(StandardCharsets.US_ASCII), new byte[]{1})})
        );

        int disables = 0;
        for (NdefMessage bad : malformedMessages) {
            reader.perform(request(), true, owner, outcomes::add);
            adapter.callback.onTagDiscovered(new Tag(RAW_UID, new Ndef(bad)));
            host.main.drainPosts();
            expect("failed");
            disables++;
            require(adapter.disables == disables, "malformed tag did not disable reader mode");
        }

        List<NdefMessage> tightBoundMessages = List.of(
                // Exceeds maxRecords (request asks for 2).
                new NdefMessage(new NdefRecord[]{okText, okText, okText}),
                // Exceeds maxRecordBytes (request asks for 16).
                new NdefMessage(new NdefRecord[]{textRecord(false, "en", "0123456789abcdefX".getBytes(StandardCharsets.UTF_8))})
        );
        for (NdefMessage bad : tightBoundMessages) {
            reader.perform(JSON.object("operation", "read-ndef", "maxRecords", 2, "maxRecordBytes", 16), true, owner, outcomes::add);
            adapter.callback.onTagDiscovered(new Tag(RAW_UID, new Ndef(bad)));
            host.main.drainPosts();
            expect("failed");
            disables++;
            require(adapter.disables == disables, "oversized tag did not disable reader mode");
        }

        // Combined 16 KiB cap exceeded (4 * 4096 + 1 byte = 16385).
        NdefMessage overTotal = new NdefMessage(new NdefRecord[]{
                new NdefRecord(NdefRecord.TNF_UNKNOWN, new byte[0], fourKiB),
                new NdefRecord(NdefRecord.TNF_UNKNOWN, new byte[0], fourKiB),
                new NdefRecord(NdefRecord.TNF_UNKNOWN, new byte[0], fourKiB),
                new NdefRecord(NdefRecord.TNF_UNKNOWN, new byte[0], fourKiB),
                okText,
        });
        reader.perform(request(), true, owner, outcomes::add);
        adapter.callback.onTagDiscovered(new Tag(RAW_UID, new Ndef(overTotal)));
        host.main.drainPosts();
        expect("failed");
        require(adapter.disables == disables + 1, "combined cap failure did not disable reader mode");
    }

    private void ioErrorsAndNonNdef() {
        NfcAdapter adapter = new NfcAdapter();
        NfcAdapter.defaultAdapter = adapter;

        // Non-NDEF tag (Ndef.get returns null).
        reader.perform(request(), true, owner, outcomes::add);
        adapter.callback.onTagDiscovered(new Tag(RAW_UID, null));
        host.main.drainPosts();
        expect("failed");
        require(adapter.disables == 1, "non-NDEF tag did not disable reader mode");

        // Tag I/O error during connect/read still closes Ndef and disables reader mode.
        Ndef failingNdef = new Ndef(null);
        failingNdef.readError = new IOException("tag lost");
        reader.perform(request(), true, owner, outcomes::add);
        adapter.callback.onTagDiscovered(new Tag(RAW_UID, failingNdef));
        host.main.drainPosts();
        expect("failed");
        require(failingNdef.closes == 1 && adapter.disables == 2, "IOException leaked Ndef or reader mode");

        // FormatException during getNdefMessage.
        Ndef corruptNdef = new Ndef(null);
        corruptNdef.formatError = new FormatException("corrupt");
        reader.perform(request(), true, owner, outcomes::add);
        adapter.callback.onTagDiscovered(new Tag(RAW_UID, corruptNdef));
        host.main.drainPosts();
        expect("failed");
        require(corruptNdef.closes == 1 && adapter.disables == 3, "FormatException leaked Ndef or reader mode");

        // Runtime failure in dialog.show() after enableReaderMode still disables reader mode.
        host.dialogShowError = new RuntimeException("bad window token");
        reader.perform(request(), true, owner, outcomes::add);
        host.dialogShowError = null;
        expect("failed");
        require(adapter.disables == 4 && host.main.deadline == null, "dialog.show failure leaked reader mode or deadline");
    }

    private void lifecycleAndCleanup() {
        NfcAdapter adapter = new NfcAdapter();
        NfcAdapter.defaultAdapter = adapter;
        NdefMessage valid = new NdefMessage(new NdefRecord[]{textRecord(false, "en", "late".getBytes(StandardCharsets.UTF_8))});

        for (String reason : List.of("timeout", "dialog", "back", "pause", "owner", "dispose")) {
            reader.perform(request(), true, owner, outcomes::add);
            int beforeDisables = adapter.disables;
            NfcAdapter.ReaderCallback oldCallback = adapter.callback;
            switch (reason) {
                case "timeout":
                    host.main.deadline.run();
                    break;
                case "dialog":
                    host.dialog.negative.run();
                    break;
                case "back":
                    require(reader.cancel(), "Back did not cancel NFC read");
                    break;
                case "pause":
                    reader.pause();
                    break;
                case "owner":
                    reader.ownerLost(new Object());
                    require(outcomes.isEmpty(), "unrelated owner cancelled NFC read");
                    reader.ownerLost(owner);
                    break;
                case "dispose":
                    reader.dispose();
                    break;
            }
            if (!"dispose".equals(reason)) expect("cancelled");
            require(outcomes.isEmpty(), reason + " delivered an unexpected outcome");
            require(adapter.disables == beforeDisables + 1 && host.main.deadline == null && !host.dialog.showing,
                    reason + " did not release NFC reader mode");

            reader.perform(request(), true, owner, outcomes::add);
            Ndef stale = new Ndef(valid);
            deliverTag(oldCallback, stale);
            require(stale.connects == 0 && stale.reads == 0, reason + " let a retired callback access the tag");
            require(host.main.posted.isEmpty(), reason + " let a retired callback post an outcome");

            Ndef current = new Ndef(valid);
            deliverTag(adapter.callback, current);
            host.main.drainPosts();
            expect("completed");
            require(current.connects == 1 && current.reads == 1, "replacement request did not read the tag");
        }

        // A callback can arrive while Android is disabling reader mode.
        reader.perform(request(), true, owner, outcomes::add);
        Ndef stale = new Ndef(valid);
        NfcAdapter.ReaderCallback retiring = adapter.callback;
        adapter.onDisable = () -> deliverTag(retiring, stale);
        reader.cancel();
        expect("cancelled");
        require(stale.connects == 0 && stale.reads == 0, "callback accessed the tag during reader teardown");
        require(host.main.posted.isEmpty(), "callback posted an outcome during reader teardown");
    }

    private void cancelDuringConnect() {
        NfcAdapter adapter = new NfcAdapter();
        NfcAdapter.defaultAdapter = adapter;
        reader.perform(request(), true, owner, outcomes::add);

        CompletableFuture<Void> connecting = new CompletableFuture<>();
        CompletableFuture<Void> resume = new CompletableFuture<>();
        Ndef ndef = new Ndef(null);
        ndef.onConnect = () -> {
            connecting.complete(null);
            waitFor(resume);
        };
        NfcAdapter.ReaderCallback callback = adapter.callback;
        CompletableFuture<Void> delivery = CompletableFuture.runAsync(() -> callback.onTagDiscovered(new Tag(RAW_UID, ndef)));
        waitFor(connecting);
        reader.cancel();
        require(outcomes.isEmpty(), "cancellation settled while connect was still running");
        require(resume.complete(null), "cancellation blocked on connect");
        waitFor(delivery);

        host.main.drainPosts();
        expect("cancelled");
        require(ndef.connects == 1 && ndef.closes == 1, "cancelled connection did not close");
        require(ndef.reads == 0, "callback read NDEF after cancellation during connect");
    }

    private void cancelBeforeIO(boolean connected) {
        NfcAdapter adapter = new NfcAdapter();
        NfcAdapter.defaultAdapter = adapter;
        reader.perform(request(), true, owner, outcomes::add);

        CompletableFuture<Void> beforeIO = new CompletableFuture<>();
        CompletableFuture<Void> resume = new CompletableFuture<>();
        Ndef ndef = new Ndef(null);
        ndef.beforeIO = () -> {
            beforeIO.complete(null);
            waitFor(resume);
        };
        NfcAdapter.ReaderCallback callback = adapter.callback;
        CompletableFuture<Void> delivery = CompletableFuture.runAsync(() -> callback.onTagDiscovered(new Tag(RAW_UID, ndef)));
        waitFor(beforeIO);

        require(ndef.connects == (connected ? 1 : 0) && ndef.reads == 0, "callback paused at the wrong call");
        require(reader.cancel(), "cancellation was refused");
        require(adapter.disables == 1 && host.main.deadline == null && !host.dialog.showing,
                "cancellation did not release reader mode while the callback was paused");
        host.main.drainPosts();
        boolean settled = !outcomes.isEmpty();
        require(resume.complete(null), "cancellation blocked on the NFC callback");
        waitFor(delivery);

        int calls = connected ? ndef.reads : ndef.connects;
        require(!settled || calls == 0, (connected ? "getNdefMessage()" : "connect()") + " started after cancellation settled");
        host.main.drainPosts();
        expect("cancelled");
        require(ndef.closes == 1, "cancelled callback did not close the tag connection");
        if (!connected) require(ndef.reads == 0, "cancelled callback read NDEF after connect");
    }

    private static void deliverTag(NfcAdapter.ReaderCallback callback, Ndef ndef) {
        waitFor(CompletableFuture.runAsync(() -> callback.onTagDiscovered(new Tag(RAW_UID, ndef))));
    }

    private static void waitFor(CompletableFuture<Void> event) {
        event.orTimeout(5, TimeUnit.SECONDS).join();
    }

    private static JSONObject request() {
        return JSON.object("operation", "read-ndef");
    }

    private static NdefRecord textRecord(boolean utf16, String lang, byte[] textBytes) {
        byte[] langBytes = lang.getBytes(StandardCharsets.US_ASCII);
        byte status = (byte) ((utf16 ? 0x80 : 0x00) | (langBytes.length & 0x3F));
        byte[] payload = new byte[1 + langBytes.length + textBytes.length];
        payload[0] = status;
        System.arraycopy(langBytes, 0, payload, 1, langBytes.length);
        System.arraycopy(textBytes, 0, payload, 1 + langBytes.length, textBytes.length);
        return new NdefRecord(NdefRecord.TNF_WELL_KNOWN, NdefRecord.RTD_TEXT, payload);
    }

    private static NdefRecord uriRecord(int prefixCode, String suffix) {
        byte[] suffixBytes = suffix.getBytes(StandardCharsets.UTF_8);
        byte[] payload = new byte[1 + suffixBytes.length];
        payload[0] = (byte) prefixCode;
        System.arraycopy(suffixBytes, 0, payload, 1, suffixBytes.length);
        return new NdefRecord(NdefRecord.TNF_WELL_KNOWN, NdefRecord.RTD_URI, payload);
    }

    private static byte[] concat(byte[] a, byte[] b) {
        byte[] out = new byte[a.length + b.length];
        System.arraycopy(a, 0, out, 0, a.length);
        System.arraycopy(b, 0, out, a.length, b.length);
        return out;
    }

    private static void checkRecord(JSONArray records, int index, String kind, String field, String want) {
        JSONObject rec = (JSONObject) records.opt(index);
        require(kind.equals(rec.opt("kind")) && want.equals(rec.opt(field)),
                "record[" + index + "] = " + rec + ", want kind=" + kind + " " + field + "=" + want);
    }

    private JSONObject expect(String status) {
        require(outcomes.size() == 1 && status.equals(outcomes.get(0).opt("status")), "expected " + status + ", got " + outcomes);
        JSONObject outcome = outcomes.remove(0);
        if (!"completed".equals(status)) require(outcome.opt("nfc") == null, "unsuccessful NFC read leaked payload");
        return outcome;
    }

    static void require(boolean condition, String message) {
        if (!condition) throw new AssertionError(message);
    }
}

final class GofastrActivity {
    final PackageManager packages = new PackageManager();
    final Handler main = new Handler();
    boolean enabled = true, foreground = true;
    AlertDialog dialog;
    RuntimeException dialogShowError;
    boolean nfcEnabled() { return enabled; }
    PackageManager getPackageManager() { return packages; }
}

final class Handler {
    Runnable deadline;
    long delay;
    final List<Runnable> posted = new ArrayList<>();
    boolean post(Runnable task) { posted.add(task); return true; }
    boolean postDelayed(Runnable task, long delay) { this.deadline = task; this.delay = delay; return true; }
    void removeCallbacks(Runnable task) { if (deadline == task) deadline = null; }
    void drainPosts() {
        while (!posted.isEmpty()) posted.remove(0).run();
    }
}

final class PackageManager {
    static final String FEATURE_NFC = "android.hardware.nfc";
    boolean nfc = true;
    boolean hasSystemFeature(String feature) { return FEATURE_NFC.equals(feature) && nfc; }
}

final class NfcAdapter {
    static final int FLAG_READER_NFC_A = 0x1;
    static final int FLAG_READER_NFC_B = 0x2;
    static final int FLAG_READER_NFC_F = 0x4;
    static final int FLAG_READER_NFC_V = 0x8;
    static final int FLAG_READER_NFC_BARCODE = 0x10;
    static NfcAdapter defaultAdapter;
    boolean enabled = true;
    int enables, disables, flags;
    ReaderCallback callback;
    Runnable onDisable;

    interface ReaderCallback {
        void onTagDiscovered(Tag tag);
    }

    static NfcAdapter getDefaultAdapter(GofastrActivity host) { return defaultAdapter; }
    boolean isEnabled() { return enabled; }
    void enableReaderMode(GofastrActivity host, ReaderCallback callback, int flags, Object extras) {
        this.enables++;
        this.callback = callback;
        this.flags = flags;
    }
    void disableReaderMode(GofastrActivity host) {
        this.disables++;
        if (onDisable != null) onDisable.run();
    }
}

final class Tag {
    final byte[] id;
    final Ndef ndef;
    Tag(byte[] id, Ndef ndef) { this.id = id; this.ndef = ndef; }
    byte[] getId() { return id; }
}

final class Ndef {
    final NdefMessage message;
    IOException readError;
    FormatException formatError;
    int connects, reads, closes;
    Runnable onConnect;
    Runnable beforeIO;
    Ndef(NdefMessage message) { this.message = message; }
    static Ndef get(Tag tag) { return tag.ndef; }
    void connect() throws IOException {
        connects++;
        if (onConnect != null) onConnect.run();
        if (readError != null) throw readError;
    }
    NdefMessage getNdefMessage() throws IOException, FormatException {
        reads++;
        if (formatError != null) throw formatError;
        return message;
    }
    void close() throws IOException { closes++; }
}

final class FormatException extends Exception {
    FormatException(String message) { super(message); }
}

final class NdefMessage {
    final NdefRecord[] records;
    NdefMessage(NdefRecord[] records) { this.records = records; }
    NdefRecord[] getRecords() { return records; }
}

final class NdefRecord {
    static final short TNF_EMPTY = 0;
    static final short TNF_WELL_KNOWN = 1;
    static final short TNF_MIME_MEDIA = 2;
    static final short TNF_ABSOLUTE_URI = 3;
    static final short TNF_EXTERNAL_TYPE = 4;
    static final short TNF_UNKNOWN = 5;
    static final byte[] RTD_TEXT = new byte[]{'T'};
    static final byte[] RTD_URI = new byte[]{'U'};
    final short tnf;
    final byte[] type;
    final byte[] payload;
    NdefRecord(short tnf, byte[] type, byte[] payload) {
        this.tnf = tnf;
        this.type = type;
        this.payload = payload;
    }
    short getTnf() { return tnf; }
    byte[] getType() { return type; }
    byte[] getPayload() { return payload; }
}

final class Base64 {
    static final int NO_WRAP = 2;
    static String encodeToString(byte[] data, int flags) {
        return java.util.Base64.getEncoder().encodeToString(data);
    }
}

final class AlertDialog {
    final GofastrActivity host;
    boolean showing;
    Runnable negative;
    AlertDialog(GofastrActivity host) { this.host = host; }
    void show() {
        if (host.dialogShowError != null) throw host.dialogShowError;
        showing = true;
    }
    void dismiss() { showing = false; }
    void setOnCancelListener(Consumer<AlertDialog> cancel) {}
    interface ButtonClick { void click(AlertDialog dialog, int which); }
    static final class Builder {
        final AlertDialog dialog;
        Builder(GofastrActivity host) { host.dialog = dialog = new AlertDialog(host); }
        Builder setMessage(String text) { return this; }
        Builder setNegativeButton(String text, ButtonClick click) { dialog.negative = () -> click.click(dialog, -1); return this; }
        AlertDialog create() { return dialog; }
    }
}

final class Services {
    static JSONObject outcome(String status, String message) { return JSON.object("status", status, "message", message); }
}

final class JSON {
    static JSONObject object(Object... pairs) {
        JSONObject out = new JSONObject();
        for (int i = 0; i < pairs.length; i += 2) out.put((String) pairs[i], pairs[i + 1]);
        return out;
    }
}

final class JSONObject {
    static final Object NULL = new Object();
    final java.util.Map<String, Object> data = new java.util.LinkedHashMap<>();
    JSONObject put(String key, Object value) { data.put(key, value); return this; }
    Object opt(String key) { return data.get(key); }
    JSONArray optJSONArray(String key) { return data.get(key) instanceof JSONArray ? (JSONArray) data.get(key) : null; }
    @Override public String toString() { return data.toString(); }
}

final class JSONArray {
    final java.util.List<Object> data = new java.util.ArrayList<>();
    JSONArray() {}
    void put(Object value) { data.add(value); }
    Object opt(int index) { return data.get(index); }
    int length() { return data.size(); }
    @Override public String toString() { return data.toString(); }
}
