package arm32on64;

import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.nio.file.Paths;
import java.util.ArrayList;
import java.util.List;
import java.util.Map;

/**
 * The app's logic that has no screen in it: the JSON the command prints and its steps, file names, what the phone runs,
 * the verdict on an app file (the command's, from app/test/verdicts.json, which a Go test writes), the steps an import
 * shows, the words in both languages, and which report files are taken. It runs on a computer, with Android's classes
 * from the SDK there to be loaded; none of them is called.
 */
public final class AppTest {
    private static int checks;

    private AppTest() {
    }

    /** Counts a check, and stops the test with what was wrong where it fails. */
    private static void expect(boolean ok, String otherwise) {
        checks++;
        if (!ok) {
            throw new AssertionError(otherwise);
        }
    }

    /** What the command prints is read as it was written, and written back the same way. */
    private static void testJson() {
        Map<String, Object> o = Json.object(Json.parse("{\"path\": \"a b.apk\", \"version_code\": 12, \"abis\": [\"armeabi-v7a\", \"x86\"],"
                + " \"has64\": false, \"packed\": true, \"label\": \"Caf\\u00e9 \\\"Go\\\"\\n\", \"backup\": null, \"size\": 1.5e3}"));
        expect(Json.text(o, "path").equals("a b.apk"), "path: " + o);
        expect(Json.number(o, "version_code") == 12, "version_code: " + o);
        expect(Json.texts(o, "abis").size() == 2 && Json.texts(o, "abis").get(1).equals("x86"), "abis: " + o);
        expect(!Json.flag(o, "has64") && Json.flag(o, "packed"), "flags: " + o);
        expect(Json.text(o, "label").equals("Café \"Go\"\n"), "label: " + Json.text(o, "label"));
        expect(o.containsKey("backup") && o.get("backup") == null, "null: " + o);
        expect(Json.number(o, "size") == 1500, "size: " + o);
        // Written back, it reads the same.
        expect(Json.object(Json.parse(Json.write(o))).equals(o), "written: " + Json.write(o));
        expect(Json.write(o).contains("\"version_code\":12"), "a whole number is written whole: " + Json.write(o));
        for (String bad : new String[] {"", "{", "{\"a\" 1}", "[1,", "\"open", "{} x", "nul"}) {
            try {
                Json.parse(bad);
                expect(false, "read " + bad);
            } catch (IllegalArgumentException e) {
                checks++;
            }
        }
        // What is no object reads as an empty one.
        expect(Json.object(Json.parse("[1]")).isEmpty() && Json.text(Json.object(null), "x").isEmpty(), "not an object");
    }

    /** A step of --steps is taken, with its numbers; any other line of stderr is kept for the error. */
    private static void testSteps() {
        final List<String> got = new ArrayList<String>();
        Tool.Steps hear = new Tool.Steps() {
            @Override
            public void step(String name, long done, long total, boolean bytes) {
                got.add(name + " " + done + "/" + total + (bytes ? " bytes" : ""));
            }
        };
        // As the command writes them (internal/cli printStep).
        expect(Tool.step("{\"name\":\"Adding the runtime\",\"done\":1,\"total\":2}", hear), "a step is no step");
        expect(Tool.step("{\"name\":\"Reading\",\"done\":5,\"total\":9,\"bytes\":true}", hear), "a step of bytes is no step");
        expect(!Tool.step("arm32on64: made this computer's signing key at /x", hear), "words are a step");
        expect(!Tool.step("{\"name\": broken", hear), "a broken line is a step");
        expect(got.size() == 2 && got.get(0).equals("Adding the runtime 1/2") && got.get(1).equals("Reading 5/9 bytes"), "steps: " + got);
        // The command's error, from its JSON on stdout or from its words on stderr.
        expect(new Tool.Result(1, "{\n  \"error\": \"game.apk is not an app\",\n  \"status\": 1\n}\n", "").error().equals("game.apk is not an app"),
                "the JSON error");
        expect(new Tool.Result(1, "", "arm32on64: no room\n").error().equals("no room"), "the words of an error");
        // Each command's line as the app gives it.
        expect(Tool.args("pack", "--json").size() == 2, "args");
        // The steps an import shows, and which step of the command's each row takes.
        String[][] install = Steps.of(Job.INSTALL, true);
        expect(install.length == 5 && install[3][0].equals("Installing") && install[4][0].equals("Copying expansion files"), "install steps");
        expect(Steps.of(Job.TO_FILE, true).length == 4 && Steps.of(Job.TO_FILE, true)[3][0].equals("Saving"), "steps to a file");
        expect(Steps.of(Job.AS_IS, false).length == 1, "steps as it is");
        expect(Steps.same("Signing", "Writing") && Steps.same("Reading", "Reading") && !Steps.same("Reading", "Signing"), "same step");
        for (int mode : new int[] {Job.INSTALL, Job.AS_IS, Job.TO_FILE}) {
            for (String[] s : Steps.of(mode, true)) {
                expect(Say.has(s[1]), "no words for " + s[1]);
            }
        }
    }

