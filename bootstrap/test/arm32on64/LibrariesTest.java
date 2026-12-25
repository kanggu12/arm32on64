package arm32on64;

import java.io.File;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.StringReader;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.List;

/**
 * Holds what the bootstrap says where no library of the app reached the runtime (Libraries): which files it takes for 32-bit
 * ARM code, which ones it finds in a data folder, and no more of it than it may look at, without following a link out of
 * it; when it takes the runtime for loaded; and the words of the log's lines and of the note, which report reads. It
 * writes in the folder it is given.
 */
public final class LibrariesTest {
    private static File base;
    private static int checks;

    private LibrariesTest() {
    }

    /** Counts a check, and stops the test with what was wrong where it fails. */
    private static void expect(boolean ok, String otherwise) {
        checks++;
        if (!ok) {
            throw new AssertionError(otherwise);
        }
    }

    /**
     * The first bytes of an ELF file: its class (1 for 32 bits, 2 for 64), its byte order (1 low byte first, 2 high byte
     * first) and its machine, padded with zeros to size bytes.
     */
    private static byte[] elf(int elfClass, int order, int machine, int size) {
        // Room for the machine's bytes, cut to the size at the end.
        byte[] b = new byte[Math.max(size, 20)];
        b[0] = 0x7f;
        b[1] = 'E';
        b[2] = 'L';
        b[3] = 'F';
        b[4] = (byte) elfClass;
        b[5] = (byte) order;
        // e_type: a shared library.
        b[16] = 3;
        if (order == 2) {
            b[18] = (byte) (machine >> 8);
            b[19] = (byte) machine;
        } else {
            b[18] = (byte) machine;
            b[19] = (byte) (machine >> 8);
        }
        return Arrays.copyOf(b, size);
    }

    private static void put(File f, byte[] bytes) throws IOException {
        f.getParentFile().mkdirs();
        FileOutputStream out = new FileOutputStream(f);
        try {
            out.write(bytes);
        } finally {
            out.close();
        }
    }

    /** The headers it takes for 32-bit ARM code, and those it does not. */
    private static void testHeaders() {
        expect(Libraries.arm32(elf(1, 1, 40, 64), 64), "32-bit ARM code is not taken");
        expect(Libraries.arm32(elf(1, 2, 40, 64), 64), "32-bit ARM code with the high byte first is not taken");
        expect(Libraries.arm32(elf(1, 1, 40, 20), 20), "the first 20 bytes do not say enough");
        expect(!Libraries.arm32(elf(1, 1, 40, 19), 19), "19 bytes are taken");
        expect(!Libraries.arm32(elf(2, 1, 183, 64), 64), "64-bit ARM code is taken");
        expect(!Libraries.arm32(elf(2, 1, 40, 64), 64), "a 64-bit file that says ARM is taken");
        expect(!Libraries.arm32(elf(1, 1, 3, 64), 64), "32-bit x86 code is taken");
        expect(!Libraries.arm32(elf(1, 1, 40 << 8, 64), 64), "the machine's bytes in the other order are taken");
        expect(!Libraries.arm32(elf(1, 3, 40, 64), 64), "a byte order that is none is taken");
        byte[] text = "this is not code at all, but it is long enough".getBytes(StandardCharsets.UTF_8);
        expect(!Libraries.arm32(text, text.length), "text is taken");
    }

