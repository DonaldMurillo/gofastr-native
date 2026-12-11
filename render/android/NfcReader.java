package dev.gofastr.nativeui;

import android.app.AlertDialog;
import android.content.pm.PackageManager;
import android.nfc.FormatException;
import android.nfc.NdefMessage;
import android.nfc.NdefRecord;
import android.nfc.NfcAdapter;
import android.nfc.Tag;
import android.nfc.tech.Ndef;
import android.util.Base64;
import org.json.JSONArray;
import org.json.JSONObject;
import java.io.IOException;
import java.nio.ByteBuffer;
import java.nio.CharBuffer;
import java.nio.charset.CharacterCodingException;
import java.nio.charset.Charset;
import java.nio.charset.CharsetDecoder;
import java.nio.charset.CodingErrorAction;
import java.nio.charset.StandardCharsets;
import java.security.GeneralSecurityException;
import java.security.SecureRandom;
import java.util.Arrays;
import java.util.function.BooleanSupplier;
import java.util.function.Consumer;
import java.util.regex.Pattern;
import javax.crypto.Mac;
import javax.crypto.spec.SecretKeySpec;

/** One foreground NFC NDEF tag read. Lifecycle runs on main; tag I/O runs on the NFC callback thread. */
final class NfcReader {
    static final String CAPABILITY = "nfc/v1";
    static final String READ_NDEF = "read-ndef";
    private static final int DEFAULT_TIMEOUT_MILLIS = 10000;
    private static final int MAX_TIMEOUT_MILLIS = 30000;
    private static final int DEFAULT_MAX_RECORDS = 16;
    private static final int MAX_RECORDS_LIMIT = 16;
    private static final int DEFAULT_MAX_RECORD_BYTES = 4096;
    private static final int MAX_RECORD_BYTES_LIMIT = 4096;
    private static final int MAX_TOTAL_PAYLOAD_BYTES = 16384;
    private static final int MAX_TYPE_BYTES = 256;
    private static final int READER_FLAGS = NfcAdapter.FLAG_READER_NFC_A
            | NfcAdapter.FLAG_READER_NFC_B
            | NfcAdapter.FLAG_READER_NFC_F
            | NfcAdapter.FLAG_READER_NFC_V
            | NfcAdapter.FLAG_READER_NFC_BARCODE;
    private static final Pattern LANGUAGE_CODE = Pattern.compile("[A-Za-z0-9-]{1,63}");
    private static final Pattern MIME_TYPE = Pattern.compile("[A-Za-z0-9!#$&^_.+-]+/[A-Za-z0-9!#$&^_.+-]+(?:;[^\\r\\n\\x00-\\x1f]*)?");
    private static final String[] URI_PREFIXES = {
            "",
            "http://www.",
            "https://www.",
            "http://",
            "https://",
            "tel:",
            "mailto:",
            "ftp://anonymous:anonymous@",
            "ftp://ftp.",
            "ftps://",
            "sftp://",
            "smb://",
            "nfs://",
            "ftp://",
            "dav://",
            "news:",
            "telnet://",
            "imap:",
            "rtsp://",
            "urn:",
            "pop:",
            "sip:",
            "sips:",
            "tftp://",
            "btspp://",
            "btl2cap://",
            "btgoep://",
            "tcpobex://",
            "irdaobex://",
            "file://",
            "urn:epc:id:",
            "urn:epc:tag:",
            "urn:epc:pat:",
            "urn:epc:raw:",
            "urn:epc:",
            "urn:nfc:",
    };

    private final GofastrActivity host;
    private final BooleanSupplier foreground;
    private ReadTask active;

    NfcReader(GofastrActivity host, BooleanSupplier foreground) {
        this.host = host;
        this.foreground = foreground;
    }

    static boolean available(GofastrActivity host) {
        return adapter(host) != null;
    }

    private static NfcAdapter adapter(GofastrActivity host) {
        if (!host.nfcEnabled()
                || !host.getPackageManager().hasSystemFeature(PackageManager.FEATURE_NFC)) return null;
        return NfcAdapter.getDefaultAdapter(host);
    }

