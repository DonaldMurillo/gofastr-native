package main

import "testing"

func TestAndroidThermalAvailabilityAndAppEventCleanup(t *testing.T) {
	runAndroidDeviceEventChecks(t, "ThermalEventChecks", androidThermalEventChecks)
}

const androidEventPowerManager = `package android.os;
public class PowerManager {
    public static final String ACTION_POWER_SAVE_MODE_CHANGED = "power-save";
    public static final int THERMAL_STATUS_NONE=0, THERMAL_STATUS_LIGHT=1, THERMAL_STATUS_MODERATE=2,
            THERMAL_STATUS_SEVERE=3, THERMAL_STATUS_CRITICAL=4, THERMAL_STATUS_EMERGENCY=5, THERMAL_STATUS_SHUTDOWN=6;
    public interface OnThermalStatusChangedListener { void onThermalStatusChanged(int status); }
    public boolean saving, failRead, failRegistration;
    public int status, reads, registrations, removals;
    public OnThermalStatusChangedListener listener;
    public final Handler main = new Handler();

    public boolean isPowerSaveMode() { return saving; }
    public int getCurrentThermalStatus() {
        if (Build.VERSION.SDK_INT < 29) throw new AssertionError("read requires API 29");
        reads++;
        if (failRead) throw new IllegalStateException("no thermal reading");
        return status;
    }
    public void addThermalStatusListener(OnThermalStatusChangedListener next) {
        if (Build.VERSION.SDK_INT < 29) throw new AssertionError("listener requires API 29");
        if (listener != null) throw new AssertionError("duplicate thermal listener");
        if (failRegistration) throw new IllegalStateException("registration failed");
        listener = next;
        registrations++;
        postStatus(status);
    }
    public void removeThermalStatusListener(OnThermalStatusChangedListener previous) {
        if (listener != previous) throw new AssertionError("removed wrong thermal listener");
        listener = null;
        removals++;
    }
    public void postStatus(int value) {
        OnThermalStatusChangedListener queued = listener;
        main.post(() -> queued.onThermalStatusChanged(value));
    }
}`

