package arm32on64;

import java.io.File;
import java.nio.charset.StandardCharsets;
import java.nio.file.Files;
import java.util.ArrayList;
import java.util.List;
import java.util.Locale;

/**
 * Checks how the bootstrap reads a controller's mapping and the touches it makes of the controller (Controls), against
 * the cases in test/controller that the runtime's own code is checked against too. The folder is the first argument.
 */
public final class ControllerTest {
    private static int checks, failures;

    private static void check(boolean ok, String what) {
        checks++;
        if (!ok) {
            failures++;
            System.out.println("FAIL " + what);
        }
    }

    public static void main(String[] args) throws Exception {
        File dir = new File(args[0]);
        mappingCases(lines(new File(dir, "mapping.txt")));
        touchCases(lines(new File(dir, "touches.txt")));
        others();
        System.out.println(checks + " checks");
        if (failures > 0) {
            System.exit(1);
        }
        System.out.println("ALL CHECKS PASSED");
    }

    private static List<String> lines(File f) throws Exception {
        return Files.readAllLines(f.toPath(), StandardCharsets.UTF_8);
    }

    /** A file of a case: | for each line's end, \t and \r for a tab and a carriage return. */
    private static String unescape(String s) {
        return s.replace("|", "\n").replace("\\t", "\t").replace("\\r", "\r");
    }

    private static void mappingCases(List<String> lines) {
        for (String l : lines) {
            if (l.isEmpty() || l.startsWith("#")) {
                continue;
            }
            int arrow = l.indexOf("=>");
            String text = l.substring(0, arrow);
            // The space before the arrow parts it from the file.
            if (text.endsWith(" ")) {
                text = text.substring(0, text.length() - 1);
            }
            String want = l.substring(arrow + 2).trim();
            String got;
            try {
                Controls m = Controls.parse(unescape(text));
                String written = m.format();
                // The file as written, after its first line.
                written = written.isEmpty() ? "" : written.substring(written.indexOf('\n') + 1);
                if (!written.isEmpty()) {
                    written = written.substring(0, written.length() - 1);
                }
                got = ("ok " + written.replace("\n", "|")).trim();
                check(Controls.parse(m.format()).format().equals(m.format()), "the written file reads the same: " + l);
            } catch (IllegalArgumentException e) {
                got = "error " + e.getMessage();
            }
            check(got.equals(want), "mapping " + text + "\n    want " + want + "\n    got  " + got);
        }
    }

    private static final String[] ACTIONS = {"down", "up", "move", "cancel", "", "pointer_down", "pointer_up"};

    /** A number as the cases write it: whole, or with one decimal. */
    private static String num(float v) {
        if (Math.abs(v - Math.round(v)) < 0.001f) {
            return String.format(Locale.ROOT, "%.0f", (double) v);
        }
        return String.format(Locale.ROOT, "%.1f", (double) v);
    }

    private static String written(Controls.Touch t) {
        StringBuilder s = new StringBuilder(ACTIONS[t.action] + " " + t.index + ((t.flags & Controls.FLAG_CANCELED) != 0 ? " canceled:" : ":"));
        for (int i = 0; i < t.ids.length; i++) {
            s.append(' ').append(t.ids[i]).append('@').append(num(t.xs[i])).append(',').append(num(t.ys[i]));
        }
        return s.toString();
    }

    /** A touch of the screen's as a case writes it: ACTION INDEX: id@x,y ... */
    private static Controls.Touch touchOf(String s, long time) {
        String[] w = s.split(" ");
        int action = 0;
        for (int a = 0; a < ACTIONS.length; a++) {
            if (w[0].equals(ACTIONS[a])) {
                action = a;
            }
        }
        Controls.Touch t = new Controls.Touch(action, Integer.parseInt(w[1].replace(":", "")), time, time, w.length - 2);
        for (int i = 2; i < w.length; i++) {
            int at = w[i].indexOf('@'), comma = w[i].indexOf(',');
            t.ids[i - 2] = Integer.parseInt(w[i].substring(0, at));
            t.xs[i - 2] = Float.parseFloat(w[i].substring(at + 1, comma));
            t.ys[i - 2] = Float.parseFloat(w[i].substring(comma + 1));
        }
        return t;
    }

