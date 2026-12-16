package android.system;

import java.io.IOException;
import java.nio.file.Files;
import java.nio.file.LinkOption;
import java.nio.file.Paths;

/** Android's class of this name, as far as AppData uses it. */
public class Os {
    /** What a file is, without following a link. */
    public static StructStat lstat(String path) throws ErrnoException {
        try {
            return new StructStat((Integer) Files.getAttribute(Paths.get(path), "unix:mode", LinkOption.NOFOLLOW_LINKS));
        } catch (IOException e) {
            throw new ErrnoException();
        }
    }
}
