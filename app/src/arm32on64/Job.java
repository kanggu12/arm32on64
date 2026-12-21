package arm32on64;

import android.content.ContentResolver;
import android.content.Context;
import android.content.pm.PackageInfo;
import android.content.pm.PackageManager;
import android.database.Cursor;
import android.net.Uri;
import android.os.Environment;
import android.os.Handler;
import android.os.Looper;
import android.provider.OpenableColumns;
import android.util.Log;

import java.io.File;
import java.io.FileInputStream;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.util.ArrayList;
import java.util.Enumeration;
import java.util.List;
import java.util.Map;
import java.util.Properties;
import java.util.zip.ZipEntry;
import java.util.zip.ZipFile;
import java.util.zip.ZipOutputStream;

/**
 * One app on its way in: the file a person gave, read into the app's cache, what the command says it is, and then its
 * pack, its install and its expansion files, step by step. There is one at a time. What it is at is kept in a file, so
 * that the import sheet comes back after Android ended the app, as it does when the person allows it to install apps.
 */
final class Job {
    /** The most a document may be: no app file comes near it, and a document that never ends stops there. */
    static final long MOST = 8L << 30;
    /** The room a copy leaves on the phone, at the least. */
    static final long ROOM = 256L << 20;
    /** Where it is: reading the file, ready to pack, packing, installing, copying expansion files, done, failed. */
    static final int READING = 0, READY = 1, PACKING = 2, INSTALLING = 3, COPYING = 4, DONE = 5, FAILED = 6;
    /** What is done with it: packed and installed, installed as it is, or packed into a file the person chose. */
    static final int INSTALL = 0, AS_IS = 1, TO_FILE = 2;

    private static final String TAG = "arm32on64";
    /** The one there is, or null. */
    private static Job now;
    /** Who shows it: the screen in front, told on its own thread. */
    private static Listener listener;
    private static final Handler MAIN = new Handler(Looper.getMainLooper());

    /** Hears a job change. */
    interface Listener {
        void changed(Job job);
    }

    final File dir;
    final Context app;
    /** The command, which a stop ends. */
    private final Tool tool;
    volatile int stage = READING;
    volatile int mode = INSTALL;
    /** The file's name as the person knows it. */
    volatile String source = "";
    /** What a person gave, to read it again should the app end before it is read. */
    volatile List<Uri> given = new ArrayList<Uri>();
    /** The app file in the cache, and the expansion files picked with it beside it. */
    volatile File input;
    /** What inspect said, its icon, and the app it is, when it is installed already. */
    volatile Map<String, Object> info;
    volatile File icon;
    /** The step under way and how far it is: the command's names, then Installing, Saving and Copying. */
    volatile String step = "";
    volatile long done, total;
    volatile boolean bytes;
    /** What pack gave, the install's session, and whether it replaced an app that was there. */
    volatile Map<String, Object> packed;
    volatile int session = -1;
    /** Whether Android has all of the install's APKs, and will answer. */
    volatile boolean sent;
    /** Whether the job was read from the cache: the app's process that began it, and what ran there, ended. */
    private volatile boolean kept;
    /** Counts the runs of go(), a stop and a give-up too: work of an earlier one changes nothing any more. */
    private volatile int run;
    /**
     * Android's question to install, kept until its answer comes: the screen asks it again when it comes back to the
     * front after the person left it, and the question with it. Null when there is none.
     */
    volatile android.content.Intent asked;
    /** Whether Android asked the person for this install: a question that ended with the app's process is asked anew. */
    volatile boolean questioned;
    /** Whether the app's screen went away while the question was out, which is then asked again. */
    volatile boolean left;
    /**
     * What to do once the person has allowed installing apps in Android's settings, for this file: a mode, or -1. It is
     * the job's own, so that another file never goes on in its place.
     */
    volatile int afterAllow = -1;
    volatile boolean updated;
    /** The expansion files copied. */
    final List<String> obbsCopied = new ArrayList<String>();
    /** Why it failed, in a sentence, and the first words for it. */
    volatile String error = "";
    volatile String failedAt = "";

