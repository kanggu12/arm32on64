package arm32on64;

import java.io.File;
import java.io.FileInputStream;
import java.io.IOException;
import java.io.InputStream;
import java.security.MessageDigest;
import java.security.NoSuchAlgorithmException;
import java.util.HashMap;
import java.util.Map;

/**
 * What the provider checks of a copy of an expansion file before it takes the file's place (Bootstrap.placeObb): that
 * its bytes are those the computer sent, by their SHA-256, which the computer gives. The hash is then kept for the next
 * install, which copies nothing when the file there is the same. A copy that has as many bytes as were sent but not
 * those bytes would otherwise be kept under the hash of the right file, and never copied again. It reads no Android, so
 * a test can run it.
 */
final class Obb {
    /** What a copy whose bytes were not those sent was refused with, by its name, until another copy of it comes. */
    private static final Map<String, String> refused = new HashMap<String, String>();

    private Obb() {
    }

    /**
     * What the copy of that name was refused with, where it was and no other copy has come since; null otherwise. The
     * computer asks again for a while after a refusal, and hears the same reason, not that none of the bytes are there.
     */
    static synchronized String refused(String name, File part) {
        return part.exists() ? null : refused.get(name);
    }

    /** Forgets a refusal, as a new copy of the file begins. */
    static synchronized void forget(String name) {
        refused.remove(name);
    }

    /**
     * Checks that a whole copy has the bytes that were sent: their SHA-256 is hash, in lower-case hex. One that does not
     * is removed, of no use to anybody, and the caller hears why.
     */
    static void check(String name, File part, String hash) throws IOException {
        // Read from the disk, outside the lock: a file of gigabytes takes seconds.
        String got = sha256(part);
        synchronized (Obb.class) {
            if (got.equals(hash)) {
                refused.remove(name);
                return;
            }
            // Its room goes back to the phone; the next install copies the file again.
            if (!part.delete()) {
                throw new IOException("cannot remove " + part);
            }
            String said = name + " came with other bytes than were sent: its SHA-256 is " + got;
            refused.put(name, said);
            throw new IOException(said);
        }
    }

    /** The SHA-256 of a file's bytes, in lower-case hex. */
    static String sha256(File f) throws IOException {
        MessageDigest digest;
        try {
            digest = MessageDigest.getInstance("SHA-256");
        } catch (NoSuchAlgorithmException e) {
            // Every Java and every Android has it; without it nothing can be checked, and nothing is kept.
            throw new IOException(e.getMessage());
        }
        InputStream in = new FileInputStream(f);
        try {
            // A large buffer: few reads for a file of gigabytes.
            byte[] buffer = new byte[1 << 20];
            for (int n = in.read(buffer); n >= 0; n = in.read(buffer)) {
                digest.update(buffer, 0, n);
            }
        } finally {
            in.close();
        }
        StringBuilder hex = new StringBuilder();
        for (byte b : digest.digest()) {
            // Two digits a byte, a leading zero kept.
            hex.append(Character.forDigit((b >> 4) & 0xf, 16)).append(Character.forDigit(b & 0xf, 16));
        }
        return hex.toString();
    }
}
