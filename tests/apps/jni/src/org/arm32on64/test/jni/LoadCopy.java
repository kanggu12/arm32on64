package org.arm32on64.test.jni;

import android.app.Activity;
import android.os.Bundle;
import android.util.Log;
import android.widget.TextView;

import java.io.File;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.util.zip.ZipEntry;
import java.util.zip.ZipFile;

/**
 * Copies the app's 32-bit library out of its APK into a folder of its data and loads the copy by its path, as an app
 * does that handles its libraries itself, then calls the library; and closes as soon as it is up when the copy did not
 * load, as such an app does that cannot go on without it. Only a test starts it, by its name: the app's own screen,
 * MainActivity, loads the library through Android's loader as before. What it did goes to the log under the tag "a32test".
 *
 * Packing names the app's engine native, so a packed app's first start of this screen goes without the runtime, and the
 * bootstrap finds the copy; from the second start on, it sends the load to the runtime.
 */
public class LoadCopy extends Activity {
    /** The log tag the tests look for. */
    private static final String TAG = "a32test";
    /** The library it copies, as the APK has it. */
    private static final String LIBRARY = "libjnitest.so";
    /** Whether the copy did not load. */
    private boolean failed;

    /** Bound by its Java_ name in the library, when the copy is loaded: nothing else binds it. */
    private static native int add(int a, int b);

    @Override
    protected void onCreate(Bundle state) {
        super.onCreate(state);
        String said;
        try {
            File copy = copy();
            // By its path, past Android's loader and the library folder.
            System.load(copy.getAbsolutePath());
            Log.i(TAG, "the copy loaded: " + copy);
            // The library's own code, through the copy that was loaded.
            said = "copy: add 2 + 3 = " + add(2, 3);
        } catch (Throwable t) {
            // An UnsatisfiedLinkError on a phone that cannot run it in this process, or no library to copy.
            failed = true;
            said = "the copy did not load: " + t;
        }
        Log.i(TAG, said);
        TextView view = new TextView(this);
        view.setText(said);
        setContentView(view);
    }

    @Override
    protected void onResume() {
        super.onResume();
        // Up, and gone at once, as an app that finds its library missing.
        if (failed) {
            finish();
        }
    }

    /** The library out of the APK's folder of 32-bit ARM code, into the app's folder app_lib; the copy's file. */
    private File copy() throws IOException {
        File out = new File(getDir("lib", MODE_PRIVATE), LIBRARY);
        ZipFile apk = new ZipFile(getApplicationInfo().sourceDir);
        try {
            // ARMv7-A, or ARMv6 in the build of the app that has it.
            ZipEntry entry = apk.getEntry("lib/armeabi-v7a/" + LIBRARY);
            if (entry == null) {
                entry = apk.getEntry("lib/armeabi/" + LIBRARY);
            }
            // A test build for an emulator leaves the folders of 32-bit code out: the same 32-bit file is there only as
            // the runtime's copy of it, beside the stand-in, in the emulator's own folder.
            for (java.util.Enumeration<? extends ZipEntry> all = apk.entries(); entry == null && all.hasMoreElements(); ) {
                ZipEntry next = all.nextElement();
                if (next.getName().startsWith("lib/") && next.getName().endsWith("/libarm32g-" + LIBRARY)) {
                    entry = next;
                }
            }
            if (entry == null) {
                throw new IOException("no " + LIBRARY + " in " + apk.getName());
            }
            InputStream in = apk.getInputStream(entry);
            try {
                OutputStream copy = new FileOutputStream(out);
                try {
                    byte[] buffer = new byte[65536];
                    int n;
                    while ((n = in.read(buffer)) > 0) {
                        copy.write(buffer, 0, n);
                    }
                } finally {
                    copy.close();
                }
            } finally {
                in.close();
            }
        } finally {
            apk.close();
        }
        return out;
    }
}
