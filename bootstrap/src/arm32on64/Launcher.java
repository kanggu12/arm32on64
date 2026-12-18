package arm32on64;

import android.annotation.TargetApi;
import android.content.ComponentName;
import android.content.Context;
import android.content.Intent;
import android.content.pm.ShortcutInfo;
import android.content.pm.ShortcutManager;
import android.graphics.drawable.Icon;
import android.os.Build;
import android.os.PersistableBundle;
import android.util.Log;

import java.util.ArrayList;
import java.util.Collections;
import java.util.List;

/**
 * Publishes the shortcut "arm32on64 settings" on the app's icon (Shortcut): a dynamic shortcut, which an app publishes
 * itself (Android 7.1 and later). The bootstrap asks at each start, and it happens in a thread of its own, only when
 * the one there is missing or says other words.
 */
final class Launcher {
    /** The log tag, the same as the runtime's reports go by. */
    private static final String TAG = "arm32on64";

    private Launcher() {
    }

    /**
     * Publishes, changes or removes the shortcut, away from the app's start; whatever goes wrong is only logged. The
     * bootstrap asks as the app starts, the panel as it opens, and the first of the app's screens once it has shown,
     * by when an app has added the dynamic shortcuts of its own that the shortcut goes after.
     */
    static void publish(Context context, boolean runtime) {
        // Android 7.0 has no shortcuts of an app's own.
        if (Build.VERSION.SDK_INT < 25) {
            return;
        }
        Thread t = new Thread(new Publish(context.getApplicationContext(), runtime), "arm32on64 shortcut");
        // Never holds the app's process up.
        t.setDaemon(true);
        t.start();
    }

    /** The work of publish, in its thread; a named class, as d8 34 trips over anonymous ones from javac 21. */
    private static final class Publish implements Runnable {
        private final Context context;
        private final boolean runtime;

        Publish(Context context, boolean runtime) {
            this.context = context;
            this.runtime = runtime;
        }

        @Override
        public void run() {
            try {
                Api25.publish(context, runtime);
            } catch (Throwable t) {
                Log.w(TAG, "shortcut", t);
            }
        }
    }

    /** The calls of Android 7.1 and later, in a class of their own: an older phone never loads it. */
    @TargetApi(25)
    private static final class Api25 {
        private Api25() {
        }

        static void publish(Context context, boolean runtime) {
            ShortcutManager sm = (ShortcutManager) context.getSystemService(Context.SHORTCUT_SERVICE);
            if (sm == null) {
                return;
            }
            boolean korean = Words.korean(context);
            String wanted = Words.text("title", korean);
            // The launcher screen the app's own dynamic shortcuts belong to unless they name another. An app without one
            // has no icon to long-press, and Android takes no shortcut of it.
            Intent launch = context.getPackageManager().getLaunchIntentForPackage(context.getPackageName());
            ComponentName main = launch == null ? null : launch.getComponent();
            if (main == null) {
                return;
            }
            ShortcutInfo ours = null;
            int others = 0, highest = -1;
            List<ShortcutInfo> all = new ArrayList<ShortcutInfo>(sm.getDynamicShortcuts());
            all.addAll(sm.getManifestShortcuts());
            for (ShortcutInfo s : all) {
                if (Shortcut.ID.equals(s.getId())) {
                    ours = s;
                } else if (main.equals(s.getActivity())) {
                    // Those that share the launcher screen with ours count against the room there.
                    others++;
                    if (s.isDynamic()) {
                        // The menu shows the dynamic ones by rank, after the manifest's.
                        highest = Math.max(highest, s.getRank());
                    }
                }
            }
            String label = ours == null || ours.getLongLabel() == null ? "" : ours.getLongLabel().toString();
            PersistableBundle extras = ours == null ? null : ours.getExtras();
            int revision = extras == null ? 0 : extras.getInt(Shortcut.REVISION_KEY, 0);
            boolean last = ours != null && ours.getRank() > highest;
            String what = Shortcut.plan(runtime, ours != null, label, revision, last, wanted, others, sm.getMaxShortcutCountPerActivity());
            if (what.equals(Shortcut.REMOVE)) {
                sm.removeDynamicShortcuts(Collections.singletonList(Shortcut.ID));
                Log.i(TAG, runtime ? "shortcut removed: the app's own need its place" : "shortcut removed: Android runs the app's 32-bit code itself");
            } else if (what.equals(Shortcut.FULL)) {
                Log.i(TAG, "no shortcut to the settings: the app's own fill the room for them");
            } else if (what.equals(Shortcut.ADD) || what.equals(Shortcut.UPDATE)) {
                // Added or changed by its id; the app's own shortcuts are not touched.
                boolean done = sm.addDynamicShortcuts(Collections.singletonList(build(context, korean, main)));
                Log.i(TAG, done ? "shortcut to the settings: " + wanted : "shortcut to the settings: Android asks to wait");
            }
        }

        /** The shortcut: its words, the mark as its icon, and an intent that opens the settings screen. */
        static ShortcutInfo build(Context context, boolean korean, ComponentName main) {
            Intent open = new Intent(Shortcut.ACTION);
            open.setClassName(context.getPackageName(), Shortcut.PANEL);
            PersistableBundle extras = new PersistableBundle();
            extras.putInt(Shortcut.REVISION_KEY, Shortcut.REVISION);
            // 108 dp of an adaptive icon, at the phone's density.
            int size = Math.round(108 * context.getResources().getDisplayMetrics().density);
            Icon icon = Build.VERSION.SDK_INT >= 26
                    ? Icon.createWithAdaptiveBitmap(Soft.Mark.icon(size, true))
                    : Icon.createWithBitmap(Soft.Mark.icon(size * 2 / 3, false));
            ShortcutInfo.Builder b = new ShortcutInfo.Builder(context, Shortcut.ID)
                    .setShortLabel(Words.text("short", korean))
                    .setLongLabel(Words.text("title", korean))
                    .setIcon(icon)
                    .setIntent(open)
                    .setRank(Shortcut.RANK)
                    .setExtras(extras);
            b.setActivity(main);
            return b.build();
        }
    }
}