    /** Names of files: what kind each is, and a name safe to keep in the app's folder. */
    private static void testNames() {
        expect(Names.kind("Game.APK").equals("apk") && Names.kind("g.xapk").equals("bundle") && Names.kind("g.apks").equals("bundle")
                && Names.kind("g.apkm").equals("bundle") && Names.kind("main.1.a.b.obb").equals("obb") && Names.kind("g.zip").isEmpty(), "kinds");
        expect(Names.file("../../evil.apk").equals("evil.apk"), "a path: " + Names.file("../../evil.apk"));
        expect(Names.file("a\\b\\c.apk").equals("c.apk"), "a Windows path: " + Names.file("a\\b\\c.apk"));
        expect(Names.file("..").equals("app...apk") && Names.file("").equals("app.apk") && Names.file(null).equals("app.apk"), "dots alone: " + Names.file(".."));
        expect(Names.file("game\u0000\n;$(x).apk").equals("game_____x_.apk"), "odd characters: " + Names.file("game\u0000\n;$(x).apk"));
        expect(Names.file("게임 1.0.apk").equals("게임 1.0.apk"), "letters of any language: " + Names.file("게임 1.0.apk"));
        StringBuilder longName = new StringBuilder();
        for (int i = 0; i < 300; i++) {
            longName.append('x');
        }
        String cut = Names.file(longName + ".xapk");
        expect(cut.length() == 120 && cut.endsWith(".xapk"), "a long name: " + cut);
        expect(Names.packed("Space Game", "com.example.space", true).equals("Space Game-arm32on64.apks"), "packed: " + Names.packed("Space Game", "com.example.space", true));
        expect(Names.packed(" ", "com.example.space", false).equals("com.example.space-arm32on64.apk"), "packed without a name");
        expect(Names.storeObb("main.12.com.example.game.obb", "com.example.game") && Names.storeObb("patch.3.com.example.game.obb", "com.example.game"),
                "a store's names");
        expect(!Names.storeObb("main.12.com.example.other.obb", "com.example.game") && !Names.storeObb("main.x.com.example.game.obb", "com.example.game")
                && !Names.storeObb("data.obb", "com.example.game"), "other names");
    }

    /** What the phone runs: the ABI the command packs for there, as core.PackABIFor picks it, and 32-bit ARM itself or not. */
    private static void testPhone() {
        expect(Phone.packAbi(new String[] {"arm64-v8a"}).equals("arm64-v8a"), "a phone");
        expect(Phone.packAbi(new String[] {"x86_64", "arm64-v8a"}).equals("x86_64"), "an x86_64 emulator with arm64 translation");
        expect(Phone.packAbi(new String[] {}).equals("arm64-v8a"), "none");
        expect(Phone.runs32(new String[] {"armeabi-v7a", "armeabi"}) && !Phone.runs32(new String[] {}) && !Phone.runs32(new String[] {"x86"}),
                "32-bit ARM");
    }

