package arm32on64;

import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;

/**
 * An app's settings as the screen on the phone shows them, with the rules of the interface on the computer
 * (internal/tui/settings.go and app.go): which ones it offers, which value each has and where that comes from, and how
 * a value, and a tile that stands for several, is said. It reads nothing itself, so a test can give it any values.
 */
final class Model {
    /** Where a value comes from, in the words of the command line's list --json. */
    static final String PACKED = "packed", DEVICE = "device", PROPERTY = "property";

    /** The settings packing baked in, set on the device, and the system properties that go over both, by key. */
    final Map<String, String> packed = new LinkedHashMap<String, String>();
    final Map<String, String> device = new LinkedHashMap<String, String>();
    final Map<String, String> properties = new LinkedHashMap<String, String>();
    /** The app's name, and its engine as packing found it ("" when it was not kept). */
    String label = "";
    String engine = "";
    /** Why the app's 32-bit code needs Vulkan, as packing found it: "" when it does not, or packing did not say. */
    String vulkan = "";
    /**
     * The settings that the app's runtime reads and its version does not tell, between spaces, as packing wrote them:
     * vulkan where the runtime has the Vulkan bridge.
     */
    String reads = "";

    /** The settings from the provider's rows (Store.rows) and the properties (Store.properties). */
    static Model of(List<String[]> rows, Map<String, String> properties) {
        Model m = new Model();
        for (String[] r : rows) {
            if ("about".equals(r[2]) && "label".equals(r[0])) {
                m.label = r[1];
            } else if ("about".equals(r[2]) && "engine".equals(r[0])) {
                m.engine = r[1];
            } else if ("about".equals(r[2]) && "vulkan".equals(r[0])) {
                m.vulkan = r[1];
            } else if ("about".equals(r[2]) && "reads".equals(r[0])) {
                m.reads = r[1];
            } else if (PACKED.equals(r[2])) {
                m.packed.put(r[0], low(Store.taken(r[0], r[1])));
            } else if (DEVICE.equals(r[2])) {
                m.device.put(r[0], low(Store.taken(r[0], r[1])));
            }
        }
        for (Map.Entry<String, String> p : properties.entrySet()) {
            // A property says yes for on as well.
            m.properties.put(p.getKey(), low(Store.taken(p.getKey(), p.getValue())));
        }
        return m;
    }

    /** What the runtime read at the app's start (Store.started), as the settings to tell a change since from. */
    static Model ran(Map<String, String> values) {
        Model m = new Model();
        for (Map.Entry<String, String> e : values.entrySet()) {
            // One layer is enough: these are the values that won.
            m.device.put(e.getKey(), low(Store.taken(e.getKey(), e.getValue())));
        }
        return m;
    }

    /** A copy, for what the app started with beside what is set now. */
    Model copy() {
        Model m = new Model();
        m.packed.putAll(packed);
        m.device.putAll(device);
        m.properties.putAll(properties);
        m.label = label;
        m.engine = engine;
        m.vulkan = vulkan;
        m.reads = reads;
        return m;
    }

    /**
     * Whether the runtime gives the app's 32-bit code its Vulkan library (runtime/src/app.cpp): with vulkan on, or at
     * auto, its default, where packing found that the app cannot start without it.
     */
    boolean vulkanOffered() {
        // A runtime without the Vulkan bridge has none to give, whatever the setting says.
        if (!readsVulkan()) {
            return false;
        }
        String v = effective("vulkan");
        return v.equals("on") || !v.equals("off") && !vulkan.isEmpty();
    }

    /** The settings that only work while the app draws with OpenGL ES: those the runtime does at its frames there. */
    static final java.util.Set<String> OPENGL_ONLY = new java.util.HashSet<String>(java.util.Arrays.asList(
            "framerate", "pacing", "latency", "scale", "upscale", "sharpness", "antialias", "brightness", "contrast", "saturation", "hud"));

    /** Whether a setting, or every setting of a group's tile ("pacing", "picture"), only works with OpenGL ES. */
    static boolean openGLOnly(String key) {
        return OPENGL_ONLY.contains(key) || key.equals("picture");
    }

    /** A value as the interface compares it: in lower case, without spaces around it. */
    private static String low(String v) {
        return v == null ? "" : Store.lower(v.trim());
    }

    /** Whether the runtime reads a setting: only those, as a packing-only key in the packed file changes nothing. */
    private static boolean runtime(String key) {
        return Store.pattern(key) != null;
    }