    private Job(Context app, File dir) {
        this.app = app.getApplicationContext();
        this.dir = dir;
        tool = new Tool(new File(this.app.getApplicationInfo().nativeLibraryDir), this.app.getFilesDir(), this.app.getCacheDir());
    }

    /** The job there is, the one kept in the cache after the app was ended, or null. */
    static synchronized Job current(Context c) {
        if (now == null) {
            now = load(c);
        }
        return now;
    }

    /** Lets the screen hear of changes, or stop hearing them with null. */
    static synchronized void listen(Listener l) {
        listener = l;
    }

    /** When the bar was last told of bytes, in milliseconds of the clock that only goes forward. */
    private long toldAt;

    /**
     * Whether the bar is due another look at the bytes: four times a second, however fast they come. Each look saves
     * the job and draws the sheet again, and a phone reading a fast document hundreds of times a second would do
     * little else, nor let TalkBack or a test read the screen.
     */
    synchronized boolean due() {
        long now = System.nanoTime() / 1000000;
        if (now - toldAt < 250) {
            return false;
        }
        toldAt = now;
        return true;
    }

    /** Tells the screen, on its thread. */
    void changed() {
        save();
        final Job j = this;
        MAIN.post(new Tell(j));
    }

    /** Tells whoever listens now. */
    private static final class Tell implements Runnable {
        private final Job job;

        Tell(Job job) {
            this.job = job;
        }

        @Override
        public void run() {
            Listener l;
            synchronized (Job.class) {
                l = listener;
            }
            if (l != null) {
                l.changed(job);
            }
        }
    }

    /** Ends the job there is and clears its files. */
    static synchronized void clear(Context c) {
        File jobs = new File(c.getCacheDir(), "jobs");
        if (now != null) {
            now.tool().stop();
        }
        now = null;
        delete(jobs);
    }

    /** Starts a job for what a person gave: an app file, or several APKs of one app, with expansion files or without. */
    static synchronized Job start(Context c, List<Uri> uris) {
        clear(c);
        File dir = new File(new File(c.getCacheDir(), "jobs"), Long.toString(System.currentTimeMillis()));
        Job j = new Job(c, dir);
        j.given = uris;
        now = j;
        j.save();
        new Thread(new Read(j, uris), "arm32on64 read").start();
        return j;
    }

    /** The command, for this app. */
    Tool tool() {
        return tool;
    }

    // ---- reading what was given

    /** Copies the files in and has the command say what they are. */
    private static final class Read implements Runnable {
        private final Job job;
        private final List<Uri> uris;

        Read(Job job, List<Uri> uris) {
            this.job = job;
            this.uris = uris;
        }

        @Override
        public void run() {
            try {
                job.read(uris);
            } catch (Throwable t) {
                Log.w(TAG, "reading", t);
                job.unread(t.getMessage() == null ? t.toString() : t.getMessage());
            }
        }
    }

    /** Fails to read what was given, and lets go of what was read of it: it may be gigabytes, on a phone that is full. */
    private void unread(String why) {
        input = null;
        delete(new File(dir, "in"));
        fail("read", why);
    }

