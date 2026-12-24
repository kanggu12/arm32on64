package arm32on64;

import android.content.Context;
import android.os.LocaleList;

import java.io.File;
import java.io.FileOutputStream;
import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.HashSet;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;
import java.util.Set;

/**
 * Holds what the settings screen on the phone promises: a choice is stored where and as `arm32on64 set` stores it, and a
 * wrong one changes nothing; the screen offers, names and says the settings as the interface on the computer does; the
 * shortcut never takes the place of the app's own; and every word reads on what it stands on, in light and in dark. It
 * writes in the folder it is given.
 */
public final class SettingsTest {
    private static File base;
    private static int checks;

    private SettingsTest() {
    }

    /** Counts a check, and stops the test with what was wrong where it fails. */
    private static void expect(boolean ok, String otherwise) {
        checks++;
        if (!ok) {
            throw new AssertionError(otherwise);
        }
    }

    private static void same(Object got, Object want, String what) {
        expect(want == null ? got == null : want.equals(got), what + ": got " + got + ", want " + want);
    }

    /** A fresh app in a folder of its own, its packed settings file as given (null for none). */
    private static Context app(String name, String packed) throws IOException {
        File dir = new File(base, name);
        Context app = new Context(dir);
        File lib = new File(dir, "lib");
        lib.mkdirs();
        app.info.nativeLibraryDir = lib.getPath();
        app.info.label = "Test App";
        if (packed != null) {
            put(new File(lib, Store.PACKED_FILE), packed);
        }
        return app;
    }

    private static void put(File f, String text) throws IOException {
        f.getParentFile().mkdirs();
        FileOutputStream out = new FileOutputStream(f);
        try {
            out.write(text.getBytes(StandardCharsets.UTF_8));
        } finally {
            out.close();
        }
    }

    private static String get(File f) throws IOException {
        return new String(Files.readAllBytes(f.toPath()), StandardCharsets.UTF_8);
    }

    /** A file of these bytes, one a character of text (ISO-8859-1), as someone may write it in any encoding. */
    private static void putBytes(File f, String latin) throws IOException {
        f.getParentFile().mkdirs();
        FileOutputStream out = new FileOutputStream(f);
        try {
            out.write(latin.getBytes(StandardCharsets.ISO_8859_1));
        } finally {
            out.close();
        }
    }

    /** A file's bytes, one a character of text. */
    private static String getBytes(File f) throws IOException {
        return new String(Files.readAllBytes(f.toPath()), StandardCharsets.ISO_8859_1);
    }

    private static Map<String, String> map(String... kv) {
        Map<String, String> m = new LinkedHashMap<String, String>();
        for (int i = 0; i + 1 < kv.length; i += 2) {
            m.put(kv[i], kv[i + 1]);
        }
        return m;
    }

    // ---- where a choice is stored

    /** A choice goes to the file the provider writes for `arm32on64 set`, in the same order and form. */
    private static void testStore() throws Exception {
        Context app = app("store", "# app: Test App\n# engine: unity 2019\nframerate=30\nhud=on\nraisetarget=on\n");
        File file = Store.file(app);
        same(file, new File(new File(app.getFilesDir(), "arm32on64"), "settings"), "the file set on the device");
        // Set in another order: written in the table's order, under the comment the provider writes.
        Store.set(app, map("hud", "off", "framerate", "60"));
        same(get(file), "# Settings set on this device with arm32on64; the runtime reads them before the packed ones.\n"
                + "framerate=60\nhud=off\n", "the file after two choices");
        // A key no device may change, and a value the runtime would not take: nothing changes, and the words say why.
        String[][] wrong = {{"raisetarget", "on", "raisetarget is not a setting a device can change"},
            {"framerate", "fast", "framerate cannot be fast"}, {"scale", "201", "scale cannot be 201"}};
        for (String[] w : wrong) {
            String said = null;
            try {
                Store.set(app, map("pacing", "off", w[0], w[1]));
            } catch (IllegalArgumentException e) {
                said = e.getMessage();
            }
            same(said, w[2], "refusing " + w[0] + "=" + w[1]);
            same(Store.read(file), map("framerate", "60", "hud", "off"), "the settings after refusing " + w[0]);
        }
        // The rows the provider lists, and the screen reads: the name, what packing wrote, then what is set here.
        List<String> rows = new ArrayList<String>();
        for (String[] r : Store.rows(app)) {
            rows.add(r[0] + "=" + r[1] + "/" + r[2]);
        }
        same(rows, Arrays.asList("label=Test App/about", "app=Test App/about", "engine=unity 2019/about", "framerate=30/packed",
                "hud=on/packed", "raisetarget=on/packed", "framerate=60/device", "hud=off/device"), "the rows");
        // One back to the packed value, then all: with none left there is no file.
        same(Store.unset(app, "hud"), 1, "unset hud");
        same(Store.read(file), map("framerate", "60"), "after unset hud");
        same(Store.unset(app, null), 1, "unset all");
        expect(!file.exists(), "the file stays with nothing set");
    }

