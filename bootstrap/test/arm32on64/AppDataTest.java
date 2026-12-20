package arm32on64;

import android.content.Context;
import android.os.Bundle;
import android.os.ParcelFileDescriptor;
import android.os.Process;

import java.io.File;
import java.io.IOException;
import java.io.OutputStream;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.security.Permission;
import java.util.Arrays;
import java.util.TreeSet;
import java.util.concurrent.CountDownLatch;
import java.util.concurrent.TimeUnit;
import java.util.zip.ZipEntry;
import java.util.zip.ZipInputStream;
import java.util.zip.ZipOutputStream;

/**
 * Holds what AppData promises of data that comes in: whatever goes wrong while it goes in place, the app has all of the
 * old data or all of the new, at the latest after its next start. Each step that changes a file is made to fail, and the
 * app is ended before each of them. It writes and deletes in the folder it is given.
 */
public final class AppDataTest {
    /** The app's data: a file in each area, and two folders in the rest. */
    private static final String[] INSIDE = {"files/save", "databases/x.db", "shared_prefs/a.xml", "app_x/y", "app_z/y"};
    private static final String[] OUTSIDE = {"files/level", "saves/slot"};
    /** The same in the zip. */
    private static final String[] ENTRIES = {"f/save", "db/x.db", "sp/a.xml", "r/app_x/y", "r/app_z/y", "ef/level", "er/saves/slot"};
    private static final String STAGE = "arm32on64-restore";

    private static File base;
    private static int checks;

    private AppDataTest() {
    }

    // ---- what goes wrong

    /** Is asked by Java before anything is written, moved or deleted, and lets that go wrong. */
    @SuppressWarnings("removal")
    private static final class Trouble extends SecurityManager {
        /** Which of them, counted from 1; 0 for none. */
        int at;
        /** How: the app ends there, this one fails, this and all after it fail, or each that needs room on the phone. */
        String how = "";
        /** A later one that goes wrong too, while the first is being made good: 0 for none. */
        int then;
        /** Whether the app ends there; else that one fails. */
        boolean thenEnds;
        /** How many there were. */
        int seen;
        /** The thread it goes for, and what the test waits for when that one stands still. */
        Thread who;
        CountDownLatch stopped;

        @Override
        public void checkPermission(Permission p) {
        }

        @Override
        public void checkDelete(String file) {
            change(false);
        }

        @Override
        public void checkWrite(String file) {
            boolean room = false;
            for (StackTraceElement e : new Throwable().getStackTrace()) {
                // A rename and a delete work on a full phone.
                room |= e.getMethodName().equals("createNewFile") || e.getMethodName().equals("mkdir")
                        || e.getClassName().equals("java.io.FileOutputStream");
            }
            change(room);
        }

        private void change(boolean room) {
            if (Thread.currentThread() != who) {
                return;
            }
            seen++;
            if (how.equals("full") && room) {
                throw new SecurityException("No space left on device");
            }
            if (at == 0 || seen < at) {
                return;
            }
            if (how.equals("end") && seen == at || thenEnds && seen == then) {
                stopped.countDown();
                while (true) {
                    // As good as ended: this thread does nothing more.
                    try {
                        Thread.sleep(Long.MAX_VALUE);
                    } catch (InterruptedException e) {
                        continue;
                    }
                }
            }
            if (how.equals("one") && seen == at || how.equals("rest") || seen == then) {
                throw new SecurityException("step " + seen + " failed");
            }
        }
    }

    private static final Trouble trouble = new Trouble();

    /** Starts the app, with the trouble given, and returns how many steps there were. */
    private static int start(final Context app, String how, int at) throws Exception {
        final CountDownLatch over = new CountDownLatch(1);
        Thread t = new Thread(new Runnable() {
            @Override
            public void run() {
                try {
                    AppData.finish(app);
                } catch (SecurityException e) {
                    // Java's own way to fail goes further up than a phone's: the app ends there.
                } finally {
                    over.countDown();
                }
            }
        });
        t.setDaemon(true);
        trouble.who = t;
        trouble.how = how;
        trouble.at = at;
        trouble.seen = 0;
        trouble.stopped = over;
        t.start();
        check(over.await(20, TimeUnit.SECONDS), "the start did not end");
        trouble.who = null;
        return trouble.seen;
    }

