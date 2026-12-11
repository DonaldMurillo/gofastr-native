package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

func TestAndroidPdfPreviewAndPrintHostWiring(t *testing.T) {
	activity, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	services, err := renderandroid.Sources.ReadFile("Services.java")
	if err != nil {
		t.Fatal(err)
	}
	media, err := renderandroid.Sources.ReadFile("MediaContent.java")
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name, source, start, end, call string
	}{
		{"pdf-preview capability", string(activity), "Map<String,String> caps =", "Map<String,List<String>> operations =", `caps.put("pdf-preview/v1", "available");`},
		{"print capability", string(activity), "Map<String,String> caps =", "Map<String,List<String>> operations =", `caps.put("print/v1", printAvailable ? "available" : "unavailable");`},
		{"print operation", string(activity), "Map<String,List<String>> operations =", "JSONObject reply = connect(caps, operations);", `operations.put("print/v1", Collections.singletonList("pdf"));`},
		{"connect pdf-preview downgrade literal", string(activity), "private JSONObject connect(", "private JSONObject request(", `omitUnknownCapability(hello, "pdf-preview/v1", message)`},
		{"connect print downgrade literal", string(activity), "private JSONObject connect(", "private JSONObject request(", `omitUnknownCapability(hello, "print/v1", message)`},
		{"onCreate cleans preview temp files", string(activity), "@Override public void onCreate(", "private JSONObject connect(", `PdfPreview.cleanTempFiles(getCacheDir());`},
		{"onPause closes active PDF preview", string(activity), "@Override protected void onPause()", "@Override protected void onSaveInstanceState(", `pdfPreviews.closeActive();`},
		{"onStop closes active PDF preview", string(activity), "@Override protected void onStop()", "@Override protected void onResume()", `pdfPreviews.closeActive();`},
		{"onDestroy closes active PDF preview", string(activity), "@Override protected void onDestroy()", "JSONObject command(", `pdfPreviews.closeActive();`},
		{"protected screen lock closes PDF preview", string(activity), "private void lockProtectedFrames()", "private void reopenLocked()", `pdfPreviews.closeActive();`},
		{"protected screen lock cancels print", string(activity), "private void lockProtectedFrames()", "private void reopenLocked()", `services.cancelPrint();`},
		{"Services cleans print temp files", string(services), "Services(GofastrActivity host,", "boolean supportsFileStreams()", `PdfPrint.cleanTempFiles(host.getCacheDir());`},
		{"Services print dispatch", string(services), "void run(JSONObject request,", "private void openURL(", `else if(request.has("print")) pdfPrint.start(request.optJSONObject("print"), admittedAction, owner, taskCallback(this::finish));`},
		{"Services back cancels print", string(services), "boolean back()", "void resume()", `pdfPrint.cancel()`},
		{"Services resume", string(services), "void resume()", "void pause()", `pdfPrint.resume();`},
		{"Services pause", string(services), "void pause()", "void stopped()", `pdfPrint.pause();`},
		{"Services ownerLost", string(services), "void ownerLost(", "void save(", `pdfPrint.ownerLost(owner);`},
		{"Services dispose", string(services), "void dispose()", "void activityResult(", `pdfPrint.dispose();`},
		{"MediaContent mounts PdfPreview", string(media), "JSONObject preview=payload.optJSONObject(\"preview\");", "order(item.box,retained.size()-1);", `item.pdf=new PdfPreview(host,preview);`},
		{"MediaContent releases PdfPreview on update", string(media), "JSONObject preview=payload.optJSONObject(\"preview\");", "order(item.box,retained.size()-1);", `item.releasePdf();`},
		{"MediaContent suspends PdfPreview", string(media), "@Override public void suspend()", "@Override public void dispose()", `item.pdf.suspend();`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			section := androidJavaSection(t, tc.source, tc.start, tc.end)
			if !strings.Contains(section, tc.call) {
				t.Errorf("missing %q in:\n%s", tc.call, section)
			}
		})
	}
}

