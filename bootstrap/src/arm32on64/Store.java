package arm32on64;

import android.content.Context;
import android.content.pm.ApplicationInfo;
import android.util.Log;

import java.io.BufferedReader;
import java.io.File;
import java.io.FileInputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.InputStreamReader;
import java.lang.reflect.Method;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.zip.ZipEntry;
import java.util.zip.ZipFile;

/**
 * The app's settings where the runtime reads them: the ones packing baked into the library folder, and the ones set on
 * the device, which the provider writes for a computer over adb and the settings screen on the phone writes for the
 * person holding it. Both go through here, so a value is checked and stored one way only.
 */
final class Store {
    /** The log tag, the same as the runtime's reports go by. */
    private static final String TAG = "arm32on64";
    /** The settings file in the bootstrap's own folder, which the runtime reads before the one packing baked in. */
    private static final String SETTINGS_FILE = "settings";
    /** Beside it, what the runtime read at its start, which it writes itself. */
    private static final String STARTED_FILE = "started";
    /** The settings file packing baked into the app's library folder. */
    static final String PACKED_FILE = "libarm32on64-settings.so";
    /** What the system properties that go over a value start with: debug.arm32on64.KEY, or with the package before KEY. */
    static final String PROPERTY = "debug.arm32on64.";

    /**
     * The settings a device may change, each with the values it takes as a pattern: the same
     * keys and values as the command line's, which checks them first. A test of the command
     * line's code reads this table and compares.
     */
    static final String[][] SETTINGS = {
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

    private Store() {
    }

    /** The settings file set on the device. */
    static File file(Context context) {
        return Bootstrap.ownFile(context, SETTINGS_FILE);
    }

    /** The file the runtime writes when it has read the settings, with what it read (runtime/src/settings.cpp). */
    static File startedFile(Context context) {
        return Bootstrap.ownFile(context, STARTED_FILE);
    }

    /**
     * What the runtime read at the start of the process pid, by key, from the file it writes then: its first line is
     * the process's id, each other one key=value. Null when the file is not there, is of another process, or is older
     * than since (milliseconds of the wall clock), as one of an earlier boot with the same id would be.
     */
    static Map<String, String> started(File file, int pid, long since) {
        if (!file.isFile() || file.lastModified() < since) {
            return null;
        }
        try {
            BufferedReader in = new BufferedReader(new InputStreamReader(new FileInputStream(file), "UTF-8"));
            try {
                String first = in.readLine();
                if (first == null || !first.trim().equals(String.valueOf(pid))) {
                    return null;
                }
                Map<String, String> out = new LinkedHashMap<String, String>();
                String line;
                while ((line = in.readLine()) != null) {
                    int eq = line.indexOf('=');
                    if (eq > 0) {
                        out.put(line.substring(0, eq), line.substring(eq + 1));
                    }
                }
                return out;
            } finally {
                in.close();
            }
        } catch (IOException e) {
            Log.w(TAG, "reading what the runtime started with", e);
            return null;
        }
    }

    /** The pattern of the values a setting takes, or null when a device may not set it. */
    static String pattern(String key) {
        for (String[] s : SETTINGS) {
            if (s[0].equals(key)) {
                return s[1];
            }
        }
        return null;
    }

    /** Reads the settings set on the device, in the order of SETTINGS; unknown keys are dropped. */
    static Map<String, String> read(File file) throws IOException {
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

    /** The settings in the order of SETTINGS, so the file reads the same way every time. */
    static Map<String, String> ordered(Map<String, String> settings) {
        Map<String, String> out = new LinkedHashMap<String, String>();
        for (String[] s : SETTINGS) {
            if (settings.containsKey(s[0])) {
                out.put(s[0], settings.get(s[0]));
            }
        }
        return out;
    }

    /** Writes the settings set on the device; with none, there is no file. */
    static void write(Context context, Map<String, String> settings) throws IOException {
        File file = file(context);
        if (settings.isEmpty()) {
            // Nothing set on the device: no file, and the packed settings apply.
            if (file.exists() && !file.delete()) {
                throw new IOException("cannot remove " + file);
            }
            return;
        }
        StringBuilder text = new StringBuilder();
        text.append("# Settings set on this device with arm32on64; the runtime reads them before the packed ones.\n");
        for (Map.Entry<String, String> e : ordered(settings).entrySet()) {
            text.append(e.getKey()).append('=').append(e.getValue()).append('\n');
        }
        Bootstrap.replace(file, text.toString());
    }

    /**
     * Sets settings on the device: every key and value is checked before anything is written, so a wrong one changes
     * nothing, and the caller hears what was wrong. Returns all the settings set on the device after it.
     */
    static synchronized Map<String, String> set(Context context, Map<String, String> values) throws IOException {
        Map<String, String> settings = read(file(context));
        for (Map.Entry<String, String> e : values.entrySet()) {
            String allowed = pattern(e.getKey());
            String value = e.getValue();
            if (allowed == null) {
                // The command line reads these words: an app packed before a setting refuses it so.
                throw new IllegalArgumentException(e.getKey() + " is not a setting a device can change");
            }
            if (value == null || !value.matches(allowed)) {
                throw new IllegalArgumentException(e.getKey() + " cannot be " + value);
            }
            settings.put(e.getKey(), value);
        }
        write(context, settings);
        return ordered(settings);
    }

    /** Puts one setting back to the packed value, or all with a key of null; returns how many were set before. */
    static synchronized int unset(Context context, String key) throws IOException {
        Map<String, String> settings = read(file(context));
        int before = settings.size();
        if (key == null) {
            settings.clear();
        } else {
            settings.remove(key);
        }
        write(context, settings);
        return before - settings.size();
    }

    /**
     * The settings rows, as name, value and where it comes from: the app's name and what packed it ("about"), the
     * settings packing baked in ("packed"), and the ones set on the device ("device"), which the runtime reads first.
     * Device properties go over both; the shell reads those itself, and properties() reads them in the app.
     */
    static List<String[]> rows(Context context) {
        List<String[]> out = new ArrayList<String[]>();
        try {
            ApplicationInfo ai = context.getApplicationInfo();
            // The name a person knows the app by, whatever ABI Android runs it with.
            out.add(new String[] {"label", String.valueOf(ai.loadLabel(context.getPackageManager())), "about"});
            // In the 64-bit library folder where Android runs the app with the runtime. Where it
            // runs the 32-bit code itself it unpacks only that, and the file is in the APK alone.
            File baked = ai.nativeLibraryDir == null ? null : new File(ai.nativeLibraryDir, PACKED_FILE);
            if (baked != null && baked.isFile()) {
                addLines(new FileInputStream(baked), "packed", out);
            } else {
                addFromApk(ai, out);
            }
            File set = file(context);
            if (set.isFile()) {
                addLines(new FileInputStream(set), "device", out);
            }
        } catch (Throwable t) {
            Log.w(TAG, "listing settings", t);
        }
        return out;
    }

    /** Adds the packed settings file as it is in the app's APK, or in the split with its libraries. */
    private static void addFromApk(ApplicationInfo ai, List<String[]> out) throws IOException {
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
    static void addLines(InputStream file, String source, List<String[]> out) throws IOException {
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
                        out.add(new String[] {name, line.substring(colon + 1).trim(), "about"});
                    }
                    continue;
                }
                // The runtime ignores a line without =; so do the rows.
                int eq = line.indexOf('=');
                if (eq > 0) {
                    out.add(new String[] {line.substring(0, eq).trim(), line.substring(eq + 1).trim(), source});
                }
            }
        } finally {
            in.close();
        }
    }

    /**
     * The system properties that go over the app's settings, by key: debug.arm32on64.PACKAGE.KEY for this app before
     * debug.arm32on64.KEY for every app, as the runtime reads them. The app reads them through the class Android itself
     * uses, which apps reach by reflection; where that is refused there are none to show.
     */
    static Map<String, String> properties(String pkg) {
        Map<String, String> out = new LinkedHashMap<String, String>();
        try {
            Method get = Class.forName("android.os.SystemProperties").getMethod("get", String.class);
            for (String[] s : SETTINGS) {
                String one = (String) get.invoke(null, PROPERTY + pkg + "." + s[0]);
                String every = (String) get.invoke(null, PROPERTY + s[0]);
                // The one for this app first; an empty property is none.
                String value = one != null && !one.isEmpty() ? one : every;
                if (value != null && !value.isEmpty()) {
                    out.put(s[0], value.trim().toLowerCase(Locale.ROOT));
                }
            }
        } catch (Throwable t) {
            Log.w(TAG, "reading the properties", t);
        }
        return out;
    }
}
