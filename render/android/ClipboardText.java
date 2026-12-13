package dev.gofastr.nativeui;

import android.content.ClipData;
import android.content.ClipDescription;
import android.content.ClipboardManager;
import android.content.Context;
import android.os.Build;
import org.json.JSONObject;
import java.nio.CharBuffer;
import java.nio.charset.CharacterCodingException;
import java.nio.charset.StandardCharsets;
import java.util.function.BooleanSupplier;
import java.util.function.Supplier;

/** Text-only clipboard operations shared by the native and WebView hosts. Discovery only checks for the system service. */
final class ClipboardText {
    private static final int MAX_TEXT_BYTES = 64 << 10; // sharing.MaxTextBytes
    private static final String READ = "read", WRITE = "write";
    final ClipboardManager manager;

    ClipboardText(Context context) {
        manager = context.getSystemService(ClipboardManager.class);
    }

    JSONObject perform(JSONObject request, BooleanSupplier owner) {
        switch (request.optString("operation")) {
            case READ:
                if (owner == null || !owner.getAsBoolean()) return cancelled();
                JSONObject result = access(this::read);
                return owner.getAsBoolean() ? result : cancelled();
            case "":
            case WRITE:
                return access(() -> write(request.optString("text")));
            default:
                return JSON.object("status", "unsupported", "message", "This clipboard operation is unavailable.");
        }
    }

    JSONObject access(Supplier<JSONObject> operation) {
        if (manager == null) return JSON.object("status", "unsupported", "message", "The clipboard is unavailable.");
        try {
            return operation.get();
        } catch (SecurityException e) {
            return JSON.object("status", "denied", "message", "Clipboard access was denied.");
        } catch (RuntimeException e) {
            // Clipboard data may appear in an exception. Report only a fixed message.
            return JSON.object("status", "failed", "message", "The clipboard operation failed.");
        }
    }

    private JSONObject read() {
        ClipData clip = manager.getPrimaryClip();
        if (clip == null || clip.getItemCount() != 1 || !clip.getDescription().hasMimeType(ClipDescription.MIMETYPE_TEXT_PLAIN)) {
            return noText();
        }
        ClipData.Item item = clip.getItemAt(0);
        if (item.getUri() != null || item.getIntent() != null) return noText();
        CharSequence value = item.getText();
        if (value == null) return noText();
        // Bound the UTF-16 input before copying it or allocating the UTF-8 buffer.
        if (value.length() > MAX_TEXT_BYTES) return oversized();
        String text = value.toString();
        if (text.indexOf('\0') >= 0) return invalidText();
        try {
            if (StandardCharsets.UTF_8.newEncoder().encode(CharBuffer.wrap(text)).remaining() > MAX_TEXT_BYTES) {
                return oversized();
            }
        } catch (CharacterCodingException e) {
            return invalidText();
        }
        return JSON.object("status", "completed", "clipboard", JSON.object("text", text));
    }

    private JSONObject write(String text) {
        if (text.isEmpty() && Build.VERSION.SDK_INT >= 28) manager.clearPrimaryClip();
        else manager.setPrimaryClip(ClipData.newPlainText("", text));
        return JSON.object("status", "completed", "message", text.isEmpty() ? "Clipboard cleared." : "Copied to clipboard.");
    }

    static JSONObject cancelled() {
        return JSON.object("status", "cancelled", "message", "Clipboard read cancelled.");
    }

    static boolean isUnicodeSpace(int cp) {
        return cp == '\t' || cp == '\n' || cp == 0x0B || cp == '\f' || cp == '\r'
            || cp == ' ' || cp == 0x85 || cp == 0xA0 || Character.isSpaceChar(cp);
    }

    static boolean isBlankName(String name) {
        if (name == null || name.isEmpty()) return true;
        // Match Go unicode.IsSpace (ASCII whitespace, U+0085, U+00A0, and Unicode Zs/Zl/Zp).
        for (int i = 0; i < name.length(); ) {
            int cp = name.codePointAt(i);
            if (!isUnicodeSpace(cp)) return false;
            i += Character.charCount(cp);
        }
        return true;
    }

    static String trimUnicodeSpace(String value) {
        if (value == null || value.isEmpty()) return "";
        int start = 0;
        int end = value.length();
        while (start < end) {
            int cp = value.codePointAt(start);
            if (!isUnicodeSpace(cp)) break;
            start += Character.charCount(cp);
        }
        while (end > start) {
            int cp = value.codePointBefore(end);
            if (!isUnicodeSpace(cp)) break;
            end -= Character.charCount(cp);
        }
        return value.substring(start, end);
    }

    static int skipUnicodeSpace(String value, int index) {
        int len = value.length();
        while (index < len) {
            int cp = value.codePointAt(index);
            if (!isUnicodeSpace(cp)) break;
            index += Character.charCount(cp);
        }
        return index;
    }

    private static JSONObject noText() {
        return JSON.object("status", "failed", "message", "The clipboard does not contain one plain-text item.");
    }

    private static JSONObject invalidText() {
        return JSON.object("status", "failed", "message", "The clipboard contains invalid text.");
    }

    private static JSONObject oversized() {
        return JSON.object("status", "failed", "message", "Clipboard text exceeds 64 KiB.");
    }
}
