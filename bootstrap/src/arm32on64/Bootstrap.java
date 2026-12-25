package arm32on64;

import android.app.Activity;
import android.app.Application;
import android.content.ComponentName;
import android.content.ContentProvider;
import android.content.ContentValues;
import android.content.Context;
import android.content.Intent;
import android.content.SharedPreferences;
import android.content.pm.ApplicationInfo;
import android.content.pm.PackageInfo;
import android.content.pm.PackageManager;
import android.content.pm.PermissionInfo;
import android.database.Cursor;
import android.database.MatrixCursor;
import android.net.Uri;
import android.os.Binder;
import android.os.Build;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.os.ParcelFileDescriptor;
import android.os.StrictMode;
import android.os.SystemClock;
import android.util.Log;

import java.io.BufferedReader;
import java.io.File;
import java.io.FileInputStream;
import java.io.FileNotFoundException;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.InputStreamReader;
import java.io.RandomAccessFile;
import java.lang.reflect.Field;
import java.nio.charset.StandardCharsets;
import java.text.SimpleDateFormat;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Date;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;

/**
 * Runs first in a packed app, before the app's own code: Android starts an app's content
 * providers before its Application.onCreate, and this one has the highest init order.
 *
 * It makes the folder the runtime writes its reports to, and, when packing raised the
 * app's target SDK so that Android 14 and later install it, makes up for what the raise
 * changes: file:// links to other apps work again, and the dangerous permissions the app
 * used to get at install are asked for once, on its first screen. And a game made with Godot 4
 * is told to draw with OpenGL, as its engine would choose Vulkan on a phone that has it, unless
 * the runtime gives it Vulkan. And Build names 32-bit ARM among what the phone runs, as apps look there for
 * the code they may load. It says in the log at every start what packed the app, and, where no library of the app
 * reaches the runtime by the time its first screen goes, says that too, in a note in the report folder (Libraries). An app
 * that loads copies of its libraries by their path has the runtime take those loads (Libraries.redirect).
 *
 * It also lets a computer over adb (the shell user, which holds the DUMP permission the
 * manifest asks of callers, and the only one of them it takes, with root and the app itself:
 * Caller) reach what Android keeps from the shell: the report folder and the expansion files
 * (from Android 11 on), and the app's own data, where the settings set on the device are kept
 * so that they last across restarts and go with the app:
 *
 *   content query  --uri content://PACKAGE.arm32on64/report          lists the reports
 *   content read   --uri content://PACKAGE.arm32on64/report/NAME     reads one
 *   content query  --uri content://PACKAGE.arm32on64/obb             lists the expansion files
 *   content read   --uri content://PACKAGE.arm32on64/obb/NAME        reads one
 *   content call   --uri content://PACKAGE.arm32on64 --method obb --arg NAME
 *                                                                    says what it has of one and how much room
 *                                                                    there is, before a copy
 *   content write  --uri content://PACKAGE.arm32on64/obb/NAME.part   writes one beside the file that is there
 *   content call   --uri content://PACKAGE.arm32on64 --method obb-done --arg NAME --extra size:l:BYTES
 *                  --extra sha256:s:HEX                              puts it in that file's place, once it is whole
 *   content delete --uri content://PACKAGE.arm32on64/obb/NAME        removes one, where a copy has no room beside it
 *   content write  --uri content://PACKAGE.arm32on64/obb/NAME        writes one in place, as arm32on64 0.1 does
 *   content query  --uri content://PACKAGE.arm32on64/settings        lists the settings, packed and set
 *   content insert --uri content://PACKAGE.arm32on64/settings --bind KEY:s:VALUE ...   sets some
 *   content delete --uri content://PACKAGE.arm32on64/settings/KEY    puts one back to the packed value
 *   content call   --uri content://PACKAGE.arm32on64 --method data   says how much data the app has, how much room there
 *                                                                    is, and how the last restore ended
 *   content read   --uri content://PACKAGE.arm32on64/data            reads the app's data, as a zip
 *   content write  --uri content://PACKAGE.arm32on64/data            takes such a zip in, beside the app's data
 *   content call   --uri content://PACKAGE.arm32on64 --method data-done --extra id:s:ID --extra files:l:COUNT
 *                  --extra bytes:l:BYTES                             has it replace the data at the app's next start
 *   content call   --uri content://PACKAGE.arm32on64 --method controller
 *                                                                    says the controller's mapping (Pad), as text escaped
 *                                                                    as in a URI, and how many places it has
 *   content call   --uri content://PACKAGE.arm32on64 --method controller-set [--arg TEXT]
 *                                                                    keeps a mapping, its text escaped the same way, once
 *                                                                    it is checked whole; without one, removes it
 *
 * Whatever goes wrong here is logged and ignored: this must never stop its app.
 *
 * The package manager calls used are the ones every Android since 7 has; newer Android
 * marks some of them deprecated, which changes nothing here.
 */