    /**
     * A file someone wrote by hand is read as the runtime reads it, and a choice changes its one line: comments, a key of
     * a later version, a value the runtime does not take and yes for on stay as they were.
     */
    private static void testHandWritten() throws Exception {
        Context app = app("hand", "framerate=30\n");
        File file = Store.file(app);
        String mine = "# mine\nHUD = yes\nframerate=abc\naccuracy=exact # for the physics\nfoo=bar\npacing=off\n";
        put(file, mine);
        same(Store.read(file), map("pacing", "off", "hud", "on", "accuracy", "exact"), "what the runtime takes of it");
        List<String> rows = new ArrayList<String>();
        for (String[] r : Store.rows(app)) {
            if (r[2].equals("device")) {
                rows.add(r[0] + "=" + r[1]);
            }
        }
        same(rows, Arrays.asList("hud=on", "framerate=abc", "accuracy=exact", "foo=bar", "pacing=off"), "the rows of it");
        Model m = Model.of(Store.rows(app), new LinkedHashMap<String, String>());
        same(m.value(Words.item("hud")), "on", "yes is on, the switch's On");
        // abc is no rate: the runtime runs the default, and does not look at the packed 30 under it.
        same(m.value(Words.item("framerate")), "auto", "a rate the runtime does not take");
        // A tap on Statistics: one line more, the rest as it was.
        Store.set(app, map("stats", "on"));
        same(get(file), mine + "stats=on\n", "a new setting at the end");
        // Exact to Fast: that line, with its comment.
        Store.set(app, map("accuracy", "fast"));
        same(get(file), mine.replace("accuracy=exact # for the physics", "accuracy=fast # for the physics") + "stats=on\n",
                "a changed value keeps its comment");
        // Two lines of a key: the runtime goes by the last, which takes the value; the other goes.
        put(file, "hud=on\nHud=off\n");
        Store.set(app, map("hud", "on"));
        same(get(file), "hud=on\n", "the key's last line takes the value");
        // Back to the packed values: the lines of settings go, a key the device may not set stays.
        put(file, "# mine\nhud=on\nfoo=bar\n");
        same(Store.unset(app, null), 1, "unset all, beside a key of a later version");
        same(get(file), "# mine\nfoo=bar\n", "the key the bootstrap does not know stays");
    }

