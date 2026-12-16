package arm32on64;

import android.content.Context;
import android.os.Bundle;
import android.os.ParcelFileDescriptor;
import android.os.Process;
import android.system.ErrnoException;
import android.system.Os;
import android.system.OsConstants;
import android.util.Log;

import java.io.BufferedInputStream;
import java.io.BufferedOutputStream;
import java.io.File;
import java.io.FileInputStream;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.nio.ByteBuffer;
import java.nio.ByteOrder;
import java.nio.charset.StandardCharsets;
import java.util.Arrays;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;
import java.util.zip.Deflater;
import java.util.zip.ZipEntry;
import java.util.zip.ZipInputStream;
import java.util.zip.ZipOutputStream;

/**
 * The app's own data, taken out as a zip and put back from one. Only the app itself may read and
 * write it, and this code runs in the app.
 *
 * The zip has a folder for each part of the data, by the short names Android's own backups have
 * for them (areas), and ends with an entry of its own, so that a copy cut off is known for one.
 * What an app can do without, and what belongs to this phone, stays out of it: the caches, the
 * folder apps keep out of backups, and the files of arm32on64.
 *
 * Data comes back in two steps. It is written beside the data that is there first, while that
 * stays as it is. Then the app is stopped, and at its next start this puts the new data in place
 * before any of the app's code runs, by renaming the folders: an app never sees half of it, and a
 * failure, or a phone that is switched off on the way, leaves the old data or the new.
 */
final class AppData {
    private static final String TAG = "arm32on64";
    /** The folder that holds data on its way in, beside the app's own ones. */
    private static final String STAGE = "arm32on64-restore";
    /** In it: the data that comes, and the data that was there until the new is in place. */
    private static final String NEW = "new", OLD = "old";
    /** There once all of the data came: what it says goes into RESULT. */
    private static final String READY = "ready";
    /** Follows the name of an area of the rest that was set aside, as it has no folder of its own to tell by. */
    private static final String OUT = "-out";
    /** The zip's last entry. */
    private static final String END = "end";
    /** The areas of everything else in the data folder, and in the app's folder in the shared storage. */
    private static final String REST = "r", SHARED_REST = "er";
    /** There once the old data is going back in place, with the reason: it goes on in that direction then. */
    private static final String BACK = "back";
    /** What arm32on64 itself keeps in an area, its folder and its preferences: a phone's own, in no backup. */
    private static final List<String> OURS = Arrays.asList("arm32on64", "arm32on64.xml", "arm32on64.xml.bak");
    /** What these folders have beside the rest: areas of their own, the caches, and what Android puts there. */
    private static final List<String> NOT_REST = Arrays.asList(
            "files", "databases", "shared_prefs", "cache", "code_cache", "no_backup", "lib", STAGE);
    private static final List<String> NOT_SHARED_REST = Arrays.asList("files", "cache", STAGE);
    /**
     * The number of a zip entry's extra field with what a zip has no place for that reads the same everywhere: one byte,
     * 1 for a program, and the time of the last change in milliseconds.
     */
    private static final short EXTRA = (short) 0xA432;

    /** What came in so far: guarded by this class. */
    private static boolean whole;
    private static long files, bytes;
    private static String problem;
    /** Counts the copies that were begun, so that an earlier one does not speak for the last. */
    private static int turn;
    /** The thread that unpacks the last one. */
    private static Thread unpacking;

    private AppData() {
    }

    /** The folders of the app's data by their names in the zip. The one in the shared storage is there when that is. */
    private static Map<String, File> areas(Context context) {
        Map<String, File> out = new LinkedHashMap<String, File>();
        out.put("f", context.getFilesDir());
        out.put("db", context.getDatabasePath("x").getParentFile());
        out.put("sp", new File(context.getDataDir(), "shared_prefs"));
        out.put(REST, context.getDataDir());
        File shared = context.getExternalFilesDir(null);
        if (shared != null) {
            out.put("ef", shared);
            out.put(SHARED_REST, shared.getParentFile());
        }
        return out;
    }

    /** Where an area's data waits: on the same storage as the area, as a rename does not go from one to another. */
    private static File stage(Context context, String area) {
        if (area.equals("ef") || area.equals(SHARED_REST)) {
            File shared = context.getExternalFilesDir(null);
            return shared == null ? null : new File(shared.getParentFile(), STAGE);
        }
        return new File(context.getDataDir(), STAGE);
    }