    /**
     * What the runtime runs with: a property, else the value set on the device, else the packed one, as Store.runs takes
     * it; "" for the default, also where the first of them with a value has one the runtime does not take.
     */
    String effective(String key) {
        if (!runtime(key)) {
            return "";
        }
        // The runtime's own order: the last of these with a value wins.
        for (Map<String, String> layer : order()) {
            String v = layer.get(key);
            if (v != null && !v.isEmpty()) {
                // That one, and no other: a value the runtime cannot use is the default, whatever the layers below say.
                return Store.runs(key, v);
            }
        }
        return "";
    }

    /** Where effective's value comes from: PROPERTY, DEVICE, PACKED, or "" for the default. */
    String source(String key) {
        if (!runtime(key)) {
            return "";
        }
        List<Map<String, String>> layers = order();
        String[] names = {PROPERTY, DEVICE, PACKED};
        for (int i = 0; i < layers.size(); i++) {
            String v = layers.get(i).get(key);
            if (v != null && !v.isEmpty()) {
                return names[i];
            }
        }
        return "";
    }

    /** The layers from the one that wins to the one that loses. */
    private List<Map<String, String>> order() {
        List<Map<String, String>> out = new ArrayList<Map<String, String>>();
        out.add(properties);
        out.add(device);
        out.add(packed);
        return out;
    }

    /**
     * What the app keeps for a setting, whatever a property says: set on the device, else packed, as Store.runs takes it;
     * "" for the default.
     */
    String kept(String key) {
        String v = device.get(key);
        if (v != null && !v.isEmpty()) {
            // As effective: the value set on the device hides the packed one, also where the runtime cannot use it.
            return Store.runs(key, v);
        }
        v = packed.get(key);
        return v == null ? "" : Store.runs(key, v);
    }

    /** A setting's default. */
    static String def(String[] item) {
        return item[3];
    }

    /** A value as one of the offered ones where it means the same ("off" is "0" for the frame rate), else as it is. */
    static String same(String[] item, String v) {
        for (String[] s : Words.SAME) {
            if (s[0].equals(item[0]) && s[1].equals(v)) {
                return s[2];
            }
        }
        return v;
    }

    /** A setting's value as the screen goes by it: effective, or the default where there is none. */
    String value(String[] item) {
        return orDefault(item, effective(item[0]));
    }

    /** A value, or the setting's default for "", as an offered one where it means the same. */
    static String orDefault(String[] item, String v) {
        return same(item, v.isEmpty() ? def(item) : v);
    }

    /** Whether a setting is of a kind: "unity", "rate" or "percent". */
    static boolean is(String[] item, String kind) {
        for (String k : item[2].split(" ")) {
            if (k.equals(kind)) {
                return true;
            }
        }
        return false;
    }

    /** The choices of a setting: value, English, Korean. */
    static List<String[]> choices(String[] item) {
        List<String[]> out = new ArrayList<String[]>();
        for (int i = Words.CHOICES; i + 2 < item.length; i += 3) {
            out.add(new String[] {item[i], item[i + 1], item[i + 2]});
        }
        return out;
    }

    /** How the screen says a value: the choice's words, or for one it does not offer the value with its unit. */
    static String words(String[] item, String v, boolean korean) {
        v = orDefault(item, v);
        for (String[] c : choices(item)) {
            if (c[0].equals(v)) {
                return korean ? c[2] : c[1];
            }
        }
        // A rate is a number of frames a second, any other number a percentage.
        if (!v.isEmpty() && v.matches("[0-9]+")) {
            if (is(item, "rate")) {
                return v + " fps";
            }
            if (is(item, "percent")) {
                return v + " %";
            }
        }
        // One set from outside may hold anything.
        return v;
    }

    /**
     * The choices with a value among them that the screen does not offer, such as a rate the command line set, so that
     * the list shows it: a number after the last smaller one, anything else last.
     */
    static List<String[]> having(String[] item, String v, boolean korean) {
        List<String[]> out = choices(item);
        for (String[] c : out) {
            if (c[0].equals(v)) {
                return out;
            }
        }
        int at = out.size();
        if (v.matches("[0-9]+")) {
            long n = Long.parseLong(v);
            at = 0;
            // The rate's 0 is a word ("As the app sets"), not a number to go by.
            String zero = words(item, "0", korean);
            for (int i = 0; i < out.size(); i++) {
                String[] c = out.get(i);
                boolean number = c[0].matches("[0-9]+");
                if (!number && i == at || number && Long.parseLong(c[0]) < n && !(korean ? c[2] : c[1]).equals(zero)) {
                    at = i + 1;
                }
            }
        }
        String said = words(item, v, korean);
        out.add(at, new String[] {v, said, said});
        return out;
    }

