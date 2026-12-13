package dev.gofastr.nativeui;

import android.app.AlertDialog;
import android.content.pm.PackageManager;
import android.nfc.FormatException;
import android.nfc.NdefMessage;
import android.nfc.NdefRecord;
import android.nfc.NfcAdapter;
import android.nfc.Tag;
import android.nfc.tech.Ndef;
import android.nfc.tech.NdefFormatable;
import android.util.Base64;
import org.json.JSONArray;
import org.json.JSONObject;
import java.io.IOException;
import java.nio.ByteBuffer;
import java.nio.CharBuffer;
import java.nio.charset.CharacterCodingException;
import java.nio.charset.Charset;
import java.nio.charset.CharsetDecoder;
import java.nio.charset.CharsetEncoder;
import java.nio.charset.CodingErrorAction;
import java.nio.charset.StandardCharsets;
import java.security.GeneralSecurityException;
import java.security.SecureRandom;
import java.util.Arrays;
import java.util.Iterator;
import java.util.List;
import java.util.function.BooleanSupplier;
import java.util.function.Consumer;
import java.util.regex.Pattern;
import javax.crypto.Mac;
import javax.crypto.spec.SecretKeySpec;

/** One foreground NFC NDEF tag read or write. Lifecycle runs on main; tag I/O runs on the NFC callback thread. */
final class NfcReader {
    static final String CAPABILITY = "nfc/v1";
    static final String READ_NDEF = "read-ndef";
    static final String WRITE_NDEF = "write-ndef";
    private static final int DEFAULT_TIMEOUT_MILLIS = 10000;
    private static final int MAX_TIMEOUT_MILLIS = 30000;
    private static final int DEFAULT_MAX_RECORDS = 16;
    private static final int MAX_RECORDS_LIMIT = 16;
    private static final int DEFAULT_MAX_RECORD_BYTES = 4096;
    private static final int MAX_RECORD_BYTES_LIMIT = 4096;
    private static final int MAX_TOTAL_PAYLOAD_BYTES = 16384;
    private static final int MAX_TYPE_BYTES = 256;
    private static final int MAX_WRITE_TYPE_BYTES = 255;
    private static final int MAX_ENCODED_MESSAGE_BYTES = 24576;
    private static final int MAX_BASE64_PAYLOAD_CHARS = ((MAX_RECORD_BYTES_LIMIT + 2) / 3) * 4;
    private static final int READER_FLAGS = NfcAdapter.FLAG_READER_NFC_A
            | NfcAdapter.FLAG_READER_NFC_B
            | NfcAdapter.FLAG_READER_NFC_F
            | NfcAdapter.FLAG_READER_NFC_V
            | NfcAdapter.FLAG_READER_NFC_BARCODE;
    private static final Pattern LANGUAGE_CODE = Pattern.compile("[A-Za-z0-9-]{1,63}");
    private static final Pattern WRITE_LANGUAGE_CODE = Pattern.compile("[A-Za-z0-9](?:[A-Za-z0-9-]{0,61}[A-Za-z0-9])?");
    private static final Pattern MIME_TYPE = Pattern.compile("[A-Za-z0-9!#$&^_.+-]+/[A-Za-z0-9!#$&^_.+-]+(?:;[^\\r\\n\\x00-\\x1f]*)?");
    private static final Pattern EXTERNAL_DOMAIN = Pattern.compile("[A-Za-z0-9](?:[A-Za-z0-9.-]*[A-Za-z0-9])?");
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
    private NfcTask active;

    NfcReader(GofastrActivity host, BooleanSupplier foreground) {
        this.host = host;
        this.foreground = foreground;
    }

    static boolean available(GofastrActivity host) {
        return adapter(host) != null;
    }

    static List<String> operations() {
        return Arrays.asList(READ_NDEF, WRITE_NDEF);
    }

    private static NfcAdapter adapter(GofastrActivity host) {
        if (!host.nfcEnabled()
                || !host.getPackageManager().hasSystemFeature(PackageManager.FEATURE_NFC)) return null;
        return NfcAdapter.getDefaultAdapter(host);
    }