    /**
     * A data folder with libraries copied here and there: the ones of 32-bit ARM code are found, nearest first, with paths
     * under the folder and their sizes, and nothing that is not, too small, too deep or behind a link.
     */
    private static void testWalk() throws IOException {
        File data = new File(base, "data");
        put(new File(data, "lib/libgame.so"), elf(1, 1, 40, 4096));
        put(new File(data, "lib/libother.so"), elf(1, 1, 40, 100));
        put(new File(data, "files/a/b/libdeep.so"), elf(1, 1, 40, 64));
        put(new File(data, "files/a/b/c/libtoodeep.so"), elf(1, 1, 40, 64));
        put(new File(data, "files/lib64.so"), elf(2, 1, 183, 64));
        put(new File(data, "files/small.so"), elf(1, 1, 40, 40));
        put(new File(data, "shared_prefs/prefs.xml"), "<map/>".getBytes(StandardCharsets.UTF_8));
        put(new File(data, "libtop.so"), elf(1, 1, 40, 64));
        // Code outside the data folder, behind a link to its folder and one to the file: neither is followed.
        File outside = new File(base, "outside/libelsewhere.so");
        put(outside, elf(1, 1, 40, 64));
        Files.createSymbolicLink(new File(data, "linked").toPath(), outside.getParentFile().toPath());
        Files.createSymbolicLink(new File(data, "files/libalias.so").toPath(), outside.toPath());
        Libraries.Walk walk = Libraries.walk(data, Libraries.DEPTH, Libraries.MOST, Libraries.MOST_IN_A_FOLDER, 10000);
        List<String> found = new ArrayList<String>();
        for (Libraries.Found f : walk.found) {
            found.add(f.path + " " + f.size);
        }
        List<String> want = Arrays.asList("libtop.so 64", "lib/libgame.so 4096", "lib/libother.so 100", "files/a/b/libdeep.so 64");
        expect(found.equals(want), "found " + found + ", want " + want);
        expect(!walk.cut, "a walk that saw everything says it stopped");
        // libtop.so, files, lib, linked, shared_prefs; a, lib64.so, libalias.so, small.so; libgame.so, libother.so;
        // prefs.xml; b; c, libdeep.so.
        expect(walk.looked == 15, "looked at " + walk.looked + " entries");
        // At most so many entries in all, or of one folder: it says that it stopped.
        Libraries.Walk few = Libraries.walk(data, Libraries.DEPTH, 3, Libraries.MOST_IN_A_FOLDER, 10000);
        expect(few.cut && few.looked == 3 && few.found.size() == 1, "3 entries: cut " + few.cut + ", looked " + few.looked + ", found " + few.found.size());
        Libraries.Walk narrow = Libraries.walk(data, Libraries.DEPTH, Libraries.MOST, 2, 10000);
        expect(narrow.cut, "a folder with more entries than it takes is not said to be cut");
        // No time left: it stops at once.
        Libraries.Walk late = Libraries.walk(data, Libraries.DEPTH, Libraries.MOST, Libraries.MOST_IN_A_FOLDER, -1);
        expect(late.cut && late.looked == 0, "out of time: cut " + late.cut + ", looked " + late.looked);
        // A folder that is not there: nothing, and no failure.
        Libraries.Walk none = Libraries.walk(new File(base, "none"), Libraries.DEPTH, Libraries.MOST, Libraries.MOST_IN_A_FOLDER, 10000);
        expect(none.found.isEmpty() && !none.cut, "a missing folder gives " + none.found.size());
        // The real file reader on a file that is there.
        expect(Libraries.arm32(new File(data, "lib/libgame.so")) && !Libraries.arm32(new File(data, "files/lib64.so"))
                && !Libraries.arm32(new File(base, "none.so")), "files read wrong");
    }

    /** The library folder: the runtime, and each library of the app beside its stand-in. */
    private static void testLibraries() throws IOException {
        File lib = new File(base, "lib/x86_64");
        put(new File(lib, "libarm32.so"), elf(2, 1, 62, 64));
        put(new File(lib, "libgame.so"), elf(2, 1, 62, 64));
        put(new File(lib, "libarm32g-libgame.so"), elf(1, 1, 40, 4096));
        put(new File(lib, "libarm32g-libother.so"), elf(1, 1, 40, 200));
        put(new File(lib, "libarm32s-linker"), elf(1, 1, 40, 64));
        put(new File(lib, "libarm32on64-settings.so"), "# packer: 0.7.1\n".getBytes(StandardCharsets.UTF_8));
        Libraries.Folder l = Libraries.Folder.of(lib);
        expect(l.runtime, "the runtime is not seen");
        expect(l.app.toString().equals("{libgame.so=4096, libother.so=200}"), "the app's libraries: " + l.app);
        expect(!Libraries.Folder.of(new File(base, "none")).runtime && Libraries.Folder.of(null).app.isEmpty(), "a missing folder has libraries");
        // Where Android runs the 32-bit code itself, every library of the folder is the app's.
        expect(Libraries.count(lib) == 5, "count " + Libraries.count(lib));
        expect(Libraries.count(null) == 0, "no folder has libraries");
    }

