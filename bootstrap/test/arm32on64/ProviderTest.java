package arm32on64;

import java.io.File;
import java.io.FileOutputStream;
import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.security.GeneralSecurityException;
import java.security.KeyPair;
import java.security.KeyPairGenerator;
import java.security.PublicKey;
import java.util.Collections;
import java.util.List;

/**
 * Holds who the provider takes calls from (Caller): adb's shell and root, for any user of the phone, and the app itself;
 * not the system, nor the apps that come with the phone holding the DUMP permission, nor any other app. And that it
 * takes a copy of an expansion file only with the bytes that were sent (Obb). And whom the provider of the app's owner
 * lets in (Proof). It writes in the folder it is given.
 */
public final class ProviderTest {
    private static int checks;
    private static File base;

    private ProviderTest() {
    }

    /** Counts a check, and stops the test with what was wrong where it fails. */
    private static void expect(boolean ok, String otherwise) {
        checks++;
        if (!ok) {
            throw new AssertionError(otherwise);
        }
    }

    /** The callers that are let in, and those that are not, for an app that runs as 10207 in the phone's first user. */
    private static void testCallers() {
        int own = 10207;
        // uid, whether it is let in, and who it is.
        Object[][] callers = {
            {2000, true, "adb's shell"},
            {0, true, "root, after adb root"},
            {1002000, true, "the shell for the phone's user 10 (content --user 10)"},
            {own, true, "the app itself"},
            {1000, false, "the system"},
            {1001, false, "the phone app (android.uid.phone)"},
            {1027, false, "NFC (android.uid.nfc)"},
            {10051, false, "the system UI, an app with DUMP"},
            {10208, false, "another app"},
            {1010207, false, "the same app in another user, which has data of its own"},
            {12000, false, "an app whose ID ends in 2000 but is no shell"},
            {99000, false, "an isolated process"},
            {-1, false, "no ID"},
            {-98000, false, "an ID below 0 whose remainder would be the shell's"},
        };
        for (Object[] c : callers) {
            int uid = (Integer) c[0];
            boolean want = (Boolean) c[1];
            expect(Caller.allowed(uid, own) == want, c[2] + " (" + uid + ") is " + (want ? "turned away" : "let in"));
        }
        // What a caller turned away hears names it.
        expect(Caller.refused(10051).startsWith("uid 10051 "), "the words: " + Caller.refused(10051));
    }

    private static void put(File f, String text) throws IOException {
        FileOutputStream out = new FileOutputStream(f);
        try {
            out.write(text.getBytes(StandardCharsets.UTF_8));
        } finally {
            out.close();
        }
    }

    /**
     * A whole copy is taken with the hash of the bytes that were sent and refused with any other, and then gone; asked
     * again, the reason stands until another copy comes or a new copy begins.
     */
    private static void testCopies() throws IOException {
        File dir = new File(base, "obb");
        dir.mkdirs();
        File part = new File(dir, "main.1.org.example.app.obb.part");
        String name = "main.1.org.example.app.obb";
        // The SHA-256 of "abc", from its standard (FIPS 180-2).
        String abc = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad";
        put(part, "abc");
        expect(Obb.sha256(part).equals(abc), "the hash of abc: " + Obb.sha256(part));
        Obb.check(name, part, abc);
        expect(part.isFile(), "a copy with the bytes that were sent is kept");
        // As many bytes, other ones.
        put(part, "abd");
        String said = null;
        try {
            Obb.check(name, part, abc);
        } catch (IOException e) {
            said = e.getMessage();
        }
        expect(said != null && said.startsWith(name + " came with other bytes than were sent"), "refused with: " + said);
        expect(!part.exists(), "the copy with other bytes is gone");
        expect(said.equals(Obb.refused(name, part)), "asked again: " + Obb.refused(name, part));
        expect(Obb.refused("main.2.org.example.app.obb", part) == null, "another file's copy is not refused for it");
        // Another copy of it on its way: it speaks for itself.
        put(part, "ab");
        expect(Obb.refused(name, part) == null, "a new copy is not refused for the old one");
        part.delete();
        Obb.forget(name);
        expect(Obb.refused(name, part) == null, "a new copy that begins forgets the refusal");
        // A copy that is right after all takes the place of the refusal too.
        put(part, "abd");
        try {
            Obb.check(name, part, abc);
        } catch (IOException e) {
            // Refused, as above.
        }
        put(part, "abc");
        Obb.check(name, part, abc);
        part.delete();
        expect(Obb.refused(name, part) == null, "a refusal outlives the copy that was right");
    }