    // ---- the app

    private static void put(File f, String text) throws IOException {
        f.getParentFile().mkdirs();
        Files.write(f.toPath(), text.getBytes(StandardCharsets.UTF_8));
    }

    private static String get(File f) throws IOException {
        return f.isFile() ? new String(Files.readAllBytes(f.toPath()), StandardCharsets.UTF_8) : null;
    }

    private static void wipe(File f) {
        File[] in = f.listFiles();
        if (in != null) {
            for (File x : in) {
                wipe(x);
            }
        }
        f.delete();
    }

    /** An app with data, and no databases yet, as many have none. */
    private static Context app() throws IOException {
        wipe(base);
        Context app = new Context(base);
        for (String name : INSIDE) {
            if (!name.startsWith("databases")) {
                put(new File(app.data, name), "old");
            }
        }
        for (String name : OUTSIDE) {
            put(new File(app.shared, name), "old");
        }
        put(new File(app.data, "files/arm32on64/settings"), "hud=on");
        put(new File(app.data, "cache/c"), "cache");
        return app;
    }

    /** What the app's own code writes as it starts, before ours runs. */
    private static void early(Context app) throws IOException {
        put(new File(app.data, "app_x/lock"), "early");
        put(new File(app.data, "files/early"), "early");
    }

    /** Sends data as the computer does, with so many files more, and says that all of it is there. */
    private static void send(Context app, int more) throws Exception {
        ParcelFileDescriptor to = AppData.write(app);
        ZipOutputStream zip = new ZipOutputStream(new ParcelFileDescriptor.AutoCloseOutputStream(to));
        long bytes = 0;
        for (int i = 0; i < ENTRIES.length + more; i++) {
            String name = i < ENTRIES.length ? ENTRIES[i] : "f/many/" + i;
            zip.putNextEntry(new ZipEntry(name));
            zip.write("new".getBytes(StandardCharsets.UTF_8));
            zip.closeEntry();
            bytes += 3;
        }
        zip.putNextEntry(new ZipEntry("end"));
        zip.closeEntry();
        // Writes the list of all entries, which has to find a reader too.
        zip.close();
        Bundle extras = new Bundle();
        extras.putString("id", "abc");
        extras.putLong("files", ENTRIES.length + more);
        extras.putLong("bytes", bytes);
        for (int i = 0; ; i++) {
            try {
                AppData.done(app, extras);
                break;
            } catch (IOException e) {
                check(i < 2000, "the data is never there: " + e.getMessage());
                Thread.sleep(1);
            }
        }
        // The answer may get lost: the same question again gets the same one.
        AppData.done(app, extras);
    }

    /** Which data the app has, "old" or "new", after it was looked at from all sides. */
    private static String whole(Context app, String when) throws IOException {
        String has = get(new File(app.data, "files/save"));
        check("old".equals(has) || "new".equals(has), when + ": files/save is " + has);
        for (String name : INSIDE) {
            String want = name.startsWith("databases") && has.equals("old") ? null : has;
            check(want == null ? get(new File(app.data, name)) == null : want.equals(get(new File(app.data, name))),
                    when + ": the app has " + has + " data, and " + name + " is " + get(new File(app.data, name)));
        }
        for (String name : OUTSIDE) {
            check(has.equals(get(new File(app.shared, name))), when + ": the app has " + has + " data, and the shared " + name
                    + " is " + get(new File(app.shared, name)));
        }
        check("hud=on".equals(get(new File(app.data, "files/arm32on64/settings"))), when + ": the phone's own settings are gone");
        check("cache".equals(get(new File(app.data, "cache/c"))), when + ": the cache is gone");
        check(!new File(app.data, STAGE).exists() && !new File(app.shared, STAGE).exists(), when + ": something is left behind");
        return has;
    }

