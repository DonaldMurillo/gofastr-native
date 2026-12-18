package android_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	renderandroid "github.com/DonaldMurillo/gofastr-native/render/android"
)

// runViewTreeJava runs a single-file Java program on the host JVM and
// requires it to print PASS.
func runViewTreeJava(t *testing.T, name, program string) {
	t.Helper()
	java, err := exec.LookPath("java")
	if err != nil {
		t.Skip("Java runtime unavailable")
	}
	path := filepath.Join(t.TempDir(), name+".java")
	if err := os.WriteFile(path, []byte(program), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(java, path).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "PASS") {
		t.Fatalf("%s failed: %v\n%s", name, err, out)
	}
}

// TestAndroidViewSecureInputUsesPasswordTypes runs TextInputControl.configure
// from ViewTree.java on a JVM, with the Android framework constants it reads,
// and checks the input type and IME options a secure field gets. A secure field
// that loses its password variation shows the secret on screen, to
// accessibility services and to the keyboard.
func TestAndroidViewSecureInputUsesPasswordTypes(t *testing.T) {
	t.Parallel()
	body, err := renderandroid.Sources.ReadFile("ViewTree.java")
	if err != nil {
		t.Fatal(err)
	}
	configure := javaSectionBetween(t, string(body), "        void configure(JSONObject node, boolean valueChanged) {", "        /** Shows the app's value.")
	program := `import java.util.*;

class ViewSecureFixture {
    // Values from the Android SDK's android.text.InputType and EditorInfo.
    static final class InputType {
        static final int TYPE_MASK_CLASS = 0x0000000f, TYPE_MASK_VARIATION = 0x00000ff0;
        static final int TYPE_CLASS_TEXT = 1, TYPE_CLASS_NUMBER = 2, TYPE_CLASS_PHONE = 3;
        static final int TYPE_TEXT_VARIATION_URI = 0x10, TYPE_TEXT_VARIATION_EMAIL_ADDRESS = 0x20;
        static final int TYPE_TEXT_VARIATION_PASSWORD = 0x80;
        static final int TYPE_TEXT_FLAG_CAP_SENTENCES = 0x4000, TYPE_TEXT_FLAG_MULTI_LINE = 0x20000;
        static final int TYPE_NUMBER_FLAG_SIGNED = 0x1000, TYPE_NUMBER_FLAG_DECIMAL = 0x2000;
        static final int TYPE_NUMBER_VARIATION_PASSWORD = 0x10;
    }
    static final class EditorInfo {
        static final int IME_ACTION_NONE = 1, IME_ACTION_SEARCH = 3, IME_ACTION_DONE = 6;
        static final int IME_FLAG_NO_PERSONALIZED_LEARNING = 0x1000000;
    }
    static final class JSONObject {
        final Map<String, Object> values = new HashMap<>();
        JSONObject put(String key, Object value) { values.put(key, value); return this; }
        String optString(String key, String fallback) { Object v = values.get(key); return v instanceof String ? (String) v : fallback; }
        boolean optBoolean(String key, boolean fallback) { Object v = values.get(key); return v instanceof Boolean ? (Boolean) v : fallback; }
        int optInt(String key, int fallback) { Object v = values.get(key); return v instanceof Integer ? (Integer) v : fallback; }
        JSONObject optJSONObject(String key) { return null; }
    }
    interface InputFilter {}
    static final class ViewTextFilter implements InputFilter { ViewTextFilter(boolean multiline, int maxLength) {} }
    static final class EditText {
        int inputType, imeOptions;
        String text = "";
        int getInputType() { return inputType; }
        void setInputType(int type) { inputType = type; }
        void setImeOptions(int options) { imeOptions = options; }
        void setSingleLine(boolean single) {}
        int getSelectionStart() { return -1; }
        int getSelectionEnd() { return -1; }
        int length() { return text.length(); }
        void setSelection(int start, int end) {}
        void setHint(String hint) {}
        void setFilters(InputFilter[] filters) {}
        void setEnabled(boolean enabled) {}
    }
    static final class Handler { void removeCallbacks(Runnable task) {} }
    final Handler handler = new Handler();
    void applyTypography(EditText edit, JSONObject typography) {}

    final class Control {
        final EditText edit = new EditText();
        final boolean multiline;
        boolean changePending;
        final Runnable changeTask = () -> {};
        Control(boolean multiline) { this.multiline = multiline; }
        void setValue(String value) { edit.text = value; }

` + configure + `
    }

    static void check(boolean ok, String msg) {
        if (!ok) throw new AssertionError(msg);
    }

    Control configured(String keyboard, boolean secure, boolean multiline) {
        Control control = new Control(multiline);
        JSONObject node = new JSONObject().put("keyboard", keyboard).put("value", "hunter2");
        if (secure) node.put("secure", true);
        control.configure(node, true);
        return control;
    }

    static int variation(Control c) { return c.edit.inputType & InputType.TYPE_MASK_VARIATION; }
    static int kind(Control c) { return c.edit.inputType & InputType.TYPE_MASK_CLASS; }
    static boolean learns(Control c) { return (c.edit.imeOptions & EditorInfo.IME_FLAG_NO_PERSONALIZED_LEARNING) == 0; }

    void run() {
        for (String keyboard : new String[] { "", "email", "url", "phone", "search" }) {
            Control secure = configured(keyboard, true, false);
            check(kind(secure) == InputType.TYPE_CLASS_TEXT && variation(secure) == InputType.TYPE_TEXT_VARIATION_PASSWORD,
                    "secure " + keyboard + " input type " + secure.edit.inputType);
            check(!learns(secure), "secure " + keyboard + " input lets the keyboard learn its value");
            Control plain = configured(keyboard, false, false);
            check(variation(plain) != InputType.TYPE_TEXT_VARIATION_PASSWORD, "plain " + keyboard + " input is a password");
            check(learns(plain), "plain " + keyboard + " input turns keyboard learning off");
        }
        for (String keyboard : new String[] { "number", "decimal" }) {
            Control secure = configured(keyboard, true, false);
            check(kind(secure) == InputType.TYPE_CLASS_NUMBER && variation(secure) == InputType.TYPE_NUMBER_VARIATION_PASSWORD,
                    "secure " + keyboard + " input type " + secure.edit.inputType);
            check(!learns(secure), "secure " + keyboard + " input lets the keyboard learn its value");
            Control plain = configured(keyboard, false, false);
            check(variation(plain) != InputType.TYPE_NUMBER_VARIATION_PASSWORD, "plain " + keyboard + " input is a password");
        }
        // A field that turns secure in place gets the password type at once.
        Control control = configured("", false, false);
        control.configure(new JSONObject().put("secure", true), false);
        check(variation(control) == InputType.TYPE_TEXT_VARIATION_PASSWORD, "a field that turns secure stays plain text");
        control.configure(new JSONObject(), false);
        check(variation(control) != InputType.TYPE_TEXT_VARIATION_PASSWORD, "a field that turns plain stays a password");
        System.out.println("PASS");
    }

    public static void main(String[] args) { new ViewSecureFixture().run(); }
}
`
	runViewTreeJava(t, "ViewSecureFixture", program)
}

