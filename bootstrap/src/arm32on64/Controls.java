package arm32on64;

import java.io.ByteArrayOutputStream;
import java.io.IOException;
import java.io.InputStream;
import java.nio.charset.StandardCharsets;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Locale;

/**
 * A game controller that presses the screen: the mapping, which gives controls of a controller places on the game's
 * window, and Fingers, which turns what the controller does into the touches a person would make there. The mapping is
 * the text file the panel and the provider write (files/arm32on64/controller), read the same way by the runtime
 * (runtime/src/controller.cpp) and the tool (internal/core/controls.go); the three are checked against the same cases
 * (test/controller). Nothing of Android in here, so that it is tested on any computer; Pad hands it the app's events.
 */
final class Controls {
    /** Each control's name in the file, in its order; a stick is a joystick or four directions, each like a button. */
    static final String[] NAMES = {
        "a", "b", "x", "y", "l1", "r1", "l2", "r2", "l3", "r3", "start", "select",
        "up", "down", "left", "right",
        "lstick", "lstick-up", "lstick-down", "lstick-left", "lstick-right",
        "rstick", "rstick-up", "rstick-down", "rstick-left", "rstick-right",
    };
    /** Controls by their place in NAMES. */
    static final int A = 0, B = 1, X = 2, Y = 3, L1 = 4, R1 = 5, L2 = 6, R2 = 7, L3 = 8, R3 = 9, START = 10, SELECT = 11;
    static final int UP = 12, DOWN = 13, LEFT = 14, RIGHT = 15;
    static final int LSTICK = 16, LSTICK_UP = 17, RSTICK = 21, RSTICK_UP = 22;
    /** The two shapes of window a mapping has a layout for: wider than tall, and not. */
    static final String[] SHAPES = {"landscape", "portrait"};
    static final int LANDSCAPE = 0, PORTRAIT = 1;
    /** The longest mapping file read, in bytes: every control in both shapes takes about a kilobyte. */
    static final int MOST = 16384;
    /** The longest number in it, in characters: three decimals are kept. */
    static final int MOST_DIGITS = 12;

    /** Android's key codes of a controller (KeyEvent), here so that this class needs no Android. */
    static final int KEY_DPAD_UP = 19, KEY_DPAD_DOWN = 20, KEY_DPAD_LEFT = 21, KEY_DPAD_RIGHT = 22;
    static final int KEY_A = 96, KEY_B = 97, KEY_X = 99, KEY_Y = 100, KEY_L1 = 102, KEY_R1 = 103, KEY_L2 = 104, KEY_R2 = 105;
    static final int KEY_THUMBL = 106, KEY_THUMBR = 107, KEY_START = 108, KEY_SELECT = 109;
    /** Android's motion actions (MotionEvent), and the flag of a finger that goes without being lifted. */
    static final int DOWN_ACTION = 0, UP_ACTION = 1, MOVE = 2, CANCEL = 3, POINTER_DOWN = 5, POINTER_UP = 6;
    static final int FLAG_CANCELED = 0x20;
    /**
     * The axes of a controller's motion event a mapping takes, which the game then reads at rest: a stick's both while
     * it is a joystick, and of a stick or the hat as four directions, an axis while it leans toward a direction that
     * has a place; a trigger's while it has one. What leans toward a direction without a place goes to the game.
     */
    static final int AXIS_LX = 1, AXIS_LY = 2, AXIS_RX = 4, AXIS_RY = 8, AXIS_HX = 16, AXIS_HY = 32, AXIS_LT = 64, AXIS_RT = 128;

    /** Places by shape and control: x and y in fractions of the window's width and height, then for a joystick its radius, a fraction of the shorter side; null for none. */
    final float[][][] at = new float[2][NAMES.length][];

    /** Whether a control is a stick as a joystick. */
    static boolean joystick(int c) {
        return c == LSTICK || c == RSTICK;
    }

    /** The joystick a direction belongs to, or -1 for a control that is no stick's direction. */
    static int stickOf(int c) {
        if (c > LSTICK && c <= LSTICK + 4) {
            return LSTICK;
        }
        if (c > RSTICK && c <= RSTICK + 4) {
            return RSTICK;
        }
        return -1;
    }

    /** A control by its name, or -1. */
    static int control(String name) {
        return Arrays.asList(NAMES).indexOf(name);
    }

    /** How many controls have a place in a shape. */
    int count(int shape) {
        int n = 0;
        for (float[] p : at[shape]) {
            n += p == null ? 0 : 1;
        }
        return n;
    }

    /** How many places in all; 0 is no mapping. */
    int count() {
        return count(LANDSCAPE) + count(PORTRAIT);
    }

    /** A copy, for a change that may not be kept. */
    Controls copy() {
        Controls c = new Controls();
        for (int s = 0; s < 2; s++) {
            for (int i = 0; i < NAMES.length; i++) {
                c.at[s][i] = at[s][i] == null ? null : at[s][i].clone();
            }
        }
        return c;
    }

    /**
     * Gives a control a place in a shape. A stick is a joystick or four directions: the other kind goes. r is the
     * joystick's radius, and nothing for the rest.
     */
    void put(int shape, int c, float x, float y, float r) {
        int stick = joystick(c) ? c : stickOf(c);
        if (stick >= 0) {
            for (int o = stick; o <= stick + 4; o++) {
                if (o != c && (joystick(o) || joystick(c))) {
                    at[shape][o] = null;
                }
            }
        }
        at[shape][c] = joystick(c) ? new float[] {clamp(x), clamp(y), Math.max(0.01f, Math.min(0.5f, r))} : new float[] {clamp(x), clamp(y), 0};
    }