@SuppressWarnings("deprecation")
public final class Bootstrap extends ContentProvider {
    /** The log tag, the same as the runtime's reports go by. */
    private static final String TAG = "arm32on64";
    /** The meta-data packing adds with the target SDK the app had, when it raised it. */
    private static final String TARGET_KEY = "arm32on64.target";
    /** The variable in which the runtime finds the app's data folder (runtime/src/settings.h). */
    private static final String DATA_ENV = "ARM32ON64_APP_DATA";
    /** The folder under the app's external files folder that the runtime writes to. */
    private static final String REPORT_DIR = "arm32on64";
    /** The preferences file that remembers that the permissions were asked for. */
    private static final String PREFS = "arm32on64";
    /** The request code of the permission request; the app never sees its result. */
    private static final int REQUEST = 0x3232;
    /** The folder under the app's own files folder that holds the settings set on the device. */
    private static final String SETTINGS_DIR = "arm32on64";
    /** The engine's library in a game made with Godot. */
    private static final String GODOT_LIBRARY = "libgodot_android.so";
    /** Where Godot's activity looks for options of its command line in the intent that starts it. */
    private static final String GODOT_OPTIONS = "command_line_params";
    /**
     * Permissions that newer Android adds to an old app, which does not know of them, and that
     * are not asked for: Android asks about notifications itself, and a second question would
     * lie on top of its own; the rest are parts of READ_EXTERNAL_STORAGE, whose answer is
     * theirs too. With the storage given at install, a question about them would come up for
     * something the app has already, and a no would change nothing.
     */
    private static final List<String> ADDED = Arrays.asList(
            "android.permission.POST_NOTIFICATIONS",
            "android.permission.READ_MEDIA_IMAGES",
            "android.permission.READ_MEDIA_VIDEO",
            "android.permission.READ_MEDIA_AUDIO",
            "android.permission.READ_MEDIA_VISUAL_USER_SELECTED",
            "android.permission.ACCESS_MEDIA_LOCATION");
    /** Beside it, the hashes of the expansion files that were copied here. */
    private static final String OBB_FILE = "obb";
    /**
     * The names an expansion file may have, as a pattern: a plain file name that ends in .obb, of letters of any
     * language, digits, dots, dashes, underscores and spaces. The command line refuses the others before it packs: a
     * test of its code reads this pattern and compares.
     */
    private static final String OBB_NAME = "[\\p{L}\\p{N}_][\\p{L}\\p{M}\\p{N}._ -]*\\.[oO][bB][bB]";
    /** The most bytes of such a name: a file system takes 255, and a copy on its way needs room for PART. */
    private static final int OBB_NAME_BYTES = 250;
    /** What follows the name of an expansion file while its bytes come in. */
    static final String PART = ".part";
    @Override
    public boolean onCreate() {
        try {
            Context context = getContext();
            // Without a context there is nothing to do; returning true keeps the provider quiet.
            if (context == null) {
                return true;
            }
            // Before the app's code loads a library, which starts the runtime.
            tellDataFolder(context);
            // Before anything else looks at the app's data.
            AppData.finish(context);
            makeReportFolder(context);
            boolean runtime = android.os.Process.is64Bit();
            // What packed the app and its settings, from the file in its library folder where the runtime runs it. Where
            // Android runs the 32-bit code itself that file is in the APK alone, which is not opened for this.
            List<String[]> rows = runtime ? Store.rows(context) : null;
            started(context, rows, runtime);
            // Before the runtime reads them, what the settings are: the panel goes by this where the runtime could not
            // write down what it read.
            panel(context, runtime, rows);
            // A controller's mapping, where the runtime runs the app, as every setting is read only there; and whether any
            // library of the app reaches the runtime at all.
            if (runtime) {
                Pad.follow(context);
                watchRuntime(context, rows, sendLoadsByPath(context, rows));
            }
            nameArm32();
            drawWithOpenGL(context);
            int originalTarget = originalTarget(context);
            // Only an app whose target was raised needs the rest.
            if (originalTarget > 0) {
                Log.i(TAG, "target SDK raised from " + originalTarget + " at packing");
                relaxFileUris();
                if (originalTarget < 23) {
                    askOnFirstScreen(context);
                }
            }
        } catch (Throwable t) {
            Log.w(TAG, "bootstrap", t);
        }
        return true;
    }

    /**
     * Readies the settings screen on the phone (Panel): it follows the app's screens from here on, keeps the settings
     * as the process starts with them, and the shortcut to it is published (Launcher). Where Android runs the app's 32-bit code
     * itself, with no runtime to read a setting, there is no shortcut.
     */
    private static void panel(Context context, boolean runtime, List<String[]> rows) {
        try {
            Context app = context.getApplicationContext();
            if (app instanceof Application) {
                ((Application) app).registerActivityLifecycleCallbacks(new Panel.Live());
            }
            if (runtime) {
                Panel.atStart = Model.of(rows, Store.properties(context.getPackageName()));
            }
            Launcher.publish(context, runtime);
        } catch (Throwable t) {
            Log.w(TAG, "settings screen", t);
        }
    }

    /**
     * Says in the log at every start what packed the app, how many libraries of 32-bit ARM code it has and what runs them
     * (Libraries.started): a log in which the runtime says nothing still shows that the app was packed and started.
     */
    private static void started(Context context, List<String[]> rows, boolean runtime) {
        try {
            File dir = new File(context.getApplicationInfo().nativeLibraryDir);
            // Where the runtime runs them, each beside its stand-in under a name of its own; elsewhere the folder's own.
            int libraries = runtime ? Libraries.Folder.of(dir).app.size() : Libraries.count(dir);
            Log.i(TAG, Libraries.started(Libraries.fact(rows, "packer"), Libraries.fact(rows, "runtime"), libraries, runtime));
        } catch (Throwable t) {
            Log.w(TAG, "what packed the app", t);
        }
    }

    /**
     * Sends the app's loads of its 32-bit libraries by their path to the runtime from this start on (Libraries.redirect),
     * where the app is known to make them: packing named its engine one whose apps do, or an earlier start found copies of
     * its packed libraries in its data folder (Libraries.COPIES). Whether it does.
     */
    private static boolean sendLoadsByPath(Context context, List<String[]> rows) {
        try {
            String why = Libraries.why(Libraries.fact(rows, "engine"), ownFile(context, Libraries.COPIES).isFile());
            // Most apps load their libraries by name: nothing is loaded early for them.
            if (why == null) {
                return false;
            }
            boolean done = Libraries.redirect();
            Log.i(TAG, done ? "loads of the app's 32-bit libraries by their path go to the runtime, " + why
                    : "loads of the app's 32-bit libraries by their path cannot go to the runtime here");
            return done;
        } catch (Throwable t) {
            Log.w(TAG, "sending loads by path to the runtime", t);
            return false;
        }
    }