// TestAndroidViewImageDecodeIsBounded runs ViewTree.java's readBounded and
// decodeBounded on a JVM. BitmapFactory is replaced by a decoder that reads
// the image size from an 8-byte header and allocates nothing, so the test can
// feed a header far larger than any real image.
func TestAndroidViewImageDecodeIsBounded(t *testing.T) {
	t.Parallel()
	body, err := renderandroid.Sources.ReadFile("ViewTree.java")
	if err != nil {
		t.Fatal(err)
	}
	source := string(body)
	limits := javaSectionBetween(t, source, "    private static final int IMAGE_MAX_BYTES", "    private static final java.util.concurrent.ExecutorService IMAGE_LOADER")
	bounded := javaSectionBetween(t, source, "    private static byte[] readBounded(", "    // Text inputs")
	program := `class ViewImageFixture {
    static final class Bitmap {
        final int width, height;
        Bitmap(int width, int height) { this.width = width; this.height = height; }
    }
    /** Reads width and height as two big-endian ints; decodes nothing. */
    static final class BitmapFactory {
        static final class Options {
            boolean inJustDecodeBounds;
            int inSampleSize, outWidth, outHeight;
        }
        static Bitmap decodeByteArray(byte[] bytes, int offset, int length, Options opts) {
            java.nio.ByteBuffer header = java.nio.ByteBuffer.wrap(bytes, offset, length);
            int w = header.getInt(), h = header.getInt();
            if (opts.inJustDecodeBounds) {
                opts.outWidth = w;
                opts.outHeight = h;
                return null;
            }
            int sample = Math.max(1, opts.inSampleSize);
            return new Bitmap(w / sample, h / sample);
        }
    }
    /** A stream of n bytes that records how many were read. */
    static final class CountingStream extends java.io.InputStream {
        final long size;
        long read;
        CountingStream(long size) { this.size = size; }
        @Override public int read() { return read < size ? (int) (read++ & 0x7f) : -1; }
        @Override public int read(byte[] b, int off, int len) {
            if (read >= size) return -1;
            int n = (int) Math.min(len, size - read);
            read += n;
            return n;
        }
    }

    static void check(boolean ok, String msg) {
        if (!ok) throw new AssertionError(msg);
    }

    static byte[] header(int w, int h) {
        return java.nio.ByteBuffer.allocate(8).putInt(w).putInt(h).array();
    }

` + limits + bounded + `
    public static void main(String[] args) throws Exception {
        check(IMAGE_MAX_BYTES == 8 << 20 && IMAGE_MAX_SIDE == 4096, "image limits changed; update this test");

        byte[] fits = readBounded(new CountingStream(IMAGE_MAX_BYTES));
        check(fits != null && fits.length == IMAGE_MAX_BYTES, "an image of exactly the byte cap must load");
        CountingStream over = new CountingStream(IMAGE_MAX_BYTES + 1L);
        check(readBounded(over) == null, "an image over the byte cap must be refused");
        CountingStream large = new CountingStream(IMAGE_MAX_BYTES * 4L);
        check(readBounded(large) == null, "a stream four times the cap must be refused");
        check(large.read <= IMAGE_MAX_BYTES + 16384L, "readBounded kept reading past the cap: " + large.read);

        Bitmap small = decodeBounded(header(640, 480));
        check(small != null && small.width == 640 && small.height == 480, "a small image must decode at full size");
        Bitmap edge = decodeBounded(header(IMAGE_MAX_SIDE, IMAGE_MAX_SIDE));
        check(edge != null && edge.width == IMAGE_MAX_SIDE, "an image at the side cap must decode at full size");
        int[][] huge = { { 4097, 10 }, { 10, 8193 }, { 30000, 20000 }, { Integer.MAX_VALUE, Integer.MAX_VALUE } };
        for (int[] size : huge) {
            Bitmap bitmap = decodeBounded(header(size[0], size[1]));
            check(bitmap != null, size[0] + "x" + size[1] + " must decode downsampled");
            check(bitmap.width <= IMAGE_MAX_SIDE && bitmap.height <= IMAGE_MAX_SIDE,
                    size[0] + "x" + size[1] + " decoded at " + bitmap.width + "x" + bitmap.height);
        }
        Bitmap halved = decodeBounded(header(8192, 6000));
        check(halved.width == 4096 && halved.height == 3000, "8192 px wide must decode at half size, not smaller");
        check(decodeBounded(header(0, 100)) == null && decodeBounded(header(-1, -1)) == null, "an unreadable header must not decode");
        System.out.println("PASS");
    }
}
`
	runViewTreeJava(t, "ViewImageFixture", program)
}