    /** The verdict on each kind of app file is the command's. */
    private static void testVerdicts(String file) throws IOException {
        Object all = Json.parse(new String(Files.readAllBytes(Paths.get(file)), StandardCharsets.UTF_8));
        int n = 0;
        for (Object c : (List<?>) all) {
            Map<String, Object> m = Json.object(c);
            String go = Json.text(m, "verdict");
            String want = go.equals("needs packing") ? Verdict.NEEDS : go.equals("runs as it is") ? Verdict.AS_IS : go.equals("packed")
                    ? Verdict.PACKED : go.equals("backup") ? Verdict.BACKUP : go.equals("cannot pack") ? Verdict.CANNOT : "?";
            String got = Verdict.of(Json.object(m.get("info")));
            expect(got.equals(want), Json.write(m.get("info")) + ": " + got + ", the command says " + go);
            expect(Say.has("verdict_" + got), "no words for verdict_" + got);
            n++;
        }
        expect(n >= 10, "only " + n + " verdicts in " + file);
    }

    /** Every word is there in both languages, without a long dash, and the words made of numbers read as the command's. */
    private static void testWords(String srcDir) throws IOException {
        // Every key the sources ask for has words.
        java.io.File[] files = new java.io.File(srcDir).listFiles();
        java.util.regex.Pattern ask = java.util.regex.Pattern.compile("Say\\.t\\(\"([a-z0-9_]+)\"\\)");
        int asked = 0;
        for (java.io.File f : files == null ? new java.io.File[0] : files) {
            String src = new String(Files.readAllBytes(f.toPath()), StandardCharsets.UTF_8);
            java.util.regex.Matcher m = ask.matcher(src);
            while (m.find()) {
                expect(Say.has(m.group(1)), f.getName() + " asks for " + m.group(1) + ", which has no words");
                asked++;
            }
        }
        expect(asked > 50, "only " + asked + " words asked for");
        // Both languages, and the product's own rule of no long dashes.
        for (boolean ko : new boolean[] {false, true}) {
            Say.korean = ko;
            for (String key : new String[] {"import", "pack_install", "verdict_needs", "allow_words", "why_other_key"}) {
                String w = Say.t(key);
                expect(!w.isEmpty() && !w.equals(key) && w.indexOf('\u2014') < 0, key + " in " + (ko ? "Korean" : "English") + ": " + w);
            }
        }
        Say.korean = false;
        expect(Say.t("import").equals("Import app"), "English");
        Say.korean = true;
        expect(Say.t("import").equals("앱 가져오기"), "Korean");
        expect(Say.amount(1, 3, false).equals("1/3"), "a count in Korean: " + Say.amount(1, 3, false));
        Say.korean = false;
        // Sizes as the command writes them (internal/cli size).
        expect(Say.size(0).equals("0 bytes") && Say.size(1).equals("1 byte") && Say.size(2048).equals("2 KB") && Say.size(3 << 20).equals("3.0 MB")
                && Say.size(5L << 30).equals("5.0 GB"), "sizes: " + Say.size(2048) + " " + Say.size(3 << 20));
        expect(Say.amount(50, 200, true).equals("25%") && Say.amount(1, 3, false).equals("1 of 3") && Say.amount(0, 0, false).isEmpty(), "amounts");
        expect(Say.fingerprint("0123456789abcdef0123456789abcdef").equals("0123 4567 89ab cdef\n0123 4567 89ab cdef"), "fingerprint: "
                + Say.fingerprint("0123456789abcdef0123456789abcdef"));
        expect(Say.engine("unity-il2cpp").equals("Unity (IL2CPP)") && Say.engine("apportable").equals("Apportable")
                && Say.engine("").equals("None"), "engines");
        expect(Say.version("2.4.1", 241).equals("version 2.4.1 (241)"), "version: " + Say.version("2.4.1", 241));
        // Android's answers, in words, with its own after them.
        expect(Say.install(5, "INSTALL_FAILED_UPDATE_INCOMPATIBLE: x").startsWith("The app is installed already, signed with another key"),
                "another key: " + Say.install(5, "INSTALL_FAILED_UPDATE_INCOMPATIBLE: x"));
        expect(Say.install(3, "x").endsWith("\nx"), "Android's words after");
        expect(Say.install(0, null).isEmpty(), "success");
        expect(Say.verdict(Verdict.NEEDS, "", true).contains("phones without 32-bit support"), "a phone that runs 32-bit code");
    }

