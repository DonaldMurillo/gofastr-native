package main

import (
	"bytes"
	"testing"
)

func TestAndroidLocaleConfigurationManifest(t *testing.T) {
	const common = "orientation|screenSize|screenLayout|keyboardHidden|uiMode"
	for _, tc := range []struct{ renderer, changes string }{
		{"native", common + "|locale|layoutDirection"},
		{"webview", common},
	} {
		t.Run(tc.renderer, func(t *testing.T) {
			a := nativeApp(t).forAndroid(34)
			a.Renderer = tc.renderer
			manifest, err := render("templates/android/AndroidManifest.xml.tmpl", a)
			if err != nil {
				t.Fatal(err)
			}
			wellFormed(t, "Android manifest", manifest)
			if !bytes.Contains(manifest, []byte(`android:configChanges="`+tc.changes+`"`)) {
				t.Fatalf("manifest did not declare configChanges=%q", tc.changes)
			}
		})
	}
}

func TestAndroidAppEventRelayWithFakeLocaleChanges(t *testing.T) {
	sources := androidDeviceEventStubs()
	sources["LocaleEventChecks.java"] = androidLocaleEventChecks
	runAndroidAppEventChecks(t, "LocaleEventChecks", []string{"DeviceLocale.java"}, sources)
}

const androidLocaleEventChecks = `package dev.gofastr.nativeui;
import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;
import android.os.Build;
import android.os.Handler;
import android.os.LocaleList;
import java.util.ArrayDeque;
import java.util.ArrayList;
import java.util.List;
import java.util.Locale;
import java.util.SimpleTimeZone;
import java.util.TimeZone;
import org.json.JSONObject;

public class LocaleEventChecks {
    final Handler main = new Handler();
    final ArrayDeque<Runnable> control = new ArrayDeque<>(), waits = new ArrayDeque<>();
    final Context context = new Context();
    final DeviceLocale locale = new DeviceLocale(context);
    final List<JSONObject> changes = new ArrayList<>();
    final AppEventRelay relay = new AppEventRelay("owner", this::call, main::post, control::add, waits::add,
            null, null, locale::observe, null);
    long generation = 1;
    boolean wanted, expired;

    JSONObject call(JSONObject request) {
        check("owner".equals(request.optString("connection")), "owner connection");
        switch (request.optString("kind")) {
            case "lifecycle":
                return JSON.object();
            case "locale-interest":
                return expired ? JSON.object("error", JSON.object("code", "expired"))
                        : JSON.object("localeWatch", JSON.object("generation", generation, "active", wanted));
            case "locale-change":
                check(!expired && wanted && request.optLong("eventGeneration") == generation, "active locale generation");
                changes.add(request.optJSONObject("localeChange"));
                return JSON.object();
            default:
                throw new AssertionError(request);
        }
    }

    static void check(boolean condition, String description) {
        if (!condition) throw new AssertionError(description);
    }

    static JSONObject snapshot(String language, String zone) {
        return JSON.object("languageTag", language, "timeZone", zone);
    }

    void read(String language, String zone) throws Exception {
        JSONObject reply = DeviceLocale.read(context, JSON.object("operation", "locale"));
        check("completed".equals(reply.optString("status")) && reply.optJSONObject("deviceInfo")
                .equals(JSON.object("locale", snapshot(language, zone))), "one-shot locale snapshot");
    }

    void configure(String tag) {
        context.resources.configuration.locales = new LocaleList(Locale.forLanguageTag(tag), Locale.US);
        locale.configurationChanged();
    }

    void deliver() { while (!control.isEmpty()) control.remove().run(); }

    void foreground() {
        relay.visibility(true);
        check(waits.isEmpty(), "wait for foreground admission");
        deliver();
        main.drain();
        poll();
    }

    void poll() {
        check(waits.size() == 1, "one locale interest poll");
        waits.remove().run();
        main.drain();
        deliver();
    }

    void demand(boolean active) {
        wanted = active;
        generation++;
        poll();
    }

    void failedFirstPublish() {
        IllegalStateException expected = new IllegalStateException("publish unavailable");
        try {
            locale.observe(value -> { throw expected; });
            throw new AssertionError("the first publish did not propagate its failure");
        } catch (IllegalStateException actual) {
            check(actual == expected, "observe changed the publish error");
        }
        check(context.timeZoneReceiver == null && context.timeZoneRegistrations == 1 && context.timeZoneRemovals == 1,
                "failed first publish retained the receiver");
        configure("de-DE");
        Runnable cancel = locale.observe(changes::add);
        check(context.timeZoneReceiver != null && changes.size() == 1
                && "de-DE".equals(changes.get(0).optString("languageTag")), "retry did not publish the current locale");
        cancel.run();
        check(context.timeZoneReceiver == null && context.timeZoneRemovals == 2, "retry did not release the receiver");
    }

    void run() throws Exception {
        TimeZone.setDefault(new SimpleTimeZone(0, "Etc/Unknown"));
        read("und", "");
        TimeZone.setDefault(TimeZone.getTimeZone("GMT+05:30"));
        configure("x-private");
        read("x-private", "GMT+05:30");
        TimeZone.setDefault(TimeZone.getTimeZone("America/New_York"));
        configure("zh-Hant-TW");
        read("zh-Hant-TW", "America/New_York");
        check(context.timeZoneRegistrations == 0 && control.isEmpty(), "reads and configuration without demand are passive");

        foreground();
        check(context.timeZoneReceiver == null && changes.isEmpty(), "foreground alone is passive");
        demand(true);
        BroadcastReceiver first = context.timeZoneReceiver;
        check(first != null && context.timeZoneRegistrations == 1 && context.timeZoneFlags == Context.RECEIVER_NOT_EXPORTED,
                "API 34 uses one non-exported receiver");
        configure("zh-Hant-TW");
        first.onReceive(context, new Intent(Intent.ACTION_TIMEZONE_CHANGED));
        configure("fr-CA");
        TimeZone.setDefault(TimeZone.getTimeZone("Europe/Paris"));
        first.onReceive(context, new Intent("unrelated"));
        first.onReceive(context, new Intent(Intent.ACTION_TIMEZONE_CHANGED));
        locale.configurationChanged();
        deliver();
        check(changes.equals(List.of(snapshot("zh-Hant-TW", "America/New_York"), snapshot("fr-CA", "America/New_York"),
                snapshot("fr-CA", "Europe/Paris"))), "configuration and broadcast deliver distinct snapshots");

        configure("en-GB");
        demand(false);
        first.onReceive(context, new Intent(Intent.ACTION_TIMEZONE_CHANGED));
        deliver();
        check(context.timeZoneReceiver == null && context.timeZoneRemovals == 1 && changes.size() == 3,
                "last unsubscribe drops queued and late changes");

        Build.VERSION.SDK_INT = 24;
        demand(true);
        BroadcastReceiver second = context.timeZoneReceiver;
        check(second != null && context.timeZoneFlags == 0 && changes.get(3).equals(snapshot("en-GB", "Europe/Paris")),
                "API 24 uses the legacy registration and reads current settings");
        configure("de-DE");
        relay.visibility(false);
        check(context.timeZoneReceiver == null && context.timeZoneRemovals == 2, "background releases the receiver immediately");
        poll();
        check(changes.size() == 4 && waits.isEmpty(), "background drops queued changes and stops polls");

        TimeZone.setDefault(TimeZone.getTimeZone("Asia/Kathmandu"));
        configure("ne-NP");
        generation++;
        foreground();
        second.onReceive(context, new Intent(Intent.ACTION_TIMEZONE_CHANGED));
        check(changes.size() == 5 && changes.get(4).equals(snapshot("ne-NP", "Asia/Kathmandu")) && control.isEmpty(),
                "resume reads fresh settings and rejects the old receiver");
        configure("en-US");
        expired = true;
        poll();
        check(context.timeZoneReceiver == null && context.timeZoneRemovals == 3 && changes.size() == 5 && waits.isEmpty(),
                "connection loss releases the receiver and drops queued changes");

        expired = false;
        relay.visibility(false);
        generation++;
        foreground();
        configure("es-MX");
        waits.remove().run();
        relay.close();
        main.drain();
        deliver();
        check(context.timeZoneReceiver == null && context.timeZoneRemovals == 4 && changes.size() == 6 && waits.isEmpty(),
                "teardown drops queued changes and pending demand");
    }

    public static void main(String[] args) throws Exception {
        new LocaleEventChecks().failedFirstPublish();
        new LocaleEventChecks().run();
    }
}`
