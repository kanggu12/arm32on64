package arm32on64;

import android.system.ErrnoException;
import android.system.Os;
import android.system.OsConstants;
import android.system.StructStat;

import java.io.BufferedReader;
import java.io.File;
import java.io.FileInputStream;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.InputStreamReader;
import java.io.Reader;
import java.nio.charset.StandardCharsets;
import java.util.ArrayDeque;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.List;
import java.util.Map;
import java.util.TreeMap;

/**
 * The app's libraries of 32-bit ARM code: how many there are, for the line the bootstrap logs at every start, whether any
 * of them reached the runtime, and the copies the app keeps in its data folder when none did. Each library of the app in
 * its library folder is a stand-in that starts the runtime and runs the 32-bit library in it, so an app that loads its
 * libraries through Android's loader reaches the runtime with the first one. An app that copies its libraries and loads
 * the copies by their path does not: Android cannot load 32-bit code in this 64-bit process, and the runtime, never
 * started, writes no line. The bootstrap says it then (Bootstrap.RuntimeWatch), in the log and in a note in the report
 * folder, which arm32on64 report takes, and from the next start on has the runtime send such loads to the stand-ins
 * (redirect), as it does from the first start for an app whose engine is known to load copies.
 *
 * Nothing here needs a phone, so that a test runs it on a computer. It reads the app's own folders alone, and stops at a
 * number of files and of milliseconds: it runs as the app's first screen goes, which may be as its process ends.
 */
final class Libraries {
    /** The note's name in the report folder; report looks for it (internal/bootstrap, NoRuntimeNote). */
    static final String NOTE = "no-runtime.txt";
    /** What begins the note's line with the process's ID, which ends the names of the runtime's session logs. */
    static final String PROCESS = "process: ";
    /** The runtime's library in the library folder (internal/apk, RuntimeLib). */
    static final String RUNTIME = "libarm32.so";
    /** What packing puts before the name of each 32-bit library of the app in the library folder (internal/pack). */
    static final String GUEST = "libarm32g-";
    /** The runtime's library as Java names it, to load it. */
    private static final String RUNTIME_NAME = "arm32";
    /**
     * The file in the bootstrap's own folder that says an earlier start found copies of the app's packed libraries in its
     * data folder, with their paths: from the next start on, loads by path go to the runtime.
     */
    static final String COPIES = "copies";
    /** The engine packing names an app made with Apportable by, whose apps load copies of their libraries (internal/core). */
    static final String COPYING_ENGINE = "apportable";
    /** Whether this process loaded the runtime's library itself, to send loads by path to it: then it is mapped whatever the app did. */
    private static boolean own;
    /** How many names deep under the data folder the walk looks: lib/libgame.so is two, a/b/c/libgame.so four. */
    static final int DEPTH = 4;
    /** The most entries the walk looks at in all. */
    static final int MOST = 1000;
    /** The most entries of one folder it looks at: a folder of a thousand saves leaves room for the rest. */
    static final int MOST_IN_A_FOLDER = 300;
    /** The most milliseconds it takes. */
    static final long MOST_MS = 30;
    /** The most files of 32-bit ARM code the note names, and the most libraries of the library folder. */
    static final int NAMED = 100;
    /** ELF's number for 32-bit ARM code (e_machine). */
    private static final int EM_ARM = 40;
    /** The size of a 32-bit ELF file's header: a smaller file holds no code, and its first bytes are not read. */
    private static final int HEADER = 52;
    /** The bytes of the header that say what a file is: up to and with e_machine. */
    private static final int MACHINE_END = 20;

    private Libraries() {
    }

    /** Whether the bytes begin an ELF file of 32-bit ARM code: ELFCLASS32 and EM_ARM, in either byte order. */
    static boolean arm32(byte[] header, int length) {
        // The magic number, and 1 for 32 bits (EI_CLASS).
        if (length < MACHINE_END || header[0] != 0x7f || header[1] != 'E' || header[2] != 'L' || header[3] != 'F'
                || header[4] != 1) {
            return false;
        }
        int first = header[18] & 0xff;
        int second = header[19] & 0xff;
        // EI_DATA: 1 for the low byte first, as ARM code on Android has it, 2 for the high byte first.
        int machine = header[5] == 1 ? second << 8 | first : header[5] == 2 ? first << 8 | second : -1;
        return machine == EM_ARM;
    }

    /** Whether a file is an ELF file of 32-bit ARM code, by its first bytes; false for one that cannot be read. */
    static boolean arm32(File file) {
        byte[] header = new byte[MACHINE_END];
        try {
            InputStream in = new FileInputStream(file);
            try {
                int length = 0;
                // A read may give fewer bytes than asked for: on until there are enough, or the file ends.
                while (length < header.length) {
                    int n = in.read(header, length, header.length - length);
                    if (n < 0) {
                        break;
                    }
                    length += n;
                }
                return arm32(header, length);
            } finally {
                in.close();
            }
        } catch (IOException e) {
            // A file the app keeps from itself, or one gone since it was listed: none of the code it loaded.
            return false;
        }
    }

