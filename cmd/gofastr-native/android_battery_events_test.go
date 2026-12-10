package main

import "testing"

func TestAndroidAppEventRelayWithFakeBatteryBroadcasts(t *testing.T) {
	sources := androidDeviceEventStubs()
	sources["BatteryEventChecks.java"] = androidBatteryEventChecks
	runAndroidAppEventChecks(t, "BatteryEventChecks", []string{"DeviceInfo.java", "DeviceLocale.java"}, sources)
}

func androidDeviceEventStubs() map[string]string {
	return map[string]string{
		"BroadcastReceiver.java": `package android.content;
public abstract class BroadcastReceiver {
    public boolean initial;
    public boolean isInitialStickyBroadcast() { return initial; }
    public abstract void onReceive(Context context, Intent intent);
}`,
		"Context.java": `package android.content;
import android.content.res.Resources;
import android.os.PowerManager;
public class Context {
    public static final String POWER_SERVICE = "power";
    public static final int RECEIVER_NOT_EXPORTED = 4;
    public final PowerManager power = new PowerManager();
    public final Resources resources = new Resources();
    public Intent sticky;
    public BroadcastReceiver receiver, timeZoneReceiver;
    public int registrations, removals, reads, timeZoneRegistrations, timeZoneRemovals, timeZoneFlags;
    public Resources getResources() { return resources; }
    public Object getSystemService(String name) { return power; }
    public String getPackageName() { return "example"; }
    public Context getPackageManager() { return this; }
    public Context getPackageInfo(String name, int flags) { return this; }
    public String versionName = "1";
    public Intent registerReceiver(BroadcastReceiver next, IntentFilter filter) {
        if (filter.actions.contains(Intent.ACTION_TIMEZONE_CHANGED)) return registerReceiver(next, filter, 0);
        if (!filter.actions.contains(Intent.ACTION_BATTERY_CHANGED)) throw new AssertionError("missing sticky battery filter");
        if (next == null) {
            if (filter.actions.size() != 1) throw new AssertionError("snapshot filter");
            reads++;
        } else {
            if (receiver != null) throw new AssertionError("duplicate registration");
            if (filter.actions.size() != 2 || !filter.actions.contains(PowerManager.ACTION_POWER_SAVE_MODE_CHANGED)) {
                throw new AssertionError("missing power-save filter");
            }
            registrations++;
            receiver = next;
        }
        return sticky;
    }
    public Intent registerReceiver(BroadcastReceiver next, IntentFilter filter, int flags) {
        if (filter.actions.size() != 1 || !filter.actions.contains(Intent.ACTION_TIMEZONE_CHANGED)) {
            throw new AssertionError("expected time zone filter");
        }
        if (next == null || timeZoneReceiver != null) throw new AssertionError("expected one registered receiver");
        timeZoneReceiver = next;
        timeZoneFlags = flags;
        timeZoneRegistrations++;
        return null;
    }
    public void unregisterReceiver(BroadcastReceiver old) {
        if (timeZoneReceiver == old) {
            timeZoneReceiver = null;
            timeZoneRemovals++;
            old.onReceive(this, new Intent(Intent.ACTION_TIMEZONE_CHANGED));
            return;
        }
        if (receiver != old) throw new AssertionError("unregistered wrong receiver");
        receiver = null;
        removals++;
        old.onReceive(this, new Intent(PowerManager.ACTION_POWER_SAVE_MODE_CHANGED));
    }
}`,
		"Intent.java": `package android.content;
import java.util.HashMap;
public class Intent {
    public static final String ACTION_BATTERY_CHANGED = "battery";
    public static final String ACTION_TIMEZONE_CHANGED = "android.intent.action.TIMEZONE_CHANGED";
    private final String action;
    private final HashMap<String,Integer> extras = new HashMap<>();
    public Intent(String action) { this.action = action; }
    public String getAction() { return action; }
    public Intent putExtra(String key, int value) { extras.put(key, value); return this; }
    public int getIntExtra(String key, int fallback) { return extras.getOrDefault(key, fallback); }
}`,
		"IntentFilter.java": `package android.content;
import java.util.HashSet;
public class IntentFilter {
    public final HashSet<String> actions = new HashSet<>();
    public IntentFilter(String action) { addAction(action); }
    public void addAction(String action) { actions.add(action); }
}`,
		"Build.java": `package android.os;
public class Build {
    public static final String MANUFACTURER = "test", MODEL = "test";
    public static class VERSION { public static final String RELEASE = "14"; public static int SDK_INT = 34; }
}`,
		"LocaleList.java": `package android.os;
import java.util.Locale;
public class LocaleList {
    private final Locale[] locales;
    public LocaleList(Locale... locales) { this.locales = locales; }
    public boolean isEmpty() { return locales.length == 0; }
    public Locale get(int index) { return locales[index]; }
}`,
		"Configuration.java": `package android.content.res;
import android.os.LocaleList;
public class Configuration {
    public LocaleList locales = new LocaleList();
    public LocaleList getLocales() { return locales; }
}`,
		"Resources.java": `package android.content.res;
public class Resources {
    public final Configuration configuration = new Configuration();
    public Configuration getConfiguration() { return configuration; }
}`,
		"BatteryManager.java": `package android.os;
public class BatteryManager {
    public static final String EXTRA_LEVEL = "level", EXTRA_SCALE = "scale", EXTRA_STATUS = "status", EXTRA_PLUGGED = "plugged";
    public static final int BATTERY_STATUS_CHARGING=2, BATTERY_STATUS_DISCHARGING=3, BATTERY_STATUS_NOT_CHARGING=4, BATTERY_STATUS_FULL=5;
    public static final int BATTERY_PLUGGED_AC=1, BATTERY_PLUGGED_USB=2, BATTERY_PLUGGED_WIRELESS=4;
}`,
		"PowerManager.java": `package android.os;
public class PowerManager {
    public static final String ACTION_POWER_SAVE_MODE_CHANGED = "power-save";
    public boolean saving;
    public boolean isPowerSaveMode() { return saving; }
}`,
	}
}

