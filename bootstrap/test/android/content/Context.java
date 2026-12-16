package android.content;

import java.io.File;

/** Android's class of this name, as far as AppData uses it: an app whose folders are in a folder of the test. */
public class Context {
    public final File data, shared;
    /** Whether the shared storage is there, which a phone has only some time after it started. */
    public boolean mounted = true;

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
}
