package arm32on64;

import android.app.Activity;
import android.graphics.Bitmap;
import android.graphics.Canvas;
import android.graphics.Paint;
import android.graphics.Rect;
import android.graphics.RectF;
import android.graphics.Typeface;
import android.graphics.drawable.GradientDrawable;
import android.os.Build;
import android.os.SystemClock;
import android.util.Log;
import android.util.TypedValue;
import android.view.Gravity;
import android.view.InputDevice;
import android.view.KeyEvent;
import android.view.MotionEvent;
import android.view.View;
import android.view.ViewConfiguration;
import android.view.ViewGroup;
import android.view.WindowInsets;
import android.widget.FrameLayout;
import android.widget.LinearLayout;
import android.widget.TextView;

import java.util.ArrayList;
import java.util.Locale;

/**
 * The settings panel's page for a game controller: over the whole screen, the game's last frame dimmed under it, with
 * the places of the mapping where they press (Controls). A button pressed on the controller waits for a tap where it
 * should press; a place can be dragged elsewhere, and a tap on it offers to remove it and, for a stick, to make it a
 * joystick or four directions, and the joystick's radius. Test lights each place up as the controller presses it. Each
 * change is kept at once where the provider keeps the mapping (Store), and the game takes it as the panel closes.
 *
 * Places are fractions of the game's window, whose shape picks the layout shown: the one for a window wider than tall,
 * or the other. Its words go on frosted glass along the top and on opaque cards, as on the panel's other pages.
 */
final class ControllerPage extends FrameLayout {
    /** The log tag, the same as the runtime's reports go by. */
    private static final String TAG = "arm32on64";
    /** What a tap on a pill does. */
    private static final int BACK = 0, TEST = 1, CLEAR = 2, REMOVE = 3, JOYSTICK = 4, DIRECTIONS = 5, SMALLER = 6, BIGGER = 7,
            CANCEL = 8, CONFIRM = 9;
    /** A new joystick's radius, and how much a tap on its pills changes it, in fractions of the window's shorter side. */
    private static final float RADIUS = 0.12f, STEP = 0.02f;

    private final Panel panel;
    private final Look look;
    private final boolean korean;
    /** The mapping as it is kept. */
    private Controls mapping;
    /** The layout shown: the game's window's shape. */
    private int shape;
    /** Where the game's window is, in this page's pixels: the places are fractions of it. */
    private final Rect game = new Rect();
    /** The control that waits for a tap, and the place whose options show; -1 for none. */
    private int armed = -1, selected = -1;
    /** Whether the places light up as the controller presses them, and whether Clear asks. */
    private boolean testing, asking;
    /** What a save that went wrong said, until the next one goes well. */
    private String failed;
    /** The controller's state while testing, as the game would see it. */
    private final Controls.Fingers fingers = new Controls.Fingers();
    /** While testing, the controller whose sticks were read last: the one whose going lets them go. */
    private int stickDevice = -1;
    /** Whether each stick, the hat and each trigger is out of its rest: a control waits once each time it leaves it. */
    private final boolean[] out = new boolean[5];
    private final Field field;
    private final LinearLayout bar;
    private final TextView title, hint;
    private final TextView backPill, testPill, clearPill;
    /** A place's options, and Clear's question, over the field where they are open. */
    private LinearLayout options, question;
    /** What a cut-out and the system's bars that show take of the page at its edges: left, top, right, bottom. */
    private final int[] safe = new int[4];
    /** Whether a place is being dragged: the bar gives way meanwhile. */
    private boolean dragging;

