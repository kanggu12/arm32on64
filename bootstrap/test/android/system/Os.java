package android.system;

import java.io.IOException;
import java.nio.file.Files;
import java.nio.file.InvalidPathException;
import java.nio.file.LinkOption;
import java.nio.file.Paths;

/** Android's class of this name, as far as AppData uses it. */
public class Os {
    /** What a file is, without following a link. */
    public static StructStat lstat(String path) throws ErrnoException {
        try {
            return new StructStat((Integer) Files.getAttribute(Paths.get(path), "unix:mode", LinkOption.NOFOLLOW_LINKS));
        } catch (IOException | InvalidPathException e) {
            // Or no name that this Java could have for a file: a phone's says that there is none.
            throw new ErrnoException();
        }
    }

    /** Sets who may do what with a file. */
    public static void chmod(String path, int mode) throws ErrnoException {
        try {
            Files.setAttribute(Paths.get(path), "unix:mode", mode);
        } catch (IOException | SecurityException e) {
            throw new ErrnoException();
        }
    }
}