    /** Takes the data out as the computer does: what is in it, and at the end the names of what is not. */
    private static TreeSet<String> read(Context app) throws IOException {
        TreeSet<String> out = new TreeSet<String>();
        ZipInputStream zip = new ZipInputStream(new ParcelFileDescriptor.AutoCloseInputStream(AppData.read(app)));
        for (ZipEntry e; (e = zip.getNextEntry()) != null; ) {
            if (!e.getName().equals("end")) {
                out.add(e.getName());
                continue;
            }
            for (String name : new String(zip.readAllBytes(), StandardCharsets.UTF_8).split("\n")) {
                if (!name.isEmpty()) {
                    out.add("not " + name);
                }
            }
        }
        zip.close();
        return out;
    }

    /** What is left out of the data is told, each by its name. */
    private static void testLeftOut() throws Exception {
        Context app = app();
        TreeSet<String> all = read(app);
        check(all.contains("f/save") && !all.toString().contains("not ") && !all.toString().contains("arm32on64"), "an app like any other gives " + all);
        // A link to a save, one that leads nowhere, one to a folder, and a file in the storage for the time before the unlock.
        Files.createSymbolicLink(new File(app.data, "files/last").toPath(), new File("save").toPath());
        Files.createSymbolicLink(new File(app.data, "files/lock").toPath(), new File("nothing").toPath());
        Files.createSymbolicLink(new File(app.data, "app_x/dir").toPath(), app.data.toPath());
        put(new File(app.createDeviceProtectedStorageContext().getDataDir(), "shared_prefs/a.xml"), "early");
        TreeSet<String> want = new TreeSet<String>(all);
        want.addAll(Arrays.asList("not f/last", "not r/app_x/dir", "not early/"));
        check(read(app).equals(want), "with links it gives " + read(app) + ", not " + want);
        // Caches there are nobody's data.
        app = app();
        put(new File(app.createDeviceProtectedStorageContext().getDataDir(), "cache/c"), "early");
        check(read(app).equals(all), "an early cache is told as " + read(app));
    }

    /** Makes a file in a folder whose name is no text to Java: a word as a game of the time before UTF-8 wrote it. */
    private static void unnamed(File dir) throws Exception {
        dir.mkdirs();
        shell("echo x > \"$1\"/$(printf 'caf\\351')", dir);
    }

    private static void shell(String command, File at) throws Exception {
        check(new ProcessBuilder("sh", "-c", command, "sh", at.getPath()).inheritIO().start().waitFor() == 0, command + " failed");
    }

    /** Files that Java cannot name do not keep data from coming in, the first time and the next, nor from being removed. */
    private static void testUnnamed() throws Exception {
        Context app = app();
        unnamed(new File(app.data, "files"));
        unnamed(new File(app.data, "files/deep/er"));
        unnamed(new File(app.data, "app_x"));
        unnamed(app.data);
        unnamed(new File(app.shared, "files"));
        // And a folder that the app closed to itself.
        put(new File(app.data, "files/closed/x"), "x");
        shell("chmod 0 \"$1\"", new File(app.data, "files/closed"));
        for (String time : new String[] {"the first time", "the next time"}) {
            send(app, 0);
            start(app, "", 0);
            check(whole(app, "names that are no text, " + time).equals("new"), "the new data is not there " + time + ": " + get(Bootstrap.ownFile(app, "restore")));
            check("abc ok".equals(get(Bootstrap.ownFile(app, "restore"))), time + " it says " + get(Bootstrap.ownFile(app, "restore")));
            // Such a file comes with the next save.
            unnamed(new File(app.data, "files/deep"));
            unnamed(new File(app.shared, "saves"));
        }
        // It goes back too when the new data does not get there.
        send(app, 0);
        start(app, "rest", 9);
        start(app, "", 0);
        start(app, "", 0);
        whole(app, "names that are no text, and a step that failed");
        shell("rm -rf \"$1\"", base);
    }