    /**
     * The lines a choice does not change keep their bytes: words in another encoding than UTF-8, Windows and old Mac
     * line ends, a last line without one; and a file left with comments of someone's own only stays.
     */
    private static void testBytesKept() throws Exception {
        Context app = app("bytes", null);
        File file = Store.file(app);
        String mine = "# caf\u00e9 note\n\u00ff\u00fe\nhud=on\n";
        putBytes(file, mine);
        Store.set(app, map("hud", "off"));
        same(getBytes(file), mine.replace("hud=on", "hud=off"), "bytes that are not UTF-8 stay as they were");
        putBytes(file, "a=1\r\nhud=on # mine\r\n");
        Store.set(app, map("hud", "off", "stats", "on"));
        same(getBytes(file), "a=1\r\nhud=off # mine\r\nstats=on\r\n", "Windows line ends, and a new line with one");
        putBytes(file, "a=1\rhud=on");
        Store.set(app, map("stats", "on"));
        same(getBytes(file), "a=1\rhud=on\rstats=on\r", "old Mac line ends, and the last line given one before the new");
        putBytes(file, "# only a note of mine\nhud=on\n");
        same(Store.unset(app, "hud"), 1, "the last setting taken out");
        same(getBytes(file), "# only a note of mine\n", "the note stays, and so does the file");
        file.delete();
        Store.set(app, map("hud", "on"));
        Store.unset(app, null);
        expect(!file.exists(), "a file of the bootstrap's own first line alone goes");
        // The facts packing writes, in UTF-8, read back as they were.
        Context named = app("named", "# app: Caf\u00e9 \ud55c\uae00\n# reads: vulkan\n# other: words\nframerate=30\n");
        String name = null, reads = null;
        for (String[] r : Store.rows(named)) {
            if (r[0].equals("app") && r[2].equals("about")) {
                name = r[1];
            }
            if (r[0].equals("reads") && r[2].equals("about")) {
                reads = r[1];
            }
            expect(!r[0].equals("other"), "a comment that is no fact of packing's is no row");
        }
        same(name, "Caf\u00e9 \ud55c\uae00", "an app's name outside ASCII");
        same(reads, "vulkan", "what the runtime reads, for the tool");
    }

    /**
     * A file is read as the runtime reads it (runtime/tests/host/settings_test.cpp has the same files): a carriage
     * return alone ends a line, a NUL or another control byte at the ends of a key or value is trimmed, and nothing past
     * 64 KB is read, which no change is written to.
     */
    private static void testSameReading() throws Exception {
        Context app = app("reading", "# packed\n");
        File file = Store.file(app);
        putBytes(file, "hud=on\rstats=on\r");
        same(Store.read(file), map("hud", "on", "stats", "on"), "carriage returns alone end lines");
        putBytes(file, "hud=on\u0000\n\u0001stats=on\n");
        same(Store.read(file), map("hud", "on", "stats", "on"), "control bytes at the ends of a key and a value");
        StringBuilder x = new StringBuilder();
        for (int i = 0; i < 65524; i++) {
            x.append('x');
        }
        String longer = x + "\nframerate=120\nhud=on\n";
        putBytes(file, longer);
        same(Store.read(file), map("framerate", "1"), "a file past 64 KB is read to its 64th KB");
        List<String> rows = new ArrayList<String>();
        for (String[] r : Store.rows(app)) {
            if (r[2].equals("device")) {
                rows.add(r[0] + "=" + r[1]);
            }
        }
        same(rows, Arrays.asList("framerate=1"), "the rows the tool lists, the same");
        try {
            Store.set(app, map("framerate", "60"));
            expect(false, "a change to a file past 64 KB");
        } catch (IOException e) {
            expect(e.getMessage().contains("64 KB"), "refused: " + e.getMessage());
        }
        same(getBytes(file), longer, "the file as it was");
        putBytes(file, x + "\nframerate=1");
        same(Store.read(file), map("framerate", "1"), "a file of exactly 64 KB is read whole");
        try {
            Store.set(app, map("framerate", "60"));
            expect(false, "a change that would take a file past 64 KB");
        } catch (IOException e) {
            expect(e.getMessage().contains("64 KB"), "refused: " + e.getMessage());
        }
        // Put back works on a file past 64 KB: it keeps the settings the runtime reads of it, less the one put back, and
        // nothing else, so that a change is taken after it; the lines past 64 KB, which it never read, stay out of reach.
        putBytes(file, longer);
        same(Store.unset(app, "framerate"), 1, "a setting put back in a file past 64 KB");
        expect(!file.exists(), "a file past 64 KB with no setting left stays");
        Store.set(app, map("framerate", "60"));
        same(Store.read(file), map("framerate", "60"), "a change after it");
        putBytes(file, "stats=on\nhud=on\n" + x + "xxxxxx\nhud=off\n");
        same(Store.unset(app, "hud"), 1, "one of two settings put back in a file past 64 KB");
        same(getBytes(file), "stats=on\n", "the other, alone");
        Store.set(app, map("hud", "off"));
        same(getBytes(file), "stats=on\nhud=off\n", "a change after it");
        putBytes(file, "hud=on\n" + x + "\nstats=on\n");
        same(Store.unset(app, null), 1, "all put back in a file past 64 KB");
        expect(!file.exists(), "a file past 64 KB with all put back stays");
    }