    /** Has the app's first screen show whether any library of the app reached the runtime (RuntimeWatch). */
    private static void watchRuntime(Context context, List<String[]> rows, boolean redirected) {
        try {
            Context app = context.getApplicationContext();
            if (app instanceof Application) {
                ((Application) app).registerActivityLifecycleCallbacks(new RuntimeWatch((Application) app,
                        Libraries.fact(rows, "packer"), Libraries.fact(rows, "runtime"), redirected));
            }
        } catch (Throwable t) {
            Log.w(TAG, "watching for the runtime", t);
        }
    }

    /**
     * Looks once whether the runtime runs in the app's process (Libraries): as the app's first screen pauses or closes, or 3 s
     * after it came up, whichever comes first. An app whose libraries did not load may close at once, and its process end
     * a second later. Without the runtime it says so in the log, and in a note in the report folder that names the files
     * of 32-bit ARM code the app keeps in its data folder; then it looks again at each step of the app's screens, as an app
     * may load its libraries later, from a second screen, and once the runtime runs the note goes. With the runtime at the
     * first look, a note of an earlier start goes, and it looks no more. The settings panel is the bootstrap's, and counts
     * for none of this.
     */
    private static final class RuntimeWatch extends Screens implements Runnable {
        /** How long after the first screen came up it looks, where that screen stays. */
        private static final long LATER_MS = 3000;
        private final Application application;
        private final String packer;
        private final String runtime;
        /** Whether this start sends loads by path to the runtime already. */
        private final boolean redirected;
        /** When the first screen came up (SystemClock.uptimeMillis), 0 before. */
        private long resumed;
        /** Whether the first look was taken. */
        private boolean looked;
        /** Whether it found no runtime, and has not seen it since. */
        private boolean missed;

        RuntimeWatch(Application application, String packer, String runtime, boolean redirected) {
            this.application = application;
            this.packer = packer;
            this.runtime = runtime;
            this.redirected = redirected;
        }

        @Override
        public void onActivityCreated(Activity activity, Bundle state) {
            step(activity, null);
        }

        @Override
        public void onActivityResumed(Activity activity) {
            // The first screen up: the look comes 3 s later at the latest.
            if (resumed == 0 && !looked && !(activity instanceof Panel)) {
                resumed = SystemClock.uptimeMillis();
                new Handler(Looper.getMainLooper()).postDelayed(this, LATER_MS);
            }
            step(activity, null);
        }

        @Override
        public void onActivityPaused(Activity activity) {
            step(activity, "paused");
        }

        @Override
        public void onActivityDestroyed(Activity activity) {
            step(activity, "closed");
        }

        /** The first screen stayed for 3 s. */
        @Override
        public void run() {
            if (looked) {
                again();
            } else {
                look("in the " + LATER_MS / 1000 + " s after its first screen came up");
            }
        }

        /** A step of one of the app's screens: the first look as the first screen goes (event), or another after a miss. */
        private void step(Activity activity, String event) {
            if (activity instanceof Panel) {
                return;
            }
            if (!looked) {
                // A screen that comes up says nothing yet: its going counts, or its 3 s.
                if (event != null) {
                    String since = resumed == 0 ? "before it came up"
                            : SystemClock.uptimeMillis() - resumed + " ms after it came up";
                    look("by the time its first screen " + event + ", " + since);
                }
                return;
            }
            again();
        }

        /** The first look: the runtime runs, or the log and the note say that it does not. */
        private void look(String when) {
            looked = true;
            try {
                File folder = reportFolder(application);
                File note = folder == null ? null : new File(folder, Libraries.NOTE);
                if (Libraries.reached()) {
                    // What an earlier start noted no longer holds; nothing else to watch for.
                    if (note != null && note.delete()) {
                        Log.i(TAG, "the runtime runs: " + Libraries.NOTE + " of an earlier start is removed");
                    }
                    application.unregisterActivityLifecycleCallbacks(this);
                    return;
                }
                missed = true;
                ApplicationInfo info = application.getApplicationInfo();
                // The app's own data folder, and nothing outside it.
                Libraries.Walk walk = Libraries.walk(new File(info.dataDir), Libraries.DEPTH, Libraries.MOST,
                        Libraries.MOST_IN_A_FOLDER, Libraries.MOST_MS);
                String time = new SimpleDateFormat("yyyy-MM-dd HH:mm:ss", Locale.ROOT).format(new Date());
                Libraries.Folder libraries = Libraries.Folder.of(new File(info.nativeLibraryDir));
                // Copies of packed libraries: the next start sends their loads to the runtime, where this one did not yet.
                String copies = Libraries.packedCopies(walk, libraries);
                boolean nextStart = !redirected && !copies.isEmpty() && keepCopies(copies);
                String text = Libraries.note(packer, runtime, android.os.Process.myPid(), time, when,
                        Libraries.next(redirected, nextStart), info.dataDir, walk, info.nativeLibraryDir, libraries);
                boolean noted = false;
                try {
                    if (note != null) {
                        Libraries.write(note, text);
                        noted = true;
                    }
                } catch (IOException e) {
                    // No shared storage now: the log's line says what matters.
                    Log.w(TAG, "cannot write " + note + ": " + e.getMessage());
                }
                Log.w(TAG, Libraries.warning(when, walk, noted, nextStart));
            } catch (Throwable t) {
                Log.w(TAG, "looking for the runtime", t);
            }
        }

        /** Writes down for the next start the copies of packed libraries this one found (Libraries.COPIES); whether it could. */
        private boolean keepCopies(String copies) {
            try {
                File file = ownFile(application, Libraries.COPIES);
                File dir = file.getParentFile();
                if (!dir.isDirectory() && !dir.mkdirs()) {
                    return false;
                }
                // At once, without waiting for the disk: the process may end a moment later.
                Libraries.write(file, copies);
                return true;
            } catch (IOException e) {
                Log.w(TAG, "cannot keep the copies found: " + e.getMessage());
                return false;
            }
        }

