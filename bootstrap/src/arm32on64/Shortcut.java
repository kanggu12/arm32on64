package arm32on64;

/**
 * The shortcut "arm32on64 settings" that a long press on the app's icon shows, which opens the settings screen
 * (Panel): what it is, and when it is added, changed or taken away. Launcher publishes it. The app's own shortcuts stay
 * as they are: this one has an id of its own, is added only where it leaves room for one more of theirs, and comes
 * after them. Where Android runs the app's 32-bit code itself the runtime reads no setting, and there is no shortcut.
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
    /** A rank above any an app gives its own: the launcher shows them first. */
    static final int RANK = 1000;

    /** What Launcher.publish does: nothing, add the shortcut, change its words, take it away, or nothing for want of room. */
    static final String NONE = "none", ADD = "add", UPDATE = "update", REMOVE = "remove", FULL = "full";

    private Shortcut() {
    }

    /**
     * What to do with the shortcut: runtime says whether the runtime runs the app; there says whether the app has the
     * shortcut now, with which long label and revision; others counts the app's own shortcuts for its launcher screen,
     * of which there may be at most max.
     */
    static String plan(boolean runtime, boolean there, String label, int revision, String wanted, int others, int max) {
        if (!runtime) {
            return there ? REMOVE : NONE;
        }
        // The app's own come first: there is one only where it leaves a place free beside them, so that an app that
        // adds one more of its own later finds room for it, as it did before; one there gives its place back.
        if (others + 1 >= max) {
            return there ? REMOVE : FULL;
        }
        if (there) {
            return wanted.equals(label) && revision == REVISION ? NONE : UPDATE;
        }
        return ADD;
    }
}