    void perform(JSONObject request, boolean admittedAction, Object owner, Consumer<JSONObject> callback) {
        NfcAdapter adapter = adapter(host);
        if (adapter == null) {
            callback.accept(Services.outcome("unsupported", "NFC tag reading is unavailable on this build or device."));
            return;
        }
        if (!admittedAction || owner == null || !foreground.getAsBoolean()) {
            callback.accept(cancelled());
            return;
        }
        if (active != null) {
            callback.accept(Services.outcome("failed", "An NFC tag read is already running."));
            return;
        }
        ReadTask task;
        try {
            task = new ReadTask(request, adapter, owner, callback);
        } catch (IllegalArgumentException error) {
            callback.accept(Services.outcome("failed", "The NFC read request limits are invalid."));
            return;
        }
        boolean enabled;
        try {
            enabled = adapter.isEnabled();
        } catch (RuntimeException error) {
            callback.accept(Services.outcome("failed", "NFC availability could not be checked."));
            return;
        }
        if (!enabled) {
            callback.accept(disabled());
            return;
        }
        active = task;
        start(task);
    }

    private void start(ReadTask task) {
        task.deadline = () -> finish(task, timedOut());
        host.main.postDelayed(task.deadline, task.timeoutMillis);
        try {
            task.adapter.enableReaderMode(host, tag -> handleTag(task, tag), READER_FLAGS, null);
            task.readerActive = true;
            if (active != task) {
                disableReader(task);
                return;
            }
            task.dialog = new AlertDialog.Builder(host)
                    .setMessage("Hold an NFC tag near this device…")
                    .setNegativeButton("Cancel", (dialog, which) -> finish(task, cancelled()))
                    .create();
            task.dialog.setOnCancelListener(dialog -> finish(task, cancelled()));
            task.dialog.show();
        } catch (SecurityException error) {
            finish(task, Services.outcome("denied", "NFC access was denied."));
        } catch (RuntimeException error) {
            boolean enabled = false;
            try { enabled = task.adapter.isEnabled(); } catch (RuntimeException ignored) {}
            finish(task, enabled ? Services.outcome("failed", "NFC tag reading could not start.") : disabled());
        }
    }

    private void handleTag(ReadTask task, Tag tag) {
        if (!task.beginRead()) return;
        JSONObject outcome = null;
        try {
            outcome = readTag(task, tag);
        } finally {
            task.endRead();
            JSONObject result = outcome;
            host.main.post(() -> {
                if (task.retired()) settle(task);
                else if (result != null) finish(task, result);
            });
        }
    }

    private JSONObject readTag(ReadTask task, Tag tag) {
        if (tag == null) return Services.outcome("failed", "No NFC tag was detected.");
        Ndef ndef = Ndef.get(tag);
        if (ndef == null) return Services.outcome("failed", "The tag does not support NDEF.");
        if (task.retired()) return null;
        NdefMessage message;
        try {
            ndef.connect();
            if (task.retired()) return null;
            message = ndef.getNdefMessage();
        } catch (IOException | FormatException | RuntimeException error) {
            return Services.outcome("failed", "Could not read NDEF data from the NFC tag.");
        } finally {
            try { ndef.close(); } catch (IOException | RuntimeException ignored) {}
        }
        if (task.retired()) return null;
        try {
            JSONArray decoded = decodeMessage(message, task.maxRecords, task.maxRecordBytes);
            String id = opaqueTagId(tag.getId());
            JSONObject payload = id.isEmpty() ? JSON.object("records", decoded) : JSON.object("tagId", id, "records", decoded);
            return JSON.object("status", "completed", "nfc", payload);
        } catch (IllegalArgumentException error) {
            return Services.outcome("failed", error.getMessage());
        } catch (GeneralSecurityException error) {
            return Services.outcome("failed", "Could not construct an opaque NFC tag identifier.");
        }
    }

    static JSONArray decodeMessage(NdefMessage message, int maxRecords, int maxRecordBytes) {
        JSONArray out = new JSONArray();
        if (message == null) return out;
        NdefRecord[] records = message.getRecords();
        if (records == null) return out;
        int totalBytes = 0;
        for (NdefRecord record : records) {
            if (record == null) throw new IllegalArgumentException("The NFC tag contains a null NDEF record.");
            short tnf = record.getTnf();
            if (tnf == NdefRecord.TNF_EMPTY) continue;
            if (out.length() >= maxRecords) {
                throw new IllegalArgumentException("The NFC tag exceeds the requested NDEF record limit.");
            }
            byte[] type = nonNull(record.getType());
            byte[] payload = nonNull(record.getPayload());
            DecodedRecord decoded = decodeRecord(tnf, type, payload, maxRecordBytes);
            totalBytes += decoded.sizeBytes;
            if (totalBytes > MAX_TOTAL_PAYLOAD_BYTES) {
                throw new IllegalArgumentException("The NFC tag exceeds the 16 KiB NDEF payload limit.");
            }
            out.put(decoded.json);
        }
        return out;
    }