    /** When the runtime is taken for loaded, by the lines of /proc/self/maps. */
    private static void testLoaded() throws IOException {
        String head = "7f5a1c000000-7f5a1c021000 r--p 00000000 fd:05 4113 /system/lib64/libc.so\n";
        String runtime = "7f5a1d000000-7f5a1d400000 r-xp 00000000 fd:05 9123 /data/app/~~a==/org.example.game-b==/lib/arm64/libarm32.so\n";
        String guest = "7f5a1e000000-7f5a1e400000 r--p 00000000 fd:05 9124 /data/app/~~a==/org.example.game-b==/lib/arm64/libarm32g-libgame.so\n";
        String deleted = "7f5a1d000000-7f5a1d400000 r-xp 00000000 fd:05 9123 /data/app/~~a==/org.example.game-b==/lib/arm64/libarm32.so (deleted)\n";
        String other = "7f5a1f000000-7f5a1f400000 r-xp 00000000 fd:05 9125 /data/user/0/org.example.game/lib/notlibarm32.so\n";
        expect(Libraries.loaded(new StringReader(head + runtime)), "the runtime is not seen");
        expect(Libraries.loaded(new StringReader(head + deleted)), "the runtime replaced on the disk is not seen");
        expect(!Libraries.loaded(new StringReader(head + guest)), "a library of the app is taken for the runtime");
        expect(!Libraries.loaded(new StringReader(head + other)), "a library whose name ends the same is taken for the runtime");
        expect(!Libraries.loaded(new StringReader("")), "nothing is taken for the runtime");
    }

