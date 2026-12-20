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
    /** There when some of the data belongs in the shared storage, which may not be there yet when the phone starts. */
    private static final String SHARED = "shared";
    /** Begins what the computer is told when some of the old data is not back in its place yet. */
    private static final String UNFINISHED = "unfinished: ";
    /** Stands for all of the storage for the time before the phone is unlocked, among the names of what is left out. */
    private static final String EARLY = "early/";
    /** Follows the name of a mark that was made while there was room for it, and that a rename puts up (prepare). */
    private static final String SPARE = ".spare";
    /** What arm32on64 itself keeps in an area, its folder and its preferences: a phone's own, in no backup. */
    private static final List<String> OURS = Arrays.asList("arm32on64", "arm32on64.xml", "arm32on64.xml.bak");
    /** What these folders have beside the rest: areas of their own, the caches, and what Android puts there. */
    private static final List<String> NOT_REST = Arrays.asList(
            "files", "databases", "shared_prefs", "cache", "code_cache", "no_backup", "lib", STAGE);
    private static final List<String> NOT_SHARED_REST = Arrays.asList("files", "cache", STAGE);
    /** What the storage for the time before the phone is unlocked has beside the app's data. */
    private static final List<String> NOT_EARLY = Arrays.asList("cache", "code_cache", "no_backup", "lib");
    /**
     * The number of a zip entry's extra field with what a zip has no place for that reads the same everywhere: one byte,
     * 1 for a program, and the time of the last change in milliseconds.
     */
    private static final short EXTRA = (short) 0xA432;

    /**
     * The programs that have everything written to the disk, and that remove what Java cannot name. The test, which runs on
     * no phone, names its own.
     */
    static String sync = "/system/bin/sync", rm = "/system/bin/rm";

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
                    // No area of a backup: only that there is something is told, as of Android's own backup.
                    long[] early = new long[2];
                    File dir = context.createDeviceProtectedStorageContext().getDataDir();
                    for (String name : names(dir)) {
                        if (!NOT_EARLY.contains(name)) {
                            measure(new File(dir, name), early);
                        }
                    }
                    if (early[0] > 0) {
                        unread.append(EARLY).append('\n');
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
        } else if (f.exists() || mode == -1 && Arrays.asList(names(f.getParentFile())).contains(f.getName())) {
            // A link to something, which may be a save by its other name, or a file whose name is no text to Java. One that
            // is gone by now, and a link that leads nowhere, are missed by nobody.
            unread.append(name).append('\n');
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
                    InputStream zip = new BufferedInputStream(in, 1 << 16);
                    unpack(context, zip);
                    // The list of all entries comes after the last one, and nobody reads it: whoever sends it would wait,
                    // and then find the pipe closed.
                    byte[] rest = new byte[1 << 16];
                    while (zip.read(rest) >= 0) {
                        continue;
                    }
                    // On the disk before it counts as there: a phone that is switched off after that has all of it.
                    new ProcessBuilder(sync).start().waitFor();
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
        for (String area : new String[] {"f", "ef"}) {
            File stage = stage(context, area);
            // Old data left there would be taken for this restore's own, and the data the app has now for half of the new.
            if (stage != null && mode(stage) != -1) {
                throw new IOException("cannot remove what an earlier restore left in " + stage);
            }
        }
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
        File ready = new File(stage(context, "f"), READY);
        synchronized (AppData.class) {
            // Said before, and the answer got lost on its way.
            if (ready.isFile() && text(ready).equals(id)) {
                return new Bundle();
            }
            if (problem != null) {
                // In the words adb has for a full phone, which has many here.
                boolean full = problem.contains("ENOSPC") || problem.contains("No space left");
                throw new IOException(full ? "No space left on device" : problem);
            }
            // The last bytes may still be on their way: the caller asks again.
            if (!whole || files != extras.getLong("files", -1) || bytes != extras.getLong("bytes", -1)) {
                throw new IOException(files + " files of " + bytes + " bytes are there");
            }
            prepare(context);
            Bootstrap.replace(ready, id);
            // Once: another id finds no data on its way.
            whole = false;
        }
        return new Bundle();
    }

    /**
     * Makes the folders and the marks that putting the data in place needs, while the phone still has room for them:
     * from here on it takes renames alone, which work on a full phone too.
     */
    private static void prepare(Context context) throws IOException {
        for (Map.Entry<String, File> area : areas(context).entrySet()) {
            File stage = stage(context, area.getKey());
            // Nothing for this area.
            if (!new File(stage, NEW + "/" + area.getKey()).isDirectory()) {
                continue;
            }
            folder(area.getValue());
            if (isRest(area.getKey())) {
                folder(new File(stage, OLD + "/" + area.getKey()));
                mark(new File(stage, area.getKey() + OUT + SPARE));
            } else {
                // Without the area's own folder in it, which says that the old data is set aside.
                folder(new File(stage, OLD));
            }
            if (area.getKey().equals("ef") || area.getKey().equals(SHARED_REST)) {
                mark(new File(stage(context, "f"), SHARED));
            }
        }
        mark(new File(stage(context, "f"), BACK + SPARE));
    }

    private static void folder(File dir) throws IOException {
        if (!dir.isDirectory() && !dir.mkdirs()) {
            throw new IOException("cannot make " + dir);
        }
    }

    /** Makes an empty file. */
    private static void mark(File f) throws IOException {
        if (!f.createNewFile() && !f.isFile()) {
            throw new IOException("cannot make " + f);
        }
    }

    /** Puts up a mark that prepare made. */
    private static void putUp(File mark) throws IOException {
        if (!new File(mark.getPath() + SPARE).renameTo(mark)) {
            mark(mark);
        }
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
            // Nothing waits. A copy of data for the shared storage alone, from a zip with nothing for the app's own folder,
            // stages there and nowhere else: given up before it was whole, it is of no use to anything now.
            File shared = stage(context, "ef");
            if (shared != null) {
                remove(shared);
            }
            return;
        }
        File ready = new File(inside, READY);
        if (!ready.isFile()) {
            // A copy that was cut off.
            clear(context);
            return;
        }
        if (new File(inside, SHARED).isFile() && context.getExternalFilesDir(null) == null) {
            // Half of the data would go in place: the next start has the shared storage.
            Log.w(TAG, "the data waits for the shared storage");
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
                    // First of all: a start after this one was cut off must not go forward from half way back.
                    putUp(back);
                    said = t.getMessage() == null ? t.toString() : t.getMessage();
                    try {
                        Bootstrap.replace(back, said);
                    } catch (Exception full) {
                        // The reason is for people, and this start knows it.
                        Log.w(TAG, "writing the reason down", full);
                    }
                }
            }
            boolean all = true;
            boolean isBack = back.isFile();
            if (isBack) {
                if (said.equals("ok")) {
                    said = text(back).isEmpty() ? "it was cut off" : text(back);
                }
                for (Map.Entry<String, File> area : areas(context).entrySet()) {
                    all &= putBack(context, area.getKey(), area.getValue());
                }
            }
            if (!all) {
                // What was set aside is the only copy there is: it stays, and the next start goes on from here.
                note(context, id + " " + UNFINISHED + said);
                return;
            }
            // What is of no use any more gives its room to the note.
            for (String area : new String[] {"f", "ef"}) {
                File stage = stage(context, area);
                if (stage != null) {
                    remove(new File(stage, isBack ? NEW : OLD));
                }
            }
            Log.i(TAG, "data put in place: " + said);
            note(context, id + " " + said);
        } catch (Throwable t) {
            // Nothing is known of how far it got: all of it stays for the next start.
            Log.w(TAG, "putting data in place", t);
            return;
        }
        // From here on it is done, whichever way it went.
        if (!ready.delete()) {
            Log.w(TAG, "cannot remove " + ready);
        }
        clear(context);
        Process.killProcess(Process.myPid());
    }

    /** Writes down how the restore ended, for the computer to ask. Without room it goes without. */
    private static void note(Context context, String said) {
        try {
            Bootstrap.replace(Bootstrap.ownFile(context, "restore"), said);
        } catch (Exception e) {
            Log.w(TAG, "writing down how the restore ended", e);
        }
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
                File ours = new File(live, name), to = new File(fresh, name);
                // There already when this was cut off after it: what is here was made since.
                if (ours.exists() && !to.exists()) {
                    rename(ours, to);
                }
            }
            folder(live);
            rename(live, old);
        }
        rename(fresh, live);
    }

    /** The same for the rest of a folder, name by name, as the folder itself stays; out says the old ones are set aside. */
    private static void placeRest(String area, File live, File fresh, File old, File out) throws IOException {
        if (!out.exists()) {
            for (String name : names(live)) {
                if (left(area, name)) {
                    continue;
                }
                File from = new File(live, name), to = new File(old, name);
                if (mode(from) == -1) {
                    // Its name is no text to Java, which cannot move it: it stays, beside the new data.
                    Log.w(TAG, "left where it is: " + from);
                } else if (mode(to) == -1) {
                    rename(from, to);
                } else {
                    // Set aside before this was cut off: what is here was made since, by code of the app that runs before
                    // this.
                    remove(from);
                }
            }
            // From here on what lies there is new.
            putUp(out);
        }
        for (String name : names(fresh)) {
            File to = new File(live, name);
            remove(to);
            rename(new File(fresh, name), to);
        }
    }

    /** Takes an area's new data away again and puts the old in its place, and reports whether all of it is there. */
    private static boolean putBack(Context context, String area, File live) {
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
                    // What lies there from here on is old data again: without this the next start would remove it.
                    if (!out.delete()) {
                        throw new IOException("cannot remove " + out);
                    }
                }
                for (String name : names(old)) {
                    File to = new File(live, name);
                    // Made since it was set aside.
                    remove(to);
                    rename(new File(old, name), to);
                }
                return true;
            }
            // This phone's own go back from wherever they got to.
            for (String name : OURS) {
                File ours = new File(stage, NEW + "/" + area + "/" + name), to = new File(old.exists() ? old : live, name);
                if (!ours.exists() && !to.exists()) {
                    // With the new data in place already. Where there is one in `to`, this one was made since.
                    ours = new File(live, name);
                }
                if (ours.exists() && !ours.equals(to)) {
                    remove(to);
                    rename(ours, to);
                }
            }
            if (old.exists()) {
                remove(live);
                rename(old, live);
            }
            return true;
        } catch (Throwable t) {
            Log.w(TAG, "putting the old data back", t);
            return false;
        }
    }

    private static void rename(File from, File to) throws IOException {
        folder(to.getParentFile());
        if (from.renameTo(to)) {
            return;
        }
        // A folder that the app may not write in moves to another one only once it may, and is as it was after that.
        int mode = mode(from);
        File at = from;
        if (mode != -1 && OsConstants.S_ISDIR(mode) && (mode & OsConstants.S_IWUSR) == 0) {
            try {
                at = from.setWritable(true) && from.renameTo(to) ? to : from;
            } finally {
                close(at, mode);
            }
        }
        if (at == from) {
            throw new IOException("cannot move " + from + " to " + to);
        }
    }

    /** Gives a folder the mode back that it had. */
    private static void close(File dir, int mode) {
        try {
            Os.chmod(dir.getPath(), mode & 07777);
        } catch (ErrnoException e) {
            Log.w(TAG, "closing " + dir, e);
        }
    }

    /** Removes the data on its way, and the old data that was set aside for it. */
    private static void clear(Context context) {
        // The one in the app's own folder last: a start after this was cut off looks for that one.
        for (String area : new String[] {"ef", "f"}) {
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
            // One that the app closed to itself opens first, or nothing in it can go.
            if ((mode & OsConstants.S_IRWXU) != OsConstants.S_IRWXU
                    && !(f.setReadable(true) & f.setWritable(true) & f.setExecutable(true))) {
                Log.w(TAG, "cannot open " + f);
            }
            for (String name : names(f)) {
                remove(new File(f, name));
            }
        }
        if (!f.delete()) {
            if (OsConstants.S_ISDIR(mode)) {
                sweep(f);
            }
            if (mode(f) != -1) {
                Log.w(TAG, "cannot remove " + f);
            }
        }
    }

    /** Removes a folder with files in it whose names are no text to Java, as old games in other scripts have them. */
    private static void sweep(File dir) {
        try {
            java.lang.Process p = new ProcessBuilder(rm, "-rf", dir.getPath()).redirectErrorStream(true).start();
            // Read to its end: it would wait for that with much to say.
            byte[] said = new byte[1 << 12];
            while (p.getInputStream().read(said) >= 0) {
                continue;
            }
            p.waitFor();
        } catch (IOException e) {
            Log.w(TAG, "removing " + dir, e);
        } catch (InterruptedException e) {
            Thread.currentThread().interrupt();
        }
    }
}
