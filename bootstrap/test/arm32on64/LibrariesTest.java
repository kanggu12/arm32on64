package arm32on64;

import java.io.File;
import java.io.FileOutputStream;
import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.List;

/**
 * Holds what the bootstrap says of the app's libraries at every start (Libraries): how many there are, in the library
 * folder where the runtime runs them and where Android does, and the words of the line. It writes in the folder it is
 * given.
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

    /** The start line, and the facts it takes from the settings rows. */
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
    }

    public static void main(String[] args) throws IOException {
        base = new File(args[0]);
        testLibraries();
        testWords();
        System.out.println("LibrariesTest: " + checks + " checks passed");
    }
}