    /**
     * Values in capitals, written by hand or set as a property, are read as the runtime takes them since it lowers
     * every value: Exact is exact, OFF is off, Low is low, NIS is nis; the panel and the rows the tool lists agree.
     */
    private static void testAnyCase() throws Exception {
        Context app = app("case", "upscale=NIS\n");
        File file = Store.file(app);
        put(file, "accuracy=Exact\nframerate=OFF\nlatency=Low\nhud=Yes\n");
        same(Store.read(file), map("framerate", "off", "latency", "low", "hud", "on", "accuracy", "exact"), "what the runtime takes");
        List<String> rows = new ArrayList<String>();
        for (String[] r : Store.rows(app)) {
            if (!r[2].equals("about")) {
                rows.add(r[0] + "=" + r[1] + " " + r[2]);
            }
        }
        same(rows, Arrays.asList("upscale=nis packed", "accuracy=exact device", "framerate=off device", "latency=low device", "hud=on device"),
                "the rows the tool lists");
        Map<String, String> props = new LinkedHashMap<String, String>();
        props.put("antialias", "SMAA");
        Model m = Model.of(Store.rows(app), props);
        same(m.value(Words.item("accuracy")), "exact", "the panel's CPU accuracy");
        same(m.value(Words.item("framerate")), "0", "the panel's frame rate: off, which it holds as 0, the app's own pace");
        same(m.value(Words.item("antialias")), "smaa", "a property in capitals");
        same(Store.taken("scale", "  Auto "), "auto", "a value trimmed and lowered");
        same(Store.lower("CAF\u00c9"), "caf\u00c9", "only the letters A to Z");
    }

    /**
     * What waits for the app's next start goes by what the runtime read at this process's start, which it writes down,
     * not by what was set when the process began: the computer may have changed a setting between the two.
     */
    private static void testStarted() throws Exception {
        Context app = app("started", "framerate=30\n");
        File file = Store.startedFile(app);
        same(file, new File(new File(app.getFilesDir(), "arm32on64"), "started"), "the runtime's file");
        same(Store.started(file), null, "nothing written yet");
        put(file, "4273\nframerate=30\nhud=on\n");
        long written = file.lastModified();
        Store.Started s = Store.started(file);
        same(s.values, map("framerate", "30", "hud", "on"), "what the runtime read");
        same(s.pid, 4273, "in which process");
        expect(s.of(4273, written), "of the process that started as it wrote it");
        expect(s.of(4273, written + 900), "a second's leeway, as the clocks differ");
        expect(!s.of(4274, 0), "not of another process");
        expect(!s.of(4273, written + 60000), "not of a process that started later with the same id");
        put(file, "not a pid\nhud=on\n");
        same(Store.started(file), null, "a file the runtime did not write");
        put(file, "4273\nframerate=30\nhud=on\n");
        // Set on the computer before the game started in that process: the game runs with it, so nothing waits.
        Store.set(app, map("hud", "on"));
        Model now = Model.of(Store.rows(app), new LinkedHashMap<String, String>());
        Model ran = Model.ran(Store.started(file).values);
        same(now.differences(ran), 0, "a value the game read already");
        // Then turned off here: that waits, and is counted.
        Store.set(app, map("hud", "off", "framerate", "60"));
        now = Model.of(Store.rows(app), new LinkedHashMap<String, String>());
        same(now.differences(ran), 2, "two changes since the game read its settings");
        expect(now.differs(Words.item("hud"), ran), "the HUD turned off waits");
    }

