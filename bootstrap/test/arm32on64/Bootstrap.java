package arm32on64;

import android.content.Context;

import java.io.File;
import java.io.FileOutputStream;
import java.io.IOException;
import java.nio.charset.StandardCharsets;

/** The two methods of the bootstrap that AppData uses, word for word without the rest, which needs a phone. */
final class Bootstrap {
    private Bootstrap() {
    }

    static File ownFile(Context context, String name) {
        return new File(new File(context.getFilesDir(), "arm32on64"), name);
    }

    static void replace(File file, String text) throws IOException {
        File dir = file.getParentFile();
        if (!dir.isDirectory() && !dir.mkdirs()) {
            throw new IOException("cannot make " + dir);
        }
        File tmp = new File(file.getPath() + ".new");
        FileOutputStream out = new FileOutputStream(tmp);
        try {
            out.write(text.getBytes(StandardCharsets.UTF_8));
            out.getFD().sync();
        } finally {
            out.close();
        }
        if (!tmp.renameTo(file)) {
            throw new IOException("cannot replace " + file);
        }
    }
}
