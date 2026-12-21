package arm32on64;

import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.IOException;
import java.io.InputStream;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.List;
import java.util.Map;

/**
 * The command, arm32on64 itself, as the app runs it: the same program a computer runs, built for the phone and carried in
 * the app's library folder as libarm32on64.so, the one folder of its own from which Android lets an app run a program.
 * It reads and packs apps there as it does on a computer; it needs no adb for that. Each call is a process of its own,
 * with the app's folders for its key and its temporary files, and its result as JSON.
 */
final class Tool {
    /** The program, in the app's library folder. */
    private final File program;
    /** The signing key's file, in the app's own files: only the app reads it. */
    final File key;
    /** Where the command puts what it unpacks and writes on the way. */
    private final File temp;
    /** The process that runs now, which stop() ends; null between calls. */
    private volatile Process running;

    Tool(File libraryDir, File filesDir, File cacheDir) {
        program = new File(libraryDir, "libarm32on64.so");
        key = new File(new File(filesDir, "key"), "signing-key.pem");
        temp = new File(cacheDir, "tool");
    }

    /** What a call gave: the exit status, the result JSON on stdout, and what it said on stderr. */
    static final class Result {
        final int status;
        final String out, err;

        Result(int status, String out, String err) {
            this.status = status;
            this.out = out;
            this.err = err;
        }

        /** The result as an object: the command's result, or its {"error", "status"} when it failed. */
        Map<String, Object> json() {
            try {
                return Json.object(Json.parse(out));
            } catch (IllegalArgumentException e) {
                return Json.object(null);
            }
        }

        /** Why it failed, in the command's sentence, or what it printed when it said nothing as JSON. */
        String error() {
            String said = Json.text(json(), "error");
            if (!said.isEmpty()) {
                return said;
            }
            String text = (err.isEmpty() ? out : err).trim();
            return text.startsWith("arm32on64: ") ? text.substring("arm32on64: ".length()) : text;
        }
    }

    /** Hears the steps a call reports as it goes (--steps). */
    interface Steps {
        void step(String name, long done, long total, boolean bytes);
    }

    /** Runs the command with these arguments, the password in its environment where one is given. */
    Result run(List<String> args, String password, Steps steps) throws IOException, InterruptedException {
        return run(args, password, steps, key);
    }

    /** Runs the command with another key file of the app's own: one it kept, which signs apps installed with it. */
    Result run(List<String> args, String password, Steps steps, File keyFile) throws IOException, InterruptedException {
        List<String> line = new ArrayList<String>();
        line.add(program.getPath());
        line.addAll(args);
        ProcessBuilder b = new ProcessBuilder(line);
        // The key in the app's files, made by the first pack; temporary files in its cache, which Android may empty.
        if (!key.getParentFile().isDirectory() && !key.getParentFile().mkdirs()) {
            throw new IOException("cannot make " + key.getParentFile());
        }
        if (!temp.isDirectory() && !temp.mkdirs()) {
            throw new IOException("cannot make " + temp);
        }
        Map<String, String> env = b.environment();
        env.put("ARM32ON64_KEY", keyFile.getPath());
        env.put("TMPDIR", temp.getPath());
        // Its home is the app's files folder: nothing of it lies anywhere else.
        env.put("HOME", key.getParentFile().getParent());
        // The phone's app has no network: the command does not look for a new release of itself.
        env.put("ARM32ON64_NO_UPDATE_CHECK", "1");
        if (password != null) {
            // In the environment of this process alone, which only the app's own user may read.
            env.put("ARM32ON64_KEY_PASSWORD", password);
        } else {
            env.remove("ARM32ON64_KEY_PASSWORD");
        }
        Process p = b.start();
        running = p;
        try {
            p.getOutputStream().close();
            // stdout is read whole in a thread of its own; stderr, line by line, has the steps.
            Reader out = new Reader(p.getInputStream());
            out.start();
            String err = steps(p.getErrorStream(), steps);
            out.join();
            int status = p.waitFor();
            return new Result(status, out.text(), err);
        } finally {
            // Another call may run by now, after a stop: that one stays the one to end.
            if (running == p) {
                running = null;
            }
        }
    }

    /** Ends the call that runs, which cleans up what it wrote as on a computer's ctrl+c. */
    void stop() {
        Process p = running;
        if (p != null) {
            p.destroy();
        }
    }

    /** Reads stderr: each line that is a step goes to steps; the rest is kept, for the error. */
    private static String steps(InputStream in, Steps steps) throws IOException {
        StringBuilder rest = new StringBuilder();
        ByteArrayOutputStream line = new ByteArrayOutputStream();
        int c;
        while ((c = in.read()) >= 0) {
            if (c != '\n') {
                line.write(c);
                continue;
            }
            String text = new String(line.toByteArray(), StandardCharsets.UTF_8);
            line.reset();
            if (!step(text, steps)) {
                rest.append(text).append('\n');
            }
        }
        if (line.size() > 0) {
            rest.append(new String(line.toByteArray(), StandardCharsets.UTF_8));
        }
        return rest.toString();
    }

    /** Takes one line of stderr as a step, and says whether it was one. */
    static boolean step(String line, Steps steps) {
        if (!line.startsWith("{\"name\":")) {
            return false;
        }
        try {
            Map<String, Object> s = Json.object(Json.parse(line));
            if (steps != null) {
                steps.step(Json.text(s, "name"), Json.number(s, "done"), Json.number(s, "total"), Json.flag(s, "bytes"));
            }
            return true;
        } catch (IllegalArgumentException e) {
            return false;
        }
    }

    /** The arguments of a call, as a list. */
    static List<String> args(String... a) {
        return new ArrayList<String>(Arrays.asList(a));
    }

    /** Reads a stream whole, in a thread of its own. */
    private static final class Reader extends Thread {
        private final InputStream in;
        private final ByteArrayOutputStream got = new ByteArrayOutputStream();

        Reader(InputStream in) {
            this.in = in;
        }

        @Override
        public void run() {
            byte[] b = new byte[8192];
            try {
                int n;
                while ((n = in.read(b)) > 0) {
                    got.write(b, 0, n);
                }
            } catch (IOException e) {
                // What came is what there is.
            }
        }

        String text() {
            return new String(got.toByteArray(), StandardCharsets.UTF_8);
        }
    }
}