    private void read(List<Uri> uris) throws IOException, InterruptedException {
        File in = new File(dir, "in");
        if (!in.isDirectory() && !in.mkdirs()) {
            throw new IOException("cannot make " + in);
        }
        ContentResolver cr = app.getContentResolver();
        List<File> apks = new ArrayList<File>();
        File file = null;
        long all = 0;
        for (Uri u : uris) {
            // An address of a file of this app's own, or another app's, is none to read: the files of the shared storage
            // alone, and documents other apps hand over.
            if (!Names.takes(u.getScheme(), u.getAuthority(), u.getPath(), app.getPackageName(), canonical(Environment.getExternalStorageDirectory()))) {
                throw new IOException(Say.t("not_here") + ": " + u);
            }
            // What is no app file is known by its name, before anything of it is read.
            String kind = Names.kind(Names.file(name(cr, u)));
            if (kind.isEmpty()) {
                throw new IOException(Say.t("not_app") + ": " + Names.file(name(cr, u)));
            }
            long size = size(cr, u);
            if (size > MOST) {
                throw new IOException(Say.t("too_big") + ": " + Names.file(name(cr, u)));
            }
            all += Math.max(0, size);
        }
        // Its name from now on, not only once it is read.
        source = name(cr, uris.get(0));
        step = "Reading";
        total = all;
        bytes = true;
        changed();
        for (Uri u : uris) {
            String name = Names.file(name(cr, u));
            File to = new File(in, name);
            copy(cr, u, to);
            String kind = Names.kind(name);
            if (kind.equals("apk")) {
                apks.add(to);
            } else if (kind.equals("bundle")) {
                if (file != null) {
                    throw new IOException(Say.t("one_app"));
                }
                file = to;
            } else if (!kind.equals("obb")) {
                throw new IOException(Say.t("not_app") + ": " + name);
            }
        }
        // Several APKs of one app: a bundle of them, as an .apks file is.
        if (file == null && apks.size() == 1) {
            file = apks.get(0);
        } else if (file == null && apks.size() > 1) {
            file = new File(in, "app.apks");
            bundle(apks, file);
        } else if (file != null && !apks.isEmpty()) {
            throw new IOException(Say.t("one_app"));
        }
        if (file == null) {
            throw new IOException(Say.t("no_app"));
        }
        input = file;
        source = uris.size() == 1 ? name(cr, uris.get(0)) : file.getName();
        Tool.Result r = tool().run(Tool.args("inspect", "--json", file.getPath()), null, null);
        if (r.status != 0) {
            unread(r.error());
            return;
        }
        // A package name is a file name here and there: one Android would not install is refused before any of that.
        if (!Names.packageName(Json.text(r.json(), "package"))) {
            unread(Say.t("bad_package") + ": " + Json.text(r.json(), "package"));
            return;
        }
        info = r.json();
        // The icon, where the app has one as a picture; one drawn as a vector has none to show.
        File png = new File(dir, "icon.png");
        tool().run(Tool.args("inspect", "--icon", png.getPath(), file.getPath()), null, null);
        icon = png.isFile() ? png : null;
        stage = READY;
        step = "";
        changed();
    }

    /** The name a document gives itself, or the last part of its address. */
    static String name(ContentResolver cr, Uri u) {
        Cursor c = null;
        try {
            c = cr.query(u, new String[] {OpenableColumns.DISPLAY_NAME}, null, null, null);
            // By its name: a provider may give its columns in another order, or more of them.
            int at = c == null ? -1 : c.getColumnIndex(OpenableColumns.DISPLAY_NAME);
            if (at >= 0 && c.moveToFirst() && !c.isNull(at)) {
                return c.getString(at);
            }
        } catch (RuntimeException e) {
            // A provider that cannot say: the address names it.
        } finally {
            if (c != null) {
                c.close();
            }
        }
        String last = u.getLastPathSegment();
        return last == null ? "app.apk" : last;
    }

    /** The size a document says it has, or -1. */
    private static long size(ContentResolver cr, Uri u) {
        Cursor c = null;
        try {
            c = cr.query(u, new String[] {OpenableColumns.SIZE}, null, null, null);
            int at = c == null ? -1 : c.getColumnIndex(OpenableColumns.SIZE);
            if (at >= 0 && c.moveToFirst() && !c.isNull(at)) {
                return c.getLong(at);
            }
        } catch (RuntimeException e) {
            // Not known: the bar shows what has come.
        } finally {
            if (c != null) {
                c.close();
            }
        }
        return -1;
    }