func TestAndroidPdfPreviewAndPrintLegacyHello(t *testing.T) {
	activity, err := renderandroid.Sources.ReadFile("GofastrActivity.java")
	if err != nil {
		t.Fatal(err)
	}
	connect := androidJavaSection(t, string(activity), "    private JSONObject connect(", "    private JSONObject request(")

	runAndroidJavaFixture(t, "AndroidPdfPrintHelloChecks", `import java.util.*;

public class AndroidPdfPrintHelloChecks {
    static class MotionSensors { static final String CAPABILITY = "motion/v1"; }
    static class WindowBrightness { static final String CAPABILITY = "window-brightness/v1"; }
    static class ScreenOrientation { static final String CAPABILITY = "screen-orientation/v1"; }
    static class StatusBar { static final String CAPABILITY = "status-bar/v1"; }
    static class StoreReview { static final String CAPABILITY = "store-review/v1"; }
    static class SystemHandoff { static final String CAPABILITY = "system-handoff/v1"; }
    static class JSONObject extends LinkedHashMap<String,Object> {
        JSONObject() {}
        JSONObject(Map<String,?> values) { super(values); }
        boolean has(String key) { return containsKey(key); }
        JSONObject getJSONObject(String key) { return (JSONObject) get(key); }
        JSONObject optJSONObject(String key) { Object v = get(key); return v instanceof JSONObject ? (JSONObject) v : null; }
        String optString(String key) { Object v = get(key); return v == null ? "" : v.toString(); }
    }
    static class JSONArray extends ArrayList<Object> {
        JSONArray(Collection<?> c) { super(c); }
    }
    static class JSON {
        static JSONObject object(Object... kv) {
            JSONObject o = new JSONObject();
            for (int i = 0; i < kv.length; i += 2) o.put((String) kv[i], kv[i + 1]);
            return o;
        }
    }

    final boolean rejectPdfPreview;
    final boolean rejectPrint;
    final boolean rejectLifecycle;
    final boolean rejectOperations;
    int calls;
    JSONObject lastHello;

    AndroidPdfPrintHelloChecks(boolean rejectPdfPreview, boolean rejectPrint, boolean rejectLifecycle, boolean rejectOperations) {
        this.rejectPdfPreview = rejectPdfPreview;
        this.rejectPrint = rejectPrint;
        this.rejectLifecycle = rejectLifecycle;
        this.rejectOperations = rejectOperations;
    }

    JSONObject command(JSONObject req) throws Exception {
        calls++;
        lastHello = req.getJSONObject("hello");
        JSONObject ops = lastHello.optJSONObject("operations");
        JSONObject caps = lastHello.getJSONObject("capabilities");
        if (rejectOperations && ops != null) throw new Exception("nativeui: invalid command");
        if (rejectLifecycle && caps.has("lifecycle/v1")) {
            return JSON.object("error", JSON.object("message", "nativeui: invalid capability \"lifecycle/v1\""));
        }
        if (rejectPdfPreview && caps.has("pdf-preview/v1")) {
            return JSON.object("error", JSON.object("message", "nativeui: invalid capability \"pdf-preview/v1\""));
        }
        if (rejectPrint && caps.has("print/v1")) {
            return JSON.object("error", JSON.object("message", "nativeui: invalid capability \"print/v1\""));
        }
        return JSON.object("connection", "c1");
    }

    static void check(boolean cond, String msg) { if (!cond) throw new AssertionError(msg); }

    public static void main(String[] args) throws Exception {
        Map<String,String> caps = new LinkedHashMap<>();
        caps.put("navigation/v1", "available");
        caps.put("editor/v1", "available");
        caps.put("lifecycle/v1", "available");
        caps.put("pdf-preview/v1", "available");
        caps.put("print/v1", "available");
        caps.put(StoreReview.CAPABILITY, "available");
        Map<String,List<String>> ops = new LinkedHashMap<>();
        ops.put("print/v1", Collections.singletonList("pdf"));
        ops.put(StoreReview.CAPABILITY, Collections.singletonList("request"));

        // 1. Modern runtime keeps both pdf-preview/v1 and print/v1 + pdf operation.
        AndroidPdfPrintHelloChecks modern = new AndroidPdfPrintHelloChecks(false, false, false, false);
        JSONObject reply = modern.connect(caps, ops);
        check("c1".equals(reply.optString("connection")) && modern.calls == 1, "modern hello failed");
        check("available".equals(modern.lastHello.getJSONObject("capabilities").get("pdf-preview/v1")), "missing pdf-preview");
        check("available".equals(modern.lastHello.getJSONObject("capabilities").get("print/v1")), "missing print");
        check(Collections.singletonList("pdf").equals(modern.lastHello.getJSONObject("operations").get("print/v1")), "missing print op");

        // 2. Older runtime rejecting pdf-preview/v1 keeps print/v1.
        AndroidPdfPrintHelloChecks noPreview = new AndroidPdfPrintHelloChecks(true, false, false, false);
        reply = noPreview.connect(caps, ops);
        check("c1".equals(reply.optString("connection")) && noPreview.calls == 2, "pdf-preview downgrade failed");
        check(!noPreview.lastHello.getJSONObject("capabilities").has("pdf-preview/v1"), "pdf-preview not stripped");
        check(noPreview.lastHello.getJSONObject("capabilities").has("print/v1"), "print lost during pdf-preview downgrade");

        // 3. Older runtime rejecting print/v1 strips print/v1 capability and operation while keeping pdf-preview/v1.
        AndroidPdfPrintHelloChecks noPrint = new AndroidPdfPrintHelloChecks(false, true, false, false);
        reply = noPrint.connect(caps, ops);
        check("c1".equals(reply.optString("connection")) && noPrint.calls == 2, "print downgrade failed");
        check(!noPrint.lastHello.getJSONObject("capabilities").has("print/v1"), "print cap not stripped");
        check(!noPrint.lastHello.getJSONObject("operations").has("print/v1"), "print op not stripped");
        check(noPrint.lastHello.getJSONObject("capabilities").has("pdf-preview/v1"), "pdf-preview lost");

        // 4. Older runtime rejecting both pdf-preview/v1 and print/v1.
        AndroidPdfPrintHelloChecks neither = new AndroidPdfPrintHelloChecks(true, true, false, false);
        reply = neither.connect(caps, ops);
        check("c1".equals(reply.optString("connection")) && neither.calls == 3, "dual downgrade failed");
        check(!neither.lastHello.getJSONObject("capabilities").has("pdf-preview/v1"), "pdf-preview still present");
        check(!neither.lastHello.getJSONObject("capabilities").has("print/v1"), "print still present");
        check(!neither.lastHello.getJSONObject("operations").has("print/v1"), "print op still present");

        // 5. Older runtime rejecting lifecycle/v1 drops pdf-preview/v1, print/v1, and print/v1 op together.
        AndroidPdfPrintHelloChecks preLifecycle = new AndroidPdfPrintHelloChecks(false, false, true, false);
        reply = preLifecycle.connect(caps, ops);
        check("c1".equals(reply.optString("connection")) && preLifecycle.calls == 2, "lifecycle downgrade failed");
        check(!preLifecycle.lastHello.getJSONObject("capabilities").has("pdf-preview/v1"), "lifecycle kept pdf-preview");
        check(!preLifecycle.lastHello.getJSONObject("capabilities").has("print/v1"), "lifecycle kept print");
        check(!preLifecycle.lastHello.getJSONObject("operations").has("print/v1"), "lifecycle kept print op");

        // 6. Legacy runtime rejecting operations field drops pdf-preview/v1, print/v1, and operations.
        AndroidPdfPrintHelloChecks legacy = new AndroidPdfPrintHelloChecks(false, false, false, true);
        reply = legacy.connect(caps, ops);
        check("c1".equals(reply.optString("connection")) && legacy.calls == 2, "legacy operations fallback failed");
        check(!legacy.lastHello.has("operations"), "operations still present");
        check(!legacy.lastHello.getJSONObject("capabilities").has("pdf-preview/v1"), "legacy kept pdf-preview");
        check(!legacy.lastHello.getJSONObject("capabilities").has("print/v1"), "legacy kept print");
    }
`+connect+"\n}")
}