    /** Whether a name at the top of an area is not part of the app's data. */
    private static boolean left(String area, String name) {
        return OURS.contains(name) || area.equals(REST) && NOT_REST.contains(name)
                || area.equals(SHARED_REST) && NOT_SHARED_REST.contains(name);
    }

    /** Whether an area is the rest of a folder that has others in it. */
    private static boolean isRest(String area) {
        return area.equals(REST) || area.equals(SHARED_REST);
    }

    /** What a file is, or -1: links, which may lead anywhere, and whatever is neither a file nor a folder stay out. */
    private static int mode(File f) {
        try {
            return Os.lstat(f.getPath()).st_mode;
        } catch (ErrnoException e) {
            return -1;
        }
    }

    // ---- out

    /** How much data there is, how much room for more, and how the last restore ended: its id, and "ok" or what failed. */
    static Bundle about(Context context) throws IOException {
        long[] sum = new long[2];
        for (Map.Entry<String, File> area : areas(context).entrySet()) {
            for (String name : names(area.getValue())) {
                if (!left(area.getKey(), name)) {
                    measure(new File(area.getValue(), name), sum);
                }
            }
        }
        Bundle out = new Bundle();
        out.putLong("files", sum[0]);
        out.putLong("bytes", sum[1]);
        out.putLong("room", context.getDataDir().getUsableSpace());
        File result = Bootstrap.ownFile(context, "restore");
        if (result.isFile()) {
            out.putString("restore", text(result));
        }
        return out;
    }

    /** Adds the files under f to the sum: how many, and their bytes. */
    private static void measure(File f, long[] sum) {
        int mode = mode(f);
        if (OsConstants.S_ISDIR(mode)) {
            for (String name : names(f)) {
                measure(new File(f, name), sum);
            }
        } else if (OsConstants.S_ISREG(mode)) {
            sum[0]++;
            sum[1] += f.length();
        }
    }

    /** The names in a folder in order, none for one that is not there. */
    private static String[] names(File dir) {
        String[] out = dir.list();
        if (out == null) {
            return new String[0];
        }
        Arrays.sort(out);
        return out;
    }

    /** The app's data as a zip, to read. */
    static ParcelFileDescriptor read(final Context context) throws IOException {
        final ParcelFileDescriptor[] pipe = ParcelFileDescriptor.createReliablePipe();
        // The reader is another process, which gets its end once this has returned.
        new Thread(new Writer(context, pipe[1]), "arm32on64-data").start();
        return pipe[0];
    }

    /** Writes the data to a pipe; a named class, as d8 34 trips over anonymous ones from javac 21. */
    private static final class Writer implements Runnable {
        private final Context context;
        private final ParcelFileDescriptor to;

        Writer(Context context, ParcelFileDescriptor to) {
            this.context = context;
            this.to = to;
        }

        @Override
        public void run() {
            try {
                ZipOutputStream zip = new ZipOutputStream(new BufferedOutputStream(
                        new ParcelFileDescriptor.AutoCloseOutputStream(to), 1 << 16));
                try {
                    // As it is: the computer packs it tighter than a phone should spend time on, and counts the bytes.
                    zip.setLevel(Deflater.NO_COMPRESSION);
                    byte[] buffer = new byte[1 << 16];
                    StringBuilder unread = new StringBuilder();
                    for (Map.Entry<String, File> area : areas(context).entrySet()) {
                        // An entry for the area itself, empty or not: the data is put back as it is, an empty folder too.
                        add(zip, area.getValue(), area.getKey() + "/", 0, buffer, unread);
                        for (String name : names(area.getValue())) {
                            if (!left(area.getKey(), name)) {
                                addAll(zip, new File(area.getValue(), name), area.getKey() + "/" + name, buffer, unread);
                            }
                        }
                    }
                    // The files that could not be read, for the computer to tell.
                    zip.putNextEntry(new ZipEntry(END));
                    zip.write(unread.toString().getBytes(StandardCharsets.UTF_8));
                    zip.closeEntry();
                } finally {
                    zip.close();
                }
            } catch (Throwable t) {
                // The reader finds no end, and says so.
                Log.w(TAG, "taking the app's data out", t);
            }
        }
    }

    /** Adds a file, or a folder with what is in it. */
    private static void addAll(ZipOutputStream zip, File f, String name, byte[] buffer, StringBuilder unread)
            throws IOException {
        int mode = mode(f);
        if (OsConstants.S_ISDIR(mode)) {
            add(zip, f, name + "/", mode, buffer, unread);
            for (String inner : names(f)) {
                addAll(zip, new File(f, inner), name + "/" + inner, buffer, unread);
            }
        } else if (OsConstants.S_ISREG(mode)) {
            add(zip, f, name, mode, buffer, unread);
        }
    }