    /** The log's lines and the note: what they say, and the lines report reads. */
    private static void testWords() {
        List<String[]> rows = new ArrayList<String[]>();
        rows.add(new String[] {"label", "Example", "about"});
        rows.add(new String[] {"packer", "0.7.1", "about"});
        rows.add(new String[] {"runtime", "0.7.0", "about"});
        rows.add(new String[] {"packer", "9.9.9", "device"});
        expect("0.7.1".equals(Libraries.fact(rows, "packer")) && "0.7.0".equals(Libraries.fact(rows, "runtime")), "facts read wrong");
        expect(Libraries.fact(rows, "engine") == null && Libraries.fact(null, "packer") == null, "a fact that is not there is read");
        String line = Libraries.started("0.7.1", "0.7.0", 25, true);
        expect(line.equals("packed by arm32on64 0.7.1, runtime 0.7.0: 25 libraries of 32-bit ARM code, which the runtime runs"),
                "the start line: " + line);
        line = Libraries.started(null, null, 1, false);
        expect(line.equals("packed by arm32on64: 1 library of 32-bit ARM code, which Android runs itself, without the runtime"),
                "the start line without the runtime: " + line);

        Libraries.Walk walk = new Libraries.Walk();
        walk.found.add(new Libraries.Found("app_lib/libgame.so", 4096));
        walk.found.add(new Libraries.Found("app_lib/libother.so", 99));
        walk.found.add(new Libraries.Found("files/libextra.so", 64));
        walk.looked = 42;
        walk.ms = 3;
        Libraries.Folder libraries = new Libraries.Folder();
        libraries.runtime = true;
        libraries.app.put("libgame.so", 4096L);
        libraries.app.put("libother.so", 200L);
        String when = "by the time its first screen paused, 21 ms after it came up";
        String warning = Libraries.warning(when, walk, true, false);
        expect(warning.equals("the runtime did not start: no library of the app went through arm32on64 " + when
                + "; 3 files of 32-bit ARM code in its data folder, named in the report folder's no-runtime.txt"), "the warning: " + warning);
        expect(Libraries.warning(when, new Libraries.Walk(), false, false).endsWith("; 0 files of 32-bit ARM code in its data folder"),
                "the warning without a note: " + Libraries.warning(when, new Libraries.Walk(), false, false));
        expect(Libraries.warning(when, walk, true, true).endsWith("no-runtime.txt; the next start sends their loads to the runtime"),
                "the warning of a start before one that sends loads: " + Libraries.warning(when, walk, true, true));
        // The copies of packed libraries, by their file names: libextra.so is none.
        String copies = Libraries.packedCopies(walk, libraries);
        expect(copies.equals("app_lib/libgame.so\napp_lib/libother.so\n"), "the copies of packed libraries: " + copies);
        expect(Libraries.packedCopies(walk, new Libraries.Folder()).isEmpty(), "copies with no packed libraries");
        String next = Libraries.next(false, true);
        String note = Libraries.note("0.7.1", "0.7.0", 4321, "2026-12-25 10:43:13", when, next, "/data/user/0/org.example.game", walk,
                "/data/app/~~a==/org.example.game-b==/lib/arm64", libraries);
        expect(note.contains("this 64-bit process itself.\n\nThe app's next start sends loads of its packed libraries by their path to the runtime"),
                "the note says nothing of the next start:\n" + note);
        String[] want = {
            "arm32on64 0.7.1 packed this app with runtime 0.7.0, and no library of the app went through the runtime.\n",
            // report reads this line: a process ID alone after it.
            "\nprocess: 4321\n",
            "\ntime: 2026-12-25 10:43:13\n",
            "\nchecked: " + when + "\n",
            "An app that copies its libraries and loads the copies by their path does not reach the runtime",
            "Files of 32-bit ARM code in the app's data folder, /data/user/0/org.example.game, with their size",
            "\n  app_lib/libgame.so  4096 bytes  packed\n",
            "\n  app_lib/libother.so  99 bytes  packed name, another size\n",
            "\n  files/libextra.so  64 bytes  not packed\n",
            "\n(42 entries looked at, up to 4 names deep, in 3 ms)\n",
            "The library folder, /data/app/~~a==/org.example.game-b==/lib/arm64, holds the runtime, libarm32.so, and 2 libraries of the app:\n",
            "\n  libgame.so  4096 bytes\n  libother.so  200 bytes\n",
        };
        for (String w : want) {
            expect(note.contains(w), "the note has no " + w + ":\n" + note);
        }
        // Nothing found, cut, and no runtime nor libraries in the folder.
        Libraries.Walk cut = new Libraries.Walk();
        cut.cut = true;
        note = Libraries.note(null, null, 7, "t", when, Libraries.next(true, true), "/d", cut, "/l", new Libraries.Folder());
        expect(note.contains("At this start, loads of the app's libraries by their path went to the runtime, and none came"),
                "the note of a start that sent loads already:\n" + note);
        expect(Libraries.next(false, false).isEmpty(), "a note with no copies says something of the next start");
        for (String w : new String[] {"arm32on64 packed this app, and no", "with their size and whether a library of the app has their name:\n  none\n",
            "; it stopped before it had seen them all)", "holds no runtime (libarm32.so), and 0 libraries of the app.\n"}) {
            expect(note.contains(w), "the empty note has no " + w + ":\n" + note);
        }
    }

    /** When loads by path go to the runtime from the start: the app's engine, or copies an earlier start found. */
    private static void testWhy() {
        expect(Libraries.why("apportable", false).equals("as the app's toolchain loads copies of its libraries"), "the engine is not a reason");
        expect(Libraries.why("native", true).equals("as an earlier start found copies of its libraries in its data folder"),
                "copies are not a reason");
        expect(Libraries.why("native", false) == null && Libraries.why(null, false) == null, "an app of no such kind sends its loads");
    }

    /** A note is written whole, over the one before. */
    private static void testWrite() throws IOException {
        File f = new File(base, "report/" + Libraries.NOTE);
        f.getParentFile().mkdirs();
        Libraries.write(f, "a longer note than the next one\n");
        Libraries.write(f, "näher\n");
        expect(new String(Files.readAllBytes(f.toPath()), StandardCharsets.UTF_8).equals("näher\n"), "the note is not the last one written");
    }

    public static void main(String[] args) throws IOException {
        base = new File(args[0]);
        testHeaders();
        testWalk();
        testLibraries();
        testLoaded();
        testWords();
        testWhy();
        testWrite();
        System.out.println("LibrariesTest: " + checks + " checks passed");
    }
}