const androidBatteryEventChecks = `
package dev.gofastr.nativeui;
import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;
import android.os.BatteryManager;
import android.os.Handler;
import android.os.PowerManager;
import java.util.ArrayDeque;
import java.util.ArrayList;
import java.util.List;
import org.json.JSONObject;

public class BatteryEventChecks {
    final Handler main = new Handler();
    final ArrayDeque<Runnable> control = new ArrayDeque<>(), waits = new ArrayDeque<>();
    final Context context = new Context();
    final List<String> phases = new ArrayList<>();
    final List<JSONObject> changes = new ArrayList<>();
    final AppEventRelay relay = new AppEventRelay("connection", this::call, main::post, control::add, waits::add,
            null, change -> DeviceInfo.observeBattery(context, change), null, null);
    long generation = 1;
    boolean wanted, hostLost;

    JSONObject call(JSONObject request) {
        check("connection".equals(request.optString("connection")), "owner connection");
        switch (request.optString("kind")) {
            case "lifecycle":
                phases.add(request.optString("lifecycle"));
                return JSON.object();
            case "battery-interest":
                return hostLost ? JSON.object("error", JSON.object("code", "expired"))
                        : JSON.object("batteryWatch", JSON.object("generation", generation, "active", wanted));
            case "battery-change":
                check(!hostLost && wanted && request.optLong("eventGeneration") == generation, "active battery generation");
                changes.add(request.optJSONObject("batteryChange"));
                return JSON.object();
            default:
                throw new AssertionError(request);
        }
    }

    static void check(boolean condition, String description) {
        if (!condition) throw new AssertionError(description);
    }

    static Intent battery(int level, int status, int plugged) {
        return new Intent(Intent.ACTION_BATTERY_CHANGED).putExtra(BatteryManager.EXTRA_LEVEL, level)
                .putExtra(BatteryManager.EXTRA_SCALE, 100).putExtra(BatteryManager.EXTRA_STATUS, status)
                .putExtra(BatteryManager.EXTRA_PLUGGED, plugged);
    }

    static JSONObject snapshot(boolean known, int level, String state, String source, boolean saving) {
        return JSON.object("levelKnown", known, "level", level, "state", state, "powerSource", source, "powerSave", saving);
    }

    void control() { while (!control.isEmpty()) control.remove().run(); }

    void poll() {
        waits.remove().run();
        main.drain();
        control();
    }

    void demand(boolean active) {
        wanted = active;
        generation++;
        poll();
    }

    void run() throws Exception {
        Intent charged = battery(42, BatteryManager.BATTERY_STATUS_CHARGING, BatteryManager.BATTERY_PLUGGED_AC);
        context.sticky = charged;
        JSONObject charging = snapshot(true, 42, "charging", "ac", false);
        JSONObject oneShot = DeviceInfo.snapshot(context, JSON.object("operation", "battery")).optJSONObject("deviceInfo");
        check(charging.equals(oneShot.optJSONObject("battery")) && context.reads == 1 && context.registrations == 0,
                "snapshot reads without registration");
        context.sticky = null;
        relay.visibility(true);
        check(waits.isEmpty(), "no polls before foreground admission");
        control();
        main.drain();
        poll();
        check(context.registrations == 0 && changes.isEmpty(), "no receiver before subscribe");
        demand(true);
        check(context.registrations == 1 && changes.equals(List.of(snapshot(false, 0, "unknown", "unknown", false))),
                "initial unknown with no sticky intent");
        BroadcastReceiver first = context.receiver;
        first.onReceive(context, charged);
        first.onReceive(context, battery(84, BatteryManager.BATTERY_STATUS_CHARGING, BatteryManager.BATTERY_PLUGGED_AC)
                .putExtra(BatteryManager.EXTRA_SCALE, 200));
        first.onReceive(context, battery(42, BatteryManager.BATTERY_STATUS_FULL, BatteryManager.BATTERY_PLUGGED_USB));
        context.power.saving = true;
        first.onReceive(context, new Intent(PowerManager.ACTION_POWER_SAVE_MODE_CHANGED));
        control();
        check(changes.equals(List.of(snapshot(false, 0, "unknown", "unknown", false), charging,
                snapshot(true, 42, "full", "usb", false), snapshot(true, 42, "full", "usb", true))),
                "changed charge state, source and saver arrive in order, duplicate snapshot is suppressed");
        first.onReceive(context, battery(43, BatteryManager.BATTERY_STATUS_DISCHARGING, 0));
        demand(false);
        first.onReceive(context, charged);
        control();
        check(context.receiver == null && context.removals == 1 && changes.size() == 4,
                "unsubscribe drops queued and late callbacks");

        context.sticky = charged;
        demand(true);
        BroadcastReceiver second = context.receiver;
        second.onReceive(context, battery(0, BatteryManager.BATTERY_STATUS_DISCHARGING, 0));
        second.initial = true;
        second.onReceive(context, charged);
        second.initial = false;
        control();
        check(context.registrations == 2 && changes.size() == 6 &&
                changes.get(5).equals(snapshot(true, 0, "discharging", "none", true)),
                "late initial sticky delivery cannot overwrite known zero");
        second.onReceive(context, charged);
        relay.visibility(false);
        check(context.receiver == null && context.removals == 2, "background unregisters immediately");
        poll();
        check(changes.size() == 6 && waits.isEmpty(), "background fences queued updates and polls");

        relay.visibility(true);
        control();
        main.drain();
        poll();
        check(phases.equals(List.of("foreground", "background", "foreground")) && context.registrations == 3 &&
                changes.get(6).equals(snapshot(true, 42, "charging", "ac", true)), "resume gets current sticky snapshot");
        context.receiver.onReceive(context, battery(41, BatteryManager.BATTERY_STATUS_DISCHARGING, 0));
        hostLost = true;
        poll();
        check(context.receiver == null && context.removals == 3 && changes.size() == 7 && waits.isEmpty(),
                "host loss unregisters and fences queued changes");

        hostLost = false;
        relay.visibility(false);
        relay.visibility(true);
        control();
        main.drain();
        poll();
        context.receiver.onReceive(context, battery(41, BatteryManager.BATTERY_STATUS_DISCHARGING, 0));
        waits.remove().run();
        relay.close();
        main.drain();
        control();
        check(context.receiver == null && context.removals == 4 && changes.size() == 8 && waits.isEmpty(),
                "destroy fences queued demand and changes");
    }

    public static void main(String[] args) throws Exception { new BatteryEventChecks().run(); }
}
`