    /** The door's question is signed only when it is one: 64 hex digits, and nothing a provider of another app makes up. */
    private static void testQuestion() {
        expect(Reach.question("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"), "a question");
        for (String no : new String[] {null, "", "anything the squatter likes\nsecond line", "0123456789ABCDEF0123456789abcdef0123456789abcdef0123456789abcdef",
            "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcde", "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef0",
            "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef\n"}) {
            expect(!Reach.question(no), "signed: " + no);
        }
    }

    /**
     * What the app reads: documents of other apps, and files of the shared storage, followed through their links; never
     * a file or a document of its own. And package names Android installs, which become file names.
     */
    private static void testTakes() throws IOException {
        String own = "io.github.kanggu12.arm32on64";
        java.io.File root = Files.createTempDirectory("storage").toFile().getCanonicalFile();
        java.io.File other = Files.createTempDirectory("data").toFile().getCanonicalFile();
        try {
            String storage = root.getPath();
            expect(Names.takes("content", "com.android.externalstorage.documents", "/document/x", own, storage), "a document of another app");
            expect(!Names.takes("content", own + ".files", "/report.zip", own, storage), "a document of its own provider");
            expect(!Names.takes("content", own, "/x", own, storage), "a document of its own name");
            expect(!Names.takes("content", "0@" + own + ".files", "/report.zip", own, storage), "its own provider, by a user's number");
            expect(!Names.takes("content", "x@10@" + own, "/x", own, storage), "its own name, by more than that");
            expect(Names.takes("content", "10@com.android.externalstorage.documents", "/document/x", own, storage), "another user's document");
            expect(!Names.takes("content", null, "/x", own, storage), "a document of no app");
            expect(Names.takes("file", null, storage + "/Download/game.apk", own, storage), "a file of the shared storage");
            expect(!Names.takes("file", null, "/data/user/0/" + own + "/files/key/signing-key.pem", own, storage), "the app's own key");
            expect(!Names.takes("file", null, storage + "/../" + other.getName() + "/x.apk", own, storage), "a way out of the storage");
            expect(!Names.takes("file", null, storage, own, storage), "the storage's folder itself");
            // A link in the shared storage to a file elsewhere is that file.
            java.nio.file.Path link = new java.io.File(root, "link.apk").toPath();
            Files.write(new java.io.File(other, "secret.apk").toPath(), new byte[] {1});
            Files.createSymbolicLink(link, new java.io.File(other, "secret.apk").toPath());
            expect(!Names.takes("file", null, link.toString(), own, storage), "a link out of the storage");
            expect(!Names.takes("http", "example.org", "/x.apk", own, storage) && !Names.takes(null, null, null, own, storage), "other addresses");
        } finally {
            for (java.io.File d : new java.io.File[] {root, other}) {
                java.io.File[] in = d.listFiles();
                for (java.io.File f : in == null ? new java.io.File[0] : in) {
                    f.delete();
                }
                d.delete();
            }
        }
        for (String ok : new String[] {"org.arm32on64.test.jni", "com.example.game_2", "a.b"}) {
            expect(Names.packageName(ok), "refused " + ok);
        }
        for (String no : new String[] {"../../../../files/zzzz", "game", "com..example", "com.example.", ".com.example", "com.1example", "com.exa mple",
            "com/example", "", null}) {
            expect(!Names.packageName(no), "took " + no);
        }
        expect(Job.MOST == 8L << 30 && Job.ROOM > 0, "the limits");
    }

    /**
     * Korean attaches a particle to the word before it, a Latin word or a number too ("zip으로", "Android가"), and none
     * stands after a version, whose particle would go by how the number is read.
     */
    private static void testKorean() {
        // A particle set apart from a Latin word or a number; and one that goes by the sound of a version number before it.
        java.util.regex.Pattern apart = java.util.regex.Pattern.compile("[A-Za-z0-9)] (이|가|을|를|은|는|와|과|으로|로|에|에서|들[가-힣]*)([ .,:]|$)"
                + "|[0-9]\\.[0-9]+(이|가|을|를|은|는|와|과|으로|로)([ .,:]|$)");
        Say.korean = true;
        List<String> all = new ArrayList<String>();
        for (String k : Say.keys()) {
            all.add(Say.t(k));
        }
        all.add(Say.installed("1.0.3", true, false));
        all.add(Say.installed("1.0.3", false, false));
        all.add(Say.older("0.4.3"));
        all.add(Say.verdict(Verdict.PACKED, "0.4.3", false));
        all.add(Say.verdict(Verdict.BACKUP, "", false));
        all.add(Say.busy("game.apk"));
        all.add(Say.kept(java.util.Arrays.asList("JNI Test")));
        all.add(Say.imported("0123456789abcdef0123", true));
        for (int status = -1; status <= 7; status++) {
            all.add(Say.install(status, ""));
        }
        for (String w : all) {
            expect(!apart.matcher(w).find(), "a particle set apart, or after a version: " + w);
        }
        Say.korean = false;
    }