    /** Copies a document into a file, counting the bytes into the step. */
    private void copy(ContentResolver cr, Uri u, File to) throws IOException {
        InputStream in = cr.openInputStream(u);
        if (in == null) {
            throw new IOException(Say.t("cannot_read") + ": " + u);
        }
        boolean whole = false;
        try {
            OutputStream out = new FileOutputStream(to);
            try {
                byte[] b = new byte[1 << 16];
                int n;
                long got = 0;
                while ((n = in.read(b)) > 0) {
                    // Closed meanwhile: the job is gone, and so is what it read.
                    if (!current()) {
                        throw new IOException(Say.t("stopped"));
                    }
                    got += n;
                    // No more than an app file can be, nor than the room there is: a document may never end.
                    if (got > MOST) {
                        throw new IOException(Say.t("too_big") + ": " + to.getName());
                    }
                    if ((got & ((1 << 26) - 1)) < n && to.getUsableSpace() < ROOM) {
                        throw new IOException(Say.t("no_room"));
                    }
                    out.write(b, 0, n);
                    done += n;
                    // A few times a second is enough for a bar.
                    if (due()) {
                        changed();
                    }
                }
                whole = true;
            } finally {
                out.close();
            }
        } finally {
            in.close();
            if (!whole && to.exists() && !to.delete()) {
                Log.w(TAG, "cannot remove " + to);
            }
        }
    }

    /** Whether this is the job there is: one that was closed stops reading. */
    private boolean current() {
        synchronized (Job.class) {
            return now == this;
        }
    }

    /** A file's path with its links followed, or its path as it is where that cannot be had. */
    static String canonical(File f) {
        try {
            return f.getCanonicalPath();
        } catch (IOException e) {
            return f.getAbsolutePath();
        }
    }

    /** Puts APKs into a bundle file, each stored as it is. */
    private static void bundle(List<File> apks, File to) throws IOException {
        ZipOutputStream z = new ZipOutputStream(new FileOutputStream(to));
        try {
            byte[] b = new byte[1 << 16];
            for (File f : apks) {
                z.putNextEntry(new ZipEntry(f.getName()));
                FileInputStream in = new FileInputStream(f);
                try {
                    int n;
                    while ((n = in.read(b)) > 0) {
                        z.write(b, 0, n);
                    }
                } finally {
                    in.close();
                }
                z.closeEntry();
            }
        } finally {
            z.close();
        }
    }

    // ---- packing and installing

    /** What the app is to Android: its package name. */
    String pkg() {
        return info == null ? "" : Json.text(info, "package");
    }

    /** The app as installed on this phone, or null when it is not. */
    PackageInfo installed() {
        try {
            return app.getPackageManager().getPackageInfo(pkg(), 0);
        } catch (PackageManager.NameNotFoundException e) {
            return null;
        }
    }

    /**
     * Packs and installs it, installs it as it is, or packs it into the document chosen, in a thread of its own; says
     * whether it began, which it does not while another run goes on.
     */
    synchronized boolean go(int how, Uri to) {
        if (stage != READY && stage != FAILED) {
            return false;
        }
        mode = how;
        session = -1;
        sent = false;
        kept = false;
        afterAllow = -1;
        asked = null;
        questioned = false;
        error = "";
        failedAt = "";
        packed = null;
        updated = installed() != null;
        obbsCopied.clear();
        stage = how == AS_IS ? INSTALLING : PACKING;
        step = how == AS_IS ? "Installing" : "Reading";
        done = 0;
        total = 0;
        changed();
        new Thread(new Work(this, ++run, how, to), "arm32on64 pack").start();
        return true;
    }

    /** Whether a run of go() is over: stopped, given up, or its job cleared away. */
    private boolean over(int mine) {
        return run != mine || !current();
    }

    /** Takes a run on to its next stage and step, unless it is over. */
    private synchronized boolean next(int mine, int to, String name) {
        if (over(mine)) {
            return false;
        }
        stage = to;
        step = name;
        done = 0;
        total = 0;
        return true;
    }

    /** Stops a pack that runs: the command ends and clears what it wrote, and the job is ready again. */
    synchronized void stop() {
        if (stage == PACKING) {
            run++;
            stage = READY;
            step = "";
            tool.stop();
            changed();
        }
    }

    /** One run of go(): its number, what it does, and the document it writes where it does that. */
    private static final class Work implements Runnable, Session.Watch {
        private final Job job;
        private final int mine, how;
        private final Uri to;
        /** Whether the document was begun, and whether all of the packed file is in it. */
        private boolean begun, whole;

