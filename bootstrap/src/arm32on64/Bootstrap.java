package arm32on64;

import android.Manifest;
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
import android.os.Build;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.os.ParcelFileDescriptor;
import android.os.StrictMode;
import android.util.Log;

import java.io.BufferedReader;
import java.io.File;
import java.io.FileInputStream;
import java.io.FileNotFoundException;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.InputStreamReader;
import java.io.RandomAccessFile;
import java.lang.reflect.Field;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.zip.ZipEntry;
import java.util.zip.ZipFile;

/**
 * Runs first in a packed app, before the app's own code: Android starts an app's content
 * providers before its Application.onCreate, and this one has the highest init order.
 *
 * It makes the folder the runtime writes its reports to, and, when packing raised the
 * app's target SDK so that Android 14 and later install it, makes up for what the raise
 * changes: file:// links to other apps work again, and the dangerous permissions the app
 * used to get at install are asked for once, on its first screen. And a game made with Godot 4
 * is told to draw with OpenGL, as its engine would choose Vulkan on a phone that has it, and the
 * runtime does not. And Build names 32-bit ARM among what the phone runs, as apps look there for
 * the code they may load.
 *
 * It also lets a computer over adb (the shell user, which holds the DUMP permission the
 * manifest asks of callers) reach what Android keeps from the shell: the report folder and
 * the expansion files (from Android 11 on), and the app's own data, where the settings set
 * on the device are kept so that they last across restarts and go with the app:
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
    /** The settings file in it, which the runtime reads before the one packing baked in. */
    private static final String SETTINGS_FILE = "settings";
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
    private static final String PART = ".part";
    /** The settings file packing baked into the app's library folder. */
    private static final String PACKED_FILE = "libarm32on64-settings.so";

    /**
     * The settings a device may change, each with the values it takes as a pattern: the same
     * keys and values as the command line's, which checks them first. A test of the command
     * line's code reads this table and compares.
     */
    private static final String[][] SETTINGS = {
        {"framerate", "auto|0|off|[1-9][0-9]{0,2}|1000"},
        {"pacing", "on|off"},
        {"latency", "normal|low"},
        {"unityfps", "off|auto|[1-9][0-9]{0,2}|1000"},
        {"scale", "auto|[5-9][0-9]|1[0-9]{2}|200"},
        {"upscale", "fsr|nis|linear"},
        {"sharpness", "[0-9]|[1-9][0-9]|100"},
        {"antialias", "off|fxaa|smaa"},
        {"brightness", "[0-9]|[1-9][0-9]|1[0-9]{2}|200"},
        {"contrast", "[0-9]|[1-9][0-9]|1[0-9]{2}|200"},
        {"saturation", "[0-9]|[1-9][0-9]|1[0-9]{2}|200"},
        {"hud", "on|off"},
        {"accuracy", "fast|exact"},
        {"stats", "on|off"},
        {"trace", "on|off"},
    };

    @Override
    public boolean onCreate() {
        try {
            Context context = getContext();
            // Without a context there is nothing to do; returning true keeps the provider quiet.
            if (context == null) {
                return true;
            }
            // Before anything else looks at the app's data.
            AppData.finish(context);
            makeReportFolder(context);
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
     * Has a game made with Godot 4 use the engine's OpenGL renderer. The engine's Java code asks
     * Android whether the phone has Vulkan, which it has, makes a screen for it, and its 32-bit
     * code finds no Vulkan then: nothing is drawn. A phone without Vulkan gets the OpenGL
     * renderer, and so does a game whose command line asks for it, as this does.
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
            if (dir != null && new File(dir, GODOT_LIBRARY).isFile() && app instanceof Application) {
                ((Application) app).registerActivityLifecycleCallbacks(new GodotOptions());
            }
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

    /** Callbacks for an app's screens that do nothing, for the ones below to do one thing. */
    private static class Screens implements Application.ActivityLifecycleCallbacks {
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
            if (done) {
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

    /** The report folder, or null when there is no external storage. */
    private File reportFolder() {
        Context context = getContext();
        File base = context == null ? null : context.getExternalFilesDir(null);
        return base == null ? null : new File(base, REPORT_DIR);
    }

    /**
     * The path under a folder that a URI's segments after the first name, or null when it
     * is empty or tries to leave the folder.
     */
    private static File under(File folder, List<String> segments) {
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
        List<String> seg = uri.getPathSegments();
        // The shell asks: a cursor with no rows tells it "nothing", an exception would not.
        if (seg.size() == 1 && "settings".equals(seg.get(0))) {
            return settingsRows();
        }
        MatrixCursor out = new MatrixCursor(new String[] {"name", "size"});
        try {
            if (seg.size() == 1 && "report".equals(seg.get(0))) {
                list(reportFolder(), "", out);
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
    private static void list(File dir, String prefix, MatrixCursor out) {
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
        List<String> seg = uri.getPathSegments();
        Context context = getContext();
        if (context != null && !seg.isEmpty()) {
            if ("report".equals(seg.get(0)) && "r".equals(mode)) {
                File f = under(reportFolder(), seg);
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
    private static boolean isObbName(String name) {
        return name.matches(OBB_NAME) && name.getBytes(StandardCharsets.UTF_8).length <= OBB_NAME_BYTES;
    }

    /** A file name without the PART at its end, when it has one. */
    private static String withoutPart(String name) {
        return name.endsWith(PART) ? name.substring(0, name.length() - PART.length()) : name;
    }

    /** The app's folder for expansion files, made when it is not there. */
    private static File obbFolder(Context context) throws IOException {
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
        Context context = getContext();
        if (context != null && ("data".equals(method) || "data-done".equals(method))) {
            context.enforceCallingPermission(Manifest.permission.DUMP, "arm32on64");
            try {
                return "data".equals(method) ? AppData.about(context) : AppData.done(context, extras);
            } catch (IOException e) {
                throw new IllegalStateException(e.getMessage());
            }
        }
        boolean done = "obb-done".equals(method);
        if (context == null || arg == null || !done && !"obb".equals(method)) {
            return super.call(method, arg, extras);
        }
        // Android leaves the permission of a call to the provider; of a read and a write it checks it itself.
        context.enforceCallingPermission(Manifest.permission.DUMP, "arm32on64");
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
    private static Bundle findObb(Context context, String name) throws IOException {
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

    /** Puts the copy of an expansion file in its place when all its bytes are here; before that, says how many are. */
    private static Bundle placeObb(Context context, String name, Bundle extras) throws IOException {
        File f = new File(obbFolder(context), name);
        File part = new File(f.getPath() + PART);
        long size = extras == null ? -1 : extras.getLong("size", -1);
        String hash = extras == null ? null : extras.getString("sha256");
        if (hash == null || !hash.matches("[0-9a-f]{64}")) {
            throw new IOException("no hash was given for " + name);
        }
        // A copy that filled the storage: no more of it will come. In the words adb has for it.
        if (part.isFile() && size - part.length() > part.getUsableSpace()) {
            throw new IOException("No space left on device");
        }
        // The last bytes may still be on their way: the caller asks again.
        if (!part.isFile() || part.length() != size) {
            throw new IOException(part.length() + " of " + size + " bytes of " + name + " are there");
        }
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
     * The settings rows: the app's name and what packed it ("about"), the settings packing
     * baked in ("packed"), and the ones set on the device ("device"), which the runtime reads
     * first. Device properties go over both; the shell reads those itself.
     */
    private Cursor settingsRows() {
        MatrixCursor out = new MatrixCursor(new String[] {"name", "value", "source"});
        try {
            Context context = getContext();
            if (context == null) {
                return out;
            }
            ApplicationInfo ai = context.getApplicationInfo();
            // The name a person knows the app by, whatever ABI Android runs it with.
            out.addRow(new Object[] {"label", String.valueOf(ai.loadLabel(context.getPackageManager())), "about"});
            // In the 64-bit library folder where Android runs the app with the runtime. Where it
            // runs the 32-bit code itself it unpacks only that, and the file is in the APK alone.
            File baked = ai.nativeLibraryDir == null ? null : new File(ai.nativeLibraryDir, PACKED_FILE);
            if (baked != null && baked.isFile()) {
                addLines(new FileInputStream(baked), "packed", out);
            } else {
                addFromApk(ai, out);
            }
            File set = settingsFile(context);
            if (set.isFile()) {
                addLines(new FileInputStream(set), "device", out);
            }
        } catch (Throwable t) {
            Log.w(TAG, "listing settings", t);
        }
        return out;
    }

    /** Adds the packed settings file as it is in the app's APK, or in the split with its libraries. */
    private static void addFromApk(ApplicationInfo ai, MatrixCursor out) throws IOException {
        List<String> apks = new ArrayList<String>();
        apks.add(ai.sourceDir);
        if (ai.splitSourceDirs != null) {
            for (String split : ai.splitSourceDirs) {
                apks.add(split);
            }
        }
        for (String apk : apks) {
            ZipFile zip = new ZipFile(apk);
            try {
                // Only an app packed for phones keeps its 32-bit code where Android can run it.
                ZipEntry e = zip.getEntry("lib/arm64-v8a/" + PACKED_FILE);
                if (e != null) {
                    addLines(zip.getInputStream(e), "packed", out);
                    return;
                }
            } finally {
                zip.close();
            }
        }
    }

    /**
     * Adds a settings file's lines to the rows: key=value as settings, and the "# name: value"
     * comments packing writes (app, packer, runtime, engine) as "about" rows. Closes the file.
     */
    private static void addLines(InputStream file, String source, MatrixCursor out) throws IOException {
        BufferedReader in = new BufferedReader(new InputStreamReader(file, "UTF-8"));
        try {
            String line;
            while ((line = in.readLine()) != null) {
                line = line.trim();
                if (line.startsWith("#")) {
                    // "# app: Name": the facts packing wrote down; other comments are words for people.
                    int colon = line.indexOf(':');
                    String name = colon > 0 ? line.substring(1, colon).trim() : "";
                    if (name.equals("app") || name.equals("packer") || name.equals("runtime") || name.equals("engine")) {
                        out.addRow(new Object[] {name, line.substring(colon + 1).trim(), "about"});
                    }
                    continue;
                }
                // The runtime ignores a line without =; so do the rows.
                int eq = line.indexOf('=');
                if (eq > 0) {
                    out.addRow(new Object[] {line.substring(0, eq).trim(), line.substring(eq + 1).trim(), source});
                }
            }
        } finally {
            in.close();
        }
    }

    /** A file of the bootstrap's own, in the app's own files folder. */
    static File ownFile(Context context, String name) {
        return new File(new File(context.getFilesDir(), SETTINGS_DIR), name);
    }

    /** The settings file set on the device. */
    private static File settingsFile(Context context) {
        return ownFile(context, SETTINGS_FILE);
    }

    /** Whether a URI names the settings, and nothing under them. */
    private static boolean isSettings(Uri uri) {
        List<String> seg = uri.getPathSegments();
        return seg.size() == 1 && "settings".equals(seg.get(0));
    }

    /** The pattern of the values a setting takes, or null when a device may not set it. */
    private static String pattern(String key) {
        for (String[] s : SETTINGS) {
            if (s[0].equals(key)) {
                return s[1];
            }
        }
        return null;
    }

    /** Reads the settings set on the device, in the order of SETTINGS; unknown keys are dropped. */
    private static Map<String, String> readSettings(File file) throws IOException {
        Map<String, String> found = new LinkedHashMap<String, String>();
        if (file.isFile()) {
            BufferedReader in = new BufferedReader(new InputStreamReader(new FileInputStream(file), "UTF-8"));
            try {
                String line;
                while ((line = in.readLine()) != null) {
                    int eq = line.indexOf('=');
                    // Comments and lines without = are not settings.
                    if (!line.trim().startsWith("#") && eq > 0) {
                        found.put(line.substring(0, eq).trim(), line.substring(eq + 1).trim());
                    }
                }
            } finally {
                in.close();
            }
        }
        Map<String, String> out = new LinkedHashMap<String, String>();
        for (String[] s : SETTINGS) {
            String value = found.get(s[0]);
            // A line someone changed by hand to a value the runtime would not take goes.
            if (value != null && value.matches(s[1])) {
                out.put(s[0], value);
            }
        }
        return out;
    }

    /** Writes the settings set on the device; with none, there is no file. */
    private static void writeSettings(Context context, Map<String, String> settings) throws IOException {
        File file = settingsFile(context);
        if (settings.isEmpty()) {
            // Nothing set on the device: no file, and the packed settings apply.
            if (file.exists() && !file.delete()) {
                throw new IOException("cannot remove " + file);
            }
            return;
        }
        StringBuilder text = new StringBuilder();
        text.append("# Settings set on this device with arm32on64 set; the runtime reads them before the packed ones.\n");
        for (Map.Entry<String, String> e : settings.entrySet()) {
            text.append(e.getKey()).append('=').append(e.getValue()).append('\n');
        }
        replace(file, text.toString());
    }

    /** Writes a file of the bootstrap's own whole, through a new file renamed over it: never half written. */
    static void replace(File file, String text) throws IOException {
        File dir = file.getParentFile();
        if (!dir.isDirectory() && !dir.mkdirs()) {
            throw new IOException("cannot make " + dir);
        }
        File tmp = new File(file.getPath() + ".new");
        FileOutputStream out = new FileOutputStream(tmp);
        try {
            out.write(text.getBytes(StandardCharsets.UTF_8));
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
        Context context = getContext();
        if (context == null || !isSettings(uri)) {
            return null;
        }
        try {
            Map<String, String> settings = readSettings(settingsFile(context));
            for (String key : values.keySet()) {
                String allowed = pattern(key);
                String value = values.getAsString(key);
                if (allowed == null) {
                    throw new IllegalArgumentException(key + " is not a setting a device can change");
                }
                if (value == null || !value.matches(allowed)) {
                    throw new IllegalArgumentException(key + " cannot be " + value);
                }
                settings.put(key, value);
            }
            writeSettings(context, ordered(settings));
            Log.i(TAG, "settings set over adb: " + settings);
            return uri;
        } catch (IOException e) {
            // The caller is told; the app goes on.
            throw new IllegalStateException("cannot write the settings: " + e.getMessage());
        }
    }

    /** The settings in the order of SETTINGS, so the file reads the same way every time. */
    private static Map<String, String> ordered(Map<String, String> settings) {
        Map<String, String> out = new LinkedHashMap<String, String>();
        for (String[] s : SETTINGS) {
            if (settings.containsKey(s[0])) {
                out.put(s[0], settings.get(s[0]));
            }
        }
        return out;
    }

    /**
     * Puts one setting (settings/KEY) or all (settings) back to the packed value, or removes an expansion file
     * (obb/NAME); returns how many were there.
     */
    @Override
    public int delete(Uri uri, String selection, String[] args) {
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
            Map<String, String> settings = readSettings(settingsFile(context));
            int before = settings.size();
            if (seg.size() == 1) {
                settings.clear();
            } else {
                settings.remove(seg.get(1));
            }
            writeSettings(context, settings);
            Log.i(TAG, "settings set over adb: " + settings);
            return before - settings.size();
        } catch (IOException e) {
            throw new IllegalStateException("cannot write the settings: " + e.getMessage());
        }
    }

    // The rest of a provider: no types, no rows to update in place.

    @Override
    public String getType(Uri uri) {
        return null;
    }

    @Override
    public int update(Uri uri, ContentValues values, String selection, String[] args) {
        return 0;
    }
}
