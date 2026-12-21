package arm32on64;

import java.nio.charset.StandardCharsets;
import java.security.GeneralSecurityException;
import java.security.PrivateKey;
import java.security.PublicKey;
import java.security.SecureRandom;
import java.security.Signature;
import java.util.HashMap;
import java.util.List;
import java.util.Map;

/**
 * How a caller shows the packed app that it holds the key the app is signed with: the app asks a question, a number it
 * has never asked before, and the caller signs it with that key. Whoever holds the key can sign an update of the app,
 * which Android installs over it with its data, and so has the app in hand already: such a caller may read the app's
 * reports and open its settings panel too (Owner). arm32on64's app on the phone holds the key it packs with.
 *
 * What is signed names the app, the caller's user ID and the question, so that an answer is good for one caller of one
 * app, once. It reads no Android itself, so a test can give it any numbers and times; the app on the phone signs with
 * the same message.
 */
final class Proof {
    /** How long a question waits for its answer, in milliseconds. */
    static final long ASKED_FOR = 60000;
    /** How long a caller that answered is let in, in milliseconds: long enough to read the reports and open the panel. */
    static final long TRUSTED_FOR = 60000;
    /** The signature the answer is: RSA over SHA-256, as the app's own signature, and every Android has it. */
    static final String ALGORITHM = "SHA256withRSA";

    private final SecureRandom random = new SecureRandom();
    /** The question asked of each caller that has not answered yet, and when. */
    private final Map<Integer, String> asked = new HashMap<Integer, String>();
    private final Map<Integer, Long> askedAt = new HashMap<Integer, Long>();
    /** When each caller answered right. */
    private final Map<Integer, Long> answered = new HashMap<Integer, Long>();

    /** Asks a caller a new question, in place of one it was asked before, and returns it: 64 hex digits. */
    synchronized String ask(int uid, long now) {
        byte[] b = new byte[32];
        random.nextBytes(b);
        StringBuilder s = new StringBuilder();
        for (byte x : b) {
            s.append(Character.forDigit(x >> 4 & 0xF, 16)).append(Character.forDigit(x & 0xF, 16));
        }
        asked.put(uid, s.toString());
        askedAt.put(uid, now);
        return s.toString();
    }

    /**
     * Takes a caller's answer, a signature of message(pkg, uid, question): right when one of the keys checks it, and the
     * question is the one asked of that caller and is still fresh. A question is answered once, right or wrong.
     */
    synchronized boolean answer(int uid, byte[] signature, String pkg, List<PublicKey> keys, long now) {
        String question = asked.remove(uid);
        Long at = askedAt.remove(uid);
        // Never asked, or asked too long ago: nothing can be right.
        if (question == null || at == null || now - at > ASKED_FOR || now < at || signature == null) {
            return false;
        }
        byte[] message = message(pkg, uid, question);
        for (PublicKey key : keys) {
            if (verify(key, message, signature)) {
                answered.put(uid, now);
                return true;
            }
        }
        return false;
    }

    /** Whether a caller answered right lately. */
    synchronized boolean trusted(int uid, long now) {
        Long at = answered.get(uid);
        if (at == null) {
            return false;
        }
        if (now - at > TRUSTED_FOR || now < at) {
            // Over: the next call asks again.
            answered.remove(uid);
            return false;
        }
        return true;
    }

    /** What the caller signs: whose question it is, for which app, and the question. */
    static byte[] message(String pkg, int uid, String question) {
        return ("arm32on64 owner\n" + pkg + "\n" + uid + "\n" + question + "\n").getBytes(StandardCharsets.UTF_8);
    }

    /** Signs a message with the key: the caller's half. */
    static byte[] sign(PrivateKey key, byte[] message) throws GeneralSecurityException {
        Signature s = Signature.getInstance(ALGORITHM);
        s.initSign(key);
        s.update(message);
        return s.sign();
    }

    /** Whether a signature of the message is the key's. A key of another kind than RSA checks nothing. */
    static boolean verify(PublicKey key, byte[] message, byte[] signature) {
        try {
            Signature s = Signature.getInstance(ALGORITHM);
            s.initVerify(key);
            s.update(message);
            return s.verify(signature);
        } catch (GeneralSecurityException e) {
            return false;
        } catch (RuntimeException e) {
            // A signature of another length, or a key the provider cannot take.
            return false;
        }
    }
}