        Work(Job job, int mine, int how, Uri to) {
            this.job = job;
            this.mine = mine;
            this.how = how;
            this.to = to;
        }

        @Override
        public void run() {
            File out = new File(job.dir, "out-" + mine);
            try {
                job.work(this, out);
            } catch (Throwable t) {
                // One that was stopped or given up says so by itself.
                if (!job.over(mine)) {
                    Log.w(TAG, "packing", t);
                    job.fail(job.stage == INSTALLING ? "install" : "pack", t.getMessage() == null ? t.toString() : t.getMessage());
                }
            }
            // What it packed is in the session or the document by now, or for nothing.
            delete(out);
            // Stopped or failed: no empty or half file stays under the packed file's name.
            if (to != null && !whole) {
                Picked.gone(job.app, to, begun);
            }
        }

        @Override
        public void made(int id) {
            synchronized (job) {
                if (!job.over(mine)) {
                    job.session = id;
                }
            }
            // Kept at once: an install whose process ends here is known for one that was cut short.
            job.changed();
        }

        @Override
        public boolean stopped() {
            return job.over(mine);
        }

        @Override
        public void sent() {
            if (!job.over(mine)) {
                job.sent = true;
                job.changed();
            }
        }
    }

    private void work(Work w, File out) throws Exception {
        List<Session.Part> parts;
        if (w.how == AS_IS) {
            parts = Session.parts(input, Json.texts(info, "splits"));
        } else {
            if (!out.mkdirs()) {
                throw new IOException("cannot make " + out);
            }
            boolean bundle = !Json.texts(info, "splits").isEmpty();
            File packedFile = new File(out, bundle ? "app.apks" : "app.apk");
            // An app installed with a key this app keeps is packed with that key, which Android takes for its update; a
            // new one with the key in use.
            File key = installed() == null ? null : Key.forApp(app, pkg());
            Tool.Result r = tool().run(Tool.args("pack", "--json", "--steps", "--host-abi", Phone.packAbi(), "-o", packedFile.getPath(),
                    input.getPath()), null, new Steps(this, w.mine), key == null ? tool().key : key);
            // Stopped by the person: ready again already.
            if (over(w.mine)) {
                return;
            }
            if (r.status != 0) {
                fail("pack", r.error());
                return;
            }
            packed = r.json();
            if (w.how == TO_FILE) {
                if (!next(w.mine, PACKING, "Saving")) {
                    return;
                }
                total = packedFile.length();
                bytes = true;
                changed();
                save(packedFile, w);
                w.whole = true;
                if (next(w.mine, DONE, "")) {
                    changed();
                }
                return;
            }
            parts = Session.parts(packedFile, bundle ? Json.texts(packed, "files") : null);
        }
        if (!next(w.mine, INSTALLING, "Installing")) {
            return;
        }
        changed();
        Session.install(app, pkg(), parts, w);
        // The rest comes with Android's answer (installed).
    }

    /** Hears the command's steps. */
    private static final class Steps implements Tool.Steps {
        private final Job job;
        private final int mine;

        Steps(Job job, int mine) {
            this.job = job;
            this.mine = mine;
        }

        @Override
        public void step(String name, long done, long total, boolean bytes) {
            if (job.over(mine)) {
                return;
            }
            job.step = name;
            job.done = done;
            job.total = total;
            job.bytes = bytes;
            job.changed();
        }
    }

    /** Copies the packed file into the document the person chose. */
    private void save(File from, Work w) throws IOException {
        OutputStream out = app.getContentResolver().openOutputStream(w.to, "wt");
        if (out == null) {
            throw new IOException(Say.t("cannot_write"));
        }
        w.begun = true;
        try {
            InputStream in = new FileInputStream(from);
            try {
                byte[] b = new byte[1 << 16];
                int n;
                while ((n = in.read(b)) > 0) {
                    if (w.stopped()) {
                        throw new IOException(Say.t("stopped"));
                    }
                    out.write(b, 0, n);
                    done += n;
                    if (due()) {
                        changed();
                    }
                }
            } finally {
                in.close();
            }
        } finally {
            out.close();
        }
    }