        /** After a miss: once the runtime runs, the note goes, and the watch with it. */
        private void again() {
            try {
                if (!missed || !Libraries.reached()) {
                    return;
                }
                missed = false;
                File folder = reportFolder(application);
                boolean removed = folder != null && new File(folder, Libraries.NOTE).delete();
                // How late, where the first screen came up at all, and that the note is gone where there was one.
                Log.i(TAG, "the runtime started after all" + (resumed == 0 ? "" : ", " + (SystemClock.uptimeMillis() - resumed)
                        + " ms after the app's first screen came up") + (removed ? ": " + Libraries.NOTE + " is removed" : ""));
                application.unregisterActivityLifecycleCallbacks(this);
            } catch (Throwable t) {
                // In a callback of the app's screens: never past here.
                Log.w(TAG, "looking for the runtime again", t);
            }
        }
    }

    /**
     * Tells the runtime where the app's data folder is, as Android gives it: its saved settings and its code_cache are
     * there. On a volume adopted as internal storage it is under /mnt/expand, where the runtime would not look on its own.
     * The runtime reads it from this process's environment when the app first calls into it.
     */
    private static void tellDataFolder(Context context) {
        try {
            // The folder of the app's own files, credential or device protected as the app has it.
            String dir = context.getApplicationInfo().dataDir;
            if (dir != null) {
                android.system.Os.setenv(DATA_ENV, dir, true);
            }
        } catch (Throwable t) {
            Log.w(TAG, "data folder", t);
        }
    }

    /** Makes the report folder, so that the runtime and a report pull find it. */
    private static void makeReportFolder(Context context) {
        try {
            // getExternalFilesDir makes the app's own folder, which needs no permission.
            File base = context.getExternalFilesDir(null);
            if (base == null) {
                return;
            }
            File dir = new File(base, REPORT_DIR);
            if (!dir.isDirectory() && !dir.mkdirs()) {
                Log.w(TAG, "cannot make " + dir);
            }
        } catch (Throwable t) {
            Log.w(TAG, "report folder", t);
        }
    }

    /**
     * Names 32-bit ARM among what the phone runs, in this app alone, as Build does on a phone
     * that runs both: after the phone's own names. An app looks there for the code it may load,
     * and takes a phone without it for one it cannot run on: the screen of an app made with
     * Qt 5 closes at once.
     */
    private static void nameArm32() {
        try {
            // Android names it itself where it runs the 32-bit code.
            if (!android.os.Process.is64Bit() || Arrays.asList(Build.SUPPORTED_ABIS).contains("armeabi-v7a")) {
                return;
            }
            String[] arm32 = {"armeabi-v7a", "armeabi"};
            String[] all = Arrays.copyOf(Build.SUPPORTED_ABIS, Build.SUPPORTED_ABIS.length + arm32.length);
            System.arraycopy(arm32, 0, all, Build.SUPPORTED_ABIS.length, arm32.length);
            setBuild("SUPPORTED_ABIS", all);
            setBuild("SUPPORTED_32_BIT_ABIS", arm32);
            // What an app from before Android 5 reads: the second name is empty on such a phone.
            if (Build.CPU_ABI2.isEmpty()) {
                setBuild("CPU_ABI2", arm32[0]);
            }
        } catch (Throwable t) {
            // Android 17 keeps its constants from an app made for it: that one goes without.
            Log.w(TAG, "names of 32-bit ARM", t);
        }
    }

    /** Sets a constant of Build, which is this process's own copy. */
    private static void setBuild(String name, Object value) throws Exception {
        Field field = Build.class.getField(name);
        // Lifts the check that a final field is not written to.
        field.setAccessible(true);
        field.set(null, value);
    }

    /**
     * Has a game made with Godot 4 use the engine's OpenGL renderer, unless the runtime gives it
     * Vulkan (the vulkan setting). The engine's Java code asks Android whether the phone has
     * Vulkan, which it has, makes a screen for it, and its 32-bit code would find no Vulkan then:
     * nothing is drawn. A phone without Vulkan gets the OpenGL renderer, and so does a game whose
     * command line asks for it, as this does; on OpenGL the runtime's picture settings, HUD and
     * pacing work.
     */
    private static void drawWithOpenGL(Context context) {
        try {
            // Where Android runs the 32-bit code itself the game stays as it is. The callback that
            // comes before an activity's own code is there since Android 10, older than any phone
            // without 32-bit support.
            if (Build.VERSION.SDK_INT < 29 || !android.os.Process.is64Bit()) {
                return;
            }
            String dir = context.getApplicationInfo().nativeLibraryDir;
            Context app = context.getApplicationContext();
            if (dir == null || !new File(dir, GODOT_LIBRARY).isFile() || !(app instanceof Application)) {
                return;
            }
            // Given Vulkan, by vulkan=on or as a Godot of before 4.4 cannot start without it, the game keeps the
            // renderer it chose.
            if (Model.of(Store.rows(context), Store.properties(context.getPackageName())).vulkanOffered()) {
                Log.i(TAG, "Godot: the renderer the game chose, as the runtime gives it Vulkan");
                return;
            }
            ((Application) app).registerActivityLifecycleCallbacks(new GodotOptions());
        } catch (Throwable t) {
            Log.w(TAG, "renderer", t);
        }
    }

    /** The target SDK the app had before packing raised it, or 0 when it was not raised. */
    private static int originalTarget(Context context) {
        try {
            ApplicationInfo ai = context.getPackageManager().getApplicationInfo(
                    context.getPackageName(), PackageManager.GET_META_DATA);
            Bundle meta = ai.metaData;
            if (meta == null) {
                return 0;
            }
            // Packing writes it as text; a number would come back as an Integer.
            Object value = meta.get(TARGET_KEY);
            if (value == null) {
                return 0;
            }
            return Integer.parseInt(value.toString().trim());
        } catch (Throwable t) {
            Log.w(TAG, "target", t);
            return 0;
        }
    }