    /**
     * A value the runtime does not take, set as a property or written in a file by hand, is shown as the default it runs
     * with, not as written: it still hides the sources below it, as the runtime reads no further. A whole number past
     * an end of a percentage runs as that end.
     */
    private static void testNotTaken() {
        List<String[]> rows = new ArrayList<String[]>();
        rows.add(new String[] {"scale", "80", "device"});
        rows.add(new String[] {"hud", "on", "device"});
        rows.add(new String[] {"accuracy", "exact", "packed"});
        rows.add(new String[] {"accuracy", "exactly", "device"});
        String[] scale = Words.item("scale"), hud = Words.item("hud"), accuracy = Words.item("accuracy");
        Model m = Model.of(rows, map("scale", "99999999999999999999zz", "hud", "maybe"));
        same(m.value(scale), Model.def(scale), "a property that is no number, over 80 set on the device");
        same(m.source("scale"), Model.PROPERTY, "what holds the scale at its default");
        same(Model.words(scale, m.value(scale), false), "100 %", "the words for it");
        same(m.words(m.tiles().get(2), false), "As the app draws", "the picture tile");
        same(m.value(hud), "off", "a property that is neither on nor off, over on set on the device");
        same(m.kept("hud"), "on", "what the app keeps under that property");
        same(m.value(accuracy), "fast", "a word set on the device that is no accuracy, over exact packed");
        same(m.kept("accuracy"), "", "nor is it what the app keeps");
        // Numbers past the ends, and written as strtol reads them.
        String[][] numbers = {{"250", "200"}, {"10", "50"}, {"-3", "50"}, {"+80", "80"}, {"0080", "80"},
            {"99999999999999999999", "200"}, {"8 0", "100"}, {"80%", "100"}, {"auto", "auto"}};
        for (String[] n : numbers) {
            same(Model.of(new ArrayList<String[]>(), map("scale", n[0])).value(scale), n[1], "scale=" + n[0]);
        }
        same(Model.of(new ArrayList<String[]>(), map("sharpness", "101")).value(Words.item("sharpness")), "100", "sharpness=101");
        same(Model.of(new ArrayList<String[]>(), map("framerate", "60fps")).value(Words.item("framerate")), "auto", "framerate=60fps");
        // What the runtime wrote down as it started holds the same value: nothing waits for the next start.
        Model ran = Model.ran(map("scale", "99999999999999999999zz", "hud", "maybe", "accuracy", "exactly"));
        same(m.differences(ran), 0, "the same values, as the runtime read them");
    }

    // ---- what the screen offers, and how it says it

    /** The settings, in the interface's order and grouping, with Unity's only for a Unity game. */
    private static void testTiles() {
        List<String> names = new ArrayList<String>();
        Model plain = new Model();
        plain.reads = "vulkan";
        for (Model.Tile t : plain.tiles()) {
            names.add(t.name(false) + "(" + t.parts.size() + ")");
        }
        same(names, Arrays.asList("Frame rate(1)", "Frame pacing(2)", "Picture(7)", "CPU accuracy(2)", "Performance HUD(1)",
                "Statistics(1)", "Trace log(1)", "Vulkan(1)"), "the tiles of an app of no known engine");
        // A runtime without the Vulkan bridge: no Vulkan tile.
        plain.reads = "";
        same(plain.tiles().get(plain.tiles().size() - 1).name(false), "Trace log", "no Vulkan tile where the runtime does not read it");
        Model unity = new Model();
        unity.engine = "unity 2021.3";
        same(unity.tiles().get(2).name(false), "Unity frame rate", "the third tile of a Unity game");
        // Packed before the engine was kept: a Unity rate set says it is one.
        Model old = new Model();
        old.packed.put("unityfps", "120");
        same(old.tiles().get(2).name(false), "Unity frame rate", "the third tile with unityfps set and no engine");
        old.packed.put("unityfps", "off");
        same(old.tiles().get(2).name(false), "Picture", "the third tile with unityfps off and no engine");
        // Every setting a device can change is offered, and nothing else.
        Set<String> keys = new HashSet<String>();
        for (String[] i : Words.ITEMS) {
            keys.add(i[0]);
            expect(Store.pattern(i[0]) != null, i[0] + " is offered but not stored");
            expect(Words.item(i[0]) == i, "Words.item(" + i[0] + ")");
            for (String[] c : Model.choices(i)) {
                expect(c[0].matches(Store.pattern(i[0])), i[0] + " offers " + c[0] + ", which it cannot store");
                expect(!c[1].isEmpty() && !c[2].isEmpty(), i[0] + "'s choice " + c[0] + " has no words");
            }
            expect(Model.def(i).matches(Store.pattern(i[0])), i[0] + "'s default cannot be stored");
            for (int at = 4; at < Words.CHOICES; at += 2) {
                // A name and what it does in both languages; "more" may be empty, but then in both.
                expect(i[at].isEmpty() == i[at + 1].isEmpty() && (at > 7 || !i[at].isEmpty()), i[0] + " lacks words at " + at);
            }
        }
        for (String[] s : Store.SETTINGS) {
            expect(keys.contains(s[0]), s[0] + " is stored but not offered");
        }
    }

