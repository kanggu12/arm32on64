package arm32on64;

import android.app.PendingIntent;
import android.content.Context;
import android.content.Intent;
import android.content.pm.PackageInstaller;
import android.os.Build;

import java.io.File;
import java.io.FileInputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.util.ArrayList;
import java.util.List;
import java.util.zip.ZipEntry;
import java.util.zip.ZipFile;

/**
 * Installs an app's APKs through Android's package installer, in one session: Android asks the person once, and
 * installs every APK of the app or none. Its answer comes to Done.
 */
final class Session {
    private Session() {
    }

    /** One APK to install: its name in the session and where its bytes are. */
    static final class Part {
        final String name;
        final long size;
        final File file;
        final String entry;

        Part(String name, long size, File file, String entry) {
            this.name = name;
            this.size = size;
            this.file = file;
            this.entry = entry;
        }

        /** Its bytes: the file, or its entry in the bundle file. */
        InputStream open(ZipFile zip) throws IOException {
            if (entry == null) {
                return new FileInputStream(file);
            }
            ZipEntry e = zip.getEntry(entry);
            if (e == null) {
                throw new IOException(entry);
            }
            return zip.getInputStream(e);
        }
    }

    /** The APKs of an app file: the file itself, or the entries named of the bundle it is, in their order. */
    static List<Part> parts(File file, List<String> entries) throws IOException {
        List<Part> out = new ArrayList<Part>();
        if (entries == null || entries.isEmpty()) {
            out.add(new Part("base.apk", file.length(), file, null));
            return out;
        }
        ZipFile zip = new ZipFile(file);
        try {
            int i = 0;
            for (String name : entries) {
                ZipEntry e = entry(zip, name);
                if (e == null) {
                    throw new IOException(file.getName() + ": " + name);
                }
                // Names unique in the session, in the order given: the base first.
                String base = name.substring(name.lastIndexOf('/') + 1);
                out.add(new Part(i++ + "-" + base, e.getSize(), file, e.getName()));
            }
        } finally {
            zip.close();
        }
        return out;
    }

    /**
     * A bundle's entry by its name, or by the file name of an entry in a folder (bundletool's splits/), as the command
     * names the APKs of a bundle.
     */
    static ZipEntry entry(ZipFile zip, String name) {
        ZipEntry e = zip.getEntry(name);
        if (e != null) {
            return e;
        }
        java.util.Enumeration<? extends ZipEntry> all = zip.entries();
        while (all.hasMoreElements()) {
            ZipEntry x = all.nextElement();
            String n = x.getName().replace('\\', '/');
            if (!x.isDirectory() && n.endsWith("/" + name)) {
                return x;
            }
        }
        return null;
    }

    /** Hears an install on its way, and says whether it goes on. */
    interface Watch {
        /** The session's number, before any of the APKs is in it: who gives the install up ends that session. */
        void made(int id);

        /** Whether the install was given up: no more is written then, and Android is not asked. */
        boolean stopped();

        /** Android has every APK, and answers from now on. */
        void sent();
    }

    /** Copies an APK's bytes into the session, as long as the install goes on. */
    static void pour(InputStream in, OutputStream out, Watch w) throws IOException {
        byte[] b = new byte[1 << 16];
        int n;
        while ((n = in.read(b)) > 0) {
            if (w.stopped()) {
                throw new java.io.InterruptedIOException(Say.t("stopped"));
            }
            out.write(b, 0, n);
        }
    }

    /** Writes the APKs into a new session and commits it. Android's answer goes to Done. */
    static void install(Context c, String pkg, List<Part> parts, Watch w) throws IOException {
        PackageInstaller pi = c.getPackageManager().getPackageInstaller();
        PackageInstaller.SessionParams params = new PackageInstaller.SessionParams(PackageInstaller.SessionParams.MODE_FULL_INSTALL);
        params.setAppPackageName(pkg);
        params.setInstallReason(android.content.pm.PackageManager.INSTALL_REASON_USER);
        // An update of an app this app installed goes in without a question, where Android allows it for the app's target.
        params.setRequireUserAction(PackageInstaller.SessionParams.USER_ACTION_NOT_REQUIRED);
        if (Build.VERSION.SDK_INT >= 33) {
            // A file of the person's, as Android tells apps from a store and from a file apart.
            params.setPackageSource(PackageInstaller.PACKAGE_SOURCE_LOCAL_FILE);
        }
        long all = 0;
        for (Part p : parts) {
            all += p.size;
        }
        params.setSize(all);
        int id = pi.createSession(params);
        PackageInstaller.Session s = null;
        boolean committed = false;
        ZipFile zip = null;
        try {
            w.made(id);
            s = pi.openSession(id);
            for (Part p : parts) {
                if (p.entry != null && zip == null) {
                    zip = new ZipFile(p.file);
                }
                OutputStream out = s.openWrite(p.name, 0, p.size);
                try {
                    InputStream in = p.open(zip);
                    try {
                        pour(in, out, w);
                    } finally {
                        in.close();
                    }
                    // On the disk before the session takes it.
                    s.fsync(out);
                } finally {
                    out.close();
                }
            }
            Intent answer = new Intent(c, Done.class).putExtra(Done.SESSION, id);
            // Changeable, as Android adds its answer to it; explicit, to this app's receiver alone.
            PendingIntent to = PendingIntent.getBroadcast(c, id, answer, PendingIntent.FLAG_MUTABLE | PendingIntent.FLAG_UPDATE_CURRENT);
            // Given up while the last of it was written: Android is not asked.
            if (w.stopped()) {
                throw new java.io.InterruptedIOException(Say.t("stopped"));
            }
            s.commit(to.getIntentSender());
            committed = true;
            w.sent();
        } finally {
            if (zip != null) {
                zip.close();
            }
            if (!committed) {
                try {
                    pi.abandonSession(id);
                } catch (RuntimeException e) {
                    // Ended already, by who gave the install up.
                }
            }
            if (s != null) {
                s.close();
            }
        }
    }
}
