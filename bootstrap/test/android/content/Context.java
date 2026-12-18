package android.content;

import android.content.pm.ApplicationInfo;
import android.content.pm.PackageManager;
import android.content.res.Resources;

import java.io.File;

/**
 * Android's class of this name, as far as AppData and the settings (Store, Words) use it: an app whose folders are in a
 * folder of the test.
 */
public class Context {
    public final File data, shared;
    /** Whether the shared storage is there, which a phone has only some time after it started. */
    public boolean mounted = true;
    /** Where the app is installed, and its name, which a test sets. */
    public final ApplicationInfo info = new ApplicationInfo();
    /** The phone's configuration, of which a test sets the language. */
    public final Resources resources = new Resources();

    public Context(File base) {
        data = new File(base, "data");
        shared = new File(base, "shared");
    }

    public File getDataDir() {
        return data;
    }

    /** The storage for the time before the phone is unlocked. */
    public Context createDeviceProtectedStorageContext() {
        return new Context(new File(data.getParentFile(), "early"));
    }

    public File getFilesDir() {
        return new File(data, "files");
    }

    public File getDatabasePath(String name) {
        return new File(new File(data, "databases"), name);
    }

    public File getExternalFilesDir(String type) {
        return mounted ? new File(shared, "files") : null;
    }

    public ApplicationInfo getApplicationInfo() {
        return info;
    }

    public PackageManager getPackageManager() {
        return new PackageManager();
    }

    public Resources getResources() {
        return resources;
    }

    public String getPackageName() {
        return "org.example.app";
    }
}