    /**
     * Whether the app is given Vulkan, as the runtime decides it (runtime/src/app.cpp): with vulkan on, or at auto where
     * packing wrote why the app needs it; and which settings say that they work on OpenGL ES alone then.
     */
    private static void testVulkan() {
        List<String[]> rows = new ArrayList<String[]>();
        rows.add(new String[] {"label", "Test App", "about"});
        rows.add(new String[] {"reads", "vulkan", "about"});
        Model plain = Model.of(rows, new java.util.HashMap<String, String>());
        same(plain.reads, "vulkan", "what the runtime reads, from packing");
        expect(!plain.vulkanOffered(), "no Vulkan for an app that does not need it, at auto");
        rows.add(new String[] {"vulkan", "libgame.so links libvulkan.so", "about"});
        Model needs = Model.of(rows, new java.util.HashMap<String, String>());
        same(needs.vulkan, "libgame.so links libvulkan.so", "why it needs Vulkan, from packing");
        expect(needs.vulkanOffered(), "Vulkan for an app that needs it, at auto");
        needs.device.put("vulkan", "off");
        expect(!needs.vulkanOffered(), "none with vulkan off, even where it needs it");
        plain.packed.put("vulkan", "ON");
        expect(plain.vulkanOffered(), "Vulkan for every app with vulkan on, in any case");
        plain.reads = "";
        expect(!plain.vulkanOffered(), "and none where the runtime has no Vulkan to give");
        expect(plain.copy().reads.isEmpty() && needs.copy().reads.equals("vulkan"), "what it reads, copied");
        expect(Model.openGLOnly("hud") && Model.openGLOnly("scale") && Model.openGLOnly("picture") && Model.openGLOnly("pacing"),
                "the HUD, the picture and pacing work on OpenGL ES alone");
        expect(!Model.openGLOnly("unityfps") && !Model.openGLOnly("vulkan") && !Model.openGLOnly("cpu"), "and not the others");
    }

