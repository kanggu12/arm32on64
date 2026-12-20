package arm32on64;

/**
 * Who may call the bootstrap's provider: adb's shell, root after `adb root`, and the app itself. Android lets in only
 * callers that hold the DUMP permission the manifest asks for, which the shell holds and an ordinary app cannot get; but
 * apps that come with the phone may hold it too (the system UI, the phone app, the trace tool and others), and none of
 * them has any business with the app's data. It reads no Android itself, so a test can give it any numbers.
 */
final class Caller {
    /** The shell's user ID, which adb's commands run as. */
    static final int SHELL = 2000;
    /** Root's, which they run as after `adb root`. */
    static final int ROOT = 0;
    /** How many user IDs each user of the phone has: an ID modulo this is the same program in any user's place. */
    static final int PER_USER = 100000;

    private Caller() {
    }

    /** Whether a caller of this user ID may use the provider of an app that runs as own. */
    static boolean allowed(int uid, int own) {
        // The app's own code, such as the panel, in the app's own user ID.
        if (uid == own) {
            return true;
        }
        // An ID below 0 is none; Java's remainder of one would be below 0 too, and never match.
        int app = uid % PER_USER;
        // The shell, or root, as which `content` runs for any user of the phone (`content --user N`).
        return uid >= 0 && (app == SHELL || app == ROOT);
    }

    /** What a caller that may not hears. */
    static String refused(int uid) {
        return "uid " + uid + " may not call arm32on64's provider: only adb's shell and the app itself may";
    }
}