    /** Whether the app's runtime reads vulkan, as packing says of one with the Vulkan bridge. */
    boolean readsVulkan() {
        for (String k : reads.split(" ")) {
            if (k.equals("vulkan")) {
                return true;
            }
        }
        return false;
    }

    /**
     * The settings offered for the app: the Unity one only for a Unity game, or one packed before its engine was kept where
     * it is set; vulkan only where the runtime reads it.
     */
    List<String[]> shown() {
        String e = engine;
        String unity = effective("unityfps");
        if (e.isEmpty() && !unity.isEmpty() && !unity.equals("off")) {
            e = "unity";
        }
        List<String[]> out = new ArrayList<String[]>();
        for (String[] i : Words.ITEMS) {
            if (is(i, "unity") && !e.startsWith("unity") || i[0].equals("vulkan") && !readsVulkan()) {
                continue;
            }
            out.add(i);
        }
        return out;
    }

    /**
     * The tiles: a setting each, or a group's settings behind one at the place of the first of them. A tile is its
     * settings, and its group's row of Words.GROUPS (null for one of its own).
     */
    List<Tile> tiles() {
        List<Tile> out = new ArrayList<Tile>();
        for (String[] i : shown()) {
            Tile at = null;
            for (Tile t : out) {
                if (t.group != null && t.group[0].equals(i[1])) {
                    at = t;
                }
            }
            if (i[1].isEmpty()) {
                out.add(new Tile(null, i));
            } else if (at == null) {
                out.add(new Tile(Words.group(i[1]), i));
            } else {
                at.parts.add(i);
            }
        }
        return out;
    }

    /** One tile: a setting, or a group of them. */
    static final class Tile {
        /** The group's row of Words.GROUPS, or null for a setting of its own. */
        final String[] group;
        /** Its settings: one, or the group's. */
        final List<String[]> parts = new ArrayList<String[]>();

        Tile(String[] group, String[] first) {
            this.group = group;
            parts.add(first);
        }

        /** Its name. */
        String name(boolean korean) {
            if (group != null) {
                return korean ? group[2] : group[1];
            }
            return korean ? parts.get(0)[5] : parts.get(0)[4];
        }
    }

    /** What a tile says of its settings: the value, or of several those that are not the default. */
    String words(Tile t, boolean korean) {
        if (t.group == null) {
            return words(t.parts.get(0), value(t.parts.get(0)), korean);
        }
        List<String> out = new ArrayList<String>();
        List<String[]> parts = t.parts;
        String plain = korean ? t.group[6] : t.group[5];
        if (plain.isEmpty()) {
            // A group that says its first setting's value always.
            out.add(words(parts.get(0), value(parts.get(0)), korean));
            parts = parts.subList(1, parts.size());
        }
        for (String[] p : parts) {
            // It is a part of the pacing, and does nothing without it.
            if (p[0].equals("latency") && effective("pacing").equals("off")) {
                continue;
            }
            String b = brief(p, value(p), korean);
            if (!b.isEmpty()) {
                out.add(b);
            }
        }
        if (out.isEmpty()) {
            return plain;
        }
        StringBuilder s = new StringBuilder();
        for (String w : out) {
            s.append(s.length() == 0 ? "" : ", ").append(w);
        }
        return s.toString();
    }

    /** A value that is not the default in few words, "" for the default: the interface's brief() for the parts of groups. */
    static String brief(String[] item, String v, boolean korean) {
        if (v.equals(def(item))) {
            return "";
        }
        String k = item[0];
        if (k.equals("pacing")) {
            return Words.text("nopacing", korean);
        }
        if (k.equals("latency")) {
            return v.equals("low") ? Words.text("lowlatency", korean) : korean ? "지연 시간 " + v : v + " latency";
        }
        // The interface's word for translations not kept, as on its CPU tile.
        if (k.equals("codecache")) {
            return Words.text("nocache", korean);
        }
        if (k.equals("framerate") || k.equals("scale") || k.equals("upscale") || k.equals("antialias")) {
            return words(item, v, korean);
        }
        return (korean ? item[5] : item[4]) + " " + words(item, v, korean);
    }

    /** Whether a setting has another value in this model than in other: what waits for the app's next start. */
    boolean differs(String[] item, Model other) {
        return !value(item).equals(other.value(item));
    }

    /** How many of the offered settings differ from other's. */
    int differences(Model other) {
        int n = 0;
        for (String[] i : shown()) {
            if (differs(i, other)) {
                n++;
            }
        }
        return n;
    }
}