    /** Adds one entry, with its time and whether it is a program. */
    private static void add(ZipOutputStream zip, File f, String name, int mode, byte[] buffer, StringBuilder unread)
            throws IOException {
        InputStream in = null;
        if (!name.endsWith("/")) {
            try {
                in = new FileInputStream(f);
            } catch (IOException e) {
                // Gone since it was listed, or one the app keeps from itself: the rest still counts.
                Log.w(TAG, "left out of the data: " + f, e);
                if (f.exists()) {
                    unread.append(name).append('\n');
                }
                return;
            }
        }
        try {
            ZipEntry e = new ZipEntry(name);
            byte program = (byte) (in != null && (mode & OsConstants.S_IXUSR) != 0 ? 1 : 0);
            e.setExtra(ByteBuffer.allocate(13).order(ByteOrder.LITTLE_ENDIAN)
                    .putShort(EXTRA).putShort((short) 9).put(program).putLong(f.lastModified()).array());
            zip.putNextEntry(e);
            if (in != null) {
                copy(in, zip, buffer);
            }
            zip.closeEntry();
        } finally {
            if (in != null) {
                in.close();
            }
        }
    }

    /** The extra field of an entry (EXTRA), at its first byte; null when it has none. */
    private static ByteBuffer extra(ZipEntry e) {
        byte[] all = e.getExtra();
        if (all == null) {
            return null;
        }
        ByteBuffer in = ByteBuffer.wrap(all).order(ByteOrder.LITTLE_ENDIAN);
        while (in.remaining() >= 4) {
            short id = in.getShort();
            int size = in.getShort() & 0xffff;
            if (id == EXTRA && size >= 9 && in.remaining() >= size) {
                return in;
            }
            // Another one's.
            in.position(Math.min(in.limit(), in.position() + size));
        }
        return null;
    }

    private static long copy(InputStream in, OutputStream out, byte[] buffer) throws IOException {
        long sum = 0;
        for (int n = in.read(buffer); n >= 0; n = in.read(buffer)) {
            out.write(buffer, 0, n);
            sum += n;
        }
        return sum;
    }

    // ---- in

    /** Takes the zip that is written to what this returns, and unpacks it beside the app's data. */
    static ParcelFileDescriptor write(Context context) throws IOException {
        ParcelFileDescriptor[] pipe = ParcelFileDescriptor.createReliablePipe();
        int mine;
        synchronized (AppData.class) {
            mine = ++turn;
            whole = false;
            problem = null;
            files = bytes = 0;
        }
        synchronized (AppData.class) {
            unpacking = new Thread(new Reader(context, pipe[0], mine, unpacking), "arm32on64-data");
            unpacking.start();
        }
        return pipe[1];
    }

    /** Unpacks what comes through a pipe. */
    private static final class Reader implements Runnable {
        private final Context context;
        private final ParcelFileDescriptor from;
        private final int mine;
        private final Thread before;

        Reader(Context context, ParcelFileDescriptor from, int mine, Thread before) {
            this.context = context;
            this.from = from;
            this.mine = mine;
            this.before = before;
        }

        @Override
        public void run() {
            String wrong = null;
            try {
                InputStream in = new ParcelFileDescriptor.AutoCloseInputStream(from);
                try {
                    // One that was given up writes to the same place: it ends as its command does, which fed it.
                    if (before != null) {
                        before.join();
                    }
                    unpack(context, new BufferedInputStream(in, 1 << 16));
                    // On the disk before it counts as there: a phone that is switched off after that has all of it.
                    new ProcessBuilder("/system/bin/sync").start().waitFor();
                } finally {
                    in.close();
                }
            } catch (Throwable t) {
                Log.w(TAG, "taking data in", t);
                wrong = t.getMessage() == null ? t.toString() : t.getMessage();
            }
            synchronized (AppData.class) {
                if (mine == turn) {
                    problem = wrong;
                    whole = wrong == null;
                }
            }
        }
    }