    /** Whether it waits for Android's answer to the install of this session. */
    boolean waits(int id) {
        return stage == INSTALLING && id >= 0 && session == id;
    }

    /** Android's answer to the install: done, then the expansion files; or why not. */
    void installed(boolean ok, String message) {
        asked = null;
        if (!ok) {
            fail("install", message);
            return;
        }
        List<String> obbs = Json.texts(info, "obbs");
        if (obbs.isEmpty()) {
            stage = DONE;
            changed();
            return;
        }
        stage = COPYING;
        step = "Copying expansion files";
        changed();
        new Thread(new Copy(this, obbs), "arm32on64 obb").start();
    }

    private static final class Copy implements Runnable {
        private final Job job;
        private final List<String> obbs;

        Copy(Job job, List<String> obbs) {
            this.job = job;
            this.obbs = obbs;
        }

        @Override
        public void run() {
            try {
                job.copyObbs(obbs);
                job.stage = DONE;
                job.changed();
            } catch (Throwable t) {
                Log.w(TAG, "expansion files", t);
                job.fail("obb", t.getMessage() == null ? t.toString() : t.getMessage());
            }
        }
    }

    /**
     * Copies the expansion files to the app's folder in the shared storage, where it reads them: Android lets an app that
     * may install apps write there. Each goes in beside the one there under another name first, so that an app never
     * finds half of one.
     */
    private void copyObbs(List<String> obbs) throws Exception {
        ZipFile zip = Names.kind(input.getName()).equals("bundle") ? new ZipFile(input) : null;
        try {
            total = 0;
            done = 0;
            bytes = true;
            for (String name : obbs) {
                total += obbSize(zip, name);
            }
            // A packed app takes them itself, from the holder of its key: Android lets an installer into other apps'
            // folders only from its next start after it was allowed to install.
            File key = Key.forApp(app, pkg());
            if (Reach.has(app, pkg()) && key != null) {
                Reach r = new Reach(app, pkg(), key);
                for (String name : obbs) {
                    InputStream in = obbStream(zip, name);
                    try {
                        r.obb(name, obbSize(zip, name), in, new Counted(this));
                    } finally {
                        in.close();
                    }
                    obbsCopied.add(name);
                }
                return;
            }
            File folder = new File(Environment.getExternalStorageDirectory(), "Android/obb/" + pkg());
            if (!folder.isDirectory() && !folder.mkdirs()) {
                throw new IOException(Say.t("no_obb_folder") + ": " + folder);
            }
            for (String name : obbs) {
                File to = new File(folder, name);
                File part = new File(folder, name + ".part");
                InputStream in = obbStream(zip, name);
                try {
                    OutputStream out = new FileOutputStream(part);
                    try {
                        byte[] b = new byte[1 << 16];
                        int n;
                        while ((n = in.read(b)) > 0) {
                            out.write(b, 0, n);
                            done += n;
                            if (due()) {
                                changed();
                            }
                        }
                    } finally {
                        out.close();
                    }
                } finally {
                    in.close();
                }
                if (to.exists() && !to.delete() || !part.renameTo(to)) {
                    throw new IOException(Say.t("cannot_write") + ": " + to);
                }
                obbsCopied.add(name);
            }
        } finally {
            if (zip != null) {
                zip.close();
            }
        }
    }

    /** Counts the bytes of a copy into the step, a few times a second. */
    private static final class Counted implements Reach.Count {
        private final Job job;

        Counted(Job job) {
            this.job = job;
        }

        @Override
        public void add(long n) {
            job.done += n;
            if (job.due()) {
                job.changed();
            }
        }
    }

    /** An expansion file of the bundle, or the one that came beside the app file. */
    private InputStream obbStream(ZipFile zip, String name) throws IOException {
        if (zip == null) {
            return new FileInputStream(new File(input.getParentFile(), name));
        }
        ZipEntry e = obbEntry(zip, name);
        if (e == null) {
            throw new IOException(name);
        }
        return zip.getInputStream(e);
    }

