package arm32on64;

import android.content.Context;
import android.content.pm.PackageInfo;
import android.os.Build;
import android.os.ParcelFileDescriptor;

import java.io.File;
import java.io.FileInputStream;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.nio.charset.StandardCharsets;
import java.text.SimpleDateFormat;
import java.util.Date;
import java.util.List;
import java.util.Locale;
import java.util.regex.Pattern;
import java.util.zip.ZipEntry;
import java.util.zip.ZipOutputStream;

/**
 * A report of a packed app, as `arm32on64 report` makes one on a computer: a zip with a summary, the phone and the app,
 * and the runtime's session logs from the app's report folder, with e-mail addresses taken out. The phone's own log is
 * not in it: only a computer over adb may read that.
 */
final class Report {
    /** The most of one file and of all of them that a report takes, as the command's. */
    static final long FILE_MOST = 64L << 20, MOST = 256L << 20;
    /** A name the runtime makes: words of letters, digits, - and _ with inner dots, in folders named the same way. */
    private static final Pattern NAME = Pattern.compile("^[A-Za-z0-9_-]+(\\.[A-Za-z0-9_-]+)*(/[A-Za-z0-9_-]+(\\.[A-Za-z0-9_-]+)*)*$");
    /**
     * E-mail addresses, marked where they stood. Each part has a bound, as an address has: without one, a long run of
     * letters in a log is gone through again from each of its letters, which takes minutes.
     */
    static final Pattern EMAIL = Pattern.compile("[A-Za-z0-9._%+-]{1,64}@[A-Za-z0-9.-]{1,253}\\.[A-Za-z]{2,24}");

    /** Says whether the person closed the report's sheet: what is collected then stops. */
    interface Stop {
        boolean stopped();
    }

    private Report() {
    }

    /** Whether a report takes a file of the app's folder: one the runtime makes, which leads out of no folder. */
    static boolean takes(String name) {
        return name != null && NAME.matcher(name).matches();
    }

    /** Makes the report of an app into the app's cache, where sharing reads it, and returns its file. */
    static File make(Context c, Apps.App app, Reach reach, Stop stop) throws Exception {
        Date made = new Date();
        File dir = new File(c.getCacheDir(), "share");
        Job.delete(dir);
        if (!dir.mkdirs()) {
            throw new IOException("cannot make " + dir);
        }
        String stamp = new SimpleDateFormat("yyyyMMdd-HHmmss", Locale.ROOT).format(made);
        File out = new File(dir, "arm32on64-report-" + app.pkg + "-" + stamp + ".zip");
        ZipOutputStream z = new ZipOutputStream(new FileOutputStream(out));
        try {
            Logs logs = new Logs(z, made.getTime(), stop);
            List<Reach.Entry> listed = reach.reports(logs);
            z.putNextEntry(entry("summary.txt", made.getTime()));
            z.write(summary(c, app, made, listed.isEmpty(), logs.left).getBytes(StandardCharsets.UTF_8));
            z.closeEntry();
        } finally {
            z.close();
        }
        return out;
    }

    private static ZipEntry entry(String name, long time) {
        ZipEntry e = new ZipEntry(name);
        e.setTime(time);
        return e;
    }

    /** Takes each session log into the zip under logs/, as much as a report takes of it. */
    private static final class Logs implements Reach.Reader {
        private final ZipOutputStream z;
        private final long time;
        long room = MOST;
        int left;

        private final Stop stop;

        Logs(ZipOutputStream z, long time, Stop stop) {
            this.z = z;
            this.time = time;
            this.stop = stop;
        }

        @Override
        public void read(String name, ParcelFileDescriptor fd) throws Exception {
            if (stop != null && stop.stopped()) {
                throw new java.io.InterruptedIOException(Say.t("stopped"));
            }
            long most = Math.min(FILE_MOST, room);
            if (most <= 0) {
                left++;
                return;
            }
            InputStream in = new FileInputStream(fd.getFileDescriptor());
            z.putNextEntry(entry("logs/" + name, time));
            long got = scrub(in, z, most, stop);
            z.closeEntry();
            if (got >= most && in.read() >= 0) {
                left++;
            }
            room -= got;
        }
    }

