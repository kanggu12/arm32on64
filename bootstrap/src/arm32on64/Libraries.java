package arm32on64;

import java.io.File;
import java.util.ArrayList;
import java.util.List;
import java.util.Map;
import java.util.TreeMap;

/**
 * The app's libraries of 32-bit ARM code: how many there are, for the line the bootstrap logs at every start. Each
 * library of the app in its library folder is a stand-in that starts the runtime and runs the 32-bit library in it.
 * Nothing here needs a phone, so that a test runs it on a computer.
 */
final class Libraries {
    /** The runtime's library in the library folder (internal/apk, RuntimeLib). */
    static final String RUNTIME = "libarm32.so";
    /** What packing puts before the name of each 32-bit library of the app in the library folder (internal/pack). */
    static final String GUEST = "libarm32g-";

    private Libraries() {
    }

    /** What the library folder holds: whether the runtime is there, and the app's 32-bit libraries by name, with their sizes. */
    static final class Folder {
        boolean runtime;
        final Map<String, Long> app = new TreeMap<String, Long>();

        /** Reads a library folder where the runtime runs the app; empty for none. */
        static Folder of(File dir) {
            Folder libraries = new Folder();
            String[] names = dir == null ? null : dir.list();
            if (names == null) {
                return libraries;
            }
            for (String name : names) {
                if (name.equals(RUNTIME)) {
                    libraries.runtime = true;
                } else if (name.startsWith(GUEST)) {
                    // By the name the app knows it by, which is the stand-in's beside it.
                    libraries.app.put(name.substring(GUEST.length()), new File(dir, name).length());
                }
            }
            return libraries;
        }
    }

    /** How many libraries a folder has where Android runs the app's 32-bit code itself: its own, all that end in .so. */
    static int count(File dir) {
        String[] names = dir == null ? null : dir.list();
        int count = 0;
        for (String name : names == null ? new String[0] : names) {
            if (name.endsWith(".so")) {
                count++;
            }
        }
        return count;
    }

    /** A fact of what packed the app among the settings rows (Store.rows): their value in an "about" row, or null. */
    static String fact(List<String[]> rows, String name) {
        for (String[] row : rows == null ? new ArrayList<String[]>() : rows) {
            if (row.length == 3 && name.equals(row[0]) && "about".equals(row[2])) {
                return row[1];
            }
        }
        return null;
    }

    /**
     * The line the bootstrap logs at every start, that a log shows it ran: what packed the app, how many libraries of
     * 32-bit ARM code it has, and what runs them. packer and runtime may be null where they were not read.
     */
    static String started(String packer, String runtime, int libraries, boolean byRuntime) {
        StringBuilder s = new StringBuilder("packed by arm32on64");
        if (packer != null) {
            s.append(' ').append(packer);
        }
        if (runtime != null) {
            s.append(", runtime ").append(runtime);
        }
        s.append(": ").append(libraries).append(libraries == 1 ? " library" : " libraries").append(" of 32-bit ARM code, which ");
        s.append(byRuntime ? "the runtime runs" : "Android runs itself, without the runtime");
        return s.toString();
    }
}
