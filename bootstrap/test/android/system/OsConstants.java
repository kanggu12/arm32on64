package android.system;

/** Android's class of this name, as far as AppData uses it, with Linux's numbers. */
public class OsConstants {
    public static final int S_IXUSR = 0100, S_IWUSR = 0200, S_IRWXU = 0700;

    public static boolean S_ISDIR(int mode) {
        return (mode & 0170000) == 0040000;
    }

    public static boolean S_ISREG(int mode) {
        return (mode & 0170000) == 0100000;
    }
}