    /**
     * Whether the runtime's library is mapped in the process that the lines describe (/proc/self/maps): a line ends in its
     * path, or in its path and " (deleted)" where an update replaced the file while it ran.
     */
    static boolean loaded(Reader maps) throws IOException {
        BufferedReader in = new BufferedReader(maps, 16384);
        String line;
        while ((line = in.readLine()) != null) {
            // By its file name after a slash: libarm32g-libgame.so, a library of the app, is not the runtime.
            if (line.endsWith("/" + RUNTIME) || line.contains("/" + RUNTIME + " ")) {
                return true;
            }
        }
        return false;
    }

    /** Whether the runtime's library is mapped in this process; true where that cannot be read, so that nothing false is said. */
    static boolean loaded() {
        try {
            // One byte a character: the paths are what is looked at, whatever their encoding.
            Reader maps = new InputStreamReader(new FileInputStream("/proc/self/maps"), StandardCharsets.ISO_8859_1);
            try {
                return loaded(maps);
            } finally {
                maps.close();
            }
        } catch (IOException e) {
            return true;
        }
    }

    /** Has libnativeloader send loads of the app's 32-bit libraries by their path to their stand-ins (runtime/src/load_path.cpp). */
    private static native boolean nativeRedirect();

    /** Whether a stand-in has called into the runtime in this process (runtime/src/load_path.cpp). */
    private static native boolean nativeReached();

    /**
     * Why loads of the app's 32-bit libraries by their path go to the runtime from its start, or null where they need not:
     * packing named the app's engine one whose apps load copies of their libraries, or an earlier start found copies of
     * them in its data folder.
     */
    static String why(String engine, boolean copies) {
        if (COPYING_ENGINE.equals(engine)) {
            return "as the app's toolchain loads copies of its libraries";
        }
        return copies ? "as an earlier start found copies of its libraries in its data folder" : null;
    }

    /**
     * Sends loads of the app's 32-bit libraries by their path to the runtime from now on, before the app's own code runs:
     * loads the runtime's library, whose native method changes what libnativeloader calls. Whether it does.
     */
    static boolean redirect() {
        System.loadLibrary(RUNTIME_NAME);
        own = true;
        return nativeRedirect();
    }

    /**
     * Whether any library of the app reached the runtime in this process: where the bootstrap loaded the runtime itself,
     * as the runtime says; else whether the runtime is mapped at all.
     */
    static boolean reached() {
        return own ? nativeReached() : loaded();
    }

    /** A file of 32-bit ARM code: its path under the folder walked, with / between names, and its size in bytes. */
    static final class Found {
        final String path;
        final long size;

        Found(String path, long size) {
            this.path = path;
            this.size = size;
        }
    }

    /** What a walk found, how many entries it looked at, whether it stopped before it had seen all, and how long it took. */
    static final class Walk {
        final List<Found> found = new ArrayList<Found>();
        int looked;
        boolean cut;
        long ms;
    }

    /** A folder still to look in: its path under the top, ending in / (empty for the top), and its number of names. */
    private static final class Queued {
        final File file;
        final String path;
        final int depth;

        Queued(File file, String path, int depth) {
            this.file = file;
            this.path = path;
            this.depth = depth;
        }
    }