    ControllerPage(Panel panel, Look look, boolean korean) {
        super(panel);
        this.panel = panel;
        this.look = look;
        this.korean = korean;
        mapping = Store.controller(panel);
        setClipChildren(false);
        // The bar along the top: Back, what the page is, Test and Clear, and under them what to do now. On frosted glass,
        // at most as wide as a phone held upright.
        bar = new LinearLayout(panel);
        bar.setOrientation(LinearLayout.VERTICAL);
        GradientDrawable glass = new GradientDrawable();
        glass.setColor(look.glassFill(false));
        glass.setCornerRadius(dp(24));
        glass.setStroke(Math.max(1, dp(1) / 2), look.glassEdge);
        bar.setBackground(glass);
        bar.setPadding(dp(6), dp(6), dp(6), dp(6));
        bar.setClipChildren(false);
        bar.setClipToPadding(false);
        // In one row where the screen is wide enough, the words between the pills; in two on a narrow one, the title
        // row above what to do now, with Test and Clear beside it.
        boolean wide = getResources().getConfiguration().screenWidthDp >= 600;
        LinearLayout top = new LinearLayout(panel);
        top.setOrientation(LinearLayout.HORIZONTAL);
        top.setGravity(Gravity.CENTER_VERTICAL);
        top.setClipChildren(false);
        backPill = pill("‹  " + Words.text("back", korean), look.ink, BACK);
        top.addView(backPill);
        LinearLayout words = new LinearLayout(panel);
        words.setOrientation(LinearLayout.VERTICAL);
        title = text("", 17, look.ink, true);
        title.setSingleLine(true);
        title.setEllipsize(android.text.TextUtils.TruncateAt.END);
        hint = text("", 14, look.onGlass, false);
        hint.setLineSpacing(0, 1.1f);
        // What to do next changes with the controller's presses: a screen reader says it as it does.
        hint.setAccessibilityLiveRegion(View.ACCESSIBILITY_LIVE_REGION_POLITE);
        testPill = pill(Words.text("test", korean), look.ink, TEST);
        clearPill = pill(Words.text("clear", korean), look.ink, CLEAR);
        if (wide) {
            words.setPadding(dp(10), 0, dp(10), 0);
            words.addView(title);
            hint.setPadding(0, dp(3), 0, 0);
            words.addView(hint);
            top.addView(words, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1));
            top.addView(testPill);
            top.addView(clearPill);
            bar.addView(top, new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT));
        } else {
            title.setPadding(dp(10), 0, dp(6), 0);
            top.addView(title, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1));
            bar.addView(top, new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT));
            LinearLayout under = new LinearLayout(panel);
            under.setOrientation(LinearLayout.HORIZONTAL);
            under.setGravity(Gravity.CENTER_VERTICAL);
            under.setClipChildren(false);
            // As far in as the pills' faces.
            hint.setPadding(dp(16), 0, dp(8), 0);
            under.addView(hint, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1));
            under.addView(testPill);
            under.addView(clearPill);
            bar.addView(under, new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT));
        }
        // Where it lies is arrange()'s: along the top, or wherever no place is under it.
        addView(bar, new LayoutParams(Math.min(dp(560), getResources().getDisplayMetrics().widthPixels - 2 * dp(12)),
                ViewGroup.LayoutParams.WRAP_CONTENT, Gravity.TOP | Gravity.LEFT));
        // Over the bar, so that a place under it shows; a touch on one of its pills goes to the pill (Field.onTouchEvent).
        field = new Field(this);
        addView(field, new LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT));
        // Clear of the bars and a cut-out the window reaches under.
        setOnApplyWindowInsetsListener(new Insets(this));
        update();
    }

    // ---- what the controller and the finger do

    /** A key of the controller's: in a test it lights its place, else it waits for a tap. True when it was one. */
    boolean key(KeyEvent e) {
        int c = Controls.ofKey(e.getKeyCode());
        if (c < 0 || !Pad.fromController(e)) {
            return false;
        }
        int action = e.getAction();
        if (testing) {
            ArrayList<Controls.Touch> none = new ArrayList<Controls.Touch>();
            fingers.key(e.getKeyCode(), action == KeyEvent.ACTION_DOWN, e.getDeviceId(), e.getEventTime(), none);
            field.invalidate();
        } else if (action == KeyEvent.ACTION_DOWN && e.getRepeatCount() == 0) {
            arm(c);
        }
        // Taken either way: B would otherwise go back, and the d-pad move the focus.
        return true;
    }

    /**
     * A controller went: in a test, the places it held go dark, as they let go in the game, for no event of it says any
     * more that they were let go: its buttons', and its sticks', d-pad's and triggers' where it was the one read last.
     */
    void gone(int id) {
        if (!testing) {
            return;
        }
        ArrayList<Controls.Touch> none = new ArrayList<Controls.Touch>();
        long now = SystemClock.uptimeMillis();
        fingers.unplugged(id, now, none);
        if (id == stickDevice) {
            stickDevice = -1;
            fingers.gone(now, none);
        }
        field.invalidate();
    }

    /** A move of the controller's sticks, d-pad or triggers: the same, for the control that left its rest. */
    boolean motion(MotionEvent e) {
        if ((e.getSource() & InputDevice.SOURCE_JOYSTICK) != InputDevice.SOURCE_JOYSTICK) {
            return false;
        }
        Controls.Axes a = new Controls.Axes();
        a.lx = e.getAxisValue(MotionEvent.AXIS_X);
        a.ly = e.getAxisValue(MotionEvent.AXIS_Y);
        a.rx = e.getAxisValue(MotionEvent.AXIS_Z);
        a.ry = e.getAxisValue(MotionEvent.AXIS_RZ);
        a.hx = e.getAxisValue(MotionEvent.AXIS_HAT_X);
        a.hy = e.getAxisValue(MotionEvent.AXIS_HAT_Y);
        a.lt = Math.max(e.getAxisValue(MotionEvent.AXIS_LTRIGGER), e.getAxisValue(MotionEvent.AXIS_BRAKE));
        a.rt = Math.max(e.getAxisValue(MotionEvent.AXIS_RTRIGGER), e.getAxisValue(MotionEvent.AXIS_GAS));
        if (testing) {
            int from = e.getDeviceId();
            // Not one that went: its going was told already, and this event of it came after.
            if (!fingers.went(from)) {
                stickDevice = from;
            }
            fingers.axes(a, from, e.getEventTime(), new ArrayList<Controls.Touch>());
            field.invalidate();
            return true;
        }
        stick(0, Controls.LSTICK, a.lx, a.ly);
        stick(1, Controls.RSTICK, a.rx, a.ry);
        // The d-pad as a hat, and the triggers, each as the button it stands for.
        float hat = Math.max(Math.abs(a.hx), Math.abs(a.hy));
        if (leaves(2, hat)) {
            arm(Math.abs(a.hy) >= Math.abs(a.hx) ? (a.hy < 0 ? Controls.UP : Controls.DOWN) : (a.hx < 0 ? Controls.LEFT : Controls.RIGHT));
        }
        if (leaves(3, a.lt)) {
            arm(Controls.L2);
        }
        if (leaves(4, a.rt)) {
            arm(Controls.R2);
        }
        return true;
    }

    /** Whether a part of the controller leaves its rest now: past 0.6, after it was back under 0.3. */
    private boolean leaves(int part, float amount) {
        if (!out[part] && amount > 0.6f) {
            out[part] = true;
            return true;
        }
        if (out[part] && amount < 0.3f) {
            out[part] = false;
        }
        return false;
    }

    /**
     * A stick that leaves its rest waits as the joystick it is in the layout, or as the direction it leans where the
     * layout has it as four directions. One with neither waits as a joystick, which its options can make four.
     */
    private void stick(int part, int joystick, float x, float y) {
        if (!leaves(part, (float) Math.sqrt(x * x + y * y))) {
            return;
        }
        boolean directions = false;
        for (int d = 1; d <= 4; d++) {
            directions |= at(joystick + d) != null;
        }
        if (!directions) {
            arm(joystick);
            return;
        }
        // Up, down, left, right, as the controls follow the joystick.
        float[] lean = {-y, y, -x, x};
        int most = 0;
        for (int d = 1; d < 4; d++) {
            most = lean[d] > lean[most] ? d : most;
        }
        arm(joystick + 1 + most);
    }

    /** A control waits for a tap where it should press, its place selected where it has one. */
    private void arm(int c) {
        armed = c;
        selected = at(c) != null ? c : -1;
        asking = false;
        update();
    }

    /** A tap on the field, not on a place: the control that waits goes there; else the selection goes. */
    void tapped(float x, float y) {
        if (testing) {
            return;
        }
        if (armed < 0) {
            selected = -1;
            update();
            return;
        }
        float[] p = at(armed);
        // A joystick keeps its radius where it moves; a new one gets the usual.
        float r = p != null && Controls.joystick(armed) ? p[2] : RADIUS;
        mapping.put(shape, armed, fx(x), fy(y), r);
        selected = armed;
        armed = -1;
        save();
    }

    /**
     * A place moved a step (STEP of the window) up, down, left or right, in that order, and kept at once: what a screen
     * reader moves it by. Said again with where it is now.
     */
    void nudge(int c, int direction) {
        float[] p = at(c);
        if (p == null || testing) {
            return;
        }
        float dx = direction == 2 ? -STEP : direction == 3 ? STEP : 0, dy = direction == 0 ? -STEP : direction == 1 ? STEP : 0;
        mapping.put(shape, c, p[0] + dx, p[1] + dy, p[2]);
        save();
        field.announce(describe(c));
    }

    /** A place as a screen reader says it: its name and where it is, in percent of the game's window, a radius too. */
    String describe(int c) {
        float[] p = at(c);
        String where = Math.round(p[0] * 100) + " %, " + Math.round(p[1] * 100) + " %";
        if (Controls.joystick(c)) {
            where += ", " + String.format(Locale.ROOT, Words.text("radius", korean), Math.round(p[2] * 100));
        }
        return name(c) + ", " + where;
    }

    /** A place picked up by a finger: its options show. */
    void picked(int c) {
        if (testing) {
            return;
        }
        selected = c;
        armed = -1;
        asking = false;
        update();
    }

    /**
     * A place dragged to x, y; kept once the finger lifts. Meanwhile the bar fades almost away, so that what lies under it
     * shows, and the place's card waits; once it is kept, the bar goes where no place is under it.
     */
    void dragged(int c, float x, float y, boolean done) {
        float[] p = at(c);
        if (p == null || testing) {
            return;
        }
        p[0] = fx(x);
        p[1] = fy(y);
        if (done) {
            giveWay(false);
            save();
        } else {
            giveWay(true);
            field.invalidate();
        }
    }

    /** The bar and a place's card fade while a place is dragged, and come back once it is put down. */
    private void giveWay(boolean way) {
        if (way == dragging) {
            return;
        }
        dragging = way;
        bar.animate().alpha(way ? 0.12f : 1f).setDuration(120).start();
        if (options != null) {
            options.animate().alpha(way ? 0f : 1f).setDuration(120).start();
        }
    }

    /** A tap on one of the page's pills. */
    void act(int what) {
        float[] p = selected >= 0 ? at(selected) : null;
        if (what == BACK) {
            panel.onBackPressed();
        } else if (what == TEST) {
            testing = !testing;
            stickDevice = -1;
            armed = -1;
            selected = -1;
            asking = false;
            // From rest, with what is kept now, in the window as it is.
            fingers.mapping(mapping.copy(), SystemClock.uptimeMillis(), new ArrayList<Controls.Touch>());
            fingers.window(game.width(), game.height(), SystemClock.uptimeMillis(), new ArrayList<Controls.Touch>());
            update();
        } else if (what == CLEAR) {
            asking = mapping.count(shape) > 0;
            armed = -1;
            selected = -1;
            update();
        } else if (what == CANCEL) {
            asking = false;
            update();
        } else if (what == CONFIRM) {
            for (int c = 0; c < Controls.NAMES.length; c++) {
                mapping.at[shape][c] = null;
            }
            asking = false;
            save();
        } else if (what == REMOVE && p != null) {
            mapping.at[shape][selected] = null;
            selected = -1;
            save();
        } else if (what == SMALLER && p != null || what == BIGGER && p != null) {
            mapping.put(shape, selected, p[0], p[1], p[2] + (what == BIGGER ? STEP : -STEP));
            save();
        } else if (what == JOYSTICK && p != null) {
            toJoystick();
        } else if (what == DIRECTIONS && p != null) {
            toDirections();
        }
    }

    /** The selected stick's four directions as one joystick: at their middle, its radius as far as they lie from it. */
    private void toJoystick() {
        int stick = Controls.joystick(selected) ? selected : Controls.stickOf(selected);
        float sx = 0, sy = 0, n = 0;
        for (int d = 1; d <= 4; d++) {
            float[] p = at(stick + d);
            if (p != null) {
                sx += p[0];
                sy += p[1];
                n++;
            }
        }
        if (n == 0) {
            return;
        }
        float cx = sx / n, cy = sy / n, shorter = Math.min(game.width(), game.height()), far = 0;
        for (int d = 1; d <= 4; d++) {
            float[] p = at(stick + d);
            if (p != null) {
                far += (float) Math.hypot((p[0] - cx) * game.width(), (p[1] - cy) * game.height()) / shorter;
            }
        }
        // Four directions all at one spot make a joystick of the usual size.
        float r = far / n < 0.04f ? RADIUS : far / n;
        mapping.put(shape, stick, cx, cy, r);
        selected = stick;
        save();
    }

    /** The selected joystick as four directions: each at its radius from its center, up, down, left and right. */
    private void toDirections() {
        int stick = Controls.joystick(selected) ? selected : Controls.stickOf(selected);
        float[] j = at(stick);
        if (j == null) {
            return;
        }
        float shorter = Math.min(game.width(), game.height());
        float dx = j[2] * shorter / game.width(), dy = j[2] * shorter / game.height();
        float[][] to = {{j[0], j[1] - dy}, {j[0], j[1] + dy}, {j[0] - dx, j[1]}, {j[0] + dx, j[1]}};
        for (int d = 0; d < 4; d++) {
            mapping.put(shape, stick + 1 + d, to[d][0], to[d][1], 0);
        }
        selected = stick + 1;
        save();
    }

    /** Keeps the mapping where the provider and the runtime read it, then shows it. */
    private void save() {
        try {
            Store.keepController(panel, mapping);
            failed = null;
            Log.i(TAG, "controller: a mapping of " + mapping.count() + " places was set on the phone");
        } catch (Exception e) {
            failed = e.getMessage();
            Log.w(TAG, "controller: saving the mapping", e);
        }
        update();
    }

    // ---- what shows

    /** The bar's words, the pills that apply, a place's options or Clear's question, and the field. */
    private void update() {
        String shapeWord = Words.text(shape == Controls.LANDSCAPE ? "landscape" : "portrait", korean);
        android.text.SpannableStringBuilder t = new android.text.SpannableStringBuilder(Words.text("controller", korean));
        t.append("  ");
        int from = t.length();
        t.append(shapeWord);
        t.setSpan(new android.text.style.ForegroundColorSpan(look.muted), from, t.length(), android.text.Spanned.SPAN_EXCLUSIVE_EXCLUSIVE);
        t.setSpan(new android.text.style.RelativeSizeSpan(0.8f), from, t.length(), android.text.Spanned.SPAN_EXCLUSIVE_EXCLUSIVE);
        title.setText(t);
        String said;
        int color = look.onGlass;
        if (failed != null) {
            said = String.format(Words.text("saveFailed", korean), failed);
            color = look.warn;
        } else if (testing) {
            said = Words.text("testing", korean);
        } else if (armed >= 0) {
            String name = name(armed);
            said = String.format(Words.text(at(armed) != null ? "moveTo" : Controls.joystick(armed) ? "tapCenter" : "tapFor", korean), name);
            // What waits is the thing to see: in the ink and the weight of the title, which read on the glass over any
            // game, as a color would not.
            color = look.ink;
        } else if (!connected()) {
            said = Words.text("connect", korean);
        } else if (mapping.count(shape) > 0) {
            said = Words.text("drag", korean);
        } else {
            said = Words.text("press", korean);
        }
        hint.setText(said);
        hint.setTextColor(color);
        hint.setTypeface(Typeface.create(armed >= 0 && !testing && failed == null ? "sans-serif-medium" : "sans-serif", Typeface.NORMAL));
        testPill.setText(Words.text(testing ? "done" : "test", korean));
        testPill.setTextColor(testing ? look.brand : look.ink);
        testPill.setVisibility(mapping.count(shape) > 0 || testing ? VISIBLE : GONE);
        clearPill.setVisibility(mapping.count(shape) > 0 && !testing ? VISIBLE : GONE);
        setContentDescription(said);
        arrange();
        showOptions();
        showQuestion();
        field.invalidate();
        field.excludeGestures();
        // The places as a screen reader has them, which may have moved, come or gone: what it keeps of them goes.
        if (field.getParent() != null) {
            field.getParent().notifySubtreeAccessibilityStateChanged(field, field,
                    android.view.accessibility.AccessibilityEvent.CONTENT_CHANGE_TYPE_SUBTREE);
        }
    }

    /**
     * Puts the bar where no place lies under it, each 12 dp clear of every place: along the top in the middle if it can,
     * else as near the top or the bottom and the middle as it fits, beside or between places, and on a screen too small
     * for that, narrower (its words wrap). Where no spot is free, the one with the least of them; the places are drawn
     * over the bar in any case, and every place can be dragged from under it.
     */
    private void arrange() {
        int width = getWidth(), height = getHeight();
        if (bar.getWidth() == 0 || bar.getHeight() == 0 || width == 0) {
            // Measured at its first layout, which arranges it.
            return;
        }
        int m = dp(12);
        float left = safe[0] + m, right = width - safe[2] - m, top = safe[1] + m, bottom = height - safe[3] - m;
        int widest = Math.max(dp(200), Math.min(dp(560), Math.round(right - left)));
        float[] best = null;
        float least = Float.MAX_VALUE, nearest = Float.MAX_VALUE;
        android.graphics.RectF at = new android.graphics.RectF();
        // Its usual width, then narrower ones, down to where its pills and a few words still fit.
        for (int w = widest; w >= Math.min(widest, dp(340)); w -= dp(40)) {
            int h = measuredHeight(bar, w);
            for (float[] t : spots(w, h, left, right, top, bottom, -1)) {
                at.set(t[0], t[1], t[0] + w, t[1] + h);
                float covered = covered(at, -1);
                // By the edge it keeps to, the top a little before the bottom, then by the middle.
                float off = Math.min(t[1] - top, bottom - h - t[1] + 1) * 4 + Math.abs(t[0] + w / 2f - width / 2f);
                if (covered < least || covered == least && off < nearest) {
                    least = covered;
                    nearest = off;
                    best = new float[] {t[0], t[1], w};
                }
            }
            // The widest bar that has a free spot.
            if (least == 0) {
                break;
            }
        }
        int w = Math.round(best[2]);
        if (bar.getLayoutParams().width != w) {
            // Laid out again at that width, and arranged then.
            bar.getLayoutParams().width = w;
            bar.requestLayout();
        } else {
            measuredHeight(bar, w);
        }
        bar.setX(Math.max(0, best[0]));
        bar.setY(Math.max(0, best[1]));
    }

    /** How tall a view is at a width, measured so. */
    private static int measuredHeight(View v, int width) {
        v.measure(MeasureSpec.makeMeasureSpec(width, MeasureSpec.EXACTLY), MeasureSpec.makeMeasureSpec(0, MeasureSpec.UNSPECIFIED));
        return v.getMeasuredHeight();
    }

    /**
     * Spots for a box of w by h within left, right, top and bottom: at the edges and in the middle, and just beside, under
     * and over each place but one (skip), 12 dp clear of it. A spot is its left and top.
     */
    private ArrayList<float[]> spots(float w, float h, float left, float right, float top, float bottom, int skip) {
        ArrayList<Float> xs = new ArrayList<Float>(), ys = new ArrayList<Float>();
        xs.add((getWidth() - w) / 2f);
        xs.add(left);
        xs.add(right - w);
        ys.add(top);
        ys.add(bottom - h);
        ys.add((getHeight() - h) / 2f);
        android.graphics.RectF p = new android.graphics.RectF();
        for (int c = 0; c < Controls.NAMES.length; c++) {
            if (c == skip || at(c) == null) {
                continue;
            }
            footprint(c, p);
            xs.add(p.right);
            xs.add(p.left - w);
            ys.add(p.bottom);
            ys.add(p.top - h);
        }
        ArrayList<float[]> out = new ArrayList<float[]>();
        for (float x : xs) {
            for (float y : ys) {
                // Inside the page in any case.
                out.add(new float[] {Math.max(left, Math.min(right - w, x)), Math.max(top, Math.min(bottom - h, y))});
            }
        }
        return out;
    }

    /**
     * How much of a rectangle of the page the places but one (skip) take, each with 12 dp around it: 0 where none is
     * under it.
     */
    private float covered(android.graphics.RectF r, int skip) {
        float all = 0;
        android.graphics.RectF p = new android.graphics.RectF();
        for (int c = 0; c < Controls.NAMES.length; c++) {
            if (c == skip || at(c) == null) {
                continue;
            }
            footprint(c, p);
            if (p.intersect(r)) {
                all += Math.max(1, p.width() * p.height());
            }
        }
        return all;
    }

    /** Where a place lies on the page, its disc or a joystick's ring, with 12 dp around it. */
    void footprint(int c, android.graphics.RectF out) {
        float[] p = at(c);
        float x = px(p[0]), y = py(p[1]);
        float r = Math.max(size() / 2f, Controls.joystick(c) ? radius(p) : 0) + dp(12);
        out.set(x - r, y - r, x + r, y + r);
    }

    /** A selected place's options, by it: its name, what kind of stick it is, a joystick's radius, and Remove. */
    private void showOptions() {
        if (options != null) {
            removeView(options);
            options = null;
        }
        float[] p = selected >= 0 ? at(selected) : null;
        if (p == null || testing || asking) {
            return;
        }
        options = card();
        // Its name, and Remove beside it.
        LinearLayout head = new LinearLayout(panel);
        head.setOrientation(LinearLayout.HORIZONTAL);
        head.setGravity(Gravity.CENTER_VERTICAL);
        TextView name = text(name(selected), 16, look.ink, true);
        name.setPadding(dp(6), 0, dp(6), 0);
        head.addView(name, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1));
        head.addView(pill(Words.text("remove", korean), look.ink, REMOVE));
        options.addView(head, new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT));
        int stick = Controls.joystick(selected) ? selected : Controls.stickOf(selected);
        if (stick >= 0) {
            // What kind of stick it is, and a joystick's radius, under its name.
            View kinds = kinds(Controls.joystick(selected));
            ((LinearLayout.LayoutParams) kinds.getLayoutParams()).topMargin = dp(8);
            options.addView(kinds);
        }
        if (Controls.joystick(selected)) {
            LinearLayout row = new LinearLayout(panel);
            row.setOrientation(LinearLayout.HORIZONTAL);
            row.setGravity(Gravity.CENTER_VERTICAL);
            row.addView(pill("−", look.ink, SMALLER));
            TextView r = text(String.format(Locale.ROOT, Words.text("radius", korean), Math.round(p[2] * 100)), 14, look.muted, false);
            r.setGravity(Gravity.CENTER);
            row.addView(r, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1));
            row.addView(pill("+", look.ink, BIGGER));
            options.addView(row, new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT));
        }
        addView(options, new LayoutParams(dp(300), ViewGroup.LayoutParams.WRAP_CONTENT));
        options.setVisibility(INVISIBLE);
        place(options);
    }

    /** A stick as a joystick or four directions: two choices on a track, the one it is raised from it, as the panel's switches. */
    private View kinds(boolean joystick) {
        Soft track = new Soft(look, Soft.SUNKEN, look.sunken, -1, dp(4), dp(2), dp(3));
        Panel.Segments s = new Panel.Segments(panel, track);
        s.setPadding(track.pad(), 0, track.pad(), 0);
        String[] words = {Words.text("joystick", korean), Words.text("directions", korean)};
        int[] acts = {JOYSTICK, DIRECTIONS};
        for (int i = 0; i < 2; i++) {
            boolean on = joystick == (i == 0);
            TextView t = text(words[i], 13, on ? look.onThumb : look.muted, on);
            t.setGravity(Gravity.CENTER);
            t.setSelected(on);
            t.setClickable(true);
            t.setOnClickListener(new Tap(this, acts[i]));
            s.addView(t, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.MATCH_PARENT, 1));
            if (on) {
                s.chosen = i;
            }
        }
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, dp(48));
        lp.bottomMargin = dp(4);
        s.setLayoutParams(lp);
        return s;
    }

    /**
     * Puts the options by their place, clear of it, of the bar and of the other places: under it or over it, on the side
     * with more room, or beside it, else as near it as a spot free of places is, farther out; where none is, the one with
     * the least of them. Inside the page in any case.
     */
    private void place(final View v) {
        if (v == null || selected < 0 || at(selected) == null) {
            return;
        }
        if (v.getWidth() == 0) {
            // Measured at its first layout.
            v.post(new Placed(this, v));
            return;
        }
        float[] p = at(selected);
        float x = px(p[0]), y = py(p[1]), w = v.getWidth(), h = v.getHeight();
        // How far from the place's middle the card keeps: past the disc, or the joystick's ring.
        float reach = (Controls.joystick(selected) ? radius(p) : size() / 2f) + dp(12);
        float top = safe[1] + dp(12), bottom = getHeight() - safe[3] - dp(12), left = safe[0] + dp(12), right = getWidth() - safe[2] - dp(12);
        float cx = Math.max(left, Math.min(right - w, x - w / 2));
        float cy = Math.max(top, Math.min(bottom - h, y - h / 2));
        ArrayList<float[]> tries = new ArrayList<float[]>();
        // Under it first where it is in the upper half, over it first in the lower; then beside it.
        float[] under = {cx, y + reach}, over = {cx, y - reach - h};
        tries.add(y >= getHeight() / 2f ? over : under);
        tries.add(y >= getHeight() / 2f ? under : over);
        tries.add(new float[] {x + reach, cy});
        tries.add(new float[] {x - reach - w, cy});
        tries.addAll(spots(w, h, left, right, top, bottom, -1));
        float[] at = {cx, Math.max(top, Math.min(bottom - h, y + reach))};
        float least = Float.MAX_VALUE, nearest = Float.MAX_VALUE;
        android.graphics.RectF r = new android.graphics.RectF();
        android.graphics.RectF b = new android.graphics.RectF(bar.getX() - dp(12), bar.getY() - dp(12), bar.getX() + bar.getWidth() + dp(12),
                bar.getY() + bar.getHeight() + dp(12));
        for (int i = 0; i < tries.size(); i++) {
            float[] t = tries.get(i);
            if (t[0] < left || t[0] + w > right || t[1] < top || t[1] + h > bottom) {
                continue;
            }
            r.set(t[0], t[1], t[0] + w, t[1] + h);
            // Its own place too, and never the bar.
            float covered = covered(r, -1) + (android.graphics.RectF.intersects(r, b) ? Float.MAX_VALUE / 4 : 0);
            // The first four by their order, the rest by how far they are from the place.
            float far = i < 4 ? i : 4 + (float) Math.hypot(r.centerX() - x, r.centerY() - y);
            if (covered < least || covered == least && far < nearest) {
                least = covered;
                nearest = far;
                at = t;
            }
        }
        v.setX(at[0]);
        v.setY(at[1]);
        v.setVisibility(VISIBLE);
    }

    /** A place's disc across, without its shadow. */
    int size() {
        return dp(46);
    }

    /** Clear's question, in the middle: how many places of this layout go, Cancel and Clear. */
    private void showQuestion() {
        if (question != null) {
            removeView(question);
            question = null;
        }
        if (!asking) {
            return;
        }
        question = card();
        String shapeWord = Words.text(shape == Controls.LANDSCAPE ? "landscape" : "portrait", korean);
        TextView t = text(String.format(Words.text("clearAsk", korean), mapping.count(shape), shapeWord), 15, look.ink, false);
        t.setLineSpacing(0, 1.15f);
        t.setPadding(dp(6), dp(4), dp(6), dp(12));
        question.addView(t);
        LinearLayout row = new LinearLayout(panel);
        row.setOrientation(LinearLayout.HORIZONTAL);
        row.setGravity(Gravity.END);
        row.addView(pill(Words.text("cancel", korean), look.ink, CANCEL));
        TextView yes = pill(Words.text("clear", korean), look.warn, CONFIRM);
        ((LinearLayout.LayoutParams) yes.getLayoutParams()).leftMargin = dp(8);
        row.addView(yes);
        question.addView(row, new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT));
        addView(question, new LayoutParams(dp(320), ViewGroup.LayoutParams.WRAP_CONTENT, Gravity.CENTER));
    }

    /** Says it again as a controller comes or goes: the first thing to do depends on whether one is there. */
    private final Devices devices = new Devices(this);

    @Override
    protected void onAttachedToWindow() {
        super.onAttachedToWindow();
        android.hardware.input.InputManager im = (android.hardware.input.InputManager) panel.getSystemService(android.content.Context.INPUT_SERVICE);
        if (im != null) {
            im.registerInputDeviceListener(devices, null);
        }
    }

    @Override
    protected void onDetachedFromWindow() {
        super.onDetachedFromWindow();
        android.hardware.input.InputManager im = (android.hardware.input.InputManager) panel.getSystemService(android.content.Context.INPUT_SERVICE);
        if (im != null) {
            im.unregisterInputDeviceListener(devices);
        }
    }

    @Override
    protected void onLayout(boolean changed, int l, int t, int r, int b) {
        super.onLayout(changed, l, t, r, b);
        // The game's window, where its places are, which may have changed with the size or a turn.
        Rect was = new Rect(game);
        findGame();
        if (!game.equals(was)) {
            shape = game.width() > game.height() ? Controls.LANDSCAPE : Controls.PORTRAIT;
            post(new Updated(this));
        }
        arrange();
        place(options);
    }

    /**
     * Where the game's window is under this page: the window of the app's screen in this process, which the panel goes
     * over. Without one (a game in another process, or none running), the page's own, which covers the screen as the
     * game's window does.
     */
    private void findGame() {
        game.set(0, 0, getWidth(), getHeight());
        try {
            Activity app = Panel.Live.app(panel);
            View decor = app == null || app.getWindow() == null ? null : app.getWindow().getDecorView();
            if (decor == null || decor.getWidth() <= 0 || decor.getHeight() <= 0) {
                return;
            }
            int[] there = new int[2], here = new int[2];
            decor.getLocationOnScreen(there);
            getLocationOnScreen(here);
            int x = there[0] - here[0], y = there[1] - here[1];
            game.set(x, y, x + decor.getWidth(), y + decor.getHeight());
        } catch (Throwable t) {
            Log.w(TAG, "controller: the game's window", t);
        }
    }

    // ---- parts

    /** Whether a point of the page is on one of the bar's pills that shows. */
    boolean onPill(float x, float y) {
        int[] page = new int[2], pill = new int[2];
        getLocationInWindow(page);
        for (View v : new View[] {backPill, testPill, clearPill}) {
            if (v.getVisibility() != VISIBLE) {
                continue;
            }
            v.getLocationInWindow(pill);
            float px = x + page[0] - pill[0], py = y + page[1] - pill[1];
            if (px >= 0 && py >= 0 && px < v.getWidth() && py < v.getHeight()) {
                return true;
            }
        }
        return false;
    }

    /** A place of the layout shown, or null. */
    float[] at(int c) {
        return mapping.at[shape][c];
    }

    float px(float fx) {
        return game.left + fx * game.width();
    }

    float py(float fy) {
        return game.top + fy * game.height();
    }

    private float fx(float x) {
        return Math.max(0, Math.min(1, (x - game.left) / Math.max(1, game.width())));
    }

    private float fy(float y) {
        return Math.max(0, Math.min(1, (y - game.top) / Math.max(1, game.height())));
    }

    /** A joystick's radius in pixels. */
    float radius(float[] p) {
        return p[2] * Math.min(game.width(), game.height());
    }

    /** A control's name in the phone's language. */
    private String name(int c) {
        return korean ? Words.CONTROLS[c][2] : Words.CONTROLS[c][1];
    }

    /** Whether a controller is connected: a device with the buttons of one, or a joystick. */
    private static boolean connected() {
        for (int id : InputDevice.getDeviceIds()) {
            InputDevice d = InputDevice.getDevice(id);
            int s = d == null ? 0 : d.getSources();
            if ((s & InputDevice.SOURCE_GAMEPAD) == InputDevice.SOURCE_GAMEPAD || (s & InputDevice.SOURCE_JOYSTICK) == InputDevice.SOURCE_JOYSTICK) {
                return true;
            }
        }
        return false;
    }

    int dp(float v) {
        return Math.round(v * getResources().getDisplayMetrics().density);
    }

    /** Words in a size, color and weight of the panel's. */
    private TextView text(CharSequence s, float sp, int color, boolean medium) {
        TextView t = new TextView(panel);
        t.setText(s);
        t.setTextSize(TypedValue.COMPLEX_UNIT_SP, sp);
        t.setTextColor(color);
        t.setTypeface(Typeface.create(medium ? "sans-serif-medium" : "sans-serif", Typeface.NORMAL));
        t.setIncludeFontPadding(false);
        return t;
    }

    /** A raised button of words, as the panel's. */
    private TextView pill(String words, int color, int what) {
        Soft back = new Soft(look, Soft.RAISED, look.surface, -1, 5 * getResources().getDisplayMetrics().density, dp(2), dp(5));
        TextView t = text(words, 14, color, true);
        t.setGravity(Gravity.CENTER);
        t.setBackground(back);
        t.setPadding(dp(14) + back.pad(), back.pad(), dp(14) + back.pad(), back.pad());
        t.setMinHeight(dp(40) + 2 * back.pad());
        t.setMinWidth(dp(40) + 2 * back.pad());
        t.setClickable(true);
        t.setFocusable(true);
        t.setOnClickListener(new Tap(this, what));
        t.setLayoutParams(new LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT));
        return t;
    }

    /** An opaque card raised from what is under it, which holds words and pills. */
    private LinearLayout card() {
        Soft back = new Soft(look, Soft.RAISED, look.surface, dp(20), dp(8), dp(3), dp(8));
        LinearLayout c = new LinearLayout(panel);
        c.setOrientation(LinearLayout.VERTICAL);
        c.setBackground(back);
        c.setPadding(back.pad() + dp(10), back.pad() + dp(12), back.pad() + dp(6), back.pad() + dp(8));
        c.setClipChildren(false);
        c.setClipToPadding(false);
        // Taps on it are its own, not the field's under it.
        c.setClickable(true);
        return c;
    }

    // ---- the field of places

    /**
     * Where the places are drawn and the finger picks them up: each a raised disc with its control's label, a joystick a
     * ring of its radius with its knob, the selected one ringed in the brand's color, and in a test the pressed ones
     * filled with it, a joystick's knob where the stick holds the finger.
     */
    static final class Field extends View {
        private final ControllerPage page;
        private final Paint paint = new Paint(Paint.ANTI_ALIAS_FLAG);
        private final Paint label = new Paint(Paint.ANTI_ALIAS_FLAG);
        private final RectF oval = new RectF();
        /** The discs, drawn once each: at rest and pressed. */
        private Bitmap up, down;
        private final int size, pad;
        /** The place under the finger, and whether it has moved it yet. */
        private int held = -1;
        /** The place a screen reader is at, and the one under a finger that explores the screen with it. */
        int focused = -1;
        private int hovered = -1;
        private boolean moved;
        private float downX, downY, offsetX, offsetY;
        private final int slop;

        Field(ControllerPage page) {
            super(page.getContext());
            this.page = page;
            size = page.size();
            pad = page.dp(8);
            slop = ViewConfiguration.get(page.getContext()).getScaledTouchSlop();
            label.setTextAlign(Paint.Align.CENTER);
            label.setTypeface(Typeface.create("sans-serif-medium", Typeface.NORMAL));
        }

        /**
         * A disc and its shadow, in a picture of its own: the panel draws its soft shadows on the CPU (Soft). Its edge is a
         * ring of the ink, as far from its face as the words on it are, so that its round shows over a game of any color:
         * a game too near the ring in lightness is far from the face.
         */
        private Bitmap disc(int color, int edge) {
            Soft s = new Soft(page.look, Soft.RAISED, color, -1, pad, page.dp(3), page.dp(7));
            int whole = size + 2 * pad + 2 * s.room();
            Bitmap b = Bitmap.createBitmap(whole, whole, Bitmap.Config.ARGB_8888);
            Canvas c = new Canvas(b);
            c.translate(s.room(), s.room());
            s.setBounds(0, 0, size + 2 * pad, size + 2 * pad);
            s.draw(c);
            Paint ring = new Paint(Paint.ANTI_ALIAS_FLAG);
            ring.setStyle(Paint.Style.STROKE);
            ring.setStrokeWidth(page.dp(1.5f));
            ring.setColor(edge);
            c.drawCircle(pad + size / 2f, pad + size / 2f, size / 2f - page.dp(0.75f), ring);
            return b;
        }

        @Override
        protected void onDraw(Canvas c) {
            if (up == null) {
                up = disc(page.look.surface, page.look.ink);
                down = disc(page.look.brand, page.look.surface);
            }
            Look look = page.look;
            for (int i = 0; i < Controls.NAMES.length; i++) {
                float[] p = page.at(i);
                if (p == null) {
                    continue;
                }
                float x = page.px(p[0]), y = page.py(p[1]);
                boolean pressed = page.testing && page.fingers.held(i);
                if (Controls.joystick(i)) {
                    // The ring the knob moves in: pressed into the dim, with a line at its edge, which a halo of the
                    // other lightness keeps apart from a game of any color.
                    float r = page.radius(p);
                    paint.setStyle(Paint.Style.FILL);
                    paint.setColor(Look.alpha(look.sunken, 0.55f));
                    c.drawCircle(x, y, r, paint);
                    paint.setStyle(Paint.Style.STROKE);
                    paint.setStrokeWidth(page.dp(4f));
                    paint.setColor(look.dark ? 0x99000000 : 0xD9FFFFFF);
                    c.drawCircle(x, y, r, paint);
                    paint.setStrokeWidth(page.dp(1.5f));
                    paint.setColor(look.ink);
                    c.drawCircle(x, y, r, paint);
                    float[] at = page.testing ? page.fingers.finger(i) : null;
                    if (at != null) {
                        // Where the stick holds the game's finger, in the game's window.
                        x = page.game.left + at[0];
                        y = page.game.top + at[1];
                    }
                }
                Bitmap b = pressed ? down : up;
                c.drawBitmap(b, x - b.getWidth() / 2f, y - b.getHeight() / 2f, null);
                if (i == page.selected) {
                    paint.setStyle(Paint.Style.STROKE);
                    paint.setStrokeWidth(page.dp(2.5f));
                    paint.setColor(look.brand);
                    c.drawCircle(x, y, size / 2f + page.dp(4), paint);
                }
                String name = Words.CONTROLS[i][0];
                label.setColor(pressed ? look.onThumb : look.ink);
                label.setTextSize(page.dp(name.length() > 3 ? 11.5f : 15));
                Paint.FontMetrics m = label.getFontMetrics();
                c.drawText(name, x, y - (m.ascent + m.descent) / 2, label);
            }
        }

        /**
         * Keeps Android's gestures from the screen's edges (Back, from a side) off the places near them, so that a place
         * at an edge is dragged rather than taken for a gesture (Android 10 and later).
         */
        void excludeGestures() {
            if (Build.VERSION.SDK_INT < 29) {
                return;
            }
            java.util.ArrayList<Rect> rects = new java.util.ArrayList<Rect>();
            android.graphics.RectF f = new android.graphics.RectF();
            for (int c = 0; c < Controls.NAMES.length; c++) {
                if (page.at(c) != null) {
                    page.footprint(c, f);
                    rects.add(new Rect(Math.round(f.left), Math.round(f.top), Math.round(f.right), Math.round(f.bottom)));
                }
            }
            Api29.exclude(this, rects);
        }

        /**
         * Each place as a view of its own to what reads the screen: its control's name and where it is, as a disc's
         * bounds, so that a screen reader finds it and a test of the page can tap and drag it.
         */
        @Override
        public android.view.accessibility.AccessibilityNodeProvider getAccessibilityNodeProvider() {
            return new Places(this);
        }

        /**
         * A finger that explores the screen with a screen reader on (hovers): the place under it is what the reader says.
         * Elsewhere it goes to what lies under the field, the bar's pills.
         */
        @Override
        public boolean dispatchHoverEvent(MotionEvent e) {
            android.view.accessibility.AccessibilityManager am =
                    (android.view.accessibility.AccessibilityManager) getContext().getSystemService(android.content.Context.ACCESSIBILITY_SERVICE);
            if (am == null || !am.isTouchExplorationEnabled()) {
                return super.dispatchHoverEvent(e);
            }
            int c = e.getActionMasked() == MotionEvent.ACTION_HOVER_EXIT ? -1 : hit(e.getX(), e.getY());
            if (c != hovered) {
                int was = hovered;
                hovered = c;
                if (c >= 0) {
                    send(c, android.view.accessibility.AccessibilityEvent.TYPE_VIEW_HOVER_ENTER);
                }
                if (was >= 0) {
                    send(was, android.view.accessibility.AccessibilityEvent.TYPE_VIEW_HOVER_EXIT);
                }
            }
            return c >= 0 || super.dispatchHoverEvent(e);
        }

        /** An event of a place's, as a view of its own, to what reads the screen. */
        @SuppressWarnings("deprecation")
        void send(int c, int type) {
            android.view.ViewParent parent = getParent();
            android.view.accessibility.AccessibilityManager am =
                    (android.view.accessibility.AccessibilityManager) getContext().getSystemService(android.content.Context.ACCESSIBILITY_SERVICE);
            if (parent == null || am == null || !am.isEnabled() || page.at(c) == null) {
                return;
            }
            android.view.accessibility.AccessibilityEvent e = android.view.accessibility.AccessibilityEvent.obtain(type);
            e.setSource(this, c);
            e.setPackageName(getContext().getPackageName());
            e.setClassName(View.class.getName());
            e.setContentDescription(page.describe(c));
            e.setEnabled(true);
            parent.requestSendAccessibilityEvent(this, e);
        }

        /** Words a screen reader says at once: a place where it was moved to. */
        @SuppressWarnings("deprecation")
        void announce(String words) {
            announceForAccessibility(words);
        }

        /** The place under a point: the nearest within a disc's reach, a joystick by its knob. */
        private int hit(float x, float y) {
            int best = -1;
            float most = size / 2f + page.dp(10);
            for (int i = 0; i < Controls.NAMES.length; i++) {
                float[] p = page.at(i);
                if (p == null) {
                    continue;
                }
                float d = (float) Math.hypot(x - page.px(p[0]), y - page.py(p[1]));
                if (d < most) {
                    most = d;
                    best = i;
                }
            }
            return best;
        }

        @Override
        public boolean onTouchEvent(MotionEvent e) {
            float x = e.getX(), y = e.getY();
            switch (e.getActionMasked()) {
                case MotionEvent.ACTION_DOWN:
                    held = page.testing || page.asking ? -1 : hit(x, y);
                    // The bar's pills lie under the field: theirs, as every touch that follows, unless a place is drawn
                    // over them there, which the finger picks up.
                    if (held < 0 && page.onPill(x, y)) {
                        return false;
                    }
                    // A place picked up where the control that waits is another: the tap puts that one there.
                    if (held >= 0 && page.armed >= 0 && page.armed != held) {
                        held = -1;
                    }
                    moved = false;
                    downX = x;
                    downY = y;
                    if (held >= 0) {
                        float[] p = page.at(held);
                        offsetX = page.px(p[0]) - x;
                        offsetY = page.py(p[1]) - y;
                        page.picked(held);
                    }
                    return true;
                case MotionEvent.ACTION_MOVE:
                    if (held >= 0 && (moved || Math.hypot(x - downX, y - downY) > slop)) {
                        moved = true;
                        page.dragged(held, x + offsetX, y + offsetY, false);
                    }
                    return true;
                case MotionEvent.ACTION_UP:
                    if (held >= 0 && moved) {
                        page.dragged(held, x + offsetX, y + offsetY, true);
                    } else if (held < 0 && !page.asking) {
                        page.tapped(x, y);
                    }
                    held = -1;
                    return true;
                case MotionEvent.ACTION_CANCEL:
                    held = -1;
                    return true;
                default:
                    return true;
            }
        }
    }

    /**
     * The places of the field as views of their own, for what reads the screen: each can be gone to, opened (its card,
     * as a tap), and moved a step at a time with actions of its own.
     */
    private static final class Places extends android.view.accessibility.AccessibilityNodeProvider {
        /** The actions that move a place up, down, left and right: ids from here on, which none of Android's have. */
        private static final int MOVE = 0x7f0fa000;
        private static final String[] MOVES = {"moveUp", "moveDown", "moveLeft", "moveRight"};
        private final Field field;

        Places(Field field) {
            this.field = field;
        }

        @Override
        public android.view.accessibility.AccessibilityNodeInfo createAccessibilityNodeInfo(int id) {
            ControllerPage page = field.page;
            android.view.accessibility.AccessibilityNodeInfo info;
            if (id == View.NO_ID) {
                // The field itself, with a child for each place.
                info = android.view.accessibility.AccessibilityNodeInfo.obtain(field);
                field.onInitializeAccessibilityNodeInfo(info);
                for (int c = 0; c < Controls.NAMES.length; c++) {
                    if (page.at(c) != null) {
                        info.addChild(field, c);
                    }
                }
                return info;
            }
            float[] p = id >= 0 && id < Controls.NAMES.length ? page.at(id) : null;
            if (p == null) {
                return null;
            }
            info = android.view.accessibility.AccessibilityNodeInfo.obtain(field, id);
            info.setParent(field);
            info.setPackageName(field.getContext().getPackageName());
            info.setClassName(View.class.getName());
            // Its name and where it is, in percent of the game's window, as the computer's words say it.
            info.setContentDescription(page.describe(id));
            // The disc, where a finger picks it up.
            float x = page.px(p[0]), y = page.py(p[1]), r = page.size() / 2f;
            Rect bounds = new Rect(Math.round(x - r), Math.round(y - r), Math.round(x + r), Math.round(y + r));
            setParentBounds(info, bounds);
            int[] on = new int[2];
            field.getLocationOnScreen(on);
            bounds.offset(on[0], on[1]);
            info.setBoundsInScreen(bounds);
            info.setVisibleToUser(true);
            info.setEnabled(true);
            info.setClickable(true);
            boolean focused = field.focused == id;
            info.setAccessibilityFocused(focused);
            info.addAction(focused ? android.view.accessibility.AccessibilityNodeInfo.AccessibilityAction.ACTION_CLEAR_ACCESSIBILITY_FOCUS
                    : android.view.accessibility.AccessibilityNodeInfo.AccessibilityAction.ACTION_ACCESSIBILITY_FOCUS);
            info.addAction(android.view.accessibility.AccessibilityNodeInfo.AccessibilityAction.ACTION_CLICK);
            for (int d = 0; d < MOVES.length; d++) {
                info.addAction(new android.view.accessibility.AccessibilityNodeInfo.AccessibilityAction(MOVE + d, Words.text(MOVES[d], page.korean)));
            }
            return info;
        }

        @Override
        public boolean performAction(int id, int action, android.os.Bundle arguments) {
            if (id == View.NO_ID) {
                return field.performAccessibilityAction(action, arguments);
            }
            ControllerPage page = field.page;
            if (id < 0 || id >= Controls.NAMES.length || page.at(id) == null) {
                return false;
            }
            switch (action) {
                case android.view.accessibility.AccessibilityNodeInfo.ACTION_ACCESSIBILITY_FOCUS:
                    if (field.focused == id) {
                        return false;
                    }
                    field.focused = id;
                    field.invalidate();
                    field.send(id, android.view.accessibility.AccessibilityEvent.TYPE_VIEW_ACCESSIBILITY_FOCUSED);
                    return true;
                case android.view.accessibility.AccessibilityNodeInfo.ACTION_CLEAR_ACCESSIBILITY_FOCUS:
                    if (field.focused != id) {
                        return false;
                    }
                    field.focused = -1;
                    field.invalidate();
                    field.send(id, android.view.accessibility.AccessibilityEvent.TYPE_VIEW_ACCESSIBILITY_FOCUS_CLEARED);
                    return true;
                case android.view.accessibility.AccessibilityNodeInfo.ACTION_CLICK:
                    // As a tap: its card opens.
                    page.picked(id);
                    field.send(id, android.view.accessibility.AccessibilityEvent.TYPE_VIEW_CLICKED);
                    return true;
                default:
                    if (action >= MOVE && action < MOVE + MOVES.length) {
                        page.nudge(id, action - MOVE);
                        return true;
                    }
                    return false;
            }
        }

        @SuppressWarnings("deprecation")
        private static void setParentBounds(android.view.accessibility.AccessibilityNodeInfo info, Rect bounds) {
            info.setBoundsInParent(bounds);
        }
    }

    /** The calls of newer Android, in a class of its own that an older phone never loads. */
    @android.annotation.TargetApi(29)
    private static final class Api29 {
        static void exclude(View v, java.util.List<Rect> rects) {
            v.setSystemGestureExclusionRects(rects);
        }
    }

    /** A tap on a pill; a named class, as d8 34 trips over anonymous ones from javac 21. */
    private static final class Tap implements View.OnClickListener {
        private final ControllerPage page;
        private final int what;

        Tap(ControllerPage page, int what) {
            this.page = page;
            this.what = what;
        }

        @Override
        public void onClick(View v) {
            try {
                page.act(what);
            } catch (Throwable t) {
                Log.w(TAG, "controller", t);
            }
        }
    }

    /** Places the options once they have their size. */
    private static final class Placed implements Runnable {
        private final ControllerPage page;
        private final View view;

        Placed(ControllerPage page, View view) {
            this.page = page;
            this.view = view;
        }

        @Override
        public void run() {
            if (view.getWidth() > 0) {
                page.place(view);
            }
        }
    }

    /** Shows the page again after the game's window was found anew, outside the layout pass. */
    private static final class Updated implements Runnable {
        private final ControllerPage page;

        Updated(ControllerPage page) {
            this.page = page;
        }

        @Override
        public void run() {
            page.update();
        }
    }

    /** A controller that comes or goes, on the main thread. */
    private static final class Devices implements android.hardware.input.InputManager.InputDeviceListener {
        private final ControllerPage page;

        Devices(ControllerPage page) {
            this.page = page;
        }

        @Override
        public void onInputDeviceAdded(int id) {
            page.update();
        }

        @Override
        public void onInputDeviceRemoved(int id) {
            // What it held in a test goes dark first.
            page.gone(id);
            page.update();
        }

        @Override
        public void onInputDeviceChanged(int id) {
            page.update();
        }
    }

    /** Keeps the bar and the cards clear of the system's bars that show and a cut-out. */
    private static final class Insets implements View.OnApplyWindowInsetsListener {
        private final ControllerPage page;

        Insets(ControllerPage page) {
            this.page = page;
        }

        @Override
        @SuppressWarnings("deprecation")
        public WindowInsets onApplyWindowInsets(View v, WindowInsets in) {
            int left, top, right;
            if (Build.VERSION.SDK_INT >= 30) {
                android.graphics.Insets i = in.getInsets(WindowInsets.Type.systemBars() | WindowInsets.Type.displayCutout());
                left = i.left;
                top = i.top;
                right = i.right;
            } else {
                left = in.getSystemWindowInsetLeft();
                top = in.getSystemWindowInsetTop();
                right = in.getSystemWindowInsetRight();
            }
            int bottom = Build.VERSION.SDK_INT >= 30
                    ? in.getInsets(WindowInsets.Type.systemBars() | WindowInsets.Type.displayCutout()).bottom : in.getSystemWindowInsetBottom();
            page.safe[0] = left;
            page.safe[1] = top;
            page.safe[2] = right;
            page.safe[3] = bottom;
            LayoutParams lp = (LayoutParams) page.bar.getLayoutParams();
            // As wide as what the bars and a cut-out leave at the sides allows; arrange() puts it.
            lp.width = Math.min(page.dp(560), page.getResources().getDisplayMetrics().widthPixels - left - right - 2 * page.dp(12));
            page.bar.setLayoutParams(lp);
            return in;
        }
    }
}