    private long obbSize(ZipFile zip, String name) {
        if (zip == null) {
            return new File(input.getParentFile(), name).length();
        }
        ZipEntry e = obbEntry(zip, name);
        return e == null ? 0 : e.getSize();
    }

    /** The bundle's entry of an expansion file, found by its file name, where the bundle has it in any folder. */
    private static ZipEntry obbEntry(ZipFile zip, String name) {
        Enumeration<? extends ZipEntry> all = zip.entries();
        while (all.hasMoreElements()) {
            ZipEntry e = all.nextElement();
            String n = e.getName().replace('\\', '/');
            if (!e.isDirectory() && (n.equals(name) || n.endsWith("/" + name))) {
                return e;
            }
        }
        return null;
    }

    /** Fails: where, and why in the words of the command or of Android. */
    void fail(String where, String why) {
        failedAt = where;
        error = why == null ? "" : why;
        stage = FAILED;
        changed();
    }

    /** Whether it reads, packs, installs or copies now: another file waits until it is over. */
    boolean busy() {
        return stage == READING || stage == PACKING || stage == INSTALLING || stage == COPYING;
    }

    /** Back to where it can be packed again, after a stop or a failure. */
    void again() {
        if (info != null) {
            stage = READY;
            step = "";
            changed();
        }
    }

    /**
     * Gives up an install whose question is gone, or that the person closed: Android forgets the session, which nothing
     * would answer any more, and the job is ready again.
     */
    synchronized void abandon() {
        if (stage != INSTALLING) {
            return;
        }
        // What still writes the APKs writes no more, and asks nothing.
        run++;
        if (session >= 0) {
            try {
                app.getPackageManager().getPackageInstaller().abandonSession(session);
            } catch (RuntimeException e) {
                // Over already: nothing to give up.
                Log.i(TAG, "session " + session + ": " + e.getMessage());
            }
        }
        session = -1;
        asked = null;
        questioned = false;
        again();
    }

    /**
     * Whether an install was cut short by the end of the app's process: before Android had all of its APKs, or while
     * its question was out, which ended with the process. Nothing would come of it any more. One the person had said
     * yes to goes on without the app, and its answer comes.
     */
    boolean cut() {
        if (stage != INSTALLING || !kept || asked != null) {
            return false;
        }
        return session < 0 || !sent || !sessionThere() || questioned && sessionWaiting();
    }

    /** Whether the sessions of an ended process were looked for: once in each. */
    private static boolean swept;

    /**
     * Ends the install sessions of this app that no job knows, once in each process: one made just as the process before
     * ended, its number not kept yet, would hold the room of a whole app until Android forgets it days later.
     */
    static synchronized void sweep(Context c) {
        if (swept) {
            return;
        }
        swept = true;
        Job j = current(c);
        android.content.pm.PackageInstaller pi = c.getPackageManager().getPackageInstaller();
        for (android.content.pm.PackageInstaller.SessionInfo s : pi.getMySessions()) {
            if (j == null || j.session != s.getSessionId()) {
                try {
                    pi.abandonSession(s.getSessionId());
                } catch (RuntimeException e) {
                    // Over by now.
                }
            }
        }
    }

    /** Whether Android still has the session: one that ended has given its answer, or will not. */
    boolean sessionThere() {
        try {
            return session >= 0 && app.getPackageManager().getPackageInstaller().getSessionInfo(session) != null;
        } catch (RuntimeException e) {
            return false;
        }
    }

    /**
     * Whether the session waits for the person, and nothing else: Android has it and does no work on it. Once the person
     * said yes, Android installs it and it is active until the answer comes.
     */
    boolean sessionWaiting() {
        try {
            android.content.pm.PackageInstaller.SessionInfo info = session < 0 ? null
                    : app.getPackageManager().getPackageInstaller().getSessionInfo(session);
            Log.i(TAG, "session " + session + (info == null ? ": gone" : ": active " + info.isActive() + ", progress " + info.getProgress()));
            return info != null && !info.isActive();
        } catch (RuntimeException e) {
            return false;
        }
    }

    // ---- kept across the app's end

