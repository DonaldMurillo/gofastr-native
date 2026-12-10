import java.io.ByteArrayInputStream;
import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;

// Test the renderer's actual load method with controlled connection, clock,
// and decoder objects. No sockets or Android views are required.
class RasterTileTest {
    private static final String ENDPOINT = "https://maps.example.test/";
    private static HttpsURLConnection connection;
    private static String location;
    private final String template = ENDPOINT + "{z}/{x}/{y}.png";
    private volatile long generation = 2;
    private volatile boolean disposed;

    // Production policy

    static final class Tile { final int z = 4, x = 5, y = 6; }
    static final class URL {
        URL(String url) { location = url; }
        HttpsURLConnection openConnection() throws IOException { return connection; }
    }
    static final class HttpsURLConnection {
        boolean redirects = true, caches = true, disconnected;
        int status = 200, connectsFor, readsFor, reads;
        byte[] data = new byte[1];
        Runnable beforeRead = () -> {};
        void setInstanceFollowRedirects(boolean allow) { redirects = allow; }
        void setConnectTimeout(int timeout) { connectsFor = timeout; }
        void setReadTimeout(int timeout) { readsFor = timeout; }
        void setUseCaches(boolean use) { caches = use; }
        int getResponseCode() { return status; }
        InputStream getInputStream() {
            reads++;
            return new ByteArrayInputStream(data) {
                @Override public synchronized int read(byte[] buffer, int offset, int limit) {
                    beforeRead.run();
                    return super.read(buffer, offset, limit);
                }
            };
        }
        void disconnect() { disconnected = true; }
    }
    static final class SystemClock {
        static long now;
        static long elapsedRealtime() { return now; }
    }
    static final class Bitmap {}
    static final class BitmapFactory {
        static String mime;
        static int width, height, inspected, decoded;
        static final class Options {
            boolean inJustDecodeBounds;
            String outMimeType;
            int outWidth, outHeight;
        }
        static Bitmap decodeByteArray(byte[] bytes, int offset, int length, Options options) {
            if (options.inJustDecodeBounds) {
                inspected++;
                options.outMimeType = mime;
                options.outWidth = width;
                options.outHeight = height;
                return null;
            }
            decoded++;
            return new Bitmap();
        }
    }

    static void check(boolean condition, String message) {
        if (!condition) throw new AssertionError(message);
    }

    static RasterTileTest reset() {
        location = null;
        connection = new HttpsURLConnection();
        SystemClock.now = 0;
        BitmapFactory.mime = "image/png";
        BitmapFactory.width = BitmapFactory.height = 256;
        BitmapFactory.inspected = BitmapFactory.decoded = 0;
        return new RasterTileTest();
    }

    static void rejectsBeforeDecode(RasterTileTest test, String cause) {
        check(test.load(new Tile(), 2) == null && BitmapFactory.inspected == 0 && BitmapFactory.decoded == 0,
                "decoded a tile despite " + cause);
        check(connection.disconnected, "rejected tile left connection open");
    }

    public static void main(String[] args) {
        RasterTileTest test = reset();
        connection.data = new byte[512 * 1024];
        check(test.load(new Tile(), 2) != null && BitmapFactory.inspected == 1 && BitmapFactory.decoded == 1,
                "valid tile at the response limit was not decoded");
        check((ENDPOINT + "4/5/6.png").equals(location) && !connection.redirects && !connection.caches &&
                connection.connectsFor == 5000 && connection.readsFor == 5000 && connection.disconnected,
                "tile connection did not honor URL, redirect or timeout policy");

        test = reset();
        connection.status = 302;
        rejectsBeforeDecode(test, "a redirect response");
        check(connection.reads == 0, "read the body of a rejected response");

        test = reset();
        connection.data = new byte[512 * 1024 + 1];
        rejectsBeforeDecode(test, "a response above the byte limit");

        test = reset();
        connection.beforeRead = () -> SystemClock.now = 5001;
        rejectsBeforeDecode(test, "the read deadline passing");

        for (String defect : new String[]{"mime", "width", "height"}) {
            test = reset();
            if (defect.equals("mime")) BitmapFactory.mime = "image/jpeg";
            if (defect.equals("width")) BitmapFactory.width = 257;
            if (defect.equals("height")) BitmapFactory.height = 255;
            check(test.load(new Tile(), 2) == null && BitmapFactory.inspected == 1 && BitmapFactory.decoded == 0,
                    "bad " + defect + " reached the full decoder");
        }

        for (boolean dispose : new boolean[]{false, true}) {
            RasterTileTest stale = reset();
            if (dispose) stale.disposed = true;
            else stale.generation++;
            check(stale.load(new Tile(), 2) == null && location == null, "a stale tile opened a connection");

            RasterTileTest interrupted = reset();
            connection.beforeRead = () -> {
                if (dispose) interrupted.disposed = true;
                else interrupted.generation++;
            };
            rejectsBeforeDecode(interrupted, "the map changing during download");
        }
    }
}