    /**
     * The files of 32-bit ARM code under a folder, its nearest entries first, in the order of their names: at most depth
     * names deep, at most most entries in all and mostInAFolder of one folder, for at most ms milliseconds. A link is not
     * followed, to a folder or to a file: it may lead out of the app's own folders.
     */
    static Walk walk(File top, int depth, int most, int mostInAFolder, long ms) {
        long began = System.nanoTime();
        long end = began + ms * 1000000L;
        Walk walk = new Walk();
        // Breadth first: a library copied to the top of a folder is found before a tree of saves is gone through.
        ArrayDeque<Queued> left = new ArrayDeque<Queued>();
        left.add(new Queued(top, "", 1));
        while (!left.isEmpty()) {
            Queued folder = left.poll();
            String[] names = folder.file.list();
            // A folder the app keeps from itself, or gone since: nothing in it to say.
            if (names == null) {
                continue;
            }
            // By name, so that two walks of the same folder say the same.
            Arrays.sort(names);
            if (names.length > mostInAFolder) {
                walk.cut = true;
                names = Arrays.copyOf(names, mostInAFolder);
            }
            for (String name : names) {
                // Enough: the rest stays unseen, and the note says so.
                if (walk.looked >= most || System.nanoTime() > end) {
                    walk.cut = true;
                    left.clear();
                    break;
                }
                walk.looked++;
                File file = new File(folder.file, name);
                StructStat st;
                try {
                    // The entry itself, a link as a link: one call for its kind and its size.
                    st = Os.lstat(file.getPath());
                } catch (ErrnoException e) {
                    continue;
                }
                if (OsConstants.S_ISDIR(st.st_mode)) {
                    // Its entries are a name deeper.
                    if (folder.depth < depth) {
                        left.add(new Queued(file, folder.path + name + "/", folder.depth + 1));
                    }
                } else if (OsConstants.S_ISREG(st.st_mode) && st.st_size >= HEADER && arm32(file)) {
                    walk.found.add(new Found(folder.path + name, st.st_size));
                }
            }
        }
        walk.ms = (System.nanoTime() - began) / 1000000L;
        return walk;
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

    /**
     * The log's warning where no library went through the runtime: when, how many files of 32-bit ARM code the app keeps,
     * and where the note is.
     */
    static String warning(String when, Walk walk, boolean noted, boolean nextStart) {
        int files = walk.found.size();
        return "the runtime did not start: no library of the app went through arm32on64 " + when + "; " + files
                + (files == 1 ? " file" : " files") + " of 32-bit ARM code in its data folder"
                + (noted ? ", named in the report folder's " + NOTE : "")
                + (nextStart ? "; the next start sends their loads to the runtime" : "");
    }

    /** The copies the walk found of the app's packed libraries, by their file names: their paths, a line each; "" for none. */
    static String packedCopies(Walk walk, Folder libraries) {
        StringBuilder s = new StringBuilder();
        for (Found f : walk.found) {
            if (libraries.app.containsKey(f.path.substring(f.path.lastIndexOf('/') + 1))) {
                s.append(f.path).append('\n');
            }
        }
        return s.toString();
    }

    /**
     * What comes of it, for the note: at this start loads by path went to the runtime already, and none came; or the next
     * start sends the copies' loads there; or nothing more.
     */
    static String next(boolean redirected, boolean copies) {
        if (redirected) {
            return "At this start, loads of the app's libraries by their path went to the runtime, and none came: the app loads\n"
                    + "its code in another way.\n\n";
        }
        return copies ? "The app's next start sends loads of its packed libraries by their path to the runtime, those of the\n"
                + "copies below among them.\n\n" : "";
    }

    /**
     * The note's text: what packed the app, the process and when it was looked at, what it means, the files of 32-bit ARM
     * code in the data folder with whether a library of the app has their name, and what the library folder holds.
     */
    static String note(String packer, String runtime, int pid, String time, String when, String next, String dataDir, Walk walk,
            String libraryDir, Folder libraries) {
        StringBuilder s = new StringBuilder();
        s.append("arm32on64 ").append(packer == null ? "" : packer + " ").append("packed this app")
                .append(runtime == null ? "" : " with runtime " + runtime)
                .append(", and no library of the app went through the runtime.\n");
        // Lines a program reads too: report goes by the process.
        s.append(PROCESS).append(pid).append('\n');
        s.append("time: ").append(time).append('\n');
        s.append("checked: ").append(when).append("\n\n");
        // What it means, in one sentence.
        s.append("An app that copies its libraries and loads the copies by their path does not reach the runtime: each of its\n"
                + "libraries in the library folder is a stand-in that starts the runtime and runs the 32-bit library in it, and\n"
                + "Android cannot load 32-bit code in this 64-bit process itself.\n\n");
        s.append(next);
        s.append("Files of 32-bit ARM code in the app's data folder, ").append(dataDir)
                .append(", with their size and whether a library of the app has their name:\n");
        if (walk.found.isEmpty()) {
            s.append("  none\n");
        }
        for (int i = 0; i < walk.found.size() && i < NAMED; i++) {
            Found f = walk.found.get(i);
            // A library of the app by its file name, and the same size when the file is a copy of it.
            String name = f.path.substring(f.path.lastIndexOf('/') + 1);
            Long packed = libraries.app.get(name);
            String which = packed == null ? "not packed" : packed == f.size ? "packed" : "packed name, another size";
            s.append("  ").append(f.path).append("  ").append(f.size).append(" bytes  ").append(which).append('\n');
        }
        if (walk.found.size() > NAMED) {
            s.append("  and ").append(walk.found.size() - NAMED).append(" more\n");
        }
        s.append("(").append(walk.looked).append(" entries looked at, up to ").append(DEPTH).append(" names deep, in ")
                .append(walk.ms).append(" ms").append(walk.cut ? "; it stopped before it had seen them all" : "").append(")\n\n");
        s.append("The library folder, ").append(libraryDir).append(", holds ")
                .append(libraries.runtime ? "the runtime, " + RUNTIME : "no runtime (" + RUNTIME + ")").append(", and ")
                .append(libraries.app.size()).append(libraries.app.size() == 1 ? " library" : " libraries").append(" of the app")
                .append(libraries.app.isEmpty() ? ".\n" : ":\n");
        int named = 0;
        for (Map.Entry<String, Long> e : libraries.app.entrySet()) {
            // A long list says how many more.
            if (named++ == NAMED) {
                s.append("  and ").append(libraries.app.size() - NAMED).append(" more\n");
                break;
            }
            s.append("  ").append(e.getKey()).append("  ").append(e.getValue()).append(" bytes\n");
        }
        return s.toString();
    }

    /**
     * Writes a note in one go, without waiting for the disk: the process may end a moment later, and its writes stay
     * with the system all the same.
     */
    static void write(File file, String text) throws IOException {
        FileOutputStream out = new FileOutputStream(file);
        try {
            out.write(text.getBytes(StandardCharsets.UTF_8));
        } finally {
            out.close();
        }
    }
}