    /** Writes where it is into the job's folder, while it is the job there is: one cleared away leaves nothing behind. */
    private synchronized void save() {
        synchronized (Job.class) {
            if (now != this) {
                return;
            }
        }
        Properties p = new Properties();
        // A job that runs counts as ready again after an end: what ran with it ended too.
        int kept = stage == PACKING || stage == COPYING ? READY : stage;
        p.setProperty("stage", Integer.toString(kept));
        p.setProperty("mode", Integer.toString(mode));
        p.setProperty("source", source);
        p.setProperty("session", Integer.toString(session));
        p.setProperty("sent", Boolean.toString(sent));
        p.setProperty("questioned", Boolean.toString(questioned));
        p.setProperty("after-allow", Integer.toString(afterAllow));
        p.setProperty("updated", Boolean.toString(updated));
        p.setProperty("error", error);
        p.setProperty("failed", failedAt);
        if (input != null) {
            p.setProperty("input", input.getPath());
        }
        if (icon != null) {
            p.setProperty("icon", icon.getPath());
        }
        if (info != null) {
            p.setProperty("info", Json.write(info));
        }
        if (packed != null) {
            p.setProperty("packed", Json.write(packed));
        }
        try {
            if (!dir.isDirectory() && !dir.mkdirs()) {
                return;
            }
            FileOutputStream out = new FileOutputStream(new File(dir, "job"));
            try {
                p.store(out, null);
            } finally {
                out.close();
            }
        } catch (IOException e) {
            Log.w(TAG, "keeping the job", e);
        }
    }

    /** The job kept in the cache, or null. */
    private static Job load(Context c) {
        File[] dirs = new File(c.getCacheDir(), "jobs").listFiles();
        if (dirs == null || dirs.length != 1) {
            return null;
        }
        File f = new File(dirs[0], "job");
        Properties p = new Properties();
        try {
            FileInputStream in = new FileInputStream(f);
            try {
                p.load(in);
            } finally {
                in.close();
            }
            Job j = new Job(c, dirs[0]);
            j.stage = Integer.parseInt(p.getProperty("stage", "0"));
            j.mode = Integer.parseInt(p.getProperty("mode", "0"));
            j.source = p.getProperty("source", "");
            j.kept = true;
            j.session = Integer.parseInt(p.getProperty("session", "-1"));
            j.sent = Boolean.parseBoolean(p.getProperty("sent", "false"));
            j.questioned = Boolean.parseBoolean(p.getProperty("questioned", "false"));
            j.afterAllow = Integer.parseInt(p.getProperty("after-allow", "-1"));
            j.updated = Boolean.parseBoolean(p.getProperty("updated", "false"));
            j.error = p.getProperty("error", "");
            j.failedAt = p.getProperty("failed", "");
            String in2 = p.getProperty("input");
            j.input = in2 == null ? null : new File(in2);
            String icon = p.getProperty("icon");
            j.icon = icon == null ? null : new File(icon);
            if (p.getProperty("info") != null) {
                j.info = Json.object(Json.parse(p.getProperty("info")));
            }
            if (p.getProperty("packed") != null) {
                j.packed = Json.object(Json.parse(p.getProperty("packed")));
            }
            // What a pack had written when the app ended is of no use, may be as large as the app, and lies where the
            // next one writes.
            File[] left = dirs[0].listFiles();
            for (File x : left == null ? new File[0] : left) {
                if (x.getName().startsWith("out-")) {
                    delete(x);
                }
            }
            // Reading ended with the app: what was read is gone with its permission.
            if (j.stage == READING || j.input == null || !j.input.isFile() && j.stage != DONE) {
                delete(dirs[0]);
                return null;
            }
            return j;
        } catch (Exception e) {
            delete(dirs[0]);
            return null;
        }
    }

    /** Removes a file or a folder with all in it. */
    static void delete(File f) {
        File[] in = f.listFiles();
        if (in != null) {
            for (File x : in) {
                delete(x);
            }
        }
        if (f.exists() && !f.delete()) {
            Log.w(TAG, "cannot remove " + f);
        }
    }
}