func TestAndroidPdfPreviewAndPrintBehavior(t *testing.T) {
	javac, err := exec.LookPath("javac")
	if err != nil {
		t.Skip("JDK unavailable")
	}
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("Java runtime unavailable")
	}
	fixture, err := os.ReadFile(filepath.Join("testdata", "AndroidPdfPrintFixture.java"))
	if err != nil {
		t.Fatal(err)
	}
	pdfPreviewSrc, err := renderandroid.Sources.ReadFile("PdfPreview.java")
	if err != nil {
		t.Fatal(err)
	}
	pdfPrintSrc, err := renderandroid.Sources.ReadFile("PdfPrint.java")
	if err != nil {
		t.Fatal(err)
	}
	pdfCacheSrc, err := renderandroid.Sources.ReadFile("PdfCache.java")
	if err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	files := map[string]string{
		"dev/gofastr/nativeui/PdfPreview.java":             string(pdfPreviewSrc),
		"dev/gofastr/nativeui/PdfPrint.java":               string(pdfPrintSrc),
		"dev/gofastr/nativeui/PdfCache.java":               string(pdfCacheSrc),
		"dev/gofastr/nativeui/AndroidPdfPrintFixture.java": string(fixture),
		"dev/gofastr/nativeui/JSON.java": `package dev.gofastr.nativeui;
import org.json.JSONObject;
public class JSON {
    public static JSONObject object(Object... fields) {
        JSONObject result = new JSONObject();
        for (int i = 0; i < fields.length; i += 2) result.put((String) fields[i], fields[i + 1]);
        return result;
    }
}`,
		"dev/gofastr/nativeui/Services.java": `package dev.gofastr.nativeui;
import org.json.JSONObject;
public class Services {
    public static JSONObject outcome(String status, String message) {
        return JSON.object("status", status, "message", message);
    }
}`,
		"dev/gofastr/nativeui/Appearance.java": `package dev.gofastr.nativeui;
import android.view.View;
public class Appearance {
    enum Tone { SECONDARY, OUTLINE }
    void apply(View view, Tone tone) {}
}`,
		"dev/gofastr/nativeui/GofastrActivity.java": `package dev.gofastr.nativeui;
import android.content.Context;
import android.content.res.Resources;
import android.os.Handler;
import android.view.View;
import android.widget.Button;
import android.widget.LinearLayout;
import android.widget.TextView;
import java.io.File;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;
public class GofastrActivity extends Context {
    final Handler main;
    final ExecutorService workers = Executors.newSingleThreadExecutor(r -> {
        Thread t = new Thread(r, "test-worker");
        t.setDaemon(true);
        return t;
    });
    final PdfPreview.Coordinator pdfPreviews = new PdfPreview.Coordinator();
    final Appearance appearance = new Appearance();
    private final File cacheDir;
    public GofastrActivity(Context base, Handler main, File cacheDir) {
        super(base.service);
        this.main = main;
        this.cacheDir = cacheDir;
        PdfPreview.cleanTempFiles(getCacheDir());
        PdfPrint.cleanTempFiles(getCacheDir());
    }
    @Override public File getCacheDir() { return cacheDir; }
    public Resources getResources() { return new Resources(); }
    public LinearLayout column() { return new LinearLayout(this); }
    public LinearLayout row() { return new LinearLayout(this); }
    public TextView text(String value, int size) { TextView t = new TextView(this); t.setText(value); return t; }
    public Button button(String label, String id, View.OnClickListener listener) {
        Button b = new Button(this); b.setText(label); b.setOnClickListener(listener); return b;
    }
    public int dp(int size) { return size; }
    public static void identify(View view, String id) { view.tag = id; }
}`,
		"org/json/JSONObject.java": `package org.json;
import java.util.LinkedHashMap;
import java.util.Map;
public class JSONObject {
    private final Map<String,Object> fields = new LinkedHashMap<>();
    public void put(String key, Object value) { fields.put(key, value); }
    public boolean has(String key) { return fields.containsKey(key); }
    public JSONObject optJSONObject(String key) { Object v = fields.get(key); return v instanceof JSONObject ? (JSONObject) v : null; }
    public String optString(String key) { Object v = fields.get(key); return v == null ? "" : v.toString(); }
    public int optInt(String key, int fallback) { Object v = fields.get(key); return v instanceof Number ? ((Number) v).intValue() : fallback; }
    public String toString() { return fields.toString(); }
}`,
		"android/content/Context.java": `package android.content;
import java.io.File;
public class Context {
    public static final String PRINT_SERVICE = "print";
    public final Object service;
    public Context(Object service) { this.service = service; }
    public Object getSystemService(String name) { return PRINT_SERVICE.equals(name) ? service : null; }
    public File getCacheDir() { return null; }
}`,
		"android/content/res/Resources.java": `package android.content.res;
import android.util.DisplayMetrics;
public class Resources {
    public DisplayMetrics getDisplayMetrics() { return new DisplayMetrics(); }
}`,
		"android/util/DisplayMetrics.java": `package android.util;
public class DisplayMetrics {
    public float density = 2.0f;
}`,
		"android/util/Base64.java": `package android.util;
public class Base64 {
    public static final int DEFAULT = 0;
    public static byte[] decode(String input, int flags) {
        return java.util.Base64.getMimeDecoder().decode(input);
    }
}`,
		"android/os/Bundle.java": `package android.os;
public class Bundle {}`,
		"android/os/CancellationSignal.java": `package android.os;
public class CancellationSignal {
    public volatile boolean canceled;
    public boolean isCanceled() { return canceled; }
}`,
		"android/os/Looper.java": `package android.os;
public class Looper {
    private static final Looper MAIN = new Looper();
    public static Looper getMainLooper() { return MAIN; }
    public static Looper myLooper() { return null; }
}`,
		"android/os/Handler.java": `package android.os;
import java.util.ArrayList;
import java.util.List;
import java.util.concurrent.ConcurrentLinkedQueue;
public class Handler {
    private final ConcurrentLinkedQueue<Runnable> queue = new ConcurrentLinkedQueue<>();
    private final List<Runnable> delayed = new ArrayList<>();
    public boolean post(Runnable task) { return queue.add(task); }
    public synchronized boolean postDelayed(Runnable task, long delayMs) { return delayed.add(task); }
    public synchronized void removeCallbacks(Runnable task) { delayed.remove(task); }
    public void drain() {
        Runnable task;
        while ((task = queue.poll()) != null) task.run();
    }
    public void runDelayedNow() {
        List<Runnable> copy;
        synchronized (this) {
            copy = new ArrayList<>(delayed);
            delayed.clear();
        }
        for (Runnable task : copy) task.run();
    }
}`,
		"android/os/ParcelFileDescriptor.java": `package android.os;
import java.io.Closeable;
import java.io.File;
import java.io.FileDescriptor;
import java.io.IOException;
import java.io.RandomAccessFile;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.TimeUnit;
public class ParcelFileDescriptor implements Closeable {
    public static final int MODE_READ_ONLY = 0x10000000;
    public static final int MODE_READ_WRITE = 0x30000000;
    public static volatile int openCount;
    public CountDownLatch entered;
    public CountDownLatch proceed;
    public boolean failClose;
    public boolean failWrite;
    private final RandomAccessFile raf;
    public volatile boolean closed;
    private ParcelFileDescriptor(RandomAccessFile raf) {
        this.raf = raf;
        openCount++;
    }
    public static ParcelFileDescriptor open(File file, int mode) throws IOException {
        return new ParcelFileDescriptor(new RandomAccessFile(file, mode == MODE_READ_ONLY ? "r" : "rw"));
    }
    public FileDescriptor getFileDescriptor() throws IOException {
        if (entered != null) entered.countDown();
        if (proceed != null) {
            try {
                if (!proceed.await(5, TimeUnit.SECONDS)) throw new IOException("destination timed out");
            } catch (InterruptedException e) {
                Thread.currentThread().interrupt();
                throw new IOException(e);
            }
        }
        if (failWrite) return new FileDescriptor();
        return raf.getFD();
    }
    @Override public void close() throws IOException {
        if (!closed) {
            closed = true;
            openCount--;
            raf.close();
            if (failClose) throw new IOException("destination close failed");
        }
    }
}`,
		"android/graphics/Color.java": `package android.graphics;
public class Color {
    public static final int WHITE = 0xffffffff;
}`,
		"android/graphics/Matrix.java": `package android.graphics;
public class Matrix {}`,
		"android/graphics/Rect.java": `package android.graphics;
public class Rect {}`,
		"android/graphics/Bitmap.java": `package android.graphics;
public class Bitmap {
    public enum Config { ARGB_8888, RGB_565 }
    private final int width;
    private final int height;
    public final Config config;
    public int erasedColor;
    private boolean recycled;
    private Bitmap(int width, int height, Config config) {
        this.width = width;
        this.height = height;
        this.config = config;
    }
    public static Bitmap createBitmap(int width, int height, Config config) {
        return new Bitmap(width, height, config);
    }
    public int getWidth() { return width; }
    public int getHeight() { return height; }
    public void eraseColor(int color) { erasedColor = color; }
    public void recycle() { recycled = true; }
    public boolean isRecycled() { return recycled; }
}`,
		"android/graphics/pdf/PdfRenderer.java": `package android.graphics.pdf;
import android.graphics.Bitmap;
import android.graphics.Matrix;
import android.graphics.Rect;
import android.os.ParcelFileDescriptor;
import java.io.IOException;
import java.util.concurrent.CountDownLatch;
public class PdfRenderer implements AutoCloseable {
    public static int[][] configuredPages = new int[][] {{612, 792}};
    public static int overridePageCount = -1;
    public static boolean openSecurityError;
    public static boolean openIoError;
    public static volatile int createdCount;
    public static volatile int activeRenderers;
    public static volatile int openPages;
    public static volatile int lastRenderMode;
    public static volatile CountDownLatch onRenderStart;
    public static volatile CountDownLatch renderGate;
    public static volatile boolean ignoreRenderInterrupt;

    private final ParcelFileDescriptor input;
    private boolean closed;

    public static void reset() {
        configuredPages = new int[][] {{612, 792}};
        overridePageCount = -1;
        openSecurityError = false;
        openIoError = false;
        createdCount = 0;
        activeRenderers = 0;
        openPages = 0;
        lastRenderMode = 0;
        onRenderStart = null;
        renderGate = null;
        ignoreRenderInterrupt = false;
    }

    public PdfRenderer(ParcelFileDescriptor input) throws IOException {
        createdCount++;
        if (openSecurityError) throw new SecurityException("password required");
        if (openIoError) throw new IOException("corrupt pdf");
        this.input = input;
        activeRenderers++;
    }

    public int getPageCount() {
        return overridePageCount >= 0 ? overridePageCount : configuredPages.length;
    }

    public Page openPage(int index) {
        int[] dims = configuredPages[index];
        openPages++;
        return new Page(dims[0], dims[1]);
    }

    @Override public void close() {
        if (!closed) {
            closed = true;
            try { input.close(); } catch (IOException e) { throw new IllegalStateException(e); }
            finally { activeRenderers--; }
        }
    }

    public static final class Page implements AutoCloseable {
        public static final int RENDER_MODE_FOR_DISPLAY = 1;
        private final int width;
        private final int height;
        private boolean closed;
        Page(int width, int height) { this.width = width; this.height = height; }
        public int getWidth() { return width; }
        public int getHeight() { return height; }
        public void render(Bitmap destination, Rect destClip, Matrix transform, int renderMode) {
            lastRenderMode = renderMode;
            CountDownLatch started = onRenderStart;
            if (started != null) started.countDown();
            CountDownLatch gate = renderGate;
            if (gate != null) {
                for (;;) {
                    try { gate.await(); break; } catch (InterruptedException ignored) {
                        if (!ignoreRenderInterrupt) {
                            Thread.currentThread().interrupt();
                            break;
                        }
                    }
                }
            }
        }
        @Override public void close() {
            if (!closed) {
                closed = true;
                openPages--;
            }
        }
    }
}`,
		"android/view/View.java": `package android.view;
import java.util.ArrayList;
import java.util.List;
public class View {
    public static final int VISIBLE = 0, GONE = 8;
    public static final int ACCESSIBILITY_LIVE_REGION_POLITE = 1;
    public interface OnClickListener { void onClick(View v); }
    public interface OnAttachStateChangeListener {
        void onViewAttachedToWindow(View v);
        void onViewDetachedFromWindow(View v);
    }
    public Object tag;
    private int visibility = VISIBLE;
    private boolean enabled = true;
    private CharSequence contentDescription;
    private OnClickListener clickListener;
    private final List<OnAttachStateChangeListener> attachListeners = new ArrayList<>();
    public View(android.content.Context context) {}
    public void setPadding(int l, int t, int r, int b) {}
    public void setVisibility(int visibility) { this.visibility = visibility; }
    public int getVisibility() { return visibility; }
    public void setEnabled(boolean enabled) { this.enabled = enabled; }
    public boolean isEnabled() { return enabled; }
    public void setContentDescription(CharSequence desc) { this.contentDescription = desc; }
    public CharSequence getContentDescription() { return contentDescription; }
    public void setAccessibilityLiveRegion(int mode) {}
    public void setOnClickListener(OnClickListener listener) { this.clickListener = listener; }
    public void performClick() { if (enabled && clickListener != null) clickListener.onClick(this); }
    public void addOnAttachStateChangeListener(OnAttachStateChangeListener l) { attachListeners.add(l); }
    public void dispatchAttachedToWindow() { for (OnAttachStateChangeListener l : attachListeners) l.onViewAttachedToWindow(this); }
    public void dispatchDetachedFromWindow() { for (OnAttachStateChangeListener l : attachListeners) l.onViewDetachedFromWindow(this); }
}`,
		"android/widget/LinearLayout.java": `package android.widget;
import android.content.Context;
import android.view.View;
import java.util.ArrayList;
import java.util.List;
public class LinearLayout extends View {
    public static class LayoutParams {
        public int topMargin, rightMargin;
        public LayoutParams(int w, int h) {}
        public LayoutParams(int w, int h, float weight) {}
    }
    public final List<View> children = new ArrayList<>();
    public LinearLayout(Context context) { super(context); }
    public void addView(View child, LayoutParams params) { children.add(child); }
}`,
		"android/widget/TextView.java": `package android.widget;
import android.content.Context;
import android.view.View;
public class TextView extends View {
    private String text = "";
    public TextView(Context context) { super(context); }
    public void setText(CharSequence value) { this.text = value == null ? "" : value.toString(); }
    public String getText() { return text; }
}`,
		"android/widget/Button.java": `package android.widget;
import android.content.Context;
public class Button extends TextView {
    public Button(Context context) { super(context); }
}`,
		"android/widget/ImageView.java": `package android.widget;
import android.content.Context;
import android.graphics.Bitmap;
import android.view.View;
public class ImageView extends View {
    public enum ScaleType { FIT_CENTER }
    public Bitmap bitmap;
    public ImageView(Context context) { super(context); }
    public void setAdjustViewBounds(boolean adjust) {}
    public void setScaleType(ScaleType scaleType) {}
    public void setImageBitmap(Bitmap bitmap) { this.bitmap = bitmap; }
    public void setImageDrawable(Object drawable) { if (drawable == null) this.bitmap = null; }
}`,
		"android/print/PageRange.java": `package android.print;
public class PageRange {
    public static final PageRange ALL_PAGES = new PageRange();
}`,
		"android/print/PrintAttributes.java": `package android.print;
public class PrintAttributes {}`,
		"android/print/PrintDocumentInfo.java": `package android.print;
public class PrintDocumentInfo {
    public static final int CONTENT_TYPE_DOCUMENT = 0;
    public static final int PAGE_COUNT_UNKNOWN = -1;
    public final String name;
    public final int pageCount;
    PrintDocumentInfo(String name, int pageCount) { this.name = name; this.pageCount = pageCount; }
    public static final class Builder {
        private final String name;
        private int pageCount = PAGE_COUNT_UNKNOWN;
        public Builder(String name) { this.name = name; }
        public Builder setContentType(int type) { return this; }
        public Builder setPageCount(int count) { this.pageCount = count; return this; }
        public PrintDocumentInfo build() { return new PrintDocumentInfo(name, pageCount); }
    }
}`,
		"android/print/PrintDocumentAdapter.java": `package android.print;
import android.os.Bundle;
import android.os.CancellationSignal;
import android.os.ParcelFileDescriptor;
public abstract class PrintDocumentAdapter {
    public static class LayoutResultCallback {
        public boolean finished;
        public boolean cancelled;
        public PrintDocumentInfo info;
        public void onLayoutFinished(PrintDocumentInfo info, boolean changed) { this.finished = true; this.info = info; }
        public void onLayoutCancelled() { this.cancelled = true; }
    }
    public static class WriteResultCallback {
        public boolean finished;
        public boolean cancelled;
        public CharSequence failed;
        public volatile int calls;
        public void onWriteFinished(PageRange[] pages) { this.finished = true; calls++; }
        public void onWriteCancelled() { this.cancelled = true; calls++; }
        public void onWriteFailed(CharSequence error) { this.failed = error; calls++; }
    }
    public abstract void onLayout(PrintAttributes oldAttributes, PrintAttributes newAttributes,
            CancellationSignal cancellationSignal, LayoutResultCallback callback, Bundle extras);
    public abstract void onWrite(PageRange[] pages, ParcelFileDescriptor destination,
            CancellationSignal cancellationSignal, WriteResultCallback callback);
    public void onFinish() {}
}`,
		"android/print/PrintJob.java": `package android.print;
public class PrintJob {
    public boolean cancelled;
    public boolean failed;
    public boolean queued;
    public boolean started;
    public boolean completed;
    public boolean blocked;
    public void cancel() { cancelled = true; }
    public boolean isCancelled() { return cancelled; }
    public boolean isFailed() { return failed; }
    public boolean isQueued() { return queued; }
    public boolean isStarted() { return started; }
    public boolean isCompleted() { return completed; }
    public boolean isBlocked() { return blocked; }
}`,
		"android/print/PrintManager.java": `package android.print;
public class PrintManager {
    public String lastJobName;
    public PrintDocumentAdapter lastAdapter;
    public PrintJob lastJob;
    public PrintJob print(String printJobName, PrintDocumentAdapter documentAdapter, PrintAttributes attributes) {
        this.lastJobName = printJobName;
        this.lastAdapter = documentAdapter;
        this.lastJob = new PrintJob();
        return this.lastJob;
    }
}`,
	}

	args := []string{"--release", "11", "-encoding", "UTF-8", "-d", dir}
	for rel, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		args = append(args, path)
	}
	if output, err := exec.Command(javac, args...).CombinedOutput(); err != nil {
		t.Fatalf("compile Android PDF preview/print fixture: %v\n%s", err, output)
	}
	for _, scenario := range []string{"existing", "print-retry", "print-destination", "shared-cache", "retired-preview"} {
		t.Run(scenario, func(t *testing.T) {
			if output, err := exec.Command(java, "-cp", dir, "dev.gofastr.nativeui.AndroidPdfPrintFixture", scenario).CombinedOutput(); err != nil {
				t.Fatalf("Android PDF preview/print fixture failed: %v\n%s", err, output)
			}
		})
	}
}