    private static float clamp(float v) {
        return Math.max(0, Math.min(1, v));
    }

    /**
     * Reads a mapping file, in the same words as the runtime and the tool when it is wrong: such a file maps nothing. Its
     * length goes by its bytes in UTF-8, as the file has them.
     */
    static Controls parse(String text) {
        if (text.getBytes(StandardCharsets.UTF_8).length > MOST) {
            throw longer();
        }
        return parseText(text);
    }

    /**
     * Reads a mapping file from a stream: no more than one byte past MOST, so that a file of any size is never read whole,
     * and one past it is refused.
     */
    static Controls read(InputStream in) throws IOException {
        ByteArrayOutputStream all = new ByteArrayOutputStream();
        byte[] buf = new byte[4096];
        for (int n; all.size() <= MOST && (n = in.read(buf, 0, Math.min(buf.length, MOST + 1 - all.size()))) > 0;) {
            all.write(buf, 0, n);
        }
        if (all.size() > MOST) {
            throw longer();
        }
        // Counted as bytes before they are read as text, where what is not UTF-8 would count otherwise.
        return parseText(new String(all.toByteArray(), StandardCharsets.UTF_8));
    }

    private static IllegalArgumentException longer() {
        return new IllegalArgumentException("the mapping is longer than 16 KB");
    }

    private static Controls parseText(String text) {
        Controls out = new Controls();
        int shape = -1;
        boolean[] seen = new boolean[2];
        String[] lines = text.split("\n", -1);
        for (int n = 0; n < lines.length; n++) {
            String line = lines[n];
            int lineNo = n + 1;
            // A comment runs from # to the line's end.
            int hash = line.indexOf('#');
            if (hash >= 0) {
                line = line.substring(0, hash);
            }
            String[] w = words(line);
            if (w.length == 0) {
                continue;
            }
            String name = lowerAscii(w[0]);
            // A shape's line: the lines after it are its places.
            if (w.length == 1 && (name.equals(SHAPES[0]) || name.equals(SHAPES[1]))) {
                shape = name.equals(SHAPES[0]) ? LANDSCAPE : PORTRAIT;
                if (seen[shape]) {
                    throw wrong(lineNo, name + " is there twice");
                }
                seen[shape] = true;
                continue;
            }
            int c = control(name);
            if (c < 0) {
                throw wrong(lineNo, w[0] + " is not a control of a controller");
            }
            if (shape < 0) {
                throw wrong(lineNo, "a place before landscape or portrait");
            }
            int want = joystick(c) ? 4 : 3;
            if (w.length != want) {
                throw wrong(lineNo, name + (want == 4 ? " takes x, y and a radius" : " takes x and y"));
            }
            float[] p = new float[3];
            for (int i = 1; i < want; i++) {
                boolean radius = i == 3;
                double v = number(w[i]);
                // More digits than any place needs is a mistake, not a finer place.
                if (!Double.isNaN(v) && w[i].length() > MOST_DIGITS) {
                    throw wrong(lineNo, w[i] + " has more than " + MOST_DIGITS + " characters");
                }
                // A place on the window, or a radius that is neither a dot nor more than the window.
                if (Double.isNaN(v) || (radius ? v < 0.01 || v > 0.5 : v > 1)) {
                    throw wrong(lineNo, w[i] + (radius ? " is not a radius from 0.01 to 0.5" : " is not a number from 0 to 1"));
                }
                p[i - 1] = (float) v;
            }
            float[][] l = out.at[shape];
            if (l[c] != null) {
                throw wrong(lineNo, name + " is in " + SHAPES[shape] + " twice");
            }
            // A stick is a joystick or four directions in one layout, not both.
            int stick = joystick(c) ? c : stickOf(c);
            if (stick >= 0) {
                for (int o = stick; o <= stick + 4; o++) {
                    if (o != c && l[o] != null && (joystick(o) || joystick(c))) {
                        throw wrong(lineNo, name + " goes with " + NAMES[o] + " in " + SHAPES[shape]
                                + ": a stick is a joystick or four directions");
                    }
                }
            }
            l[c] = p;
        }
        return out;
    }

    private static IllegalArgumentException wrong(int line, String what) {
        return new IllegalArgumentException("line " + line + ": " + what);
    }

    /** The words of a line: what spaces, tabs and a carriage return of a file from Windows part. */
    private static String[] words(String line) {
        ArrayList<String> out = new ArrayList<String>();
        int i = 0;
        while (i < line.length()) {
            while (i < line.length() && blank(line.charAt(i))) {
                i++;
            }
            int j = i;
            while (j < line.length() && !blank(line.charAt(j))) {
                j++;
            }
            if (j > i) {
                out.add(line.substring(i, j));
            }
            i = j;
        }
        return out.toArray(new String[0]);
    }

    /** A word with A to Z in lower case and nothing else changed, as the runtime and the tool read names. */
    static String lowerAscii(String s) {
        char[] c = s.toCharArray();
        for (int i = 0; i < c.length; i++) {
            if (c[i] >= 'A' && c[i] <= 'Z') {
                c[i] = (char) (c[i] - 'A' + 'a');
            }
        }
        return new String(c);
    }