    private static DecodedRecord decodeRecord(short tnf, byte[] type, byte[] payload, int maxRecordBytes) {
        if (tnf == NdefRecord.TNF_WELL_KNOWN && Arrays.equals(type, NdefRecord.RTD_TEXT)) {
            return decodeTextRecord(payload, maxRecordBytes);
        }
        if (tnf == NdefRecord.TNF_WELL_KNOWN && Arrays.equals(type, NdefRecord.RTD_URI)) {
            return decodeWellKnownURI(payload, maxRecordBytes);
        }
        if (tnf == NdefRecord.TNF_ABSOLUTE_URI) {
            return decodeAbsoluteURI(type, payload, maxRecordBytes);
        }
        if (tnf == NdefRecord.TNF_MIME_MEDIA) {
            return decodeMimeRecord(type, payload, maxRecordBytes);
        }
        if (tnf == NdefRecord.TNF_EXTERNAL_TYPE) {
            return decodeExternalRecord(type, payload, maxRecordBytes);
        }
        if (tnf == NdefRecord.TNF_UNKNOWN || tnf == NdefRecord.TNF_WELL_KNOWN) {
            return decodeBinaryRecord("unknown", null, null, payload, maxRecordBytes);
        }
        throw new IllegalArgumentException("The NFC tag contains an unsupported NDEF record type.");
    }

    private static DecodedRecord decodeTextRecord(byte[] payload, int maxRecordBytes) {
        if (payload.length < 1) throw new IllegalArgumentException("Truncated NDEF text record.");
        int status = payload[0] & 0xFF;
        if ((status & 0x40) != 0) throw new IllegalArgumentException("Invalid NDEF text record header.");
        boolean utf16 = (status & 0x80) != 0;
        int langLen = status & 0x3F;
        if (1 + langLen > payload.length) throw new IllegalArgumentException("Truncated NDEF text record language.");
        String language = decodeStrict(payload, 1, langLen, StandardCharsets.US_ASCII, "Invalid NDEF text language.");
        if (!language.isEmpty() && !LANGUAGE_CODE.matcher(language).matches()) {
            throw new IllegalArgumentException("Invalid NDEF text language code.");
        }
        int textOffset = 1 + langLen;
        int textBytes = payload.length - textOffset;
        String text;
        if (utf16) {
            if ((textBytes & 1) != 0) throw new IllegalArgumentException("Truncated UTF-16 NDEF text record.");
            if (textBytes > maxRecordBytes * 2 + 2) throw new IllegalArgumentException("NDEF text record exceeds byte limit.");
            Charset charset = StandardCharsets.UTF_16BE;
            if (textBytes >= 2 && payload[textOffset] == (byte) 0xFF && payload[textOffset + 1] == (byte) 0xFE) {
                charset = StandardCharsets.UTF_16LE;
                textOffset += 2;
                textBytes -= 2;
            } else if (textBytes >= 2 && payload[textOffset] == (byte) 0xFE && payload[textOffset + 1] == (byte) 0xFF) {
                textOffset += 2;
                textBytes -= 2;
            }
            text = decodeStrict(payload, textOffset, textBytes, charset, "Invalid UTF-16 NDEF text payload.");
        } else {
            if (textBytes > maxRecordBytes) throw new IllegalArgumentException("NDEF text record exceeds byte limit.");
            text = decodeStrict(payload, textOffset, textBytes, StandardCharsets.UTF_8, "Invalid UTF-8 NDEF text payload.");
        }
        if (text.indexOf('\0') >= 0) throw new IllegalArgumentException("NDEF text record contains NUL bytes.");
        int utf8Bytes = text.getBytes(StandardCharsets.UTF_8).length;
        if (utf8Bytes > maxRecordBytes) throw new IllegalArgumentException("NDEF text record exceeds byte limit.");
        JSONObject json = language.isEmpty()
                ? JSON.object("kind", "text", "text", text)
                : JSON.object("kind", "text", "language", language, "text", text);
        return new DecodedRecord(json, utf8Bytes);
    }

    private static DecodedRecord decodeWellKnownURI(byte[] payload, int maxRecordBytes) {
        if (payload.length < 1) throw new IllegalArgumentException("Truncated NDEF URI record.");
        int code = payload[0] & 0xFF;
        if (code >= URI_PREFIXES.length) throw new IllegalArgumentException("Unknown NDEF URI prefix code.");
        int suffixLen = payload.length - 1;
        if (suffixLen > maxRecordBytes) throw new IllegalArgumentException("NDEF URI record exceeds byte limit.");
        String suffix = decodeStrict(payload, 1, suffixLen, StandardCharsets.UTF_8, "Invalid UTF-8 NDEF URI payload.");
        String uri = URI_PREFIXES[code] + suffix;
        return validateURI(uri, maxRecordBytes);
    }

