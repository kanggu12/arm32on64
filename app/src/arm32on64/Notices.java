package arm32on64;

import android.content.Context;

import java.io.BufferedReader;
import java.io.IOException;
import java.io.InputStream;
import java.io.InputStreamReader;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.List;
import java.util.zip.GZIPInputStream;

/**
 * The licenses the app carries, as files in its assets: arm32on64's own, the command's third-party notices, and the
 * runtime's, which packing adds to apps (the Android libraries' notices come gzipped, as the runtime bundle has them).
 */
final class Notices {
    /** The files, in the order the licenses page lists them. */
    static final String[] FILES = {"LICENSE", "THIRD_PARTY_NOTICES.md", "runtime/NOTICES.txt", "runtime/android-NOTICE.html.gz",
        "runtime/ndk-NOTICE.gz"};

    private Notices() {
    }

    /** A license's text in parts of some hundred lines, so that a long one is laid out a part at a time. */
    static List<String> read(Context c, String file) {
        List<String> parts = new ArrayList<String>();
        try {
            InputStream in = c.getAssets().open("licenses/" + file);
            if (file.endsWith(".gz")) {
                in = new GZIPInputStream(in);
            }
            BufferedReader r = new BufferedReader(new InputStreamReader(in, StandardCharsets.UTF_8));
            try {
                StringBuilder part = new StringBuilder();
                int lines = 0;
                boolean html = file.endsWith(".html.gz");
                String line;
                while ((line = r.readLine()) != null) {
                    if (html) {
                        // The text of the HTML, its tags left out: what a person reads of it.
                        line = line.replaceAll("<[^>]*>", "").replace("&lt;", "<").replace("&gt;", ">").replace("&quot;", "\"")
                                .replace("&#39;", "'").replace("&amp;", "&");
                    }
                    part.append(line).append('\n');
                    if (++lines == 200) {
                        parts.add(part.toString());
                        part.setLength(0);
                        lines = 0;
                    }
                }
                if (part.length() > 0) {
                    parts.add(part.toString());
                }
            } finally {
                r.close();
            }
        } catch (IOException e) {
            parts.add(e.toString());
        }
        return parts;
    }
}