    /**
     * Who the owner's provider lets in (Proof): a caller that signs the question it was asked with the app's key, for a
     * while; not one that signs with another key, answers another caller's question, answers twice or too late.
     */
    private static void testOwner() throws GeneralSecurityException {
        KeyPairGenerator g = KeyPairGenerator.getInstance("RSA");
        g.initialize(2048);
        KeyPair key = g.generateKeyPair(), other = g.generateKeyPair();
        List<PublicKey> app = Collections.singletonList(key.getPublic());
        String pkg = "org.example.game";
        int caller = 10301, stranger = 10302;
        Proof proof = new Proof();
        long t = 5000000;
        expect(!proof.trusted(caller, t), "a caller that never answered is let in");
        // Asked, and answered with the key: let in, for a while.
        String q = proof.ask(caller, t);
        expect(q.matches("[0-9a-f]{64}"), "the question is " + q);
        expect(!q.equals(proof.ask(stranger, t)), "two callers are asked the same question");
        byte[] right = Proof.sign(key.getPrivate(), Proof.message(pkg, caller, q));
        expect(proof.answer(caller, right, pkg, app, t + 1000), "the right answer is refused");
        expect(proof.trusted(caller, t + 1000 + Proof.TRUSTED_FOR - 1), "the caller is turned away before its time");
        expect(!proof.trusted(caller, t + 1000 + Proof.TRUSTED_FOR + 1), "the caller is let in after its time");
        // The same answer again: the question was answered once.
        expect(!proof.answer(caller, right, pkg, app, t + 2000), "an answer is taken twice");
        // Another caller with that answer: it was for the first one.
        proof.ask(stranger, t);
        expect(!proof.answer(stranger, right, pkg, app, t + 1000), "another caller's answer is taken");
        expect(!proof.trusted(stranger, t + 1000), "a caller with another's answer is let in");
        // Signed with another key, or for another app.
        q = proof.ask(caller, t);
        expect(!proof.answer(caller, Proof.sign(other.getPrivate(), Proof.message(pkg, caller, q)), pkg, app, t + 1),
                "an answer signed with another key is taken");
        q = proof.ask(caller, t);
        expect(!proof.answer(caller, Proof.sign(key.getPrivate(), Proof.message("org.example.other", caller, q)), pkg, app, t + 1),
                "an answer for another app is taken");
        // Too late, or with no answer at all, or with no key to check it against.
        q = proof.ask(caller, t);
        expect(!proof.answer(caller, Proof.sign(key.getPrivate(), Proof.message(pkg, caller, q)), pkg, app, t + Proof.ASKED_FOR + 1),
                "an answer after its time is taken");
        proof.ask(caller, t);
        expect(!proof.answer(caller, null, pkg, app, t + 1), "no answer is taken");
        q = proof.ask(caller, t);
        expect(!proof.answer(caller, Proof.sign(key.getPrivate(), Proof.message(pkg, caller, q)), pkg,
                Collections.<PublicKey>emptyList(), t + 1), "an answer is taken with no key to check it");
        expect(!proof.answer(caller, new byte[] {1, 2, 3}, pkg, app, t + 1), "an answer with no question is taken");
        // What is signed, in words that the app on the phone signs too.
        expect(new String(Proof.message(pkg, 10301, "ab"), StandardCharsets.UTF_8).equals("arm32on64 owner\norg.example.game\n10301\nab\n"),
                "the message is " + new String(Proof.message(pkg, 10301, "ab"), StandardCharsets.UTF_8));
    }

    public static void main(String[] args) throws IOException, GeneralSecurityException {
        base = new File(args[0]);
        testCallers();
        testCopies();
        testOwner();
        System.out.println("ProviderTest: " + checks + " checks passed");
    }
}