    /**
     * Lets the app hand file:// links to other apps again. Android 7 and later stop an app
     * that targets 24 or more when it does that; the app was written for a target below.
     */
    private static void relaxFileUris() {
        try {
            // A policy that detects nothing: the app's own code may set a stricter one after.
            StrictMode.setVmPolicy(new StrictMode.VmPolicy.Builder().build());
        } catch (Throwable t) {
            Log.w(TAG, "file links", t);
        }
    }

    /** Asks for the missing dangerous permissions when the app's first screen comes up. */
    private static void askOnFirstScreen(Context context) {
        try {
            final SharedPreferences prefs = context.getSharedPreferences(PREFS, Context.MODE_PRIVATE);
            // Once only: a person who said no keeps their answer.
            if (prefs.getBoolean("asked", false)) {
                return;
            }
            final String[] missing = missingPermissions(context);
            if (missing.length == 0) {
                return;
            }
            Context app = context.getApplicationContext();
            if (!(app instanceof Application)) {
                return;
            }
            final Application application = (Application) app;
            application.registerActivityLifecycleCallbacks(new FirstScreen(application, prefs, missing));
        } catch (Throwable t) {
            Log.w(TAG, "permissions", t);
        }
    }

    /** The dangerous permissions the manifest asks for that are not granted. */
    private static String[] missingPermissions(Context context) throws Exception {
        PackageManager pm = context.getPackageManager();
        PackageInfo info = pm.getPackageInfo(context.getPackageName(), PackageManager.GET_PERMISSIONS);
        ArrayList<String> out = new ArrayList<String>();
        if (info.requestedPermissions == null) {
            return new String[0];
        }
        for (String name : info.requestedPermissions) {
            if (ADDED.contains(name)) {
                continue;
            }
            try {
                PermissionInfo p = pm.getPermissionInfo(name, 0);
                int base = p.protectionLevel & PermissionInfo.PROTECTION_MASK_BASE;
                if (base == PermissionInfo.PROTECTION_DANGEROUS
                        && context.checkSelfPermission(name) != PackageManager.PERMISSION_GRANTED) {
                    out.add(name);
                }
            } catch (PackageManager.NameNotFoundException e) {
                // A permission this Android does not know: nothing to ask for.
            }
        }
        return out.toArray(new String[0]);
    }

    /** Callbacks for an app's screens that do nothing, for the ones below and the panel's to do one thing. */
    static class Screens implements Application.ActivityLifecycleCallbacks {
        @Override
        public void onActivityCreated(Activity activity, Bundle state) {
        }

        @Override
        public void onActivityStarted(Activity activity) {
        }

        @Override
        public void onActivityResumed(Activity activity) {
        }

        @Override
        public void onActivityPaused(Activity activity) {
        }

        @Override
        public void onActivityStopped(Activity activity) {
        }

        @Override
        public void onActivitySaveInstanceState(Activity activity, Bundle state) {
        }

        @Override
        public void onActivityDestroyed(Activity activity) {
        }
    }

    /** Adds the OpenGL renderer to the options Godot's activity finds in its intent. */
    private static final class GodotOptions extends Screens {
        @Override
        public void onActivityPreCreated(Activity activity, Bundle state) {
            try {
                Intent intent = activity.getIntent();
                if (intent == null) {
                    return;
                }
                ArrayList<String> options = new ArrayList<String>();
                ComponentName screen = new ComponentName(activity, activity.getClass());
                if (!screen.equals(intent.getComponent()) && !exported(activity, screen)) {
                    // Godot 4.6 opens its screen to other apps by another name only, and takes
                    // no options from an intent with that name: theirs are dropped here as there,
                    // and this one comes by the screen's own.
                    intent.setComponent(screen);
                } else if (intent.getStringArrayExtra(GODOT_OPTIONS) != null) {
                    options.addAll(Arrays.asList(intent.getStringArrayExtra(GODOT_OPTIONS)));
                }
                // One that chose its renderer itself keeps it, and so does a screen made again.
                if (options.contains("--rendering-method")) {
                    return;
                }
                options.add("--rendering-method");
                options.add("gl_compatibility");
                intent.putExtra(GODOT_OPTIONS, options.toArray(new String[0]));
                Log.i(TAG, "Godot: the OpenGL renderer, as the 32-bit side has no Vulkan");
            } catch (Throwable t) {
                Log.w(TAG, "renderer", t);
            }
        }
    }

    /** Whether other apps may open a screen of this one; true, the careful answer, when not known. */
    private static boolean exported(Context context, ComponentName screen) {
        try {
            return context.getPackageManager().getActivityInfo(screen, 0).exported;
        } catch (PackageManager.NameNotFoundException e) {
            return true;
        }
    }

    /** Waits for the first screen, asks once, then lets go. */
    private static final class FirstScreen extends Screens {
        private final Application application;
        private final SharedPreferences prefs;
        private final String[] missing;
        private boolean done;

        FirstScreen(Application application, SharedPreferences prefs, String[] missing) {
            this.application = application;
            this.prefs = prefs;
            this.missing = missing;
        }

        @Override
        public void onActivityResumed(Activity activity) {
            // The settings panel is not the app's: the question is the app's, and waits for one of its own screens.
            if (done || activity instanceof Panel) {
                return;
            }
            done = true;
            try {
                application.unregisterActivityLifecycleCallbacks(this);
                prefs.edit().putBoolean("asked", true).apply();
                // After the screen has settled: asking from inside onResume would pause it again at once.
                new Handler(Looper.getMainLooper()).post(new Ask(activity, missing));
            } catch (Throwable t) {
                Log.w(TAG, "first screen", t);
            }
        }
    }

    /** Asks an activity for permissions; a named class, as d8 34 trips over anonymous ones from javac 21. */
    private static final class Ask implements Runnable {
        private final Activity activity;
        private final String[] missing;

        Ask(Activity activity, String[] missing) {
            this.activity = activity;
            this.missing = missing;
        }

        @Override
        public void run() {
            try {
                if (!activity.isFinishing()) {
                    Log.i(TAG, "asking for " + Arrays.toString(missing));
                    activity.requestPermissions(missing, REQUEST);
                }
            } catch (Throwable t) {
                Log.w(TAG, "asking for permissions", t);
            }
        }
    }