    /** The key code of a control's key. */
    private static int keycodeOf(String name) {
        for (int k = 0; k < 200; k++) {
            int c = Controls.ofKey(k);
            if (c >= 0 && Controls.NAMES[c].equals(name)) {
                return k;
            }
        }
        return -1;
    }

    private static void touchCases(List<String> lines) {
        Controls.Fingers pad = new Controls.Fingers();
        String name = "";
        long time = 0;
        for (String l : lines) {
            if (l.isEmpty() || l.startsWith("#")) {
                continue;
            }
            if (l.startsWith("case ")) {
                // Each case from nothing.
                pad = new Controls.Fingers();
                name = l.substring(5);
                continue;
            }
            int arrow = l.indexOf(" -> ");
            String step = arrow < 0 ? l : l.substring(0, arrow);
            String want = arrow < 0 ? "" : l.substring(arrow + 4);
            String[] w = step.split(" ");
            ArrayList<Controls.Touch> out = new ArrayList<Controls.Touch>();
            ArrayList<String> got = new ArrayList<String>();
            time++;
            if (w[0].equals("map")) {
                pad.mapping(Controls.parse(unescape(step.length() > 4 ? step.substring(4) : "")), time, out);
            } else if (w[0].equals("window")) {
                pad.window(Float.parseFloat(w[1]), Float.parseFloat(w[2]), time, out);
            } else if (w[0].equals("release")) {
                // The focus goes: the controller's fingers, and Android's own d-pad keys.
                pad.release(time, out);
                pad.handled();
            } else if (w[0].equals("gone")) {
                pad.gone(time, out);
            } else if (w[0].equals("unplugged")) {
                pad.unplugged(Integer.parseInt(w[1]), time, out);
            } else if (w[0].equals("key")) {
                // The controller's number after "from", 0 without.
                int device = w.length > 4 && w[3].equals("from") ? Integer.parseInt(w[4]) : 0;
                boolean taken = w[2].equals("canceled") ? pad.cancel(keycodeOf(w[1]), device, time, out)
                        : pad.key(keycodeOf(w[1]), w[2].equals("down"), device, time, out);
                got.add(taken ? "taken" : "game");
            } else if (w[0].equals("fallback")) {
                // A d-pad key Android made, by its direction.
                int keycode = Controls.KEY_DPAD_UP + java.util.Arrays.asList("up", "down", "left", "right").indexOf(w[1]);
                got.add(pad.fallback(keycode, !w[2].equals("up"), w[2].equals("repeat")) ? "taken" : "game");
            } else if (w[0].equals("handled")) {
                pad.handled();
            } else if (w[0].equals("axes") || w[0].equals("unhandled")) {
                Controls.Axes a = new Controls.Axes();
                // Android's cancel of the motion, with the values after it.
                boolean canceled = w.length > 1 && w[1].equals("canceled");
                // The controller's number after "from", 0 without.
                int device = 0;
                for (int i = canceled ? 2 : 1; i < w.length; i++) {
                    if (w[i].equals("from")) {
                        device = Integer.parseInt(w[i + 1]);
                        break;
                    }
                    String k = w[i].substring(0, 2);
                    float v = Float.parseFloat(w[i].substring(3));
                    if (k.equals("lx")) {
                        a.lx = v;
                    } else if (k.equals("ly")) {
                        a.ly = v;
                    } else if (k.equals("rx")) {
                        a.rx = v;
                    } else if (k.equals("ry")) {
                        a.ry = v;
                    } else if (k.equals("hx")) {
                        a.hx = v;
                    } else if (k.equals("hy")) {
                        a.hy = v;
                    } else if (k.equals("lt")) {
                        a.lt = v;
                    } else {
                        a.rt = v;
                    }
                }
                if (w[0].equals("unhandled")) {
                    pad.unhandled(a);
                } else {
                    int taken = canceled ? pad.axesCanceled(a, device, time, out) : pad.axes(a, device, time, out);
                    String[] names = {"lx", "ly", "rx", "ry", "hx", "hy", "lt", "rt"};
                    StringBuilder axes = new StringBuilder();
                    for (int i = 0; i < names.length; i++) {
                        if ((taken & (1 << i)) != 0) {
                            axes.append(axes.length() == 0 ? "" : ",").append(names[i]);
                        }
                    }
                    got.add("takes " + (axes.length() == 0 ? "nothing" : axes.toString()));
                }
            } else if (w[0].equals("touch")) {
                got.add(pad.touch(touchOf(step.substring(6), time), out) ? "taken" : "game");
            } else {
                check(false, name + ": a step this test knows: " + step);
            }
            for (Controls.Touch t : out) {
                got.add(written(t));
            }
            check(String.join(" ; ", got).equals(want), name + ": " + step + "\n    want " + want + "\n    got  " + String.join(" ; ", got));
        }
    }

