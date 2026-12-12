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
import java.util.Arrays;
import java.util.Collections;
import java.util.List;
import java.util.function.BooleanSupplier;
import java.util.function.Supplier;

/** Explicit clipboard operations. Discovery only checks for the system service. */
final class ClipboardAccess {
    private static final int MAX_TEXT_BYTES = 64 << 10; // sharing.MaxTextBytes
    private static final String READ = "read", WRITE = "write";
    private final ClipboardManager manager;

    ClipboardAccess(Context context) {
        manager = context.getSystemService(ClipboardManager.class);
    }

    List<String> operations() {
        return manager == null ? Collections.emptyList() : Arrays.asList(READ, WRITE);
    }

    static boolean isRead(JSONObject service) {
        JSONObject clipboard = service == null ? null : service.optJSONObject("clipboard");
        return clipboard != null && READ.equals(clipboard.optString("operation"));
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

    private JSONObject access(Supplier<JSONObject> operation) {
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