    /** The report folder, or null when there is no external storage; for Owner too, which reads it for the app's owner. */
    static File reportFolder(Context context) {
        File base = context == null ? null : context.getExternalFilesDir(null);
        return base == null ? null : new File(base, REPORT_DIR);
    }

    /**
     * The path under a folder that a URI's segments after the first name, or null when it
     * is empty or tries to leave the folder.
     */
    static File under(File folder, List<String> segments) {
        if (folder == null || segments.size() < 2) {
            return null;
        }
        File f = folder;
        for (String s : segments.subList(1, segments.size())) {
            // No way out of the folder.
            if (s.isEmpty() || s.equals(".") || s.equals("..") || s.indexOf('/') >= 0 || s.indexOf('\\') >= 0) {
                return null;
            }
            f = new File(f, s);
        }
        return f;
    }

    /**
     * Lists the report folder's files or the expansion files (name, relative with /, and
     * size), or the settings (name, value, and where it comes from).
     */
    @Override
    public Cursor query(Uri uri, String[] projection, String selection, String[] args, String order) {
        // Before anything is read: another app holding DUMP hears no more than an app without it.
        adbOnly();
        List<String> seg = uri.getPathSegments();
        // The shell asks: a cursor with no rows tells it "nothing", an exception would not.
        if (seg.size() == 1 && "settings".equals(seg.get(0))) {
            return settingsRows();
        }
        MatrixCursor out = new MatrixCursor(new String[] {"name", "size"});
        try {
            if (seg.size() == 1 && "report".equals(seg.get(0))) {
                list(reportFolder(getContext()), "", out);
            }
            // The expansion files, so that a copy can be checked.
            Context context = getContext();
            if (seg.size() == 1 && "obb".equals(seg.get(0)) && context != null) {
                list(context.getObbDir(), "", out);
            }
        } catch (Throwable t) {
            Log.w(TAG, "listing reports", t);
        }
        return out;
    }

    /** Adds the files under dir to the cursor, with names relative to the report folder. */
    static void list(File dir, String prefix, MatrixCursor out) {
        File[] files = dir == null ? null : dir.listFiles();
        if (files == null) {
            return;
        }
        for (File f : files) {
            if (f.isDirectory()) {
                list(f, prefix + f.getName() + "/", out);
            } else {
                out.addRow(new Object[] {prefix + f.getName(), f.length()});
            }
        }
    }

    /** Opens a report to read, an expansion file of this app to write, or the app's data for either. */
    @Override
    public ParcelFileDescriptor openFile(Uri uri, String mode) throws FileNotFoundException {
        // Before anything is opened: the app's data above all goes to the shell alone.
        adbOnly();
        List<String> seg = uri.getPathSegments();
        Context context = getContext();
        if (context != null && !seg.isEmpty()) {
            if ("report".equals(seg.get(0)) && "r".equals(mode)) {
                File f = under(reportFolder(context), seg);
                if (f != null && f.isFile()) {
                    return ParcelFileDescriptor.open(f, ParcelFileDescriptor.MODE_READ_ONLY);
                }
            }
            if ("data".equals(seg.get(0)) && seg.size() == 1) {
                try {
                    if ("r".equals(mode)) {
                        return AppData.read(context);
                    }
                    if (mode.startsWith("w")) {
                        return AppData.write(context);
                    }
                } catch (IOException e) {
                    throw new FileNotFoundException(e.getMessage());
                }
            }
            // An expansion file to copy to a computer.
            if ("obb".equals(seg.get(0)) && seg.size() == 2 && "r".equals(mode) && isObbName(seg.get(1))) {
                File f = new File(context.getObbDir(), seg.get(1));
                if (f.isFile()) {
                    return ParcelFileDescriptor.open(f, ParcelFileDescriptor.MODE_READ_ONLY);
                }
            }
            // NAME.part, a copy on its way beside the file that is there, or NAME itself.
            if ("obb".equals(seg.get(0)) && seg.size() == 2 && mode.startsWith("w") && isObbName(withoutPart(seg.get(1)))) {
                File f;
                try {
                    f = new File(obbFolder(context), seg.get(1));
                } catch (IOException e) {
                    throw new FileNotFoundException(e.getMessage());
                }
                Log.i(TAG, "writing " + f);
                // Always from the start: a file written again must not keep an old tail.
                return ParcelFileDescriptor.open(f, ParcelFileDescriptor.MODE_WRITE_ONLY
                        | ParcelFileDescriptor.MODE_CREATE | ParcelFileDescriptor.MODE_TRUNCATE);
            }
        }
        throw new FileNotFoundException(uri.toString());
    }

    /** Whether a name is one an expansion file may have (OBB_NAME). */
    static boolean isObbName(String name) {
        return name.matches(OBB_NAME) && name.getBytes(StandardCharsets.UTF_8).length <= OBB_NAME_BYTES;
    }

    /** A file name without the PART at its end, when it has one. */
    static String withoutPart(String name) {
        return name.endsWith(PART) ? name.substring(0, name.length() - PART.length()) : name;
    }

    /** The app's folder for expansion files, made when it is not there. */
    static File obbFolder(Context context) throws IOException {
        File dir = context.getObbDir();
        // No shared storage, or one that is full or read-only.
        if (dir == null || !dir.isDirectory() && !dir.mkdirs()) {
            throw new IOException("the folder for expansion files cannot be made");
        }
        return dir;
    }