    /** Values as the interface says them, and where they come from. */
    private static void testWords() {
        List<String[]> rows = new ArrayList<String[]>();
        rows.add(new String[] {"label", "Test App", "about"});
        rows.add(new String[] {"framerate", "45", "packed"});
        rows.add(new String[] {"pacing", "off", "packed"});
        rows.add(new String[] {"latency", "low", "packed"});
        rows.add(new String[] {"scale", "67", "device"});
        rows.add(new String[] {"accuracy", "EXACT", "device"});
        rows.add(new String[] {"raisetarget", "on", "packed"});
        Model m = Model.of(rows, map("hud", "on"));
        same(m.label, "Test App", "the label");
        String[] rate = Words.item("framerate"), scale = Words.item("scale"), hud = Words.item("hud");
        same(m.value(rate), "45", "a rate the screen does not offer");
        same(Model.words(rate, "45", false), "45 fps", "its words");
        same(Model.words(rate, "off", false), "As the app sets", "off for the frame rate");
        same(Model.words(Words.item("sharpness"), "33", true), "33 %", "a percentage in Korean");
        same(Model.words(rate, "", true), "자동", "the default in Korean");
        // It goes into the list after the last smaller number, past the words for 0.
        List<String> list = new ArrayList<String>();
        for (String[] c : Model.having(rate, "45", false)) {
            list.add(c[0]);
        }
        same(list, Arrays.asList("auto", "30", "45", "60", "90", "120", "0"), "the rates with 45");
        list.clear();
        for (String[] c : Model.having(rate, "240", false)) {
            list.add(c[0]);
        }
        same(list, Arrays.asList("auto", "30", "60", "90", "120", "240", "0"), "the rates with 240");
        same(Model.having(scale, "67", false).size(), Model.choices(scale).size(), "an offered value adds nothing");
        // Where each comes from: a property over all, then the device, then packing.
        same(m.source("hud"), Model.PROPERTY, "hud's source");
        same(m.source("scale"), Model.DEVICE, "scale's source");
        same(m.source("framerate"), Model.PACKED, "framerate's source");
        same(m.source("sharpness"), "", "sharpness's source");
        same(m.source("raisetarget"), "", "a packing-only setting");
        same(m.value(Words.item("accuracy")), "exact", "a value in capitals");
        // The tiles' words: pacing off hides the latency, and the picture names what differs.
        same(m.words(m.tiles().get(1), false), "Off", "the pacing tile with pacing off, which leaves latency out");
        same(m.words(m.tiles().get(2), false), "67 %", "the picture tile");
        same(m.words(m.tiles().get(2), true), "67 %", "the picture tile in Korean");
        same(new Model().words(new Model().tiles().get(2), false), "As the app draws", "the picture tile at the defaults");
        same(new Model().words(new Model().tiles().get(1), false), "On", "the pacing tile at the defaults");
        Model low = new Model();
        low.device.put("latency", "low");
        low.device.put("saturation", "0");
        low.device.put("antialias", "smaa");
        same(low.words(low.tiles().get(1), false), "On, low latency", "the pacing tile with low latency");
        same(low.words(low.tiles().get(2), false), "SMAA, Saturation 0 %", "the picture tile with two");
        same(low.words(low.tiles().get(2), true), "SMAA, 채도 0 %", "the same in Korean");
        // What waits for the next start: the values that differ from those the app started with.
        Model start = m.copy();
        same(m.differences(start), 0, "nothing changed yet");
        m.device.put("scale", "100");
        m.device.put("hud", "off");
        expect(m.differs(scale, start), "scale differs");
        expect(!m.differs(hud, start), "hud, under its property, differs");
        same(m.differences(start), 1, "one change waits");
        // The same value said another way is none.
        Model zero = new Model();
        Model off = new Model();
        zero.device.put("framerate", "0");
        off.device.put("framerate", "off");
        same(zero.differences(off), 0, "off and 0 for the frame rate");
    }

    /** The phone's language picks the words: Korean for Korean, English for every other. */
    private static void testLanguage() throws Exception {
        Context app = app("language", null);
        app.resources.configuration.locales = new LocaleList(Locale.KOREA, Locale.US);
        expect(Words.korean(app), "a Korean phone");
        app.resources.configuration.locales = new LocaleList(Locale.JAPAN, Locale.KOREA);
        expect(!Words.korean(app), "a Japanese phone that knows Korean second");
        app.resources.configuration.locales = new LocaleList(new Locale("ko"));
        expect(Words.korean(app), "Korean of no country");
        same(Words.text("title", true), "arm32on64 설정", "the title in Korean");
        same(Words.text("title", false), "arm32on64 settings", "the title in English");
        for (String[] t : Words.TEXT) {
            expect(t.length == 3 && !t[1].isEmpty() && !t[2].isEmpty(), t[0] + " lacks words");
            // A value goes into the same place in both.
            expect(t[1].contains("%") == t[2].contains("%"), t[0] + " takes a value in one language only");
        }
        for (String[] g : Words.GROUPS) {
            expect(g.length == 7 && !g[1].isEmpty() && !g[2].isEmpty() && !g[3].isEmpty() && !g[4].isEmpty(), g[0] + " lacks words");
        }
    }

    // ---- the shortcut