    private static void unpack(Context context, InputStream from) throws IOException {
        // What an earlier copy left, which nothing would ever finish.
        clear(context);
        Map<String, File> areas = areas(context);
        ZipInputStream zip = new ZipInputStream(from);
        byte[] buffer = new byte[1 << 16];
        boolean end = false;
        for (ZipEntry e = zip.getNextEntry(); e != null; e = zip.getNextEntry()) {
            if (e.getName().equals(END)) {
                end = true;
                continue;
            }
            int slash = e.getName().indexOf('/');
            String area = slash < 0 ? "" : e.getName().substring(0, slash);
            // The shared storage may not be there, and another name is nothing an app has.
            if (!areas.containsKey(area)) {
                throw new IOException("this phone has no place for " + e.getName());
            }
            String path = e.getName().substring(slash + 1);
            File f = inside(new File(stage(context, area), NEW + "/" + area), path);
            String top = path.indexOf('/') < 0 ? path : path.substring(0, path.indexOf('/'));
            if (f == null || left(area, top)) {
                throw new IOException(e.getName() + " is not a file of an app's data");
            }
            File dir = e.isDirectory() ? f : f.getParentFile();
            if (!dir.isDirectory() && !dir.mkdirs()) {
                throw new IOException("cannot make " + dir);
            }
            long size = 0;
            if (!e.isDirectory()) {
                FileOutputStream out = new FileOutputStream(f);
                try {
                    size = copy(zip, out, buffer);
                } finally {
                    out.close();
                }
                ByteBuffer extra = extra(e);
                if (extra != null) {
                    if (extra.get() == 1 && !f.setExecutable(true)) {
                        Log.w(TAG, "not a program any more: " + f);
                    }
                    f.setLastModified(Math.max(extra.getLong(), 0));
                }
            }
            synchronized (AppData.class) {
                if (!e.isDirectory()) {
                    files++;
                    bytes += size;
                }
            }
        }
        if (!end) {
            throw new IOException("the data stopped before its end");
        }
    }

    /** The file of a path under a folder, the folder itself for an empty path; null for a path that leads out of it. */
    private static File inside(File dir, String path) {
        File f = dir;
        // Without the slash at the end of a folder's name.
        for (String part : path.split("/")) {
            if (part.equals(".") || part.equals("..") || part.indexOf('\0') >= 0) {
                return null;
            }
            f = part.isEmpty() ? f : new File(f, part);
        }
        return f;
    }

    /**
     * Says that all of the data was sent, so many files and bytes: the data goes in place at the app's next start. The id
     * is the caller's, who finds it again in the result.
     */
    static Bundle done(Context context, Bundle extras) throws IOException {
        String id = extras == null ? null : extras.getString("id");
        if (id == null || !id.matches("[0-9a-zA-Z]{1,40}")) {
            throw new IOException("no id was given");
        }
        synchronized (AppData.class) {
            if (problem != null) {
                // In the words adb has for a full phone, which has many here.
                boolean full = problem.contains("ENOSPC") || problem.contains("No space left");
                throw new IOException(full ? "No space left on device" : problem);
            }
            // The last bytes may still be on their way: the caller asks again.
            if (!whole || files != extras.getLong("files", -1) || bytes != extras.getLong("bytes", -1)) {
                throw new IOException(files + " files of " + bytes + " bytes are there");
            }
            Bootstrap.replace(new File(stage(context, "f"), READY), id);
            // Once: a second call finds no data on its way.
            whole = false;
        }
        return new Bundle();
    }

    private static String text(File f) throws IOException {
        byte[] all = new byte[(int) Math.min(f.length(), 4096)];
        InputStream in = new FileInputStream(f);
        try {
            int n = in.read(all);
            return new String(all, 0, Math.max(n, 0), StandardCharsets.UTF_8);
        } finally {
            in.close();
        }
    }

    // ---- in place

    /**
     * At the app's start: puts data that came in its place. Then this process ends, as parts of the app that run before
     * this may have read the old data already; the next start is one with the new data from its first line on.
     */
    static void finish(Context context) {
        File inside = stage(context, "f");
        if (!inside.exists()) {
            return;
        }
        File ready = new File(inside, READY);
        if (!ready.isFile()) {
            // A copy that was cut off.
            clear(context);
            return;
        }
        try {
            String id = text(ready);
            String said = "ok";
            File back = new File(inside, BACK);
            if (!back.isFile()) {
                try {
                    for (Map.Entry<String, File> area : areas(context).entrySet()) {
                        place(context, area.getKey(), area.getValue());
                    }
                } catch (Throwable t) {
                    Log.w(TAG, "putting data in place", t);
                    // Written first: a start after this one was cut off must not go forward from half way back.
                    Bootstrap.replace(back, t.getMessage() == null ? t.toString() : t.getMessage());
                }
            }
            if (back.isFile()) {
                said = text(back);
                for (Map.Entry<String, File> area : areas(context).entrySet()) {
                    putBack(context, area.getKey(), area.getValue());
                }
            }
            Log.i(TAG, "data put in place: " + said);
            Bootstrap.replace(Bootstrap.ownFile(context, "restore"), id + " " + said);
        } catch (Throwable t) {
            Log.w(TAG, "putting data in place", t);
        }
        // From here on it is done, whichever way it went.
        if (!ready.delete()) {
            Log.w(TAG, "cannot remove " + ready);
        }
        clear(context);
        Process.killProcess(Process.myPid());
    }