    private static DecodedRecord decodeAbsoluteURI(byte[] type, byte[] payload, int maxRecordBytes) {
        if (type.length == 0 || type.length > maxRecordBytes || payload.length > maxRecordBytes) {
            throw new IllegalArgumentException("Invalid or oversized absolute URI NDEF record.");
        }
        String uri = decodeStrict(type, 0, type.length, StandardCharsets.UTF_8, "Invalid UTF-8 absolute URI NDEF record.");
        return validateURI(uri, maxRecordBytes);
    }

    private static DecodedRecord validateURI(String uri, int maxRecordBytes) {
        if (uri.isEmpty() || hasControlChar(uri)) throw new IllegalArgumentException("Invalid NDEF URI record.");
        int utf8Bytes = uri.getBytes(StandardCharsets.UTF_8).length;
        if (utf8Bytes > maxRecordBytes) throw new IllegalArgumentException("NDEF URI record exceeds byte limit.");
        return new DecodedRecord(JSON.object("kind", "uri", "uri", uri), utf8Bytes);
    }

    private static DecodedRecord decodeMimeRecord(byte[] type, byte[] payload, int maxRecordBytes) {
        if (type.length == 0 || type.length > MAX_TYPE_BYTES) throw new IllegalArgumentException("Invalid NDEF MIME type.");
        String mimeType = decodeStrict(type, 0, type.length, StandardCharsets.US_ASCII, "Invalid NDEF MIME type.");
        if (!MIME_TYPE.matcher(mimeType).matches() || hasControlChar(mimeType)) {
            throw new IllegalArgumentException("Malformed NDEF MIME type.");
        }
        return decodeBinaryRecord("mime", "mimeType", mimeType, payload, maxRecordBytes);
    }

    private static DecodedRecord decodeExternalRecord(byte[] type, byte[] payload, int maxRecordBytes) {
        if (type.length == 0 || type.length > MAX_TYPE_BYTES) throw new IllegalArgumentException("Invalid NDEF external type.");
        String external = decodeStrict(type, 0, type.length, StandardCharsets.UTF_8, "Invalid NDEF external type.");
        if (external.isEmpty() || hasControlChar(external) || external.getBytes(StandardCharsets.UTF_8).length > MAX_TYPE_BYTES) {
            throw new IllegalArgumentException("Invalid NDEF external type.");
        }
        return decodeBinaryRecord("external", "external", external, payload, maxRecordBytes);
    }

    private static DecodedRecord decodeBinaryRecord(String kind, String typeField, String typeValue, byte[] payload, int maxRecordBytes) {
        if (payload.length > maxRecordBytes) throw new IllegalArgumentException("NDEF record payload exceeds byte limit.");
        JSONObject json;
        if (typeField != null && payload.length > 0) {
            json = JSON.object("kind", kind, typeField, typeValue, "payload", Base64.encodeToString(payload, Base64.NO_WRAP));
        } else if (typeField != null) {
            json = JSON.object("kind", kind, typeField, typeValue);
        } else if (payload.length > 0) {
            json = JSON.object("kind", kind, "payload", Base64.encodeToString(payload, Base64.NO_WRAP));
        } else {
            json = JSON.object("kind", kind);
        }
        return new DecodedRecord(json, payload.length);
    }

    private static String decodeStrict(byte[] bytes, int offset, int length, Charset charset, String errorMessage) {
        CharsetDecoder decoder = charset.newDecoder()
                .onMalformedInput(CodingErrorAction.REPORT)
                .onUnmappableCharacter(CodingErrorAction.REPORT);
        try {
            CharBuffer out = decoder.decode(ByteBuffer.wrap(bytes, offset, length));
            return out.toString();
        } catch (CharacterCodingException error) {
            throw new IllegalArgumentException(errorMessage);
        }
    }

    private static boolean hasControlChar(String text) {
        for (int i = 0; i < text.length(); i++) {
            if (Character.isISOControl(text.charAt(i))) return true;
        }
        return false;
    }

    private static byte[] nonNull(byte[] data) {
        return data == null ? new byte[0] : data;
    }

    void pause() {
        cancel();
    }

    void ownerLost(Object owner) {
        if (active != null && active.owner == owner) cancel();
    }

    boolean cancel() {
        if (active == null) return false;
        finish(active, cancelled());
        return true;
    }

    void dispose() {
        if (active == null) return;
        active.outcome = null;
        finish(active, null);
    }

