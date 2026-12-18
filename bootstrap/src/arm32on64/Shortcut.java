package arm32on64;

/**
 * The shortcut "arm32on64 settings" that a long press on the app's icon shows, which opens the settings screen
 * (Panel): what it is, and when it is added, changed or taken away. Launcher publishes it. The app's own shortcuts stay
 * as they are: this one has an id of its own, is there only while the long-press menu has room for it after them, and
 * comes after them. Where Android runs the app's 32-bit code itself the runtime reads no setting, and there is no
 * shortcut.
 */
final class Shortcut {
    /** The shortcut's id, which no app of its own would choose. */
    static final String ID = "arm32on64.settings";
    /** What the shortcut's intent asks for: Android wants an action in every shortcut's intent. */
    static final String ACTION = "arm32on64.SETTINGS";
    /** The settings screen, as the manifest names it. */
    static final String PANEL = "arm32on64.Panel";
    /** The version of the shortcut's looks: a new icon or intent raises it, and the one on the phone is replaced. */
    static final int REVISION = 1;
    /** Where the shortcut keeps its revision. */
    static final String REVISION_KEY = "arm32on64.revision";
    /**
     * A rank above any an app gives its own, so that Android, which numbers an app's dynamic shortcuts 0, 1, 2 at each
     * change, puts this one after them; one the app adds later goes after it, until Launcher asks again.
     */
    static final int RANK = 1000;
    /** How many shortcuts a launcher shows on a long press: four in Android's own, and in most others. */
    static final int MENU = 4;

    /** What Launcher.publish does: nothing, add the shortcut, change its words, take it away, or nothing for want of room. */
    static final String NONE = "none", ADD = "add", UPDATE = "update", REMOVE = "remove", FULL = "full";

    private Shortcut() {
    }

    /**
     * What to do with the shortcut: runtime says whether the runtime runs the app; there says whether the app has the
     * shortcut now, with which long label and revision, and last whether it comes after all of the app's own dynamic
     * ones; others counts the app's own shortcuts for its launcher screen, of which there may be at most max.
     */
    static String plan(boolean runtime, boolean there, String label, int revision, boolean last, String wanted, int others, int max) {
        if (!runtime) {
            return there ? REMOVE : NONE;
        }
        // The app's own come first: there is one only where the menu shows it after all of theirs, and where it leaves
        // a place free beside them, so that an app that adds one more of its own finds room for it, as it did before.
        // One there gives its place back.
        if (others >= MENU || others + 1 >= max) {
            return there ? REMOVE : FULL;
        }
        if (there) {
            // Ahead of one the app added since, it goes back behind it.
            return wanted.equals(label) && revision == REVISION && last ? NONE : UPDATE;
        }
        return ADD;
    }
}
