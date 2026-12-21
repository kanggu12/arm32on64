package arm32on64;

import android.app.PendingIntent;
import android.content.ContentProviderClient;
import android.content.Context;
import android.database.Cursor;
import android.net.Uri;
import android.os.Bundle;
import android.os.ParcelFileDescriptor;
import android.os.Process;

import java.io.File;
import java.util.ArrayList;
import java.util.List;

/**
 * A packed app's door for the holder of its key (the bootstrap's Owner): the app asks a question, this app signs it
 * with the key it packs with, and is let in for a minute, to open the app's settings panel and read its reports.
 */
final class Reach {
    private final Context c;
    private final String pkg;
    private final File key;
    private final Uri base;

    Reach(Context c, String pkg, File key) {
        this.c = c;
        this.pkg = pkg;
        this.key = key;
        base = Uri.parse("content://" + pkg + Apps.OWNER);
    }

    /**
     * Whether the app has the door at all, its own: one packed by 0.6.0 and later. A provider's name is any app's to take
     * first, so one of that name in another package is none.
     */
    static boolean has(Context c, String pkg) {
        android.content.pm.ProviderInfo pi = c.getPackageManager().resolveContentProvider(pkg + Apps.OWNER, 0);
        return pi != null && pkg.equals(pi.packageName);
    }

    /** Whether a question is one the door asks: 32 bytes in hex, and nothing else to sign. */
    static boolean question(String q) {
        return q != null && q.matches("[0-9a-f]{64}");
    }

    /**
     * The provider, once it has let this app in. Before anything is signed or sent: the door is the app's own, and the
     * app is signed with the key this app signs with.
     */
    private ContentProviderClient in() throws Exception {
        if (!has(c, pkg)) {
            throw new IllegalStateException(Say.t("reach_none"));
        }
        if (!Apps.signedWith(c, pkg, Key.publicKey(key))) {
            throw new SecurityException(Say.t("why_other_key"));
        }
        ContentProviderClient cp = c.getContentResolver().acquireUnstableContentProviderClient(base);
        if (cp == null) {
            throw new IllegalStateException(Say.t("reach_none"));
        }
        try {
            prove(cp);
            return cp;
        } catch (Exception e) {
            cp.close();
            throw e;
        }
    }

    /** Answers the app's question with the key: let in for a minute. */
    private void prove(ContentProviderClient cp) throws Exception {
        Bundle q = cp.call("ask", null, null);
        String question = q == null ? null : q.getString("question");
        if (!question(question)) {
            throw new IllegalStateException(Say.t("reach_none"));
        }
        Bundle answer = new Bundle();
        answer.putByteArray("signature", Proof.sign(Key.privateKey(key), Proof.message(pkg, Process.myUid(), question)));
        cp.call("answer", null, answer);
    }

    /** Hears how many bytes went. */
    interface Count {
        void add(long n);
    }

    /**
     * Copies an expansion file into the app's own folder, through the app: beside the one there, then in its place once
     * the app has read it through and its SHA-256 is the one of the bytes sent, as a copy from a computer goes.
     */
    void obb(String name, long size, java.io.InputStream from, Count count) throws Exception {
        ContentProviderClient cp = in();
        try {
            String arg = Uri.encode(name);
            // Clears a copy that was cut off, and says what is there.
            cp.call("obb", arg, null);
            java.security.MessageDigest sha = java.security.MessageDigest.getInstance("SHA-256");
            ParcelFileDescriptor fd = cp.openFile(Uri.parse(base + "/obb/" + Uri.encode(name + ".part")), "w");
            if (fd == null) {
                throw new java.io.IOException(Say.t("cannot_write") + ": " + name);
            }
            java.io.OutputStream out = new ParcelFileDescriptor.AutoCloseOutputStream(fd);
            try {
                byte[] b = new byte[1 << 16];
                int n;
                while ((n = from.read(b)) > 0) {
                    out.write(b, 0, n);
                    sha.update(b, 0, n);
                    count.add(n);
                }
            } finally {
                out.close();
            }
            StringBuilder hex = new StringBuilder();
            for (byte x : sha.digest()) {
                hex.append(Character.forDigit(x >> 4 & 0xF, 16)).append(Character.forDigit(x & 0xF, 16));
            }
            Bundle done = new Bundle();
            done.putLong("size", size);
            done.putString("sha256", hex.toString());
            // A large file takes longer than the minute the app lets this one in for: shown again, then put in place,
            // asked again while its last bytes are still on their way.
            for (int i = 0;; i++) {
                prove(cp);
                try {
                    cp.call("obb-done", arg, done);
                    return;
                } catch (IllegalStateException e) {
                    String m = String.valueOf(e.getMessage());
                    if (!m.contains(" bytes of ") || i >= 40) {
                        throw e;
                    }
                    Thread.sleep(250);
                }
            }
        } finally {
            cp.close();
        }
    }

    /** The app's settings panel, to start. */
    PendingIntent panel() throws Exception {
        ContentProviderClient cp = in();
        try {
            Bundle b = cp.call("panel", null, null);
            Object pi = b == null ? null : pi(b);
            // The app's own panel, made by the app: nothing else is started with this app's leave.
            if (!(pi instanceof PendingIntent) || !pkg.equals(((PendingIntent) pi).getCreatorPackage())) {
                throw new IllegalStateException(Say.t("reach_none"));
            }
            return (PendingIntent) pi;
        } finally {
            cp.close();
        }
    }

    @SuppressWarnings("deprecation")
    private static Object pi(Bundle b) {
        return b.getParcelable("panel");
    }

    /** One report file: its name in the app's report folder, and its size. */
    static final class Entry {
        final String name;
        final long size;

        Entry(String name, long size) {
            this.name = name;
            this.size = size;
        }
    }

    /** The app's reports, read one by one into what reads them. */
    interface Reader {
        void read(String name, ParcelFileDescriptor fd) throws Exception;
    }

    /** Lists the reports, newest names first, and hands each to the reader. */
    List<Entry> reports(Reader reader) throws Exception {
        ContentProviderClient cp = in();
        List<Entry> out = new ArrayList<Entry>();
        try {
            Cursor cur = cp.query(Uri.withAppendedPath(base, "report"), null, null, null, null);
            if (cur != null) {
                try {
                    while (cur.moveToNext()) {
                        out.add(new Entry(cur.getString(0), cur.getLong(1)));
                    }
                } finally {
                    cur.close();
                }
            }
            for (Entry f : out) {
                if (!Report.takes(f.name)) {
                    continue;
                }
                ParcelFileDescriptor fd = cp.openFile(Uri.parse(base + "/report/" + Uri.encode(f.name, "/")), "r");
                if (fd == null) {
                    continue;
                }
                try {
                    reader.read(f.name, fd);
                } finally {
                    fd.close();
                }
            }
        } finally {
            cp.close();
        }
        return out;
    }
}