    /** A folder that the app may not write in is set aside like any other, and comes back as it was. */
    private static void testClosed() throws Exception {
        int kept = 0;
        for (int at = 0, steps = 0; at <= steps; at++) {
            Context app = app();
            File closed = new File(app.data, "app_closed");
            put(new File(closed, "save"), "old");
            shell("chmod 555 \"$1\"", closed);
            send(app, 0);
            int seen = start(app, "one", at);
            steps = at == 0 ? seen : steps;
            start(app, "", 0);
            start(app, "", 0);
            String when = "a closed folder, and a failure at step " + at + " of " + steps, has = whole(app, when);
            check(at != 0 || has.equals("new"), "a closed folder kept the new data out: " + get(Bootstrap.ownFile(app, "restore")));
            // It is not in the new data.
            check(has.equals("old") ? "old".equals(get(new File(closed, "save"))) : !closed.exists(), when + ": it is not with its data");
            if (has.equals("old")) {
                kept++;
                shell("[ \"$(stat -c %a \"$1\")\" = 555 ] && chmod 755 \"$1\"", closed);
            }
        }
        check(kept > 0, "the old data never came back");
    }

    /** What an earlier restore left and nothing can remove is never taken for this one's. */
    private static void testLeftBehind() throws Exception {
        Context app = app();
        unnamed(new File(app.data, STAGE + "/old/f"));
        String rm = AppData.rm;
        AppData.rm = "true";
        ParcelFileDescriptor to = AppData.write(app);
        try {
            ZipOutputStream zip = new ZipOutputStream(new ParcelFileDescriptor.AutoCloseOutputStream(to));
            zip.putNextEntry(new ZipEntry("f/save"));
            zip.closeEntry();
            zip.close();
        } catch (IOException e) {
            // Nobody reads it.
        }
        String said = "";
        for (int i = 0; i < 2000 && !said.startsWith("cannot remove"); i++) {
            try {
                Bundle extras = new Bundle();
                extras.putString("id", "abc");
                AppData.done(app, extras);
            } catch (IOException e) {
                said = e.getMessage();
                Thread.sleep(1);
            }
        }
        check(said.startsWith("cannot remove what an earlier restore left"), "it says " + said);
        start(app, "", 0);
        check("old".equals(get(new File(app.data, "files/save"))), "the data that was there is gone");
        AppData.rm = rm;
        shell("rm -rf \"$1\"", base);
    }

    /**
     * Data for the shared storage alone, which stages nowhere else, and given up before it was whole: what it left there
     * goes at the next start, and the data stays as it was.
     */
    private static void testSharedOnly() throws Exception {
        Context app = app();
        ParcelFileDescriptor to = AppData.write(app);
        ZipOutputStream zip = new ZipOutputStream(new ParcelFileDescriptor.AutoCloseOutputStream(to));
        for (String name : new String[] {"ef/level", "er/saves/slot"}) {
            zip.putNextEntry(new ZipEntry(name));
            zip.write("new".getBytes(StandardCharsets.UTF_8));
            zip.closeEntry();
        }
        // Without its end: the copy was cut off, and the app says so when it is told that all of it came.
        zip.close();
        String said = "";
        for (int i = 0; i < 2000 && !said.contains("before its end"); i++) {
            try {
                Bundle extras = new Bundle();
                extras.putString("id", "abc");
                AppData.done(app, extras);
            } catch (IOException e) {
                said = e.getMessage();
                Thread.sleep(1);
            }
        }
        check(said.contains("before its end"), "it says " + said);
        // As a phone has it then: the copy in the shared storage, and nothing in the app's own folder.
        check(new File(app.shared, STAGE + "/new/ef/level").isFile() && !new File(app.data, STAGE).exists(), "nothing was staged as on a phone");
        start(app, "", 0);
        check(whole(app, "a copy for the shared storage alone, given up").equals("old"), "the data changed");
    }