    /**
     * What goes around a write, for the shell. An expansion file: "obb" says what is here under its name, and "obb-done"
     * puts the copy in its place; the name comes as in a URI, its letters outside ASCII escaped. The app's data: "data"
     * says how much there is, and "data-done" has the copy replace it.
     */
    @Override
    public Bundle call(String method, String arg, Bundle extras) {
        // Android leaves the permission of a call to the provider; of a read and a write it checks it itself. The caller
        // is checked here before either, for every method.
        adbOnly();
        Context context = getContext();
        if (context != null && ("data".equals(method) || "data-done".equals(method))) {
            try {
                return "data".equals(method) ? AppData.about(context) : AppData.done(context, extras);
            } catch (IOException e) {
                throw new IllegalStateException(e.getMessage());
            }
        }
        // An app packed before the mapping answers these with nothing: the computer tells it so.
        if (context != null && "controller".equals(method)) {
            return controller(Store.controller(context));
        }
        if (context != null && "controller-set".equals(method)) {
            return keepController(context, arg);
        }
        boolean done = "obb-done".equals(method);
        if (context == null || arg == null || !done && !"obb".equals(method)) {
            return super.call(method, arg, extras);
        }
        String name = Uri.decode(arg);
        if (!isObbName(name)) {
            throw new IllegalArgumentException(name + " is not a name of an expansion file");
        }
        try {
            return done ? placeObb(context, name, extras) : findObb(context, name);
        } catch (IOException e) {
            // The caller is told; the app goes on.
            throw new IllegalStateException(e.getMessage());
        }
    }

    /**
     * What is here under an expansion file's name: its size, and its hash when it is the file that was copied here. And
     * how many bytes there is room for. A copy that was cut off is removed first, which nothing would ever finish.
     */
    static Bundle findObb(Context context, String name) throws IOException {
        // A copy begins: what an earlier one was refused with no longer speaks for it.
        Obb.forget(name);
        File dir = obbFolder(context);
        File[] files = dir.listFiles();
        for (File f : files == null ? new File[0] : files) {
            // Only copies of ours: the app may keep files of its own here.
            if (f.getName().endsWith(PART) && isObbName(withoutPart(f.getName())) && !f.delete()) {
                Log.w(TAG, "cannot remove " + f);
            }
        }
        Bundle out = new Bundle();
        // An app packed before this answers a call with nothing: this tells the two apart.
        out.putBoolean("parts", true);
        out.putLong("room", dir.getUsableSpace());
        File there = new File(dir, name);
        if (there.isFile()) {
            out.putLong("size", there.length());
        }
        // Unknown for one that came another way: from arm32on64 0.1, or from the person.
        String hash = hashes(context).get(name);
        if (hash != null) {
            out.putString("sha256", hash);
        }
        return out;
    }

    /**
     * Puts the copy of an expansion file in its place when all its bytes are here and they are those that were sent;
     * before that, says how many are.
     */
    static Bundle placeObb(Context context, String name, Bundle extras) throws IOException {
        File f = new File(obbFolder(context), name);
        File part = new File(f.getPath() + PART);
        long size = extras == null ? -1 : extras.getLong("size", -1);
        String hash = extras == null ? null : extras.getString("sha256");
        if (hash == null || !hash.matches("[0-9a-f]{64}")) {
            throw new IOException("no hash was given for " + name);
        }
        // Refused for its bytes, and asked about again: the reason stands, where the copy is gone.
        String refused = Obb.refused(name, part);
        if (refused != null) {
            throw new IOException(refused);
        }
        // A copy that filled the storage: no more of it will come. In the words adb has for it.
        if (part.isFile() && size - part.length() > part.getUsableSpace()) {
            throw new IOException("No space left on device");
        }
        // The last bytes may still be on their way: the caller asks again.
        if (!part.isFile() || part.length() != size) {
            throw new IOException(part.length() + " of " + size + " bytes of " + name + " are there");
        }
        // The hash kept below is that of the bytes the computer sent: the copy must have them. One read of the copy, which
        // takes the phone a fraction of the time the copy took to come.
        long began = System.nanoTime();
        Obb.check(name, part, hash);
        Log.i(TAG, "checked " + name + ": " + size + " bytes in " + (System.nanoTime() - began) / 1000000 + " ms");
        // On the disk before the rename, so that a power cut leaves the old file or the new one.
        RandomAccessFile bytes = new RandomAccessFile(part, "rw");
        try {
            bytes.getFD().sync();
        } finally {
            bytes.close();
        }
        if (!part.renameTo(f)) {
            throw new IOException("cannot replace " + f);
        }
        Map<String, String> known = hashes(context);
        known.put(name, hash);
        try {
            StringBuilder text = new StringBuilder();
            for (Map.Entry<String, String> e : known.entrySet()) {
                File there = new File(f.getParentFile(), e.getKey());
                // The name last: it may have spaces in it.
                text.append(e.getValue()).append(' ').append(there.length()).append(' ').append(there.lastModified())
                        .append(' ').append(e.getKey()).append('\n');
            }
            replace(ownFile(context, OBB_FILE), text.toString());
        } catch (IOException e) {
            // The file is in its place all the same; the next install copies it once more.
            Log.w(TAG, "remembering " + name, e);
        }
        Log.i(TAG, "wrote " + f);
        return new Bundle();
    }

    /**
     * The SHA-256 of each expansion file that was copied here, by name. A file that has another size or time since is
     * left out: the app, or the person, has put another in its place.
     */
    private static Map<String, String> hashes(Context context) throws IOException {
        Map<String, String> out = new LinkedHashMap<String, String>();
        File file = ownFile(context, OBB_FILE);
        if (!file.isFile()) {
            return out;
        }
        File dir = obbFolder(context);
        BufferedReader in = new BufferedReader(new InputStreamReader(new FileInputStream(file), StandardCharsets.UTF_8));
        try {
            String line;
            while ((line = in.readLine()) != null) {
                String[] part = line.split(" ", 4);
                if (part.length < 4) {
                    continue;
                }
                File there = new File(dir, part[3]);
                if (there.isFile() && part[1].equals(String.valueOf(there.length()))
                        && part[2].equals(String.valueOf(there.lastModified()))) {
                    out.put(part[3], part[0]);
                }
            }
        } finally {
            in.close();
        }
        return out;
    }