    /**
     * The shortcut is added where the long-press menu shows it after the app's own, changed when it says other words or
     * has slipped ahead of one of the app's, and gone without the runtime or once the app's own fill the menu.
     */
    private static void testShortcut() {
        String t = "arm32on64 settings";
        same(Shortcut.plan(true, false, "", 0, false, t, 0, 15), Shortcut.ADD, "a new app");
        same(Shortcut.plan(true, false, "", 0, false, t, 3, 15), Shortcut.ADD, "three of its own: the menu's fourth place");
        same(Shortcut.plan(true, false, "", 0, false, t, 4, 15), Shortcut.FULL, "four of its own fill the menu");
        same(Shortcut.plan(true, false, "", 0, false, t, 2, 3), Shortcut.FULL, "the last place Android allows stays theirs");
        same(Shortcut.plan(true, true, t, Shortcut.REVISION, true, t, 2, 15), Shortcut.NONE, "there already, after two");
        same(Shortcut.plan(true, true, t, Shortcut.REVISION, false, t, 2, 15), Shortcut.UPDATE, "ahead of one the app added since");
        same(Shortcut.plan(true, true, t, Shortcut.REVISION, true, t, 4, 15), Shortcut.REMOVE, "there, and the app's own grew to four");
        same(Shortcut.plan(true, true, t, Shortcut.REVISION, true, "arm32on64 설정", 2, 15), Shortcut.UPDATE, "another language");
        same(Shortcut.plan(true, true, t, Shortcut.REVISION - 1, true, t, 2, 15), Shortcut.UPDATE, "an older one");
        same(Shortcut.plan(false, true, t, Shortcut.REVISION, true, t, 0, 15), Shortcut.REMOVE, "Android runs the 32-bit code");
        same(Shortcut.plan(false, false, "", 0, false, t, 0, 15), Shortcut.NONE, "nothing to take away");
        expect(Shortcut.RANK > 15, "a rank above any of the app's own");
    }

    // ---- colors

    /** Every word reads on what it stands on: 4.5 to 1 at the least, on the glass over the darkest and the lightest app. */
    private static void testColors() {
        for (boolean dark : new boolean[] {false, true}) {
            Look l = Look.of(dark);
            String mode = dark ? "dark" : "light";
            int[] words = {l.ink, l.muted, l.brand, l.warn};
            String[] names = {"ink", "muted", "brand", "warn"};
            for (int i = 0; i < words.length; i++) {
                for (int under : new int[] {l.surface, l.sunken}) {
                    double c = Look.contrast(words[i], under);
                    expect(c >= 4.5, mode + " " + names[i] + " on " + Integer.toHexString(under) + ": " + c);
                }
            }
            // A switch's chosen side stands out from the track as a control's state must, 3 to 1, flat as on Android 7
            // and 8, which draw no shadows; its words read on it.
            double side = Look.contrast(l.thumb, l.sunken);
            expect(side >= 3, mode + " thumb on the track: " + side);
            double on = Look.contrast(l.onThumb, l.thumb);
            expect(on >= 4.5, mode + " words on the thumb: " + on);
            // The glass over any app, made darker by the dim behind the panel; the blur only evens it out.
            for (boolean blurred : new boolean[] {false, true}) {
                for (int app : new int[] {0xFF000000, 0xFFFFFFFF}) {
                    int behind = Look.over(Look.alpha(0xFF000000, l.dim), app);
                    int glass = Look.over(l.glassFill(blurred), behind);
                    for (int w : new int[] {l.ink, l.onGlass}) {
                        double c = Look.contrast(w, glass);
                        expect(c >= 4.5, mode + " words on the glass over " + Integer.toHexString(app) + (blurred ? ", blurred" : "") + ": " + c);
                    }
                    // The bar that shows more rows follow: a sign a person needs to see, 3 to 1.
                    double bar = Look.contrast(l.bar, glass);
                    expect(bar >= 3, mode + " the bar on the glass over " + Integer.toHexString(app) + (blurred ? ", blurred" : "") + ": " + bar);
                }
            }
            // The glass, with and without the blur, keeps the app in sight: neither clear nor opaque.
            expect(l.glassBlurred < l.glassPlain && l.glassPlain < 1 && l.glassBlurred >= 0.5f, mode + " glass");
        }
        expect(Math.abs(Look.contrast(0xFF000000, 0xFFFFFFFF) - 21) < 1e-9, "black on white");
        same(Look.over(0x80FFFFFF, 0xFF000000), 0xFF808080, "half white over black");
    }

    public static void main(String[] args) throws Exception {
        base = new File(args[0]);
        testStore();
        testHandWritten();
        testAnyCase();
        testBytesKept();
        testSameReading();
        testStarted();
        testNotTaken();
        testTiles();
        testVulkan();
        testWords();
        testLanguage();
        testShortcut();
        testColors();
        System.out.println("SettingsTest: " + checks + " checks passed");
    }
}
