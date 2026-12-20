package arm32on64;

/**
 * Holds who the provider takes calls from (Caller): adb's shell and root, for any user of the phone, and the app itself;
 * not the system, nor the apps that come with the phone holding the DUMP permission, nor any other app.
 */
public final class ProviderTest {
    private static int checks;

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

    public static void main(String[] args) {
        testCallers();
        System.out.println("ProviderTest: " + checks + " checks passed");
    }
}
