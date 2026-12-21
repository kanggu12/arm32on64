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
    static Home.Ask move(Context c, boolean export, Uri doc, String password) throws Exception {
        Tool t = new Tool(new File(c.getApplicationInfo().nativeLibraryDir), c.getFilesDir(), c.getCacheDir());
        File dir = new File(c.getCacheDir(), "key");
        Job.delete(dir);
        if (!dir.mkdirs()) {
            throw new IOException("cannot make " + dir);
        }
        File f = new File(dir, "arm32on64-signing-key.json");
        try {
            if (export) {
                Tool.Result r = t.run(Tool.args("key", "export", "--json", f.getPath()), password, null);
                if (r.status != 0) {
                    return Home.Ask.message(Say.t("export_title"), r.error(), true);
                }
                copy(new FileInputStream(f), c.getContentResolver().openOutputStream(doc, "wt"));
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