const androidThermalEventChecks = `
package dev.gofastr.nativeui;
import android.content.Context;
import android.os.Build;
import android.os.PowerManager;
import java.util.ArrayDeque;
import java.util.ArrayList;
import java.util.List;
import org.json.JSONObject;

public class ThermalEventChecks {
    final Context context = new Context();
    final PowerManager power = context.power;
    final ArrayDeque<Runnable> control = new ArrayDeque<>(), waits = new ArrayDeque<>();
    final List<String> changes = new ArrayList<>();
    final AppEventRelay relay = new AppEventRelay("connection", this::call, power.main::post, control::add, waits::add,
            null, null, changed -> ThermalStatus.observe(context, changed), null, null);
    boolean foreground, wanted, ownerLost;
    long generation = 1;

    JSONObject call(JSONObject request) {
        check("connection".equals(request.optString("connection")), "event owner");
        switch (request.optString("kind")) {
            case "lifecycle":
                foreground = "foreground".equals(request.optString("lifecycle"));
                generation++;
                return JSON.object();
            case "thermal-interest":
                check(foreground, "interest requires foreground");
                return ownerLost ? JSON.object("error", JSON.object("code", "expired"))
                        : JSON.object("thermalWatch", JSON.object("generation", generation, "active", wanted));
            case "thermal-change":
                check(foreground && wanted && !ownerLost && request.optLong("eventGeneration") == generation,
                        "change requires active generation");
                changes.add(request.optJSONObject("thermalChange").optString("pressure"));
                return JSON.object();
            default:
                throw new AssertionError(request);
        }
    }

    static void check(boolean condition, String description) {
        if (!condition) throw new AssertionError(description);
    }

    void control() { while (!control.isEmpty()) control.remove().run(); }

    void poll() {
        waits.remove().run();
        power.main.drain();
        control();
    }

    void demand(boolean active) {
        wanted = active;
        generation++;
        poll();
    }

    JSONObject snapshot() {
        return ThermalStatus.snapshot(context, JSON.object("operation", "thermal"));
    }

    String pressure() throws Exception {
        JSONObject result = snapshot();
        check("completed".equals(result.optString("status")), "supported thermal snapshot");
        return result.optJSONObject("deviceInfo").optJSONObject("thermal").optString("pressure");
    }

    void availability() throws Exception {
        for (int api : new int[]{24, 28}) {
            Build.VERSION.SDK_INT = api;
            check(!ThermalStatus.available(context), "unsupported API " + api);
            JSONObject result = snapshot();
            check("unsupported".equals(result.optString("status")) && !result.has("deviceInfo"), "unsupported has no payload");
        }
        Build.VERSION.SDK_INT = 29;
        context.power = null;
        check(!ThermalStatus.available(context) && "unsupported".equals(snapshot().optString("status")), "missing power service");
        context.power = power;
        check(ThermalStatus.available(context) && power.reads == 0 && power.registrations == 0,
                "discovery checks the API and service without a read or registration");
        try {
            ThermalStatus.snapshot(context, JSON.object("operation", "thermal", "extra", true));
            throw new AssertionError("accepted arguments for a thermal snapshot");
        } catch (IllegalArgumentException expected) {}
        String[] levels = {"none", "light", "moderate", "severe", "critical", "emergency", "shutdown", "unknown"};
        for (int status = 0; status < levels.length; status++) {
            power.status = status;
            check(levels[status].equals(pressure()), "thermal status " + status);
        }
        power.failRead = true;
        check("unknown".equals(pressure()) && power.registrations == 0, "failed read stays unknown");
        power.failRead = false;
        power.failRegistration = true;
        List<JSONObject> failed = new ArrayList<>();
        check(ThermalStatus.observe(context, failed::add) == null && power.listener == null &&
                failed.equals(List.of(JSON.object("pressure", "unknown"))), "failed registration reports unknown");
        power.failRegistration = false;
    }

    void lifecycle() {
        power.status = PowerManager.THERMAL_STATUS_LIGHT;
        relay.visibility(true);
        check(waits.isEmpty(), "wait for foreground admission");
        control();
        power.main.drain();
        poll();
        check(power.listener == null && changes.isEmpty(), "no registration without demand");
        demand(true);
        check(power.registrations == 1 && changes.equals(List.of("light")), "one registration and initial snapshot");
        power.main.drain();
        power.postStatus(PowerManager.THERMAL_STATUS_LIGHT);
        power.postStatus(PowerManager.THERMAL_STATUS_SEVERE);
        power.postStatus(19);
        power.postStatus(42);
        power.main.drain();
        control();
        check(changes.equals(List.of("light", "severe", "unknown")), "distinct pressure changes in order");

        PowerManager.OnThermalStatusChangedListener first = power.listener;
        first.onThermalStatusChanged(PowerManager.THERMAL_STATUS_MODERATE);
        demand(false);
        first.onThermalStatusChanged(PowerManager.THERMAL_STATUS_CRITICAL);
        control();
        check(power.listener == null && power.removals == 1 && changes.size() == 3, "unsubscribe fences queued and late changes");

        demand(true);
        power.postStatus(PowerManager.THERMAL_STATUS_SEVERE);
        power.main.drain();
        power.postStatus(PowerManager.THERMAL_STATUS_CRITICAL);
        relay.visibility(false);
        check(power.listener == null && power.removals == 2, "background unregisters immediately");
        poll();
        check(waits.isEmpty() && changes.size() == 4, "background fences queued changes and interest");

        power.status = PowerManager.THERMAL_STATUS_MODERATE;
        relay.visibility(true);
        control();
        power.main.drain();
        poll();
        check(power.registrations == 3 && changes.get(4).equals("moderate"), "resume takes a fresh snapshot");
        power.main.drain();
        power.listener.onThermalStatusChanged(PowerManager.THERMAL_STATUS_CRITICAL);
        ownerLost = true;
        poll();
        check(power.listener == null && power.removals == 3 && waits.isEmpty() && changes.size() == 5,
                "owner loss releases the observer and fences changes");

        ownerLost = false;
        relay.visibility(false);
        relay.visibility(true);
        control();
        power.main.drain();
        poll();
        power.postStatus(PowerManager.THERMAL_STATUS_CRITICAL);
        waits.remove().run();
        relay.close();
        power.main.drain();
        control();
        check(power.listener == null && power.removals == 4 && waits.isEmpty() && changes.size() == 6,
                "destroy fences pending platform and interest callbacks");
    }

    public static void main(String[] args) throws Exception {
        ThermalEventChecks test = new ThermalEventChecks();
        test.availability();
        test.lifecycle();
    }
}
`
