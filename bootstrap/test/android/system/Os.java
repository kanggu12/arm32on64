package android.system;

import java.io.IOException;
import java.nio.file.Files;
import java.nio.file.InvalidPathException;
import java.nio.file.LinkOption;
import java.nio.file.Paths;
import java.util.Map;

/** Android's class of this name, as far as AppData and Libraries use it. */
public class Os {
    /** What a file is and its size, without following a link. */
    public static StructStat lstat(String path) throws ErrnoException {
        try {
            Map<String, Object> st = Files.readAttributes(Paths.get(path), "unix:mode,size", LinkOption.NOFOLLOW_LINKS);
            return new StructStat((Integer) st.get("mode"), (Long) st.get("size"));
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
