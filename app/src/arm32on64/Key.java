package arm32on64;

import android.content.Context;
import android.net.Uri;

import java.io.ByteArrayInputStream;
import java.io.File;
import java.io.FileInputStream;
import java.io.FileOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.io.OutputStream;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.security.KeyFactory;
import java.security.PrivateKey;
import java.security.PublicKey;
import java.security.cert.CertificateFactory;
import java.security.spec.PKCS8EncodedKeySpec;
import java.util.Base64;
import java.util.Map;

/**
 * The signing key, as the command keeps it: one file in the app's own files, the private key and its certificate as PEM
 * (sign.Key). The first pack makes it; export writes it into a file sealed with a password, in the command's format, and
 * import takes such a file from here or from a computer. The app reads the file itself only to compare who signed an
 * app and to show the key to a packed app (Reach).
 */
final class Key {
    private Key() {
    }

    /** The key's file. */
    static File file(Context c) {
        return new File(new File(c.getFilesDir(), "key"), "signing-key.pem");
    }

    /**
     * Every key the app holds: the one it signs new apps with first, then those an import replaced, which the command
     * keeps beside it as .old, .old-2 and on, the newest of them first. Each still signs the apps installed with it.
     * A key imported back is in use and kept: it counts once, at the first place it has.
     */
    static java.util.List<File> all(Context c) {
        return all(file(c));
    }

    /** The keys beside this one, and itself. */
    static java.util.List<File> all(File now) {
        java.util.List<File> out = new java.util.ArrayList<File>();
        java.util.Set<String> seen = new java.util.HashSet<String>();
        if (now.isFile()) {
            out.add(now);
            seen.add(fingerprint(now));
        }
        java.util.List<File> kept = new java.util.ArrayList<File>();
        for (int n = 1;; n++) {
            File f = new File(now.getPath() + (n == 1 ? ".old" : ".old-" + n));
            if (!f.isFile()) {
                break;
            }
            kept.add(0, f);
        }
        for (File f : kept) {
            // One that cannot be read signs nothing, and has nothing to show or export.
            String fp = fingerprint(f);
            if (!fp.isEmpty() && seen.add(fp)) {
                out.add(f);
            }
        }
        return out;
    }

    /** The key of those the app holds whose certificate signs an installed app now, or null for none of them. */
    static File forApp(Context c, String pkg) {
        for (File f : all(c)) {
            if (Apps.signedWith(c, pkg, publicKey(f))) {
                return f;
            }
        }
        return null;
    }

    /** A key's SHA-256, as the command and apksigner give it: of its own certificate, in lowercase hex; "" when unread. */
    static String fingerprint(File f) {
        try {
            byte[] cert = block(read(f), "CERTIFICATE");
            byte[] d = java.security.MessageDigest.getInstance("SHA-256").digest(cert);
            StringBuilder s = new StringBuilder();
            for (byte x : d) {
                s.append(Character.forDigit(x >> 4 & 0xF, 16)).append(Character.forDigit(x & 0xF, 16));
            }
            return s.toString();
        } catch (Exception e) {
            return "";
        }
    }

    /** The PEM block of a kind, decoded, or null. */
    static byte[] block(String pem, String kind) {
        String begin = "-----BEGIN " + kind + "-----", end = "-----END " + kind + "-----";
        int a = pem.indexOf(begin), b = pem.indexOf(end);
        if (a < 0 || b < a) {
            return null;
        }
        return Base64.getMimeDecoder().decode(pem.substring(a + begin.length(), b));
    }

    /** The public key of the key's own certificate, or null where there is no key yet or it cannot be read. */
    static PublicKey publicKey(File f) {
        try {
            byte[] cert = block(read(f), "CERTIFICATE");
            if (cert == null) {
                return null;
            }
            return CertificateFactory.getInstance("X.509").generateCertificate(new ByteArrayInputStream(cert)).getPublicKey();
        } catch (Exception e) {
            return null;
        }
    }

    /** The private key, to sign with. */
    static PrivateKey privateKey(File f) throws Exception {
        byte[] der = block(read(f), "PRIVATE KEY");
        if (der == null) {
            throw new IOException(Say.t("no_key_file"));
        }
        return KeyFactory.getInstance("RSA").generatePrivate(new PKCS8EncodedKeySpec(der));
    }

    private static String read(File f) throws IOException {
        return new String(Files.readAllBytes(f.toPath()), StandardCharsets.US_ASCII);
    }

    /**
     * Exports the key into the document chosen, or imports the key in it, with the password, through the command; says
     * how it went as a message for the sheet.
     */
    static Home.Ask move(Context c, boolean export, Uri doc, String password, File keyFile) throws Exception {
        Tool t = new Tool(new File(c.getApplicationInfo().nativeLibraryDir), c.getFilesDir(), c.getCacheDir());
        File dir = new File(c.getCacheDir(), "key");
        Job.delete(dir);
        if (!dir.mkdirs()) {
            throw new IOException("cannot make " + dir);
        }
        File f = new File(dir, "arm32on64-signing-key.json");
        try {
            if (export) {
                // The key asked for, the one in use or one kept, as the command keeps and reads them.
                Tool.Result r = t.run(Tool.args("key", "export", "--json", f.getPath()), password, null, keyFile == null ? t.key : keyFile);
                if (r.status != 0) {
                    Picked.gone(c, doc, false);
                    return Home.Ask.message(Say.t("export_title"), r.error(), true);
                }
                OutputStream to = null;
                try {
                    to = c.getContentResolver().openOutputStream(doc, "wt");
                    copy(new FileInputStream(f), to);
                } catch (IOException e) {
                    Picked.gone(c, doc, to != null);
                    throw e;
                }
                return Home.Ask.message(Say.t("exported"), Say.t("exported_words"), false);
            }
            copy(c.getContentResolver().openInputStream(doc), new FileOutputStream(f));
            Tool.Result r = t.run(Tool.args("key", "import", "--json", f.getPath()), password, null);
            if (r.status != 0) {
                return Home.Ask.message(Say.t("import_title"), r.error(), true);
            }
            Map<String, Object> got = r.json();
            return Home.Ask.message(Say.t("imported"), Say.imported(Json.text(got, "fingerprint"), !Json.text(got, "replaced").isEmpty()), false);
        } finally {
            Job.delete(dir);
        }
    }

    private static void copy(InputStream in, OutputStream out) throws IOException {
        if (in == null || out == null) {
            throw new IOException(Say.t("cannot_read"));
        }
        try {
            byte[] b = new byte[1 << 16];
            int n;
            while ((n = in.read(b)) > 0) {
                out.write(b, 0, n);
            }
        } finally {
            in.close();
            out.close();
        }
    }
}