    /** How much of a log is gone through at once, and how far an address may reach past a cut between two such blocks. */
    static final int BLOCK = 1 << 20, REACH = 512;

    /**
     * Passes on a log with its e-mail addresses marked, at most so many of its bytes, and says how many it took: a block
     * at a time, as a phone gives an app too little memory for a whole one of tens of megabytes.
     */
    static long scrub(InputStream in, java.io.OutputStream out, long most, Stop stop) throws IOException {
        byte[] b = new byte[BLOCK];
        int have = 0;
        long got = 0;
        while (true) {
            int n = got < most ? in.read(b, have, (int) Math.min(b.length - have, most - got)) : -1;
            if (n > 0) {
                have += n;
                got += n;
                if (have < b.length) {
                    continue;
                }
            }
            if (stop != null && stop.stopped()) {
                throw new java.io.InterruptedIOException(Say.t("stopped"));
            }
            // A letter for each byte, whatever the bytes are: they come out as they went in, and an address is ASCII.
            String text = new String(b, 0, have, StandardCharsets.ISO_8859_1);
            boolean last = n <= 0;
            int cut = last ? have : cut(text);
            out.write(scrub(text.substring(0, cut)).getBytes(StandardCharsets.ISO_8859_1));
            System.arraycopy(b, cut, b, 0, have - cut);
            have -= cut;
            if (last) {
                return got;
            }
        }
    }

    /** Where a block is cut from the next: short of its end by more than an address's length, and inside none. */
    private static int cut(String text) {
        int cut = text.length() - REACH;
        java.util.regex.Matcher m = EMAIL.matcher(text);
        // From as far before the cut as an address may begin that reaches over it.
        for (int at = Math.max(0, cut - REACH); m.find(at) && m.start() < cut; at = m.end()) {
            if (m.end() > cut) {
                return m.start();
            }
        }
        return cut;
    }

    /** Text with its e-mail addresses marked. */
    static String scrub(String text) {
        return EMAIL.matcher(text).replaceAll("<e-mail>");
    }

    /** What someone reading the report asks first, in the words of the command's report. */
    static String summary(Context c, Apps.App app, Date made, boolean none, int left) {
        StringBuilder s = new StringBuilder();
        String version = "";
        try {
            PackageInfo me = c.getPackageManager().getPackageInfo(c.getPackageName(), 0);
            version = me.versionName;
        } catch (Exception e) {
            // Without it, the rest still says what it says.
        }
        s.append("arm32on64 report\n");
        s.append("made: ").append(new SimpleDateFormat("yyyy-MM-dd'T'HH:mm:ssXXX", Locale.ROOT).format(made))
                .append(" by arm32on64 ").append(version).append(" on the phone\n");
        s.append("app: ").append(app.pkg).append(' ').append(app.version).append(", packed by ").append(app.packedBy).append('\n');
        s.append("runs as: ").append(app.native32 ? "armeabi-v7a, by the device itself, without the runtime" : Phone.packAbi()).append('\n');
        s.append("device: ").append(Build.MODEL).append(", Android ").append(Build.VERSION.RELEASE).append(" (SDK ")
                .append(Build.VERSION.SDK_INT).append("), ABIs ").append(String.join(",", Build.SUPPORTED_ABIS)).append('\n');
        s.append("logcat: not in a report made on the phone\n");
        if (none) {
            s.append("report folder: no logs that the app can read (it may not have run with the runtime yet)\n");
        }
        if (left > 0) {
            s.append("report folder: ").append(left).append(left == 1 ? " file" : " files").append(" cut short or left out, as a report takes at most ")
                    .append(FILE_MOST >> 20).append(" MB of a file and ").append(MOST >> 20).append(" MB in all\n");
        }
        return scrub(s.toString());
    }
}