    private static boolean blank(char c) {
        return c == ' ' || c == '\t' || c == '\r';
    }

    /**
     * A number as the file has it: digits with a point and more digits, either side may be left out but not both. No
     * sign, no exponent and no comma; NaN for anything else. Read digit by digit, as the runtime and the tool read it.
     */
    static double number(String s) {
        if (s.isEmpty()) {
            return Double.NaN;
        }
        double whole = 0, part = 0, scale = 1;
        boolean point = false, digits = false;
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            if (c == '.' && !point) {
                point = true;
                continue;
            }
            if (c < '0' || c > '9') {
                return Double.NaN;
            }
            digits = true;
            if (point) {
                scale /= 10;
                part += (c - '0') * scale;
            } else {
                whole = whole * 10 + (c - '0');
            }
        }
        return digits ? whole + part : Double.NaN;
    }

    /** The file as it is written: every place with three decimals, the shapes and controls in their order; "" for none. */
    String format() {
        if (count() == 0) {
            return "";
        }
        StringBuilder out = new StringBuilder("# arm32on64 controller\n");
        for (int s = 0; s < 2; s++) {
            if (count(s) == 0) {
                continue;
            }
            out.append(SHAPES[s]).append('\n');
            for (int c = 0; c < NAMES.length; c++) {
                float[] p = at[s][c];
                if (p == null) {
                    continue;
                }
                // Three decimals: a pixel or so on any screen, and the same text from every reader of it.
                out.append(NAMES[c]).append(' ').append(three(p[0])).append(' ').append(three(p[1]));
                if (joystick(c)) {
                    out.append(' ').append(three(p[2]));
                }
                out.append('\n');
            }
        }
        return out.toString();
    }

    /**
     * A number with three decimals: rounded to thousandths first, half up, so that a place half way between two (0.0625)
     * is written the same by the runtime and the tool, whose formatting rounds ties otherwise.
     */
    private static String three(float v) {
        return String.format(Locale.ROOT, "%.3f", Math.round((double) v * 1000) / 1000.0);
    }

    /** The control a key of a controller is, or -1 for a key that is none. */
    static int ofKey(int keycode) {
        switch (keycode) {
            case KEY_A: return A;
            case KEY_B: return B;
            case KEY_X: return X;
            case KEY_Y: return Y;
            case KEY_L1: return L1;
            case KEY_R1: return R1;
            case KEY_L2: return L2;
            case KEY_R2: return R2;
            case KEY_THUMBL: return L3;
            case KEY_THUMBR: return R3;
            case KEY_START: return START;
            case KEY_SELECT: return SELECT;
            case KEY_DPAD_UP: return UP;
            case KEY_DPAD_DOWN: return DOWN;
            case KEY_DPAD_LEFT: return LEFT;
            case KEY_DPAD_RIGHT: return RIGHT;
            default: return -1;
        }
    }

    /**
     * A touch event as the game gets it: Android's action, the index of the finger it is about, the time of the
     * gesture's first finger and of this event, and every finger down in the order of their ids.
     */
    static final class Touch {
        int action;
        int index;
        /** FLAG_CANCELED on a finger that goes up without being lifted, where others stay. */
        int flags;
        long downTime, time;
        int[] ids;
        float[] xs, ys;

        Touch(int action, int index, long downTime, long time, int n) {
            this.action = action;
            this.index = index;
            this.downTime = downTime;
            this.time = time;
            ids = new int[n];
            xs = new float[n];
            ys = new float[n];
        }
    }

    /**
     * What a controller's sticks, d-pad and triggers read in one event, as Android reports them for a standard
     * controller: the left stick on AXIS_X and AXIS_Y, the right on AXIS_Z and AXIS_RZ, the d-pad on the hat axes, and
     * each trigger on its own axis or as brake and gas.
     */
    static final class Axes {
        float lx, ly, rx, ry, hx, hy, lt, rt;
    }

    /**
     * The touches a mapping makes of a controller, merged with the person's own on the screen into one stream, as the
     * game would get from fingers: runtime/src/controller.cpp's Pad, step for step. A controller's finger takes the lowest
     * pointer id that none has; a finger of the screen keeps its own unless one of the controller's has it, and takes
     * the lowest free one then, until it lifts. While no finger of the controller is down and none of the screen's has
     * another id, the screen's events go to the game as they are. One thread at a time.
     */
    static final class Fingers {
        /** A finger down: its id to the game, where it is, and whose: a control's (control >= 0), or the screen's id. */
        private static final class Slot {
            int id;
            float x, y;
            int control;
            int real;

            Slot(int id, float x, float y, int control, int real) {
                this.id = id;
                this.x = x;
                this.y = y;
                this.control = control;
                this.real = real;
            }
        }

        /** Controllers' numbers, a few at a time: whether one is there, and it put in once or taken out. */
        private static final class Ids {
            private final ArrayList<Integer> ids = new ArrayList<Integer>();

            /** A list for each of n controls. */
            static Ids[] each(int n) {
                Ids[] all = new Ids[n];
                for (int i = 0; i < n; i++) {
                    all[i] = new Ids();
                }
                return all;
            }

            boolean has(int id) {
                return ids.contains(id);
            }

            void add(int id) {
                if (!ids.contains(id)) {
                    ids.add(id);
                }
            }

            void drop(int id) {
                ids.remove(Integer.valueOf(id));
            }

            boolean empty() {
                return ids.isEmpty();
            }

            /** The numbers as they are now, for a loop that changes the list. */
            ArrayList<Integer> all() {
                return new ArrayList<Integer>(ids);
            }

            void clear() {
                ids.clear();
            }
        }

        private Controls mapping = new Controls();
        private int shape = LANDSCAPE;
        private float width, height;
        /**
         * What holds each control down: the keys of controllers, by their numbers (the place stays down while any of them
         * does), or an axis past its threshold.
         */
        private final Ids[] holders = Ids.each(NAMES.length);
        private final boolean[] moved = new boolean[NAMES.length];
        /**
         * Whether each stick's joystick finger is down, and the controller whose motion events were read last, whose axes
         * those are.
         */
        private final boolean[] engaged = new boolean[2];
        private int sticksFrom = -1;
        /**
         * Keys whose down the mapping took and which counted as let go since (release), by their controllers: their
         * repeats and ups change nothing. Keys whose down went to the game, by their controllers: their ups go there too.
         */
        private final Ids[] letGo = Ids.each(NAMES.length);
        private final Ids[] game = Ids.each(NAMES.length);
        /** The controllers that went, the last few of them. */
        private final ArrayList<Integer> gone = new ArrayList<Integer>();
        /**
         * Android's d-pad keys made of the left stick and the hat: where it holds each of their axes (x and y of the
         * stick, x and y of the hat: -1, 0 or 1), the downs it made and the game has not had yet, in order (direction
         * from up, and 4 more where the mapping takes it), and whether the last down of each direction was taken.
         */
        private final int[] android = new int[4];
        private final ArrayList<Integer> made = new ArrayList<Integer>();
        private final boolean[] heldKey = new boolean[4];
        /** The fingers down, in the order of their ids. */
        private final ArrayList<Slot> slots = new ArrayList<Slot>();
        private long downTime;

        /** The mapping to go by; the controller's fingers lift first. */
        void mapping(Controls m, long time, ArrayList<Touch> out) {
            release(time, out);
            mapping = m;
        }

        /** The mapping gone by now. */
        Controls mapping() {
            return mapping;
        }

        /** The window's size in pixels; fingers down at another size lift, and the controls go on from rest. */
        void window(float w, float h, long time, ArrayList<Touch> out) {
            if (w == width && h == height) {
                return;
            }
            release(time, out);
            width = w;
            height = h;
            shape = w > h ? LANDSCAPE : PORTRAIT;
        }

        /** The layout's shape, by the window's. */
        int shape() {
            return shape;
        }

        /** Whether the layout for the window as it is has a place: with none, the controller goes to the game. */
        boolean active() {
            return width > 0 && height > 0 && mapping.count(shape) > 0;
        }

        /** Whether a control is held down now, for a test of the mapping. */
        boolean held(int c) {
            return !holders[c].empty() || moved[c];
        }

        /** Where a stick's finger is now, in pixels, or null while it is not down. */
        float[] finger(int c) {
            Slot s = controlSlot(c);
            return s == null ? null : new float[] {s.x, s.y};
        }

        private float[] place(int c) {
            float[] p = mapping.at[shape][c];
            return new float[] {p[0] * width, p[1] * height};
        }

        /**
         * A key of a controller going down or up; from is the controller's number, as Android gives it. True when the
         * mapping takes it, which the game then does not get.
         */
        boolean key(int keycode, boolean down, int from, long time, ArrayList<Touch> out) {
            int c = ofKey(keycode);
            if (c < 0) {
                return false;
            }
            // A key of a controller that went: what it held went with it (unplugged), and what comes of it after (its up
            // read late, a repeat on the way, Android's cancel of a key it still counts down as the focus goes) changes
            // nothing, but where the key's down went to the game, which gets the rest as it would. Android numbers each
            // controller that comes anew, so one that went never comes back under its number.
            if (gone.contains(from) && !game[c].has(from)) {
                return true;
            }
            // A key of this controller's whose down went to the game goes there until it is up, whatever the mapping says
            // by then.
            if (game[c].has(from)) {
                if (!down) {
                    game[c].drop(from);
                }
                return false;
            }
            // A key of this controller's that the mapping took and let go since (the focus went, or the mapping or the
            // window changed): its repeats and its up change nothing.
            if (letGo[c].has(from)) {
                if (!down) {
                    letGo[c].drop(from);
                }
                return true;
            }
            // A key the layout has no place for goes to the game, and its up after it.
            if (!active() || mapping.at[shape][c] == null) {
                if (down) {
                    game[c].add(from);
                }
                return false;
            }
            if (down) {
                // The place goes down with the first controller that holds it; a repeat, or another controller's key,
                // changes nothing.
                holders[c].add(from);
                update(c, time, out);
                return true;
            }
            if (holders[c].has(from)) {
                // The place lifts when the last controller that held it lets go.
                holders[c].drop(from);
                update(c, time, out);
                return true;
            }
            // Held by another controller: its own up lifts the place.
            if (!holders[c].empty()) {
                return true;
            }
            // An up without its down: Android took the down before the app saw it (the first d-pad press after a touch,
            // which moves the focus to a widget). The place is tapped, so that the press is not lost.
            holders[c].add(from);
            update(c, time, out);
            holders[c].drop(from);
            update(c, time, out);
            return true;
        }

        /**
         * A key's up that Android canceled (FLAG_CANCELED), as it does for a key down when the window loses the focus or
         * the controller goes: what that controller's keys hold goes as an interrupted gesture's does (end). True when the
         * mapping takes the key.
         */
        boolean cancel(int keycode, int from, long time, ArrayList<Touch> out) {
            int c = ofKey(keycode);
            // A key the mapping did not press a place for with this controller, or one of a controller that went, goes as
            // any up does.
            if (c < 0 || !holders[c].has(from) || gone.contains(from)) {
                return key(keycode, false, from, time, out);
            }
            end(from, time, out);
            // Its up is this one; the controller's other keys still down find nothing to lift when theirs come.
            letGo[c].drop(from);
            return true;
        }

        /**
         * The controller `from` went (unplugged, out of battery). The up of a key it held can go with it, unread, and
         * Android 17 then sends none, not even a cancel: a key of it whose down the mapping took and that is still down
         * ends as Android's cancel of it would end it (cancel), and what other controllers hold stays down. What comes of
         * the controller after, its up read late or Android's cancel of a key it still counts down as the focus goes,
         * changes nothing, but where the key's down went to the game.
         */
        void unplugged(int from, long time, ArrayList<Touch> out) {
            if (gone.contains(from)) {
                return;
            }
            gone.add(from);
            // The last few are enough, as each controller that comes has a number of its own.
            if (gone.size() > 8) {
                gone.remove(0);
            }
            // Its keys still down: as Android's cancel of one would, what they hold goes as an interrupted gesture's does,
            // and what other controllers hold stays.
            end(from, time, out);
            // Its keys counted as let go wait for an up that changes nothing now (key), whether it comes or not.
            for (int c = 0; c < NAMES.length; c++) {
                letGo[c].drop(from);
            }
        }

        /**
         * What one controller's keys hold goes as an interrupted gesture's does: the fingers of places no other
         * controller holds too go, with a cancel where they are all the fingers down, else each up as canceled; its keys
         * count as let go.
         */
        private void end(int from, long time, ArrayList<Touch> out) {
            // Its keys count as let go, their ups to change nothing.
            boolean had = false;
            for (int c = 0; c < NAMES.length; c++) {
                if (!holders[c].has(from)) {
                    continue;
                }
                holders[c].drop(from);
                letGo[c].add(from);
                had = true;
            }
            // None of its keys held anything, and its motion events were not the last read: a stick of it lifts when it
            // comes back to rest, or as the controller goes (gone). Where they were, its d-pad as a hat and its triggers as
            // axes end as its keys would, in one cancel, as on a controller that reports them as keys.
            if (!had && from != sticksFrom) {
                return;
            }
            // Its axes, where its motion events were the last read: they go with its keys, so that its whole hold ends at
            // once.
            boolean axes = from == sticksFrom;
            // The places no other controller holds now: those fingers go. One an axis holds stays, unless the axes go too.
            ArrayList<Integer> going = new ArrayList<Integer>();
            for (int c = 0; c < NAMES.length; c++) {
                if (controlSlot(c) == null || !holders[c].empty() || (moved[c] && !axes)) {
                    continue;
                }
                going.add(c);
            }
            if (axes) {
                // From rest, as after the focus went (release).
                java.util.Arrays.fill(moved, false);
                engaged[0] = false;
                engaged[1] = false;
                sticksFrom = -1;
            }
            if (going.isEmpty()) {
                return;
            }
            if (going.size() == slots.size()) {
                // They are all the fingers down: the gesture ends as Android ends one it interrupts, so that a game acting
                // on a lift (a button that fires as it is let go) does nothing.
                out.add(now(CANCEL, 0, time));
                slots.clear();
                return;
            }
            // Other fingers stay, the screen's or another controller's: each of these goes up, marked as canceled.
            for (int c : going) {
                Slot s = controlSlot(c);
                Touch t = now(POINTER_UP, slots.indexOf(s), time);
                t.flags = FLAG_CANCELED;
                out.add(t);
                slots.remove(s);
            }
        }

        private void update(int c, long time, ArrayList<Touch> out) {
            boolean want = !holders[c].empty() || moved[c];
            boolean has = controlSlot(c) != null;
            if (want && !has && mapping.at[shape][c] != null) {
                float[] p = place(c);
                press(c, p[0], p[1], time, out);
            } else if (!want && has) {
                lift(c, time, out);
            }
        }

        /**
         * The axes of a controller's motion event, from the controller `from`; returns the axes the mapping takes in it
         * (mask), read at rest. One of a controller that went, come after Android told of its going (the two come
         * different ways), presses and lifts nothing.
         */
        int axes(Axes a, int from, long time, ArrayList<Touch> out) {
            // Of a controller that went: its going was told already, and nothing would lift what this pressed. The app
            // reads what the mapping takes at rest all the same.
            if (gone.contains(from)) {
                return mask(a);
            }
            // Whose these axes are: its going, or Android's cancel of its key, ends them with its keys (end).
            sticksFrom = from;
            return sticks(a, time, out);
        }

        /**
         * Android's cancel of a controller's motion (ACTION_CANCEL, with the last values), which it sends where a stick,
         * the d-pad or a trigger is off rest as the controller goes, and as the focus leaves the window: what the
         * controller `from` holds goes as an interrupted gesture's does (end), as with Android's cancel of one of its
         * keys. The notice of its going comes another way and may be first or after: the hold ends once, the same either
         * way. The controller does not count as gone, as the focus may be all that went. Returns the axes the mapping
         * takes in it (mask), read at rest.
         */
        int axesCanceled(Axes a, int from, long time, ArrayList<Touch> out) {
            // Its hold ends as with a canceled key of it: its keys' places, and its axes where its motion events were the
            // last read, in one cancel where they are all the fingers down. Of a controller that went, its going ended
            // them already.
            if (!gone.contains(from)) {
                end(from, time, out);
            }
            // The app reads what the mapping takes at rest in it all the same.
            return mask(a);
        }

        /** Whether a controller is one that went (unplugged): what comes of it changes nothing. */
        boolean went(int from) {
            return gone.contains(from);
        }

        /** The sticks, the hat and the triggers as they read now (axes). */
        private int sticks(Axes a, long time, ArrayList<Touch> out) {
            if (!active()) {
                return 0;
            }
            float[][] l = mapping.at[shape];
            boolean[] movedOne = new boolean[1];
            if (l[LSTICK] != null) {
                stick(LSTICK, a.lx, a.ly, time, out, movedOne);
            } else if (any(l, LSTICK_UP)) {
                directions(LSTICK_UP, a.lx, a.ly, 0.5f, 0.35f, time, out);
            }
            if (l[RSTICK] != null) {
                stick(RSTICK, a.rx, a.ry, time, out, movedOne);
            } else if (any(l, RSTICK_UP)) {
                directions(RSTICK_UP, a.rx, a.ry, 0.5f, 0.35f, time, out);
            }
            // The d-pad as a hat: -1, 0 or 1 on each axis.
            if (any(l, UP)) {
                directions(UP, a.hx, a.hy, 0.5f, 0.5f, time, out);
            }
            if (l[L2] != null) {
                trigger(L2, a.lt, time, out);
            }
            if (l[R2] != null) {
                trigger(R2, a.rt, time, out);
            }
            // One move event for every joystick finger that moved.
            if (movedOne[0]) {
                out.add(now(MOVE, 0, time));
            }
            return mask(a);
        }

        /** The axes the mapping takes in an event with these values (AXIS_*). */
        int mask(Axes a) {
            if (!active()) {
                return 0;
            }
            float[][] l = mapping.at[shape];
            int m = 0;
            // A stick as a joystick: both of its axes, wherever it leans; as four directions, an axis while it leans
            // toward a direction that has a place. The other way goes to the game as it is.
            m |= l[LSTICK] != null ? AXIS_LX | AXIS_LY : lean(l, LSTICK_UP, a.lx, a.ly, AXIS_LX, AXIS_LY);
            m |= l[RSTICK] != null ? AXIS_RX | AXIS_RY : lean(l, RSTICK_UP, a.rx, a.ry, AXIS_RX, AXIS_RY);
            m |= lean(l, UP, a.hx, a.hy, AXIS_HX, AXIS_HY);
            if (l[L2] != null) {
                m |= AXIS_LT;
            }
            if (l[R2] != null) {
                m |= AXIS_RT;
            }
            return m;
        }

        private static int lean(float[][] l, int up, float x, float y, int bx, int by) {
            int m = 0;
            if ((y < 0 && l[up] != null) || (y > 0 && l[up + 1] != null)) {
                m |= by;
            }
            if ((x < 0 && l[up + 2] != null) || (x > 0 && l[up + 3] != null)) {
                m |= bx;
            }
            return m;
        }

        /**
         * The controller went (unplugged, out of battery): what its sticks, d-pad and triggers held lifts, as no event of
         * it comes any more to say they came back to rest.
         */
        void gone(long time, ArrayList<Touch> out) {
            sticks(new Axes(), time, out);
        }

        /**
         * The game did not take a controller's motion event, a move: Android turns it into d-pad keys of its own
         * (FLAG_FALLBACK) where the left stick or the hat crosses half way (android.view.ViewRootImpl's joystick keys).
         */
        void unhandled(Axes a) {
            // In Android's order: the left stick's x and y, then the hat's.
            float[] v = {a.lx, a.ly, a.hx, a.hy};
            for (int i = 0; i < 4; i++) {
                int state = v[i] >= 0.5f ? 1 : v[i] <= -0.5f ? -1 : 0;
                if (state == android[i]) {
                    continue;
                }
                android[i] = state;
                // Back to the middle: Android makes the up of the key it held, which goes as its down went (fallback).
                if (state == 0) {
                    continue;
                }
                // An x axis makes left or right, a y axis up or down, in the order of the controls: up, down, left, right.
                int direction = (i % 2 == 0 ? 2 : 0) + (state > 0 ? 1 : 0);
                float[][] l = mapping.at[shape];
                boolean take = active() && (i < 2 ? l[LSTICK] != null || l[LSTICK_UP + direction] != null : l[UP + direction] != null);
                // A few at most wait at once; more means Android made fewer than counted, and the oldest are of no use.
                if (made.size() >= 16) {
                    made.remove(0);
                }
                made.add(direction + (take ? 4 : 0));
            }
        }

        /** The game took a controller's motion event, or one that is not a move came: Android lets go of its keys. */
        void handled() {
            Arrays.fill(android, 0);
        }

        /**
         * A d-pad key Android made so: true when the mapping takes what made it, which the game then does not get (the
         * left stick as a joystick, or a direction of it or of the hat that has a place). A key whose down was taken has
         * its repeats and its up taken too.
         */
        boolean fallback(int keycode, boolean down, boolean repeat) {
            // DPAD_UP, DOWN, LEFT and RIGHT are four codes in a row, in the order of the controls.
            int d = keycode - KEY_DPAD_UP;
            if (d < 0 || d > 3) {
                return false;
            }
            if (!down) {
                boolean taken = heldKey[d];
                heldKey[d] = false;
                return taken;
            }
            if (repeat) {
                return heldKey[d];
            }
            // The first down made of that direction that has not come yet; any before it did not come at all.
            for (int i = 0; i < made.size(); i++) {
                int m = made.get(i);
                if (m % 4 != d) {
                    continue;
                }
                heldKey[d] = m >= 4;
                made.subList(0, i + 1).clear();
                return heldKey[d];
            }
            heldKey[d] = false;
            return false;
        }

        private static boolean any(float[][] l, int from) {
            return l[from] != null || l[from + 1] != null || l[from + 2] != null || l[from + 3] != null;
        }

        private void stick(int c, float x, float y, long time, ArrayList<Touch> out, boolean[] movedOne) {
            int k = c == LSTICK ? 0 : 1;
            float m = (float) Math.sqrt(x * x + y * y);
            float[] center = place(c);
            // Out of the middle: the finger comes down at the center and moves from there. Back in it, by less than it
            // took to start, so that a stick at the edge does not flicker: it lifts.
            if (!engaged[k] && m > 0.25f) {
                engaged[k] = true;
                moved[c] = true;
                press(c, center[0], center[1], time, out);
            } else if (engaged[k] && m < 0.15f) {
                engaged[k] = false;
                moved[c] = false;
                lift(c, time, out);
                return;
            }
            Slot s = engaged[k] ? controlSlot(c) : null;
            if (s == null) {
                return;
            }
            // As far from the center as the stick is from its rest, out to the radius, by the window's shorter side.
            float scale = m > 1 ? 1 / m : 1;
            float r = mapping.at[shape][c][2] * Math.min(width, height);
            float nx = center[0] + x * scale * r, ny = center[1] + y * scale * r;
            if (nx != s.x || ny != s.y) {
                s.x = nx;
                s.y = ny;
                movedOne[0] = true;
            }
        }

        private void directions(int up, float x, float y, float pressAt, float letGo, long time, ArrayList<Touch> out) {
            // Up, down, left and right: how far the stick or the hat leans that way.
            float[] amount = {-y, y, -x, x};
            for (int i = 0; i < 4; i++) {
                int c = up + i;
                boolean was = moved[c];
                boolean is = was ? amount[i] > letGo : amount[i] > pressAt;
                if (is != was) {
                    moved[c] = is;
                    update(c, time, out);
                }
            }
        }

        private void trigger(int c, float v, long time, ArrayList<Touch> out) {
            // Half way pressed, and let go below a third, so that a trigger held at the point does not flicker.
            boolean was = moved[c];
            boolean is = was ? v > 0.35f : v > 0.5f;
            if (is != was) {
                moved[c] = is;
                update(c, time, out);
            }
        }

        /**
         * The window lost the focus: the controller's fingers go as an interrupted gesture's do (a cancel where the screen
         * has no finger down, else each one up as canceled), and every control counts as let go.
         */
        void release(long time, ArrayList<Touch> out) {
            boolean screen = false, controller = false;
            for (Slot s : slots) {
                screen |= s.control < 0;
                controller |= s.control >= 0;
            }
            if (controller && !screen) {
                // Only the controller's fingers: the gesture ends as Android ends one it interrupts, so that a game acting
                // on a lift (a button that fires as it is let go) does nothing.
                out.add(now(CANCEL, 0, time));
                slots.clear();
            } else if (controller) {
                // The screen's fingers stay: each of the controller's goes up, marked as canceled.
                for (int c = 0; c < NAMES.length; c++) {
                    Slot s = controlSlot(c);
                    if (s == null) {
                        continue;
                    }
                    Touch t = now(POINTER_UP, slots.indexOf(s), time);
                    t.flags = FLAG_CANCELED;
                    out.add(t);
                    slots.remove(s);
                }
            }
            for (int c = 0; c < NAMES.length; c++) {
                // A key still down: its up, when it comes, finds nothing to lift.
                for (int d : holders[c].all()) {
                    letGo[c].add(d);
                }
                holders[c].clear();
                moved[c] = false;
            }
            engaged[0] = false;
            engaged[1] = false;
        }

        /**
         * A touch of the screen's, as action, index and fingers (ids and places). True when it is merged: the game gets
         * out in its place. False: it goes to the game as it is.
         */
        boolean touch(Touch real, ArrayList<Touch> out) {
            switch (real.action) {
                case DOWN_ACTION: {
                    // A gesture of the screen's begins: what is left of one that never ended goes.
                    for (int i = slots.size() - 1; i >= 0; i--) {
                        if (slots.get(i).control < 0) {
                            slots.remove(i);
                        }
                    }
                    if (real.ids.length == 0) {
                        return false;
                    }
                    if (slots.isEmpty()) {
                        downTime = real.downTime;
                    }
                    Slot s = add(real.ids[0], real.xs[0], real.ys[0]);
                    if (!merging()) {
                        return false;
                    }
                    out.add(now(slots.size() == 1 ? DOWN_ACTION : POINTER_DOWN, slots.indexOf(s), real.time));
                    return true;
                }
                case POINTER_DOWN: {
                    if (real.index < 0 || real.index >= real.ids.length) {
                        return merging();
                    }
                    follow(real);
                    Slot s = add(real.ids[real.index], real.xs[real.index], real.ys[real.index]);
                    if (!merging()) {
                        return false;
                    }
                    out.add(now(POINTER_DOWN, slots.indexOf(s), real.time));
                    return true;
                }
                case MOVE:
                    follow(real);
                    if (!merging()) {
                        return false;
                    }
                    out.add(now(MOVE, 0, real.time));
                    return true;
                case POINTER_UP:
                case UP_ACTION: {
                    if (real.index < 0 || real.index >= real.ids.length) {
                        return merging();
                    }
                    follow(real);
                    boolean merged = merging();
                    Slot s = realSlot(real.ids[real.index]);
                    if (s != null && merged) {
                        out.add(now(slots.size() == 1 ? UP_ACTION : POINTER_UP, slots.indexOf(s), real.time));
                    }
                    if (s != null) {
                        slots.remove(s);
                    }
                    return merged;
                }
                case CANCEL: {
                    boolean merged = merging();
                    boolean controller = false;
                    for (Slot s : slots) {
                        controller |= s.control >= 0;
                    }
                    if (merged && !controller) {
                        // Only the screen's fingers, under other ids: the gesture ends as the screen ended it.
                        out.add(now(CANCEL, 0, real.time));
                    }
                    // With the controller's fingers down, the screen's go up one by one, marked as canceled as Android ended
                    // them, and the controller's stay.
                    for (int i = slots.size() - 1; i >= 0; i--) {
                        if (slots.get(i).control >= 0) {
                            continue;
                        }
                        if (merged && controller) {
                            Touch t = now(POINTER_UP, i, real.time);
                            t.flags = FLAG_CANCELED;
                            out.add(t);
                        }
                        slots.remove(i);
                    }
                    return merged;
                }
                default:
                    // Anything else (a hover, say) goes as it is.
                    return false;
            }
        }

        /** The screen's fingers as the event has them: where each is now. */
        private void follow(Touch real) {
            for (int i = 0; i < real.ids.length; i++) {
                Slot s = realSlot(real.ids[i]);
                if (s != null) {
                    s.x = real.xs[i];
                    s.y = real.ys[i];
                }
            }
        }

        /** A finger of the screen's that comes down: its own id, or the lowest free one where the controller has that. */
        private Slot add(int id, float x, float y) {
            boolean taken = false;
            for (Slot s : slots) {
                taken |= s.id == id;
            }
            Slot s = new Slot(taken ? freeId() : id, x, y, -1, id);
            insert(s);
            return s;
        }

        private void insert(Slot s) {
            int i = 0;
            while (i < slots.size() && slots.get(i).id <= s.id) {
                i++;
            }
            slots.add(i, s);
        }

        private void press(int control, float x, float y, long time, ArrayList<Touch> out) {
            Slot s = new Slot(freeId(), x, y, control, -1);
            insert(s);
            if (slots.size() == 1) {
                // The first finger: a gesture begins.
                downTime = time;
                out.add(now(DOWN_ACTION, 0, time));
                return;
            }
            out.add(now(POINTER_DOWN, slots.indexOf(s), time));
        }

        private void lift(int control, long time, ArrayList<Touch> out) {
            Slot s = controlSlot(control);
            if (s == null) {
                return;
            }
            // The last finger ends the gesture; another lifts from it.
            out.add(now(slots.size() == 1 ? UP_ACTION : POINTER_UP, slots.indexOf(s), time));
            slots.remove(s);
        }

        private Touch now(int action, int index, long time) {
            Touch t = new Touch(action, index, downTime, time, slots.size());
            for (int i = 0; i < slots.size(); i++) {
                Slot s = slots.get(i);
                t.ids[i] = s.id;
                t.xs[i] = s.x;
                t.ys[i] = s.y;
            }
            return t;
        }

        private int freeId() {
            int id = 0;
            // The slots are in the order of their ids: the first gap.
            for (Slot s : slots) {
                if (s.id != id) {
                    break;
                }
                id++;
            }
            return id;
        }

        private Slot controlSlot(int control) {
            for (Slot s : slots) {
                if (s.control == control) {
                    return s;
                }
            }
            return null;
        }

        private Slot realSlot(int real) {
            for (Slot s : slots) {
                if (s.control < 0 && s.real == real) {
                    return s;
                }
            }
            return null;
        }

        /** Whether the screen's events are rewritten: a finger of the controller is down, or one of the screen's has another id. */
        private boolean merging() {
            for (Slot s : slots) {
                if (s.control >= 0 || s.id != s.real) {
                    return true;
                }
            }
            return false;
        }
    }
}