    /** A report takes the files the runtime makes, and leaves e-mail addresses out. */
    private static void testReport() {
        for (String ok : new String[] {"session-20261221-104500.log", "hang/dump.1.txt", "a_b-c.d"}) {
            expect(Report.takes(ok), "a report leaves out " + ok);
        }
        for (String no : new String[] {"../x", "/etc/passwd", "a/../b", "a//b", ".hidden", "a b", "x.", "", null}) {
            expect(!Report.takes(no), "a report takes " + no);
        }
        expect(Report.scrub("from someone@example.org at 1").equals("from <e-mail> at 1"), "an address: " + Report.scrub("from someone@example.org at 1"));
        // A line of 150 000 letters, which the pattern without bounds took minutes on: well under a second.
        StringBuilder run = new StringBuilder();
        for (int i = 0; i < 150000; i++) {
            run.append((char) ('a' + i % 26));
        }
        long began = System.nanoTime();
        String scrubbed = Report.scrub(run + " me@example.com");
        long ms = (System.nanoTime() - began) / 1000000;
        expect(ms < 1000 && scrubbed.endsWith(" <e-mail>"), "150 000 letters took " + ms + " ms");
    }

    /** The APKs of a bundle, found by the names the command gives them: in the bundle's own folders too. */
    private static void testBundleEntries() throws IOException {
        java.io.File f = java.io.File.createTempFile("bundle", ".apks");
        try {
            java.util.zip.ZipOutputStream z = new java.util.zip.ZipOutputStream(new java.io.FileOutputStream(f));
            for (String name : new String[] {"toc.pb", "splits/base-master.apk", "splits/base-armeabi_v7a.apk", "base.apk"}) {
                z.putNextEntry(new java.util.zip.ZipEntry(name));
                z.write(name.getBytes(StandardCharsets.UTF_8));
                z.closeEntry();
            }
            z.close();
            java.util.zip.ZipFile zip = new java.util.zip.ZipFile(f);
            try {
                expect(Session.entry(zip, "base-master.apk").getName().equals("splits/base-master.apk"), "an APK in a folder");
                expect(Session.entry(zip, "base.apk").getName().equals("base.apk"), "an APK by its whole name");
                expect(Session.entry(zip, "master.apk") == null && Session.entry(zip, "none.apk") == null, "a name that is not there");
            } finally {
                zip.close();
            }
            List<Session.Part> parts = Session.parts(f, java.util.Arrays.asList("base-master.apk", "base-armeabi_v7a.apk"));
            expect(parts.size() == 2 && parts.get(0).name.equals("0-base-master.apk") && parts.get(1).entry.equals("splits/base-armeabi_v7a.apk"),
                    "the session's parts");
            expect(Session.parts(f, null).size() == 1 && Session.parts(f, null).get(0).name.equals("base.apk"), "a plain APK is one part");
        } finally {
            if (!f.delete()) {
                f.deleteOnExit();
            }
        }
    }

