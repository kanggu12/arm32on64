package android.util;

/** Android's class of this name, as far as AppData uses it. It says nothing: failing is what the test is about. */
public class Log {
    public static int i(String tag, String said) {
        return 0;
    }

    public static int w(String tag, String said) {
        return 0;
    }

    public static int w(String tag, String said, Throwable t) {
        return 0;
    }
}