    /** Puts an area's new data in place. Each step is seen from what is where, so one that was cut off goes on. */
    private static void place(Context context, String area, File live) throws IOException {
        File stage = stage(context, area);
        File fresh = new File(stage, NEW + "/" + area);
        File old = new File(stage, OLD + "/" + area);
        // Not in the zip: it stays as it is. Or in place already.
        if (!fresh.isDirectory()) {
            return;
        }
        if (isRest(area)) {
            placeRest(area, live, fresh, old, new File(stage, area + OUT));
            return;
        }
        if (old.exists()) {
            // Cut off between the two renames: whatever is here was made since.
            remove(live);
        } else {
            // This phone's own settings go on from the old folder to the new one.
            for (String name : OURS) {
                File ours = new File(live, name);
                if (ours.exists()) {
                    rename(ours, new File(fresh, name));
                }
            }
            if (!live.exists() && !live.mkdirs()) {
                throw new IOException("cannot make " + live);
            }
            rename(live, old);
        }
        rename(fresh, live);
    }

    /** The same for the rest of a folder, name by name, as the folder itself stays; out says the old ones are set aside. */
    private static void placeRest(String area, File live, File fresh, File old, File out) throws IOException {
        if (!out.exists()) {
            for (String name : names(live)) {
                if (!left(area, name)) {
                    rename(new File(live, name), new File(old, name));
                }
            }
            // From here on what lies there is new.
            if (!out.createNewFile()) {
                throw new IOException("cannot make " + out);
            }
        }
        for (String name : names(fresh)) {
            File to = new File(live, name);
            remove(to);
            rename(new File(fresh, name), to);
        }
    }

    /** Takes an area's new data away again and puts the old in its place. */
    private static void putBack(Context context, String area, File live) {
        File stage = stage(context, area);
        File old = new File(stage, OLD + "/" + area);
        try {
            if (isRest(area)) {
                File out = new File(stage, area + OUT);
                if (out.exists()) {
                    for (String name : names(live)) {
                        if (!left(area, name)) {
                            remove(new File(live, name));
                        }
                    }
                    // What lies there from here on is old data again.
                    remove(out);
                }
                for (String name : names(old)) {
                    rename(new File(old, name), new File(live, name));
                }
                return;
            }
            // This phone's own go back from wherever they got to.
            File to = old.exists() ? old : live;
            for (File from : new File[] {new File(stage, NEW + "/" + area), live}) {
                for (String name : OURS) {
                    File ours = new File(from, name);
                    if (ours.exists() && !from.equals(to)) {
                        rename(ours, new File(to, name));
                    }
                }
            }
            if (old.exists()) {
                remove(live);
                rename(old, live);
            }
        } catch (Throwable t) {
            Log.w(TAG, "putting the old data back", t);
        }
    }

    private static void rename(File from, File to) throws IOException {
        File dir = to.getParentFile();
        if (!dir.isDirectory() && !dir.mkdirs()) {
            throw new IOException("cannot make " + dir);
        }
        if (!from.renameTo(to)) {
            throw new IOException("cannot move " + from + " to " + to);
        }
    }

    /** Removes the data on its way, and the old data that was set aside for it. */
    private static void clear(Context context) {
        for (String area : new String[] {"f", "ef"}) {
            File stage = stage(context, area);
            if (stage != null) {
                remove(stage);
            }
        }
    }

    /** Removes a file, or a folder with what is in it; a link goes by itself, never what it leads to. */
    private static void remove(File f) {
        int mode = mode(f);
        if (mode == -1) {
            return;
        }
        if (OsConstants.S_ISDIR(mode)) {
            for (String name : names(f)) {
                remove(new File(f, name));
            }
        }
        if (!f.delete()) {
            Log.w(TAG, "cannot remove " + f);
        }
    }
}