    private static void check(boolean ok, String otherwise) {
        checks++;
        if (!ok) {
            throw new AssertionError(otherwise);
        }
    }

    @SuppressWarnings({"removal", "deprecation"})
    public static void main(String[] args) throws Exception {
        base = new File(args[0]);
        AppData.sync = "sync";
        AppData.rm = "rm";
        System.setSecurityManager(trouble);

        testLeftOut();
        Context app = app();
        send(app, 0);
        int steps = start(app, "", 0);
        check(whole(app, "all well").equals("new"), "the new data is not there");
        check("abc ok".equals(get(Bootstrap.ownFile(app, "restore"))), "it says " + get(Bootstrap.ownFile(app, "restore")));
        check(Process.ended == 1, "the app did not end itself to start with the new data");
        testUnnamed();
        testLeftBehind();
        testSharedOnly();
        testClosed();

        // The list at the end of the zip is longer than what a pipe holds.
        app = app();
        send(app, 3000);
        start(app, "", 0);
        check(whole(app, "many files").equals("new"), "the new data is not there");

        // A full phone: all that is left to do works there.
        app = app();
        send(app, 0);
        start(app, "full", 0);
        check(whole(app, "a full phone").equals("new"), "a full phone kept the new data out");

        // Started before the shared storage is there: nothing happens until it is.
        app = app();
        send(app, 0);
        app.mounted = false;
        start(app, "", 0);
        check("old".equals(get(new File(app.data, "files/save"))), "half of the data went in place");
        app.mounted = true;
        start(app, "", 0);
        check(whole(app, "the shared storage came late").equals("new"), "the new data is not there");

        for (String how : new String[] {"end", "one", "rest"}) {
            int fresh = 0, silent = 0;
            for (int at = 1; at <= steps; at++) {
                String when = how + " at step " + at + " of " + steps;
                app = app();
                send(app, 0);
                start(app, how, at);
                // The next start, and one more for what that one had to leave.
                early(app);
                start(app, "", 0);
                start(app, "", 0);
                String has = whole(app, when);
                String said = get(Bootstrap.ownFile(app, "restore"));
                // Nothing at all only where writing that down is what failed.
                check(said == null ? !how.equals("end") : said.startsWith("abc ") && said.equals("abc ok") == has.equals("new")
                        && !said.contains("unfinished"), when + ": the app has " + has + " data and says " + said);
                silent += said == null ? 1 : 0;
                fresh += has.equals("new") ? 1 : 0;
            }
            System.out.println(how + ": " + steps + " steps, the new data after " + fresh + " of them, the old after " + (steps - fresh));
            check(fresh > 0 && silent <= 5, how + ": the new data " + fresh + " times, and no word " + silent + " times");
        }
        // One goes wrong, and another while the old data goes back.
        int pairs = 0;
        for (boolean ends : new boolean[] {false, true}) {
            trouble.thenEnds = ends;
            for (int at = 1; at <= steps; at++) {
                for (trouble.then = at + 1; ; trouble.then++) {
                    app = app();
                    send(app, 0);
                    int seen = start(app, "one", at);
                    if (seen < trouble.then) {
                        break;
                    }
                    int then = trouble.then;
                    trouble.then = 0;
                    early(app);
                    start(app, "", 0);
                    start(app, "", 0);
                    whole(app, "step " + at + " failed, and then step " + then + (ends ? " ended the app" : " too"));
                    trouble.then = then;
                    pairs++;
                }
                trouble.then = 0;
            }
        }
        System.out.println("two: " + pairs + " pairs of steps");
        System.out.println("AppDataTest: " + checks + " checks passed");
    }
}