    /**
     * A mapping as the computer reads it: its file's text escaped as in a URI, which has neither a comma nor a brace that
     * would end it in what the shell prints of the answer, and how many places it has.
     */
    private static Bundle controller(Controls m) {
        Bundle out = new Bundle();
        out.putString("text", Uri.encode(m.format()));
        out.putInt("places", m.count());
        return out;
    }

    /**
     * Keeps a mapping that the computer sends, its text escaped as in a URI so that the shell passes it as one word:
     * read whole first, so that a wrong one changes nothing and the caller hears what is wrong. Without one, the mapping
     * goes. Answers with the mapping as it is kept.
     */
    private static Bundle keepController(Context context, String arg) {
        Controls m = Controls.parse(arg == null ? "" : Uri.decode(arg));
        try {
            Store.keepController(context, m);
        } catch (IOException e) {
            throw new IllegalStateException("cannot write the mapping: " + e.getMessage());
        }
        Log.i(TAG, "controller: a mapping of " + m.count() + " places was set over adb");
        // A settings screen open now shows it.
        Panel.changed();
        return controller(m);
    }

    /** The settings rows (Store.rows) as the shell reads them: name, value and where it comes from. */
    private Cursor settingsRows() {
        MatrixCursor out = new MatrixCursor(new String[] {"name", "value", "source"});
        Context context = getContext();
        // Without a context there is nothing to list: a cursor with no rows says so.
        if (context == null) {
            return out;
        }
        for (String[] row : Store.rows(context)) {
            out.addRow(row);
        }
        return out;
    }

    /** A file of the bootstrap's own, in the app's own files folder. */
    static File ownFile(Context context, String name) {
        return new File(new File(context.getFilesDir(), SETTINGS_DIR), name);
    }

    /** Whether a URI names the settings, and nothing under them. */
    private static boolean isSettings(Uri uri) {
        List<String> seg = uri.getPathSegments();
        return seg.size() == 1 && "settings".equals(seg.get(0));
    }

    /** Writes a file of the bootstrap's own whole, through a new file renamed over it: never half written. */
    static void replace(File file, String text) throws IOException {
        replace(file, text.getBytes(StandardCharsets.UTF_8));
    }

    /** The same with the bytes as given, for a file someone may have written by hand in any encoding. */
    static void replace(File file, byte[] bytes) throws IOException {
        File dir = file.getParentFile();
        if (!dir.isDirectory() && !dir.mkdirs()) {
            throw new IOException("cannot make " + dir);
        }
        File tmp = new File(file.getPath() + ".new");
        FileOutputStream out = new FileOutputStream(tmp);
        try {
            out.write(bytes);
            // On the disk before the rename, so that a power cut leaves the old file or the new.
            out.getFD().sync();
        } finally {
            out.close();
        }
        if (!tmp.renameTo(file)) {
            throw new IOException("cannot replace " + file);
        }
    }

    /**
     * Sets settings on the device: every key and value is checked before anything is
     * written, so a wrong one changes nothing. The caller hears what was wrong.
     */
    @Override
    public Uri insert(Uri uri, ContentValues values) {
        // Before anything is checked or written.
        adbOnly();
        Context context = getContext();
        if (context == null || !isSettings(uri)) {
            return null;
        }
        Map<String, String> wanted = new LinkedHashMap<String, String>();
        for (String key : values.keySet()) {
            wanted.put(key, values.getAsString(key));
        }
        try {
            // Every key and value is checked there before anything is written.
            Log.i(TAG, "settings set over adb: " + Store.set(context, wanted));
            // A settings panel open now shows it.
            Panel.changed();
            return uri;
        } catch (IOException e) {
            // The caller is told; the app goes on.
            throw new IllegalStateException("cannot write the settings: " + e.getMessage());
        }
    }

    /**
     * Puts one setting (settings/KEY) or all (settings) back to the packed value, or removes an expansion file
     * (obb/NAME); returns how many were there.
     */
    @Override
    public int delete(Uri uri, String selection, String[] args) {
        // Before anything is removed.
        adbOnly();
        Context context = getContext();
        List<String> seg = uri.getPathSegments();
        if (context != null && seg.size() == 2 && "obb".equals(seg.get(0)) && isObbName(seg.get(1))) {
            File f = new File(context.getObbDir(), seg.get(1));
            boolean there = f.exists();
            if (there && !f.delete()) {
                throw new IllegalStateException("cannot remove " + f);
            }
            Log.i(TAG, "removed " + f);
            return there ? 1 : 0;
        }
        if (context == null || seg.isEmpty() || !"settings".equals(seg.get(0)) || seg.size() > 2) {
            return 0;
        }
        try {
            // settings alone: all of them; settings/KEY: that one.
            int count = Store.unset(context, seg.size() == 1 ? null : seg.get(1));
            Log.i(TAG, "settings set over adb: " + Store.read(Store.file(context)));
            Panel.changed();
            return count;
        } catch (IOException e) {
            throw new IllegalStateException("cannot write the settings: " + e.getMessage());
        }
    }

    /**
     * Turns away every caller but adb's shell, root and the app itself (Caller), before an entry does anything. Android
     * has let in only holders of DUMP by then; some apps that come with the phone hold it too.
     */
    private static void adbOnly() {
        // The caller of the binder call this thread is in; the app's own process when there is none.
        int uid = Binder.getCallingUid();
        if (!Caller.allowed(uid, android.os.Process.myUid())) {
            // Logged for whoever looks into it on the phone; the caller hears the same.
            Log.w(TAG, Caller.refused(uid));
            throw new SecurityException(Caller.refused(uid));
        }
    }

    // The rest of a provider: no types, no rows to update in place. Neither reads nor writes anything, for any caller.

    /**
     * Android asks this for any app, and starts the app's process to ask it, before anything here can turn the caller
     * away: the answer is nothing, and nothing is read.
     */
    @Override
    public String getType(Uri uri) {
        return null;
    }

    @Override
    public int update(Uri uri, ContentValues values, String selection, String[] args) {
        return 0;
    }
}
