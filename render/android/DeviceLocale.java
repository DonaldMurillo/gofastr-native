package dev.gofastr.nativeui;

import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;
import android.content.IntentFilter;
import android.os.Build;
import android.os.LocaleList;
import java.util.TimeZone;
import java.util.function.Consumer;
import java.util.regex.Pattern;
import org.json.JSONObject;

/** Reads the activity configuration and observes changes on the main thread. */
final class DeviceLocale {
    private static final Pattern LANGUAGE_TAG = Pattern.compile("[A-Za-z]{2,8}(-[A-Za-z0-9]{1,8})*|[xX](-[A-Za-z0-9]{1,8})+");
    private static final Pattern TIME_ZONE = Pattern.compile(
            "[A-Za-z][A-Za-z0-9_.+-]*(/[A-Za-z][A-Za-z0-9_.+-]*)*|GMT[+-]([01][0-9]|2[0-3]):[0-5][0-9]");

    private final Context context;
    private Observer observer;

    DeviceLocale(Context context) {
        this.context = context;
    }

    static JSONObject read(Context context, JSONObject request) {
        if (request.length() != 1) throw new IllegalArgumentException("Locale snapshot has no arguments");
        return JSON.object("status", "completed", "deviceInfo", JSON.object("locale", snapshot(context)));
    }

    private static JSONObject snapshot(Context context) {
        LocaleList locales = context.getResources().getConfiguration().getLocales();
        String language = locales.isEmpty() ? "und" : locales.get(0).toLanguageTag();
        if (language.length() > 128 || !LANGUAGE_TAG.matcher(language).matches()) language = "und";

        String zone = TimeZone.getDefault().getID();
        if (zone.length() > 128 || "Etc/Unknown".equals(zone) || !TIME_ZONE.matcher(zone).matches()) zone = "";
        return JSON.object("languageTag", language, "timeZone", zone);
    }

    Runnable observe(Consumer<JSONObject> changed) {
        Observer next = new Observer(changed);
        IntentFilter filter = new IntentFilter(Intent.ACTION_TIMEZONE_CHANGED);
        if (Build.VERSION.SDK_INT >= 33) context.registerReceiver(next, filter, Context.RECEIVER_NOT_EXPORTED);
        else context.registerReceiver(next, filter);
        observer = next;
        try {
            next.publish();
        } catch (RuntimeException failure) {
            next.close();
            throw failure;
        }
        return next::close;
    }

    void configurationChanged() {
        if (observer != null) observer.publish();
    }

    private final class Observer extends BroadcastReceiver {
        private final Consumer<JSONObject> changed;
        private String previous;

        Observer(Consumer<JSONObject> changed) {
            this.changed = changed;
        }

        @Override public void onReceive(Context ignored, Intent intent) {
            if (observer == this && Intent.ACTION_TIMEZONE_CHANGED.equals(intent.getAction())) publish();
        }

        void publish() {
            JSONObject snapshot = snapshot(context);
            String current = snapshot.toString();
            if (current.equals(previous)) return;
            previous = current;
            changed.accept(snapshot);
        }

        void close() {
            if (observer != this) return;
            observer = null;
            context.unregisterReceiver(this);
        }
    }
}