    private static void others() {
        // A file longer than any mapping is not read.
        StringBuilder big = new StringBuilder();
        for (int i = 0; i <= Controls.MOST; i++) {
            big.append(' ');
        }
        try {
            Controls.parse(big.toString());
            check(false, "a file over 16 KB is refused");
        } catch (IllegalArgumentException e) {
            check(e.getMessage().equals("the mapping is longer than 16 KB"), "a file over 16 KB is refused: " + e.getMessage());
        }
        check(Controls.parse(big.substring(1)).count() == 0, "a file of 16 KB is read");
        // Its length goes by bytes, as the runtime and the tool count it: letters of three bytes each in a comment, fewer
        // than 16384 of them, are too many, and a longer file is refused, not read in part.
        StringBuilder korean = new StringBuilder("landscape\na 0.5 0.5 #");
        while (korean.toString().getBytes(java.nio.charset.StandardCharsets.UTF_8).length <= Controls.MOST) {
            korean.append('\uac00');
        }
        try {
            Controls.parse(korean.toString());
            check(false, "a file over 16 KB in bytes is refused");
        } catch (IllegalArgumentException e) {
            check(e.getMessage().equals("the mapping is longer than 16 KB"), "a file over 16 KB in bytes is refused: " + e.getMessage());
        }
        for (int size : new int[] {Controls.MOST + 1, 20480, 30012}) {
            byte[] file = new byte[size];
            byte[] head = "landscape\na 0.5 0.5\n#".getBytes(java.nio.charset.StandardCharsets.UTF_8);
            java.util.Arrays.fill(file, (byte) ' ');
            System.arraycopy(head, 0, file, 0, head.length);
            try {
                Controls.read(new java.io.ByteArrayInputStream(file));
                check(false, "a file of " + size + " bytes is refused");
            } catch (IllegalArgumentException | java.io.IOException e) {
                check("the mapping is longer than 16 KB".equals(e.getMessage()), "a file of " + size + " bytes is refused: " + e.getMessage());
            }
        }
        try {
            check(Controls.read(new java.io.ByteArrayInputStream("landscape\na 0.5 0.5\n".getBytes("UTF-8"))).count() == 1, "a file is read from a stream");
        } catch (java.io.IOException e) {
            check(false, "a file is read from a stream: " + e);
        }
        // The panel's edits: a joystick takes the place of its directions and the other way round, and a radius stays
        // within its ends.
        Controls m = new Controls();
        m.put(Controls.LANDSCAPE, Controls.LSTICK_UP, 0.2f, 0.3f, 0);
        m.put(Controls.LANDSCAPE, Controls.LSTICK_UP + 1, 0.2f, 0.5f, 0);
        m.put(Controls.LANDSCAPE, Controls.LSTICK, 0.2f, 0.4f, 0.9f);
        check(m.format().equals("# arm32on64 controller\nlandscape\nlstick 0.200 0.400 0.500\n"), "a joystick takes its directions' place: " + m.format());
        m.put(Controls.LANDSCAPE, Controls.LSTICK_UP, 1.5f, -1, 0);
        check(m.format().equals("# arm32on64 controller\nlandscape\nlstick-up 1.000 0.000\n"), "a direction takes the joystick's: " + m.format());
        check(m.copy().format().equals(m.format()) && m.copy() != m, "a copy is the same mapping");
        // Times: a gesture's first finger, and each event's own.
        Controls.Fingers pad = new Controls.Fingers();
        ArrayList<Controls.Touch> out = new ArrayList<Controls.Touch>();
        pad.mapping(Controls.parse("landscape\na 0.5 0.5\nb 0.1 0.1\n"), 1, out);
        pad.window(100, 50, 2, out);
        pad.key(96, true, 0, 10, out);
        pad.key(97, true, 0, 20, out);
        check(out.size() == 2 && out.get(1).downTime == 10 && out.get(1).time == 20, "a finger that joins keeps the gesture's first time");
        check(pad.held(Controls.A) && !pad.held(Controls.X), "a held control is told");
    }
}
