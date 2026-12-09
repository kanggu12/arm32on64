package arm32on64;

import android.app.Activity;
import android.app.Application;
import android.content.ContentProvider;
import android.content.ContentValues;
import android.content.Context;
import android.content.SharedPreferences;
import android.content.pm.ApplicationInfo;
import android.content.pm.PackageInfo;
import android.content.pm.PackageManager;
import android.content.pm.PermissionInfo;
import android.database.Cursor;
import android.net.Uri;
import android.os.Build;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.os.StrictMode;
import android.util.Log;

import java.io.File;
import java.util.ArrayList;

/**
 * Runs first in a packed app, before the app's own code: Android starts an app's content
 * providers before its Application.onCreate, and this one has the highest init order.
 *
 * It makes the folder the runtime writes its reports to, and, when packing raised the
 * app's target SDK so that Android 14 and later install it, makes up for what the raise
 * changes: file:// links to other apps work again, and the dangerous permissions the app
 * used to get at install are asked for once, on its first screen.
 *
 * Whatever goes wrong here is logged and ignored: this must never stop its app.
 *
 * The package manager calls used are the ones every Android since 5 has; newer Android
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

    @Override
    public boolean onCreate() {
        try {
            Context context = getContext();
            // Without a context there is nothing to do; returning true keeps the provider quiet.
            if (context == null) {
                return true;
            }
            makeReportFolder(context);
            int originalTarget = originalTarget(context);
            // Only an app whose target was raised needs the rest.
            if (originalTarget > 0) {
                Log.i(TAG, "target SDK raised from " + originalTarget + " at packing");
                relaxFileUris();
                if (originalTarget < 23 && Build.VERSION.SDK_INT >= 23) {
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
            if (Build.VERSION.SDK_INT >= 24) {
                // A policy that detects nothing: the app's own code may set a stricter one after.
                StrictMode.setVmPolicy(new StrictMode.VmPolicy.Builder().build());
            }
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

    /** Waits for the first screen, asks once, then lets go. */
    private static final class FirstScreen implements Application.ActivityLifecycleCallbacks {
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

        @Override
        public void onActivityCreated(Activity activity, Bundle state) {
        }

        @Override
        public void onActivityStarted(Activity activity) {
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
                    activity.requestPermissions(missing, REQUEST);
                }
            } catch (Throwable t) {
                Log.w(TAG, "asking for permissions", t);
            }
        }
    }

    // A provider that holds no data: every call answers "nothing".

    @Override
    public Cursor query(Uri uri, String[] projection, String selection, String[] args, String order) {
        return null;
    }

    @Override
    public String getType(Uri uri) {
        return null;
    }

    @Override
    public Uri insert(Uri uri, ContentValues values) {
        return null;
    }

    @Override
    public int delete(Uri uri, String selection, String[] args) {
        return 0;
    }

    @Override
    public int update(Uri uri, ContentValues values, String selection, String[] args) {
        return 0;
    }
}
