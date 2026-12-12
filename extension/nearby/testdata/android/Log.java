package android.util;

public class Log {
    public static int w(String tag, String message, Throwable error) { throw new AssertionError(message, error); }
}
