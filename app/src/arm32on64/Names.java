package arm32on64;

import java.util.Locale;

/**
 * File names: what kind of file a name is, and a name made safe to keep in the app's cache. A document's name comes from
 * whoever made it, and could hold a slash, or nothing at all.
 */
final class Names {
    private Names() {
    }

    /** "apk" for an APK, "bundle" for a bundle of APKs (.apks, .xapk, .apkm), "obb" for an expansion file, else "". */
    static String kind(String name) {
        String n = name.toLowerCase(Locale.ROOT);
        if (n.endsWith(".apk")) {
            return "apk";
        }
        if (n.endsWith(".apks") || n.endsWith(".xapk") || n.endsWith(".apkm")) {
            return "bundle";
        }
        if (n.endsWith(".obb")) {
            return "obb";
        }
        return "";
    }

    /**
     * A name for a file in the app's own folder: the document's last part, its letters, digits and . - _ and spaces kept,
     * anything else (a slash, a control character) made a _, never "." or ".." or empty, and at most 120 characters with
     * its ending kept. An expansion file keeps its name as it is, which is how its app finds it.
     */
    static String file(String name) {
        String n = name == null ? "" : name;
        int slash = Math.max(n.lastIndexOf('/'), n.lastIndexOf('\\'));
        n = n.substring(slash + 1);
        StringBuilder out = new StringBuilder();
        for (int i = 0; i < n.length(); i++) {
            char c = n.charAt(i);
            out.append(Character.isLetterOrDigit(c) || c == '.' || c == '-' || c == '_' || c == ' ' ? c : '_');
        }
        String s = out.toString().trim();
        // Dots alone would name a folder.
        if (s.replace(".", "").isEmpty()) {
            s = "app" + s + ".apk";
        }
        if (s.length() > 120) {
            int dot = s.lastIndexOf('.');
            String end = dot > 0 && s.length() - dot <= 6 ? s.substring(dot) : "";
            s = s.substring(0, 120 - end.length()) + end;
        }
        return s;
    }

    /** The name the packed file gets in the folder a person saves it to: the app's name and -arm32on64. */
    static String packed(String label, String pkg, boolean bundle) {
        String base = label == null || label.trim().isEmpty() ? pkg : label.trim();
        return file(base + "-arm32on64" + (bundle ? ".apks" : ".apk"));
    }

    /** Whether a name is one a store gives an expansion file of the package: main or patch, a version, the package. */
    static boolean storeObb(String name, String pkg) {
        String[] parts = {"main.", "patch."};
        for (String p : parts) {
            if (name.startsWith(p) && name.endsWith("." + pkg + ".obb")) {
                String code = name.substring(p.length(), name.length() - pkg.length() - ".obb".length() - 1);
                return code.matches("[0-9]+");
            }
        }
        return false;
    }
}
