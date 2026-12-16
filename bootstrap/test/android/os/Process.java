package android.os;

/** Android's class of this name, as far as AppData uses it. */
public class Process {
    /** How often the app ended itself. */
    public static int ended;

    public static int myPid() {
        return 1;
    }

    public static void killProcess(int pid) {
        ended++;
    }
}