    private void finish(ReadTask task, JSONObject outcome) {
        if (active != task || task.retired()) return;
        task.outcome = outcome;
        if (!release(task)) settle(task);
    }

    private void settle(ReadTask task) {
        if (active != task) return;
        active = null;
        if (task.outcome != null) task.callback.accept(task.outcome);
    }

    private boolean release(ReadTask task) {
        // Stop admitting callbacks before disabling reader mode. An admitted callback
        // may already be between a retirement check and a tag call. Let it close
        // the connection before settling, without waiting on tag I/O on main.
        boolean reading = task.retire();
        if (task.deadline != null) host.main.removeCallbacks(task.deadline);
        disableReader(task);
        if (task.dialog != null) task.dialog.dismiss();
        return reading;
    }

    private void disableReader(ReadTask task) {
        if (!task.readerActive) return;
        task.readerActive = false;
        try { task.adapter.disableReaderMode(host); }
        catch (RuntimeException ignored) { /* The NFC service or activity state may have changed. */ }
    }

    private static JSONObject cancelled() { return Services.outcome("cancelled", "NFC tag read cancelled."); }
    private static JSONObject timedOut() { return Services.outcome("cancelled", "NFC tag read timed out."); }
    private static JSONObject disabled() { return Services.outcome("failed", "NFC is disabled in system settings."); }

    private static String opaqueTagId(byte[] rawId) throws GeneralSecurityException {
        if (rawId == null || rawId.length == 0) return "";
        Mac mac = Mac.getInstance("HmacSHA256");
        mac.init(SessionKey.KEY);
        byte[] digest = mac.doFinal(rawId);
        StringBuilder id = new StringBuilder("nfc-");
        for (int i = 0; i < 16; i++) {
            id.append(Character.forDigit((digest[i] >> 4) & 15, 16));
            id.append(Character.forDigit(digest[i] & 15, 16));
        }
        return id.toString();
    }

    private static final class SessionKey {
        static final SecretKeySpec KEY = create();

        private static SecretKeySpec create() {
            byte[] bytes = new byte[32];
            new SecureRandom().nextBytes(bytes);
            return new SecretKeySpec(bytes, "HmacSHA256");
        }
    }

    private static final class DecodedRecord {
        final JSONObject json;
        final int sizeBytes;

        DecodedRecord(JSONObject json, int sizeBytes) {
            this.json = json;
            this.sizeBytes = sizeBytes;
        }
    }

    private enum ReadState { WAITING, READING, READ_FINISHED, RETIRED }

    private static final class ReadTask {
        final NfcAdapter adapter;
        final Object owner;
        final Consumer<JSONObject> callback;
        final int timeoutMillis;
        final int maxRecords;
        final int maxRecordBytes;
        private volatile ReadState state = ReadState.WAITING;
        boolean readerActive;
        AlertDialog dialog;
        Runnable deadline;
        JSONObject outcome;

        boolean retired() { return state == ReadState.RETIRED; }

        synchronized boolean beginRead() {
            if (state != ReadState.WAITING) return false;
            state = ReadState.READING;
            return true;
        }

        synchronized void endRead() {
            if (state == ReadState.READING) state = ReadState.READ_FINISHED;
        }

        synchronized boolean retire() {
            boolean reading = state == ReadState.READING;
            state = ReadState.RETIRED;
            return reading;
        }

        ReadTask(JSONObject request, NfcAdapter adapter, Object owner, Consumer<JSONObject> callback) {
            this.adapter = adapter;
            this.owner = owner;
            this.callback = callback;
            if (request == null || !READ_NDEF.equals(request.opt("operation"))) {
                throw new IllegalArgumentException("Invalid NFC operation");
            }
            timeoutMillis = boundedInt(request, "timeoutMillis", DEFAULT_TIMEOUT_MILLIS, MAX_TIMEOUT_MILLIS);
            maxRecords = boundedInt(request, "maxRecords", DEFAULT_MAX_RECORDS, MAX_RECORDS_LIMIT);
            maxRecordBytes = boundedInt(request, "maxRecordBytes", DEFAULT_MAX_RECORD_BYTES, MAX_RECORD_BYTES_LIMIT);
        }

        private static int boundedInt(JSONObject request, String key, int defaultValue, int max) {
            Object value = request.opt(key);
            if (value == null || value == JSONObject.NULL) return defaultValue;
            if (!(value instanceof Integer)) throw new IllegalArgumentException("Invalid NFC numeric limit");
            int number = (Integer) value;
            if (number == 0) return defaultValue;
            if (number < 1 || number > max) throw new IllegalArgumentException("NFC limit out of bounds");
            return number;
        }
    }
}
