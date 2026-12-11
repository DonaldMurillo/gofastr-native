package dev.gofastr.nativeui;

import android.app.Activity;
import android.content.ActivityNotFoundException;
import android.content.Intent;
import android.net.Uri;
import org.json.JSONObject;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Iterator;
import java.util.List;
import java.util.regex.Pattern;

final class SystemHandoff {
    static final String CAPABILITY = "system-handoff/v1";
    private static final Pattern MAILBOX = Pattern.compile("[a-zA-Z0-9_+-]+(\\.[a-zA-Z0-9_+-]+)*@([a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?\\.)+[a-zA-Z0-9]([a-zA-Z0-9-]{0,61}[a-zA-Z0-9])?");
    private static final Pattern NUMBER = Pattern.compile("\\+?[0-9]{1,15}");

    private SystemHandoff() {}

    static List<String> operations(Activity activity) {
        List<String> available = new ArrayList<>();
        for (String operation : new String[]{"mail", "sms", "dial"}) {
            String address = "dial".equals(operation) ? "0" : "";
            try {
                if (intent(operation, address, "", "").resolveActivity(activity.getPackageManager()) != null) {
                    available.add(operation);
                }
            } catch (RuntimeException ignored) {
                // Discovery is advisory. A launch can report its own outcome.
            }
        }
        return available;
    }

    static JSONObject open(Activity activity, JSONObject request, boolean foreground) {
        if (!foreground) return inactive();
        try {
            Intent intent = validatedIntent(request);
            // These intents have no documented activity result for sending or calling.
            activity.startActivity(intent);
            return Services.outcome("completed", "Android accepted the handoff.");
        } catch (ActivityNotFoundException ignored) {
            return Services.outcome("unsupported", "No app can open this composer or dialer.");
        } catch (SecurityException ignored) {
            return Services.outcome("denied", "Android blocked the handoff.");
        } catch (RuntimeException ignored) {
            // Launch and validation errors can contain intent data.
            return Services.outcome("failed", "The composer or dialer could not be opened.");
        }
    }

    static JSONObject inactive() {
        return Services.outcome("failed", "Choose the action again from the active screen.");
    }

    private static Intent validatedIntent(JSONObject request) {
        if (request == null) throw new IllegalArgumentException();
        for (Iterator<String> fields = request.keys(); fields.hasNext();) {
            switch (fields.next()) {
                case "operation": case "recipient": case "number": case "subject": case "body": break;
                default: throw new IllegalArgumentException();
            }
        }
        String operation = text(request, "operation", 4);
        String recipient = text(request, "recipient", 254);
        String number = text(request, "number", 16);
        String subject = text(request, "subject", 256);
        String body = text(request, "body", 4096);
        switch (operation) {
            case "mail":
                if (!number.isEmpty() || (!recipient.isEmpty() &&
                        (recipient.indexOf('@') > 64 || !MAILBOX.matcher(recipient).matches()))) {
                    throw new IllegalArgumentException();
                }
                return intent(operation, recipient, subject, body);
            case "sms":
            case "dial":
                if (!recipient.isEmpty() || !subject.isEmpty() ||
                        ("dial".equals(operation) && (number.isEmpty() || !body.isEmpty())) ||
                        (!number.isEmpty() && !NUMBER.matcher(number).matches())) {
                    throw new IllegalArgumentException();
                }
                return intent(operation, number, "", body);
            default:
                throw new IllegalArgumentException();
        }
    }

    private static String text(JSONObject request, String key, int maximum) {
        Object value = request.opt(key);
        if (value == null) return "";
        if (!(value instanceof String)) throw new IllegalArgumentException();
        String text = (String)value;
        if (text.length() > maximum || !StandardCharsets.UTF_8.newEncoder().canEncode(text) ||
                text.getBytes(StandardCharsets.UTF_8).length > maximum ||
                text.chars().anyMatch(Character::isISOControl)) throw new IllegalArgumentException();
        return text;
    }

    private static Intent intent(String operation, String address, String subject, String body) {
        switch (operation) {
            case "mail":
                String uri = "mailto:" + Uri.encode(address, "@");
                if (!subject.isEmpty()) uri += "?subject=" + Uri.encode(subject);
                if (!body.isEmpty()) uri += (subject.isEmpty() ? "?" : "&") + "body=" + Uri.encode(body);
                return new Intent(Intent.ACTION_SENDTO, Uri.parse(uri));
            case "sms":
                Intent sms = new Intent(Intent.ACTION_SENDTO, Uri.parse("smsto:" + address));
                if (!body.isEmpty()) sms.putExtra("sms_body", body);
                return sms;
            case "dial":
                return new Intent(Intent.ACTION_DIAL, Uri.parse("tel:" + address));
            default:
                throw new IllegalArgumentException();
        }
    }
}
