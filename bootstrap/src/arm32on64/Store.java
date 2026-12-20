package arm32on64;

import android.content.Context;
import android.content.pm.ApplicationInfo;
import android.util.Log;

import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.FileInputStream;
import java.io.IOException;
import java.io.InputStream;
import java.lang.reflect.Method;
import java.math.BigInteger;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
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
    /**
     * The most of a settings file the runtime reads, 64 KB (runtime/src/settings_text.h): the rows and the panel read
     * no further, and a file longer than that is not written, as a change past it would not be read.
     */
    static final int MOST = 65536;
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
        {"codecache", "on|off"},
        {"stats", "on|off"},
        {"trace", "on|off"},
    };

    private Store() {
    }

    /** The controller's mapping file (Controls), beside the settings, which the runtime reads too. */
    private static final String CONTROLLER_FILE = "controller";

    /** The controller's mapping file. */
    static File controllerFile(Context context) {
        return Bootstrap.ownFile(context, CONTROLLER_FILE);
    }

    /** The controller's mapping as it is now: none where there is no file, or one that is wrong, which the log says. */
    static Controls controller(Context context) {
        try {
            File f = controllerFile(context);
            if (!f.isFile()) {
                return new Controls();
            }
            InputStream in = new FileInputStream(f);
            ByteArrayOutputStream all = new ByteArrayOutputStream();
            try {
                byte[] buf = new byte[4096];
                // One byte more than a mapping may have, which parse refuses: a file of any size is never read whole.
                for (int n; all.size() <= Controls.MOST && (n = in.read(buf)) > 0;) {
                    all.write(buf, 0, n);
                }
            } finally {
                in.close();
            }
            return Controls.parse(new String(all.toByteArray(), StandardCharsets.UTF_8));
        } catch (Exception e) {
            Log.w(TAG, "controller: the mapping is not used: " + e.getMessage());
            return new Controls();
        }
    }

    /** Keeps a controller's mapping, whole or not at all; one with no places removes the file. */
    static void keepController(Context context, Controls m) throws IOException {
        File f = controllerFile(context);
        if (m.count() == 0) {
            if (f.exists() && !f.delete()) {
                throw new IOException("cannot remove " + f);
            }
            return;
        }
        Bootstrap.replace(f, m.format());
    }

    /** The settings file set on the device. */
    static File file(Context context) {
        return Bootstrap.ownFile(context, SETTINGS_FILE);
    }

    /** The file the runtime writes when it has read the settings, with what it read (runtime/src/settings.cpp). */
    static File startedFile(Context context) {
        return Bootstrap.ownFile(context, STARTED_FILE);
    }

    /** What the runtime wrote at a process's start: the process's id, when it wrote it, and what it read, by key. */
    static final class Started {
        final int pid;
        final long time;
        final Map<String, String> values;

        Started(int pid, long time, Map<String, String> values) {
            this.pid = pid;
            this.time = time;
            this.values = values;
        }

        /**
         * Whether it is of the process pid that started at start (milliseconds of the wall clock): not older than that,
         * give or take a second, as one of an earlier process that had the same id would be.
         */
        boolean of(int process, long start) {
            return pid == process && time >= start - 1000;
        }
    }

    /**
     * What the runtime read at the start of the process it ran in, from the file it writes then: its first line is the
     * process's id, each other one key=value. Null when the file is not there or cannot be read.
     */
    static Started started(File file) {
        if (!file.isFile()) {
            return null;
        }
        try {
            List<String> lines = lines(text(file));
            if (lines.isEmpty()) {
                return null;
            }
            int pid = Integer.parseInt(lines.get(0).trim());
            Map<String, String> out = new LinkedHashMap<String, String>();
            for (String line : lines.subList(1, lines.size())) {
                String l = line.trim();
                int eq = l.indexOf('=');
                if (eq > 0) {
                    out.put(l.substring(0, eq), l.substring(eq + 1));
                }
            }
            return new Started(pid, file.lastModified(), out);
        } catch (IOException e) {
            Log.w(TAG, "reading what the runtime started with", e);
            return null;
        } catch (NumberFormatException e) {
            // Not a file the runtime wrote.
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

    /**
     * The settings of whole numbers that the runtime keeps between two ends, with the ends (runtime/src/own_frame.cpp,
     * percent_setting): a number past one runs as that end, wherever it was set.
     */
    private static final String[][] RANGES = {
        {"scale", "50", "200"},
        {"sharpness", "0", "100"},
        {"brightness", "0", "200"},
        {"contrast", "0", "200"},
        {"saturation", "0", "200"},
    };

    /**
     * What the runtime runs with for a value of a setting from any source: the value as taken() takes it where the
     * setting's pattern does, a whole number past an end of the settings of RANGES as that end, and "" for any other,
     * with which the runtime runs the setting's default. The runtime goes by the first source that has a value, and does
     * not look at those below it when it cannot use that one: "" then stands for the default, whatever the others say.
     */
    static String runs(String key, String value) {
        String allowed = pattern(key);
        String v = taken(key, value);
        // A key the runtime does not read from these sources, or no value at all.
        if (allowed == null || v == null) {
            return "";
        }
        if (v.matches(allowed)) {
            return v;
        }
        for (String[] r : RANGES) {
            // As the runtime's strtol reads it: a sign, then digits up to the end, however many.
            if (r[0].equals(key) && v.matches("[+-]?[0-9]+")) {
                BigInteger n = new BigInteger(v.startsWith("+") ? v.substring(1) : v);
                // A number too long for a long is the long's own end to strtol, and past the setting's end all the same.
                return n.max(new BigInteger(r[1])).min(new BigInteger(r[2])).toString();
            }
        }
        // A word it does not know, a number of another kind, or a number with more after it.
        return "";
    }

    /** The first line of a settings file the bootstrap starts, for whoever opens it. */
    private static final String HEADER = "# Settings set on this device with arm32on64; the runtime reads them before the packed ones.";

    /**
     * A line's key as the runtime reads it (runtime/src/settings_text.h): before the =, up to a # that starts a comment,
     * without the characters up to the space around it (String.trim: spaces, NUL and the other control characters, as
     * the runtime trims them), the letters in lower case; "" for a line that has none.
     */
    static String keyOf(String line) {
        int hash = line.indexOf('#');
        String l = hash >= 0 ? line.substring(0, hash) : line;
        int eq = l.indexOf('=');
        return eq < 0 ? "" : lower(l.substring(0, eq).trim());
    }

    /** A line's value as the runtime reads it: after the =, up to a # that starts a comment, without the spaces around it. */
    static String valueOf(String line) {
        int hash = line.indexOf('#');
        String l = hash >= 0 ? line.substring(0, hash) : line;
        int eq = l.indexOf('=');
        return eq < 0 ? "" : l.substring(eq + 1).trim();
    }

    /** Text with the letters A to Z in lower case and every other character as it is, as the runtime lowers them. */
    static String lower(String s) {
        char[] c = s.toCharArray();
        for (int i = 0; i < c.length; i++) {
            if (c[i] >= 'A' && c[i] <= 'Z') {
                c[i] = (char) (c[i] - 'A' + 'a');
            }
        }
        return new String(c);
    }

    /**
     * A value as the runtime takes it from any source (runtime/src/settings_text.h): trimmed and in lower case, so that
     * Exact is exact; for a setting of on and off, also yes, true and 1 as on and no, false and 0 as off, as the
     * runtime's setting_on takes them.
     */
    static String taken(String key, String value) {
        if (value == null) {
            return null;
        }
        String v = lower(value.trim());
        if (!"on|off".equals(pattern(key))) {
            return v;
        }
        if (v.equals("on") || v.equals("yes") || v.equals("true") || v.equals("1")) {
            return "on";
        }
        if (v.equals("off") || v.equals("no") || v.equals("false") || v.equals("0")) {
            return "off";
        }
        return v;
    }

    /**
     * The bytes of a file the runtime reads, as text of one character a byte (ISO-8859-1): keys and values are ASCII,
     * and whatever else someone wrote, in any encoding, goes back into the file byte for byte. Closes the stream.
     */
    static String text(InputStream in) throws IOException {
        try {
            ByteArrayOutputStream all = new ByteArrayOutputStream();
            byte[] buf = new byte[4096];
            for (int n; (n = in.read(buf)) > 0;) {
                all.write(buf, 0, n);
            }
            return new String(all.toByteArray(), StandardCharsets.ISO_8859_1);
        } finally {
            in.close();
        }
    }

    /** A file's text, as text(InputStream) reads it; "" when there is no file. */
    private static String text(File file) throws IOException {
        return file.isFile() ? text(new FileInputStream(file)) : "";
    }

    /** What the runtime reads of a text: its first 64 KB. */
    static String head(String text) {
        return text.length() > MOST ? text.substring(0, MOST) : text;
    }

    /** A file's text to change, refused when the runtime would read only part of it, before the change or after. */
    private static String changeable(String text) throws IOException {
        if (text.length() > MOST) {
            throw new IOException("the settings file is over 64 KB, more than the runtime reads");
        }
        return text;
    }

    /**
     * A text's lines, each with its own line end as it was (a line feed, a carriage return and a line feed, or a
     * carriage return alone), the last one without when the text ends without; written one after the other they give
     * the text again. A line ends where the runtime ends one, at either byte.
     */
    static List<String> lines(String text) {
        List<String> out = new ArrayList<String>();
        int start = 0;
        while (start < text.length()) {
            int end = start;
            while (end < text.length() && text.charAt(end) != '\n' && text.charAt(end) != '\r') {
                end++;
            }
            // The line end with it: \r\n as one.
            if (end < text.length()) {
                end += text.startsWith("\r\n", end) ? 2 : 1;
            }
            out.add(text.substring(start, end));
            start = end;
        }
        return out;
    }

    /** A line's end: what lines() left after its words, "" for the last line of a text without one. */
    static String ending(String line) {
        int at = line.length();
        while (at > 0 && (line.charAt(at - 1) == '\n' || line.charAt(at - 1) == '\r')) {
            at--;
        }
        return line.substring(at);
    }

    /** The line end a file uses: that of its first line with one, else a line feed. */
    private static String ending(List<String> lines) {
        for (String l : lines) {
            if (!ending(l).isEmpty()) {
                return ending(l);
            }
        }
        return "\n";
    }

    /**
     * Reads the settings set on the device as the runtime reads them, in the order of SETTINGS: the last line of a key
     * wins, a comment after a value is not part of it, and yes is on; keys a device may not set, and values the runtime
     * would not take, are left out.
     */
    static Map<String, String> read(File file) throws IOException {
        Map<String, String> found = new LinkedHashMap<String, String>();
        for (String line : lines(head(text(file)))) {
            String key = keyOf(line);
            if (!key.isEmpty()) {
                found.put(key, valueOf(line));
            }
        }
        Map<String, String> out = new LinkedHashMap<String, String>();
        for (String[] s : SETTINGS) {
            String value = taken(s[0], found.get(s[0]));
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

    /**
     * Gives a key a value among a file's lines, the others left as they were, byte for byte: the line the runtime goes
     * by, the last of the key, takes the value and keeps a comment after it and its line end; earlier ones of the key,
     * which the runtime reads past, go; with none, a line is added at the end, with the line end the file uses.
     */
    static void put(List<String> lines, String key, String value) {
        int at = -1;
        for (int i = lines.size() - 1; i >= 0; i--) {
            if (keyOf(lines.get(i)).equals(key)) {
                if (at < 0) {
                    at = i;
                } else {
                    lines.remove(i);
                    // One line fewer before it.
                    at--;
                }
            }
        }
        String line = key + "=" + value;
        if (at < 0) {
            String end = ending(lines);
            int last = lines.size() - 1;
            if (last >= 0 && ending(lines.get(last)).isEmpty()) {
                // The last line ended the file without a line end: it gets one before the new line.
                lines.set(last, lines.get(last) + end);
            }
            lines.add(line + end);
            return;
        }
        String old = lines.get(at), end = ending(old);
        String words = old.substring(0, old.length() - end.length());
        int hash = words.indexOf('#');
        lines.set(at, (hash >= 0 ? line + " " + words.substring(hash) : line) + end);
    }

    /**
     * Writes a settings file's lines, byte for byte as they are. With nothing left in them but the first line the
     * bootstrap writes, there is no file, and the packed settings apply; a comment of someone's own keeps it.
     */
    private static void write(File file, List<String> lines) throws IOException {
        boolean keep = false;
        StringBuilder text = new StringBuilder();
        for (String l : lines) {
            String words = l.trim();
            keep |= !words.isEmpty() && !words.equals(HEADER);
            text.append(l);
        }
        if (!keep) {
            if (file.exists() && !file.delete()) {
                throw new IOException("cannot remove " + file);
            }
            return;
        }
        Bootstrap.replace(file, changeable(text.toString()).getBytes(StandardCharsets.ISO_8859_1));
    }

    /**
     * Sets settings on the device: every key and value is checked before anything is written, so a wrong one changes
     * nothing, and the caller hears what was wrong. The file's other lines stay as someone wrote them, comments, keys
     * of later versions and values the runtime takes in other words. Returns all the settings set on the device after it.
     */
    static synchronized Map<String, String> set(Context context, Map<String, String> values) throws IOException {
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
        }
        File file = file(context);
        List<String> lines = lines(changeable(text(file)));
        if (lines.isEmpty()) {
            lines.add(HEADER + "\n");
        }
        for (String[] s : SETTINGS) {
            // In the table's order, so a new file reads the same way every time.
            if (values.containsKey(s[0])) {
                put(lines, s[0], values.get(s[0]));
            }
        }
        write(file, lines);
        return read(file);
    }

    /**
     * Puts one setting back to the packed value, or all with a key of null, by taking their lines out; the file's other
     * lines stay. A file over 64 KB, which nothing but the app itself or root makes, and which set and the panel do not
     * change, keeps only the lines of the settings that still apply among what the runtime reads of it, its first 64 KB:
     * the runtime then reads the same settings less those put back, and the next change is taken. Returns how many were
     * set before.
     */
    static synchronized int unset(Context context, String key) throws IOException {
        File file = file(context);
        int before = read(file).size();
        String text = text(file);
        // What the runtime reads: nothing past it may come into its reach as lines go.
        List<String> lines = lines(head(text));
        boolean over = text.length() > MOST;
        for (int i = lines.size() - 1; i >= 0; i--) {
            String k = keyOf(lines.get(i));
            // The lines of the setting, or of all of them.
            boolean back = key == null ? pattern(k) != null : k.equals(key);
            // In a file over 64 KB also every line that is no setting a device sets.
            if (back || over && pattern(k) == null) {
                lines.remove(i);
            }
        }
        write(file, lines);
        return before - read(file).size();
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
            // How many places the controller's mapping has, for the list on the computer, which reads the mapping
            // itself with a call.
            int places = controller(context).count();
            if (places > 0) {
                out.add(new String[] {"controller", String.valueOf(places), "about"});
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
        for (String line : lines(head(text(file)))) {
            line = line.trim();
            if (line.startsWith("#")) {
                // "# app: Name": the facts packing wrote down, in UTF-8; other comments are words for people.
                int colon = line.indexOf(':');
                String name = colon > 0 ? line.substring(1, colon).trim() : "";
                if (name.equals("app") || name.equals("packer") || name.equals("runtime") || name.equals("engine")) {
                    String fact = line.substring(colon + 1).trim();
                    out.add(new String[] {name, new String(fact.getBytes(StandardCharsets.ISO_8859_1), StandardCharsets.UTF_8), "about"});
                }
                continue;
            }
            // As the runtime reads it: a line without = is none, a comment after a value is not part of it, and yes is on.
            String key = keyOf(line);
            if (!key.isEmpty()) {
                out.add(new String[] {key, taken(key, valueOf(line)), source});
            }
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
                    out.put(s[0], taken(s[0], value));
                }
            }
        } catch (Throwable t) {
            Log.w(TAG, "reading the properties", t);
        }
        return out;
    }
}