    /** A log is scrubbed a block at a time as it would be whole, wherever a block ends, and its other bytes stay. */
    private static void testScrubBlocks() throws IOException {
        java.util.Random r = new java.util.Random(7);
        StringBuilder s = new StringBuilder();
        // Lines, runs without an end of line longer than a block, and bytes that are no text, with addresses among them.
        while (s.length() < 3 * Report.BLOCK) {
            int run = r.nextInt(20) == 0 ? 300000 : r.nextInt(200);
            for (int i = 0; i < run; i++) {
                s.append(r.nextInt(30) == 0 ? (char) (128 + r.nextInt(128)) : r.nextInt(9) == 0 ? ' ' : (char) ('a' + r.nextInt(26)));
            }
            s.append(r.nextBoolean() ? " someone.else@mail.example.org" : "\n");
        }
        // And one across the end of every block but the last, however the cuts before moved it: a chain of them.
        StringBuilder chain = new StringBuilder();
        while (chain.length() < 3 * Report.BLOCK) {
            chain.append("a.person@example.com,");
        }
        for (String log : new String[] {s.toString(), chain.toString(), "", "x@y.org"}) {
            java.io.ByteArrayOutputStream out = new java.io.ByteArrayOutputStream();
            long got = Report.scrub(new java.io.ByteArrayInputStream(log.getBytes(StandardCharsets.ISO_8859_1)), out, Report.FILE_MOST, null);
            String whole = Report.scrub(log);
            expect(got == log.length() && out.toString("ISO-8859-1").equals(whole), "a log of " + log.length() + " in blocks is not as it is whole");
            expect(!whole.contains("@"), "an address stays");
        }
        java.io.ByteArrayOutputStream out = new java.io.ByteArrayOutputStream();
        long got = Report.scrub(new java.io.ByteArrayInputStream(new byte[1000]), out, 100, null);
        expect(got == 100 && out.size() == 100, "at most what a report takes: " + got + ", " + out.size());
    }

    /** The keys the app holds: the one in use, then the kept ones, the newest first, and each once. */
    private static void testKeys() throws IOException {
        java.io.File dir = Files.createTempDirectory("keys").toFile();
        java.io.File now = new java.io.File(dir, "signing-key.pem");
        expect(Key.all(now).isEmpty(), "keys where there is none");
        // A certificate is told by its bytes alone: "a" was replaced by "b", "b" by "c", and "a" came back.
        String[][] files = {{"", "a"}, {".old", "a"}, {".old-2", "b"}, {".old-3", "c"}, {".old-4", null}, {".old-5", "b"}};
        for (String[] f : files) {
            String pem = f[1] == null ? "not a key" : "-----BEGIN CERTIFICATE-----\n"
                    + java.util.Base64.getEncoder().encodeToString(f[1].getBytes(StandardCharsets.UTF_8)) + "\n-----END CERTIFICATE-----\n";
            Files.write(new java.io.File(now.getPath() + f[0]).toPath(), pem.getBytes(StandardCharsets.UTF_8));
        }
        StringBuilder got = new StringBuilder();
        for (java.io.File f : Key.all(now)) {
            got.append(f.getName().substring("signing-key.pem".length())).append(' ');
        }
        expect(got.toString().equals(" .old-5 .old-3 "), "the keys: " + got);
        for (java.io.File f : dir.listFiles()) {
            expect(f.delete(), "removed " + f);
        }
        expect(dir.delete(), "removed " + dir);
    }

    /** An install given up while its APKs are written writes no more: the bytes that follow are left where they are. */
    private static void testGivenUp() throws IOException {
        // Stops after so many looks, as a person's Close does at some moment.
        final class Watch implements Session.Watch {
            int looks;

            @Override
            public void made(int id) {
            }

            @Override
            public boolean stopped() {
                return looks-- <= 0;
            }

            @Override
            public void sent() {
            }
        }
        byte[] apk = new byte[300000];
        Watch w = new Watch();
        w.looks = 1000;
        java.io.ByteArrayOutputStream out = new java.io.ByteArrayOutputStream();
        Session.pour(new java.io.ByteArrayInputStream(apk), out, w);
        expect(out.size() == apk.length, "a whole APK: " + out.size());
        w.looks = 2;
        out.reset();
        try {
            Session.pour(new java.io.ByteArrayInputStream(apk), out, w);
            expect(false, "written to its end after it was given up");
        } catch (java.io.InterruptedIOException e) {
            expect(out.size() == 2 << 16, "written before it was given up: " + out.size());
        }
    }

    public static void main(String[] args) throws IOException {
        testJson();
        testSteps();
        testNames();
        testPhone();
        testVerdicts(args[0]);
        testWords(args[1]);
        testReport();
        testBundleEntries();
        testQuestion();
        testTakes();
        testKorean();
        testScrubBlocks();
        testKeys();
        testGivenUp();
        System.out.println("AppTest: " + checks + " checks passed");
    }
}