    void perform(JSONObject request, boolean admittedAction, Object owner, Consumer<JSONObject> callback) {
        NfcAdapter adapter = adapter(host);
        if (adapter == null) {
            callback.accept(Services.outcome("unsupported", "NFC tag operations are unavailable on this build or device."));
            return;
        }
        boolean writeOp = request != null && WRITE_NDEF.equals(request.opt("operation"));
        if (!admittedAction || owner == null || !foreground.getAsBoolean()) {
            callback.accept(cancelled(writeOp));
            return;
        }
        if (active != null) {
            callback.accept(Services.outcome("failed", "An NFC tag operation is already running."));
            return;
        }
        NfcTask task;
        try {
            task = new NfcTask(request, adapter, owner, callback);
        } catch (IllegalArgumentException error) {
            callback.accept(Services.outcome("failed", "The NFC request is invalid."));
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

    private void start(NfcTask task) {
        task.deadline = () -> finish(task, timedOut(task.isWrite()));
        host.main.postDelayed(task.deadline, task.timeoutMillis);
        try {
            task.adapter.enableReaderMode(host, tag -> handleTag(task, tag), READER_FLAGS, null);
            task.readerActive = true;
            if (active != task) {
                disableReader(task);
                return;
            }
            task.dialog = new AlertDialog.Builder(host)
                    .setMessage(task.isWrite()
                            ? "Hold a writable NFC tag near this device…"
                            : "Hold an NFC tag near this device…")
                    .setNegativeButton("Cancel", (dialog, which) -> finish(task, cancelled(task.isWrite())))
                    .create();
            task.dialog.setOnCancelListener(dialog -> finish(task, cancelled(task.isWrite())));
            task.dialog.show();
        } catch (SecurityException error) {
            finish(task, Services.outcome("denied", "NFC access was denied."));
        } catch (RuntimeException error) {
            boolean enabled = false;
            try { enabled = task.adapter.isEnabled(); } catch (RuntimeException ignored) {}
            finish(task, enabled
                    ? Services.outcome("failed", task.isWrite()
                            ? "NFC tag writing could not start."
                            : "NFC tag reading could not start.")
                    : disabled());
        }
    }

    private void handleTag(NfcTask task, Tag tag) {
        if (!task.beginIO()) return;
        JSONObject outcome = null;
        try {
            outcome = task.isWrite() ? writeTag(task, tag) : readTag(task, tag);
        } finally {
            task.endIO();
            JSONObject result = outcome;
            host.main.post(() -> {
                if (task.retired()) settle(task);
                else if (result != null) finish(task, result);
            });
        }
    }

    private JSONObject readTag(NfcTask task, Tag tag) {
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

    private JSONObject writeTag(NfcTask task, Tag tag) {
        if (tag == null) return Services.outcome("failed", "No NFC tag was detected.");
        Ndef writable = Ndef.get(tag);
        if (writable != null) {
            return writeExistingNdef(task, tag, writable);
        }
        NdefFormatable formatable = NdefFormatable.get(tag);
        if (formatable != null) {
            return formatAndWriteNdef(task, tag, formatable);
        }
        return Services.outcome("unsupported", "Tag does not support NDEF writing.");
    }

    private JSONObject writeExistingNdef(NfcTask task, Tag tag, Ndef writable) {
        boolean isWritable;
        int maxSize;
        try {
            isWritable = writable.isWritable();
            maxSize = writable.getMaxSize();
        } catch (RuntimeException error) {
            return Services.outcome("failed", "Could not inspect NFC tag write capability.");
        }
        if (!isWritable) {
            return Services.outcome("failed", "The NFC tag is read-only.");
        }
        if (maxSize < task.write.encodedBytes) {
            return Services.outcome("failed", "The NDEF message exceeds the NFC tag's capacity.");
        }
        if (task.retired()) return null;
        try {
            writable.connect();
            if (task.retired()) return null;
            writable.writeNdefMessage(task.write.message);
        } catch (IOException | FormatException | RuntimeException error) {
            return Services.outcome("failed", "Could not write NDEF data to the NFC tag.");
        } finally {
            try { writable.close(); } catch (IOException | RuntimeException ignored) {}
        }
        if (task.retired()) return null;
        return writeCompleted(tag, task.write.recordCount, task.write.encodedBytes, false);
    }

    private JSONObject formatAndWriteNdef(NfcTask task, Tag tag, NdefFormatable formatable) {
        if (task.retired()) return null;
        try {
            formatable.connect();
            if (task.retired()) return null;
            formatable.format(task.write.message);
        } catch (IOException | FormatException | RuntimeException error) {
            return Services.outcome("failed", "Could not format and write NDEF data to the NFC tag.");
        } finally {
            try { formatable.close(); } catch (IOException | RuntimeException ignored) {}
        }
        if (task.retired()) return null;
        return writeCompleted(tag, task.write.recordCount, task.write.encodedBytes, true);
    }

    private static JSONObject writeCompleted(Tag tag, int recordCount, int bytesWritten, boolean formatted) {
        try {
            String id = opaqueTagId(tag.getId());
            JSONObject payload = id.isEmpty()
                    ? JSON.object("recordCount", recordCount, "bytesWritten", bytesWritten, "formatted", formatted)
                    : JSON.object("tagId", id, "recordCount", recordCount, "bytesWritten", bytesWritten, "formatted", formatted);
            return JSON.object("status", "completed", "nfc", payload);
        } catch (GeneralSecurityException error) {
            return Services.outcome("failed", "Could not construct an opaque NFC tag identifier.");
        }
    }

    static PreparedWrite encodeMessage(JSONArray records) {
        if (records == null || records.length() < 1 || records.length() > MAX_RECORDS_LIMIT) {
            throw new IllegalArgumentException("NFC write requires between 1 and 16 records.");
        }
        NdefRecord[] encodedRecords = new NdefRecord[records.length()];
        int totalPayloadBytes = 0;
        for (int i = 0; i < records.length(); i++) {
            Object item = records.opt(i);
            if (!(item instanceof JSONObject)) {
                throw new IllegalArgumentException("Invalid NDEF record entry.");
            }
            EncodedRecord encoded = encodeRecord((JSONObject) item);
            totalPayloadBytes += encoded.payloadSizeBytes;
            if (totalPayloadBytes > MAX_TOTAL_PAYLOAD_BYTES) {
                throw new IllegalArgumentException("Combined NDEF payload exceeds 16 KiB limit.");
            }
            encodedRecords[i] = encoded.record;
        }
        NdefMessage message = new NdefMessage(encodedRecords);
        byte[] wire = message.toByteArray();
        if (wire == null || wire.length < 1 || wire.length > MAX_ENCODED_MESSAGE_BYTES) {
            throw new IllegalArgumentException("Encoded NDEF message exceeds size limit.");
        }
        return new PreparedWrite(message, encodedRecords.length, wire.length);
    }

    private static EncodedRecord encodeRecord(JSONObject record) {
        Object kindObj = record.opt("kind");
        if (!(kindObj instanceof String)) {
            throw new IllegalArgumentException("Missing NDEF record kind.");
        }
        String kind = (String) kindObj;
        switch (kind) {
            case "text": {
                rejectUnexpectedKeys(record, "kind", "text", "language");
                String text = optionalString(record, "text");
                String language = optionalString(record, "language");
                if (!language.isEmpty() && (!WRITE_LANGUAGE_CODE.matcher(language).matches() || language.contains("--"))) {
                    throw new IllegalArgumentException("Invalid NDEF text language code.");
                }
                if (text.indexOf('\0') >= 0) {
                    throw new IllegalArgumentException("NDEF text record contains NUL bytes.");
                }
                byte[] textBytes = encodeStrict(text, StandardCharsets.UTF_8, "Invalid UTF-8 NDEF text.");
                if (textBytes.length > MAX_RECORD_BYTES_LIMIT) {
                    throw new IllegalArgumentException("NDEF text record exceeds byte limit.");
                }
                byte[] langBytes = language.getBytes(StandardCharsets.US_ASCII);
                byte[] payload = new byte[1 + langBytes.length + textBytes.length];
                payload[0] = (byte) (langBytes.length & 0x3F);
                System.arraycopy(langBytes, 0, payload, 1, langBytes.length);
                System.arraycopy(textBytes, 0, payload, 1 + langBytes.length, textBytes.length);
                return new EncodedRecord(
                        new NdefRecord(NdefRecord.TNF_WELL_KNOWN, NdefRecord.RTD_TEXT, new byte[0], payload),
                        textBytes.length);
            }
            case "uri": {
                rejectUnexpectedKeys(record, "kind", "uri");
                String uri = requiredString(record, "uri");
                if (uri.isEmpty() || hasControlChar(uri) || uri.indexOf(' ') >= 0) {
                    throw new IllegalArgumentException("Invalid NDEF URI record.");
                }
                byte[] uriBytes = encodeStrict(uri, StandardCharsets.UTF_8, "Invalid UTF-8 NDEF URI.");
                if (uriBytes.length > MAX_RECORD_BYTES_LIMIT) {
                    throw new IllegalArgumentException("NDEF URI record exceeds byte limit.");
                }
                int prefixCode = 0;
                int prefixLen = 0;
                for (int i = 1; i < URI_PREFIXES.length; i++) {
                    String prefix = URI_PREFIXES[i];
                    if (uri.startsWith(prefix) && prefix.length() > prefixLen) {
                        prefixCode = i;
                        prefixLen = prefix.length();
                    }
                }
                byte[] suffixBytes = encodeStrict(uri.substring(prefixLen), StandardCharsets.UTF_8, "Invalid UTF-8 NDEF URI.");
                byte[] payload = new byte[1 + suffixBytes.length];
                payload[0] = (byte) prefixCode;
                System.arraycopy(suffixBytes, 0, payload, 1, suffixBytes.length);
                return new EncodedRecord(
                        new NdefRecord(NdefRecord.TNF_WELL_KNOWN, NdefRecord.RTD_URI, new byte[0], payload),
                        uriBytes.length);
            }
            case "mime": {
                rejectUnexpectedKeys(record, "kind", "mimeType", "payload");
                String mimeType = requiredString(record, "mimeType");
                if (mimeType.isEmpty() || mimeType.length() > MAX_WRITE_TYPE_BYTES
                        || !isPrintableAscii(mimeType) || hasControlChar(mimeType)
                        || !MIME_TYPE.matcher(mimeType).matches()) {
                    throw new IllegalArgumentException("Invalid NDEF MIME type.");
                }
                byte[] typeBytes = mimeType.getBytes(StandardCharsets.US_ASCII);
                byte[] payload = decodeBase64Payload(record.opt("payload"));
                return new EncodedRecord(
                        new NdefRecord(NdefRecord.TNF_MIME_MEDIA, typeBytes, new byte[0], payload),
                        payload.length);
            }
            case "external": {
                rejectUnexpectedKeys(record, "kind", "external", "payload");
                String external = requiredString(record, "external");
                if (external.isEmpty() || external.length() > MAX_WRITE_TYPE_BYTES || hasControlChar(external)) {
                    throw new IllegalArgumentException("Invalid NDEF external type.");
                }
                int colon = external.indexOf(':');
                if (colon <= 0 || colon >= external.length() - 1) {
                    throw new IllegalArgumentException("External record type must be domain:type.");
                }
                String domain = external.substring(0, colon);
                String type = external.substring(colon + 1);
                if (!EXTERNAL_DOMAIN.matcher(domain).matches() || domain.contains("..") || !isNonSpacePrintableAscii(type)) {
                    throw new IllegalArgumentException("External record type must be domain:type.");
                }
                byte[] typeBytes = encodeStrict(external, StandardCharsets.UTF_8, "Invalid NDEF external type.");
                if (typeBytes.length < 1 || typeBytes.length > MAX_WRITE_TYPE_BYTES) {
                    throw new IllegalArgumentException("Invalid NDEF external type.");
                }
                byte[] payload = decodeBase64Payload(record.opt("payload"));
                return new EncodedRecord(
                        new NdefRecord(NdefRecord.TNF_EXTERNAL_TYPE, typeBytes, new byte[0], payload),
                        payload.length);
            }
            default:
                throw new IllegalArgumentException("Unsupported NDEF record kind for writing.");
        }
    }

    private static void rejectUnexpectedKeys(JSONObject object, String... allowed) {
        Iterator<String> keys = object.keys();
        while (keys.hasNext()) {
            String key = keys.next();
            boolean ok = false;
            for (String candidate : allowed) {
                if (candidate.equals(key)) {
                    ok = true;
                    break;
                }
            }
            if (!ok) {
                throw new IllegalArgumentException("Unexpected NFC field: " + key);
            }
        }
    }

    private static String optionalString(JSONObject object, String key) {
        Object value = object.opt(key);
        if (value == null || value == JSONObject.NULL) return "";
        if (!(value instanceof String)) throw new IllegalArgumentException("Invalid NFC string field.");
        return (String) value;
    }

    private static String requiredString(JSONObject object, String key) {
        Object value = object.opt(key);
        if (!(value instanceof String)) throw new IllegalArgumentException("Missing NFC string field.");
        return (String) value;
    }

    private static byte[] decodeBase64Payload(Object value) {
        if (value == null || value == JSONObject.NULL) return new byte[0];
        if (!(value instanceof String)) throw new IllegalArgumentException("Invalid NDEF binary payload.");
        String encoded = (String) value;
        if (encoded.isEmpty()) return new byte[0];
        if (encoded.length() > MAX_BASE64_PAYLOAD_CHARS || (encoded.length() & 3) != 0) {
            throw new IllegalArgumentException("Invalid or oversized NDEF binary payload.");
        }
        for (int i = 0; i < encoded.length(); i++) {
            char c = encoded.charAt(i);
            boolean valid = (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z')
                    || (c >= '0' && c <= '9') || c == '+' || c == '/' || c == '=';
            if (!valid) {
                throw new IllegalArgumentException("Invalid NDEF base64 payload.");
            }
        }
        byte[] decoded = Base64.decode(encoded, Base64.NO_WRAP);
        if (decoded.length > MAX_RECORD_BYTES_LIMIT) {
            throw new IllegalArgumentException("NDEF record payload exceeds byte limit.");
        }
        return decoded;
    }

    private static boolean isPrintableAscii(String s) {
        if (s.isEmpty()) return false;
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            if (c < 0x20 || c > 0x7E) return false;
        }
        return true;
    }

    private static boolean isNonSpacePrintableAscii(String s) {
        if (s.isEmpty()) return false;
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            if (c < 0x21 || c > 0x7E) return false;
        }
        return true;
    }

    private static byte[] encodeStrict(String text, Charset charset, String errorMessage) {
        CharsetEncoder encoder = charset.newEncoder()
                .onMalformedInput(CodingErrorAction.REPORT)
                .onUnmappableCharacter(CodingErrorAction.REPORT);
        try {
            ByteBuffer out = encoder.encode(CharBuffer.wrap(text));
            byte[] bytes = new byte[out.remaining()];
            out.get(bytes);
            return bytes;
        } catch (CharacterCodingException error) {
            throw new IllegalArgumentException(errorMessage);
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
        finish(active, cancelled(active.isWrite()));
        return true;
    }

    void dispose() {
        if (active == null) return;
        active.outcome = null;
        finish(active, null);
    }

    private void finish(NfcTask task, JSONObject outcome) {
        if (active != task || task.retired()) return;
        task.outcome = outcome;
        if (!release(task)) settle(task);
    }

    private void settle(NfcTask task) {
        if (active != task) return;
        active = null;
        if (task.outcome != null) task.callback.accept(task.outcome);
    }

    private boolean release(NfcTask task) {
        // Stop admitting callbacks before disabling reader mode. An admitted callback
        // may already be between a retirement check and a tag call. Let it close
        // the connection before settling, without waiting on tag I/O on main.
        boolean inFlight = task.retire();
        if (task.deadline != null) host.main.removeCallbacks(task.deadline);
        disableReader(task);
        if (task.dialog != null) task.dialog.dismiss();
        return inFlight;
    }

    private void disableReader(NfcTask task) {
        if (!task.readerActive) return;
        task.readerActive = false;
        try { task.adapter.disableReaderMode(host); }
        catch (RuntimeException ignored) { /* The NFC service or activity state may have changed. */ }
    }

    private static JSONObject cancelled(boolean write) {
        return Services.outcome("cancelled", write ? "NFC tag write cancelled." : "NFC tag read cancelled.");
    }

    private static JSONObject timedOut(boolean write) {
        return Services.outcome("cancelled", write ? "NFC tag write timed out." : "NFC tag read timed out.");
    }

    private static JSONObject disabled() {
        return Services.outcome("failed", "NFC is disabled in system settings.");
    }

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

    private static final class EncodedRecord {
        final NdefRecord record;
        final int payloadSizeBytes;

        EncodedRecord(NdefRecord record, int payloadSizeBytes) {
            this.record = record;
            this.payloadSizeBytes = payloadSizeBytes;
        }
    }

    static final class PreparedWrite {
        final NdefMessage message;
        final int recordCount;
        final int encodedBytes;

        PreparedWrite(NdefMessage message, int recordCount, int encodedBytes) {
            this.message = message;
            this.recordCount = recordCount;
            this.encodedBytes = encodedBytes;
        }
    }

    private enum TaskState { WAITING, ACTIVE_IO, IO_FINISHED, RETIRED }

    private static final class NfcTask {
        final NfcAdapter adapter;
        final Object owner;
        final Consumer<JSONObject> callback;
        final int timeoutMillis;
        final int maxRecords;
        final int maxRecordBytes;
        final PreparedWrite write;
        private volatile TaskState state = TaskState.WAITING;
        boolean readerActive;
        AlertDialog dialog;
        Runnable deadline;
        JSONObject outcome;

        boolean isWrite() { return write != null; }

        boolean retired() { return state == TaskState.RETIRED; }

        synchronized boolean beginIO() {
            if (state != TaskState.WAITING) return false;
            state = TaskState.ACTIVE_IO;
            return true;
        }

        synchronized void endIO() {
            if (state == TaskState.ACTIVE_IO) state = TaskState.IO_FINISHED;
        }

        synchronized boolean retire() {
            boolean inFlight = state == TaskState.ACTIVE_IO;
            state = TaskState.RETIRED;
            return inFlight;
        }

        NfcTask(JSONObject request, NfcAdapter adapter, Object owner, Consumer<JSONObject> callback) {
            this.adapter = adapter;
            this.owner = owner;
            this.callback = callback;
            if (request == null) {
                throw new IllegalArgumentException("Missing NFC request");
            }
            Object op = request.opt("operation");
            if (READ_NDEF.equals(op)) {
                rejectUnexpectedKeys(request, "operation", "timeoutMillis", "maxRecords", "maxRecordBytes");
                timeoutMillis = boundedInt(request, "timeoutMillis", DEFAULT_TIMEOUT_MILLIS, MAX_TIMEOUT_MILLIS);
                maxRecords = boundedInt(request, "maxRecords", DEFAULT_MAX_RECORDS, MAX_RECORDS_LIMIT);
                maxRecordBytes = boundedInt(request, "maxRecordBytes", DEFAULT_MAX_RECORD_BYTES, MAX_RECORD_BYTES_LIMIT);
                write = null;
            } else if (WRITE_NDEF.equals(op)) {
                rejectUnexpectedKeys(request, "operation", "timeoutMillis", "records");
                timeoutMillis = boundedInt(request, "timeoutMillis", DEFAULT_TIMEOUT_MILLIS, MAX_TIMEOUT_MILLIS);
                maxRecords = 0;
                maxRecordBytes = 0;
                write = encodeMessage(request.optJSONArray("records"));
            } else {
                throw new IllegalArgumentException("Invalid NFC operation");
            }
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
