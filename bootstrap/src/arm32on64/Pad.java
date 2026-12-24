package arm32on64;

import android.app.Activity;
import android.app.Application;
import android.app.NativeActivity;
import android.content.Context;
import android.hardware.input.InputManager;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.os.SystemClock;
import android.util.Log;
import android.view.ActionMode;
import android.view.InputDevice;
import android.view.KeyEvent;
import android.view.Menu;
import android.view.MenuItem;
import android.view.MotionEvent;
import android.view.SearchEvent;
import android.view.View;
import android.view.Window;
import android.view.WindowManager;
import android.view.accessibility.AccessibilityEvent;

import java.lang.ref.WeakReference;
import java.util.ArrayList;

/**
 * A game controller that presses the screen of an app whose screens are Java views: each screen's window gets a
 * callback of its own in front of the app's (Window.Callback), which sees the controller's keys and moves before the
 * app does, hands the app touches in place of those the mapping takes (Controls.Fingers), and merges the screen's own
 * touches with them. The app gets the rest as it would. An app built around NativeActivity reads its input in its
 * 32-bit code, where the runtime does the same (runtime/src/input_bridge.cpp). Without a mapping nothing changes: the
 * callback only passes everything on.
 *
 * The mapping is read when the app starts and each time the window gets the focus back: one made on the settings screen
 * applies as the screen closes. Whatever goes wrong here is logged, and the event goes to the app as it came.
 *
 * A controller that goes (unplugged, out of battery) sends nothing more to say its sticks are back at rest, and the up of
 * a button let go as it went can go unread with it: Android tells of it here (InputManager.InputDeviceListener), and the
 * fingers its sticks, d-pad, triggers and buttons held lift, in the windows of Java views and, through controllerGone, in
 * the runtime's.
 */
final class Pad {
    /** The log tag, the same as the runtime's reports go by. */
    private static final String TAG = "arm32on64";

    private Pad() {
    }

    /** The callbacks in front of the app's windows, to tell of a controller that went. */
    private static final ArrayList<WeakReference<Callback>> CALLBACKS = new ArrayList<WeakReference<Callback>>();

    /** Has every screen of the app that opens from now on take the controller, where the runtime runs the app. */
    static void follow(Context context) {
        Context app = context.getApplicationContext();
        if (app instanceof Application) {
            ((Application) app).registerActivityLifecycleCallbacks(new Screens());
        }
        try {
            InputManager im = (InputManager) context.getSystemService(Context.INPUT_SERVICE);
            if (im != null) {
                // On the main thread, where the windows' callbacks run.
                im.registerInputDeviceListener(new Devices(), new Handler(Looper.getMainLooper()));
            }
        } catch (Throwable t) {
            Log.w(TAG, "controller", t);
        }
    }

    /**
     * The runtime's part of a controller that went, for a NativeActivity's window: registered by the runtime as it
     * starts (runtime/src/input_bridge.cpp), and not there before.
     */
    private static native void controllerGone(int device);

    /** Hears of controllers that come and go. */
    static final class Devices implements InputManager.InputDeviceListener {
        @Override
        public void onInputDeviceAdded(int id) {
        }

        @Override
        public void onInputDeviceChanged(int id) {
        }

        @Override
        public void onInputDeviceRemoved(int id) {
            for (int i = CALLBACKS.size() - 1; i >= 0; i--) {
                Callback c = CALLBACKS.get(i).get();
                if (c == null) {
                    // A window gone: its entry goes too.
                    CALLBACKS.remove(i);
                } else {
                    c.gone(id);
                }
            }
            try {
                controllerGone(id);
            } catch (Throwable t) {
                // No runtime in this process yet: it has no fingers down either.
            }
        }
    }

    /** Puts the callback in front of each screen's own as it is made, and again in front of one the app set since. */
    static final class Screens extends Bootstrap.Screens {
        @Override
        public void onActivityCreated(Activity activity, Bundle state) {
            wrap(activity);
        }

        @Override
        public void onActivityResumed(Activity activity) {
            wrap(activity);
        }

        private static void wrap(Activity activity) {
            // The settings screen is the bootstrap's own, and a NativeActivity's input goes to the runtime first.
            if (activity instanceof Panel || activity instanceof NativeActivity) {
                return;
            }
            try {
                Window w = activity.getWindow();
                Window.Callback cb = w == null ? null : w.getCallback();
                if (cb != null && !(cb instanceof Callback)) {
                    w.setCallback(new Callback(cb, activity));
                }
            } catch (Throwable t) {
                Log.w(TAG, "controller", t);
            }
        }
    }

    /** The callback in front of a screen's own: the controller's events become touches, the rest go on as they came. */
    static final class Callback implements Window.Callback {
        private final Window.Callback inner;
        private final WeakReference<Activity> activity;
        private final Controls.Fingers fingers = new Controls.Fingers();
        /** Whether the mapping was read for this window: at its first event, and again with each focus. */
        private boolean read;
        /** The mapping file as it was read (identity), and when it was last looked at, on the clock of input events. */
        private String seen = "";
        private long looked;
        /** The screen's device, from its last touch: what the touches made say of themselves. */
        private int device = -1;
        /** The controller of the last motion event of a stick, the d-pad or a trigger: the one whose going lifts them. */
        private int stickDevice = -1;

        Callback(Window.Callback inner, Activity activity) {
            this.inner = inner;
            this.activity = new WeakReference<Activity>(activity);
            CALLBACKS.add(new WeakReference<Callback>(this));
        }

        /**
         * A device went. Its keys still down may never have their ups (Android 17 sends none for one whose up went unread
         * with the controller), and if it is the controller whose sticks were read last, they never come back to rest.
         */
        void gone(int id) {
            try {
                ArrayList<Controls.Touch> out = new ArrayList<Controls.Touch>();
                long now = SystemClock.uptimeMillis();
                // Its keys that pressed places, as Android's cancel of them would end them, and the rest of its keys,
                // which change nothing now.
                fingers.unplugged(id, now, out);
                if (id == stickDevice) {
                    // What its sticks, d-pad and triggers held lifts.
                    stickDevice = -1;
                    fingers.gone(now, out);
                }
                send(out);
            } catch (Throwable t) {
                Log.w(TAG, "controller", t);
            }
        }

        /**
         * The mapping and the window's size, read where they may have changed; whether the mapping has places for it. A
         * mapping that `arm32on64 controls` changed while the app is in front applies from the controller's next press:
         * the file is looked at once in half a second at most, as a controller's sticks send events many times a second.
         */
        private boolean ready(long time, ArrayList<Controls.Touch> out) {
            Activity a = activity.get();
            if (a == null) {
                return false;
            }
            if (!read || time - looked >= 500 || time < looked) {
                looked = time;
                String id = identity(Store.controllerFile(a));
                if (!read || !id.equals(seen)) {
                    read = true;
                    seen = id;
                    fingers.mapping(Store.controller(a), time, out);
                }
            }
            View decor = a.getWindow().getDecorView();
            fingers.window(decor.getWidth(), decor.getHeight(), time, out);
            return fingers.active();
        }

        @Override
        public boolean dispatchKeyEvent(KeyEvent e) {
            try {
                ArrayList<Controls.Touch> out = new ArrayList<Controls.Touch>();
                int action = e.getAction();
                // A d-pad key Android made of a stick or the d-pad the app did not take: not for the app where the
                // mapping takes what made it.
                if (madeOfStick(e) && (action == KeyEvent.ACTION_DOWN || action == KeyEvent.ACTION_UP)
                        && fingers.fallback(e.getKeyCode(), action == KeyEvent.ACTION_DOWN, e.getRepeatCount() > 0)) {
                    return true;
                }
                // A key held down repeats as more downs, which change nothing; a key of several at once is no controller's.
                // An up Android canceled (the window loses the focus, the controller goes) ends what the controller holds as
                // an interrupted gesture.
                boolean canceled = action == KeyEvent.ACTION_UP && e.isCanceled();
                if (fromController(e) && (action == KeyEvent.ACTION_DOWN || action == KeyEvent.ACTION_UP) && ready(e.getEventTime(), out)
                        && (canceled ? fingers.cancel(e.getKeyCode(), e.getDeviceId(), e.getEventTime(), out)
                                : fingers.key(e.getKeyCode(), action == KeyEvent.ACTION_DOWN, e.getDeviceId(), e.getEventTime(), out))) {
                    send(out);
                    return true;
                }
                // A change of size or mapping may have lifted fingers on the way.
                send(out);
            } catch (Throwable t) {
                Log.w(TAG, "controller", t);
            }
            return inner.dispatchKeyEvent(e);
        }

        @Override
        public boolean dispatchGenericMotionEvent(MotionEvent e) {
            if ((e.getSource() & InputDevice.SOURCE_JOYSTICK) != InputDevice.SOURCE_JOYSTICK) {
                return inner.dispatchGenericMotionEvent(e);
            }
            Controls.Axes a = null;
            int taken = 0;
            boolean move = e.getAction() == MotionEvent.ACTION_MOVE;
            try {
                int from = e.getDeviceId();
                // The controller whose sticks were read last, but not one that went: its going was told already, and
                // this event of it came after (gone).
                if (!fingers.went(from)) {
                    stickDevice = from;
                }
                ArrayList<Controls.Touch> out = new ArrayList<Controls.Touch>();
                a = new Controls.Axes();
                a.lx = e.getAxisValue(MotionEvent.AXIS_X);
                a.ly = e.getAxisValue(MotionEvent.AXIS_Y);
                a.rx = e.getAxisValue(MotionEvent.AXIS_Z);
                a.ry = e.getAxisValue(MotionEvent.AXIS_RZ);
                a.hx = e.getAxisValue(MotionEvent.AXIS_HAT_X);
                a.hy = e.getAxisValue(MotionEvent.AXIS_HAT_Y);
                a.lt = Math.max(e.getAxisValue(MotionEvent.AXIS_LTRIGGER), e.getAxisValue(MotionEvent.AXIS_BRAKE));
                a.rt = Math.max(e.getAxisValue(MotionEvent.AXIS_RTRIGGER), e.getAxisValue(MotionEvent.AXIS_GAS));
                if (ready(e.getEventTime(), out)) {
                    if (move) {
                        taken = fingers.axes(a, from, e.getEventTime(), out);
                    } else {
                        // Not a move: Android's cancel, the only other action of a controller's motion, with the last
                        // values. It comes as the controller goes (before or after Android tells of its going, gone) or
                        // as the focus leaves the window: what the controller holds ends as an interrupted gesture, the
                        // same in either order, and the app reads the taken parts at rest in it.
                        taken = fingers.axesCanceled(a, from, e.getEventTime(), out);
                    }
                }
                send(out);
            } catch (Throwable t) {
                Log.w(TAG, "controller", t);
                taken = 0;
            }
            // The app gets the event with the taken axes at rest, for a game that reads the rest.
            MotionEvent rest = taken != 0 ? rested(e, taken) : null;
            boolean handled;
            try {
                handled = inner.dispatchGenericMotionEvent(rest != null ? rest : e);
            } finally {
                if (rest != null) {
                    rest.recycle();
                }
            }
            try {
                // What Android does next: of a move the app did not take, d-pad keys of the left stick and the hat, which
                // dispatchKeyEvent sees as they come; after one it took, or one that is not a move, it lets go of them.
                if (a != null && move && !handled) {
                    fingers.unhandled(a);
                } else if (a != null) {
                    fingers.handled();
                }
            } catch (Throwable t) {
                Log.w(TAG, "controller", t);
            }
            return handled;
        }

        @Override
        public boolean dispatchTouchEvent(MotionEvent e) {
            try {
                if ((e.getSource() & InputDevice.SOURCE_TOUCHSCREEN) == InputDevice.SOURCE_TOUCHSCREEN) {
                    device = e.getDeviceId();
                    Controls.Touch real = new Controls.Touch(e.getActionMasked(), e.getActionIndex(), e.getDownTime(), e.getEventTime(),
                            e.getPointerCount());
                    for (int i = 0; i < real.ids.length; i++) {
                        real.ids[i] = e.getPointerId(i);
                        real.xs[i] = e.getX(i);
                        real.ys[i] = e.getY(i);
                    }
                    ArrayList<Controls.Touch> out = new ArrayList<Controls.Touch>();
                    if (fingers.touch(real, out)) {
                        // Merged with the controller's: the app gets the stream with both in its place.
                        send(out);
                        return true;
                    }
                }
            } catch (Throwable t) {
                Log.w(TAG, "controller", t);
            }
            return inner.dispatchTouchEvent(e);
        }

        @Override
        public void onWindowFocusChanged(boolean hasFocus) {
            try {
                ArrayList<Controls.Touch> out = new ArrayList<Controls.Touch>();
                long now = SystemClock.uptimeMillis();
                if (hasFocus) {
                    // Back from the settings screen, or another app: the mapping as it is now.
                    Activity a = activity.get();
                    if (a != null) {
                        read = true;
                        seen = identity(Store.controllerFile(a));
                        looked = now;
                        Controls m = Store.controller(a);
                        if (!m.format().equals(fingers.mapping().format())) {
                            fingers.mapping(m, now, out);
                        }
                    }
                } else {
                    // What the controller held goes: its key ups now go to another window. Android lets go of the d-pad
                    // keys it made of the sticks too.
                    fingers.release(now, out);
                    fingers.handled();
                }
                send(out);
            } catch (Throwable t) {
                Log.w(TAG, "controller", t);
            }
            inner.onWindowFocusChanged(hasFocus);
        }

        /**
         * The touches made, to the app as the screen's would come: with the screen's coordinates as their raw ones, and the
         * window's as the rest, for a window that does not start at the screen's corner.
         */
        private void send(ArrayList<Controls.Touch> out) {
            if (out.isEmpty()) {
                return;
            }
            int[] at = new int[2];
            Activity a = activity.get();
            if (a != null) {
                a.getWindow().getDecorView().getLocationOnScreen(at);
            }
            for (Controls.Touch t : out) {
                int n = t.ids.length;
                MotionEvent.PointerProperties[] props = new MotionEvent.PointerProperties[n];
                MotionEvent.PointerCoords[] coords = new MotionEvent.PointerCoords[n];
                for (int i = 0; i < n; i++) {
                    props[i] = new MotionEvent.PointerProperties();
                    props[i].id = t.ids[i];
                    props[i].toolType = MotionEvent.TOOL_TYPE_FINGER;
                    coords[i] = new MotionEvent.PointerCoords();
                    coords[i].x = t.xs[i] + at[0];
                    coords[i].y = t.ys[i] + at[1];
                    // Pressed fully, as `input tap` presses.
                    coords[i].pressure = 1;
                }
                MotionEvent m = MotionEvent.obtain(t.downTime, t.time, t.action | t.index << MotionEvent.ACTION_POINTER_INDEX_SHIFT, n,
                        props, coords, 0, 0, 1, 1, device(), 0, InputDevice.SOURCE_TOUCHSCREEN, t.flags);
                // Back to the window's coordinates; the raw ones stay the screen's.
                m.offsetLocation(-at[0], -at[1]);
                try {
                    inner.dispatchTouchEvent(m);
                } finally {
                    m.recycle();
                }
            }
        }

        /** The screen's device: the one the last touch came from, or the first that is a touch screen. */
        private int device() {
            if (device >= 0) {
                return device;
            }
            for (int id : InputDevice.getDeviceIds()) {
                InputDevice d = InputDevice.getDevice(id);
                if (d != null && (d.getSources() & InputDevice.SOURCE_TOUCHSCREEN) == InputDevice.SOURCE_TOUCHSCREEN) {
                    device = id;
                    return id;
                }
            }
            return 0;
        }

        // Everything else as the screen's own callback has it.

        @Override
        public boolean dispatchKeyShortcutEvent(KeyEvent e) {
            return inner.dispatchKeyShortcutEvent(e);
        }

        @Override
        public boolean dispatchTrackballEvent(MotionEvent e) {
            return inner.dispatchTrackballEvent(e);
        }

        @Override
        public boolean dispatchPopulateAccessibilityEvent(AccessibilityEvent e) {
            return inner.dispatchPopulateAccessibilityEvent(e);
        }

        @Override
        public View onCreatePanelView(int featureId) {
            return inner.onCreatePanelView(featureId);
        }

        @Override
        public boolean onCreatePanelMenu(int featureId, Menu menu) {
            return inner.onCreatePanelMenu(featureId, menu);
        }

        @Override
        public boolean onPreparePanel(int featureId, View view, Menu menu) {
            return inner.onPreparePanel(featureId, view, menu);
        }

        @Override
        public boolean onMenuOpened(int featureId, Menu menu) {
            return inner.onMenuOpened(featureId, menu);
        }

        @Override
        public boolean onMenuItemSelected(int featureId, MenuItem item) {
            return inner.onMenuItemSelected(featureId, item);
        }

        @Override
        public void onWindowAttributesChanged(WindowManager.LayoutParams attrs) {
            inner.onWindowAttributesChanged(attrs);
        }

        @Override
        public void onContentChanged() {
            inner.onContentChanged();
        }

        @Override
        public void onAttachedToWindow() {
            inner.onAttachedToWindow();
        }

        @Override
        public void onDetachedFromWindow() {
            inner.onDetachedFromWindow();
        }

        @Override
        public void onPanelClosed(int featureId, Menu menu) {
            inner.onPanelClosed(featureId, menu);
        }

        @Override
        public boolean onSearchRequested() {
            return inner.onSearchRequested();
        }

        @Override
        public boolean onSearchRequested(SearchEvent e) {
            return inner.onSearchRequested(e);
        }

        @Override
        public ActionMode onWindowStartingActionMode(ActionMode.Callback callback) {
            return inner.onWindowStartingActionMode(callback);
        }

        @Override
        public ActionMode onWindowStartingActionMode(ActionMode.Callback callback, int type) {
            return inner.onWindowStartingActionMode(callback, type);
        }

        @Override
        public void onActionModeStarted(ActionMode mode) {
            inner.onActionModeStarted(mode);
        }

        @Override
        public void onActionModeFinished(ActionMode mode) {
            inner.onActionModeFinished(mode);
        }

        @Override
        public void onProvideKeyboardShortcuts(java.util.List<android.view.KeyboardShortcutGroup> data, Menu menu, int deviceId) {
            inner.onProvideKeyboardShortcuts(data, menu, deviceId);
        }

        @Override
        public void onPointerCaptureChanged(boolean hasCapture) {
            inner.onPointerCaptureChanged(hasCapture);
        }
    }

    /**
     * What tells one mapping file from the next, which the bootstrap writes anew and renames over the old one: its inode,
     * size and time; "" for none.
     */
    static String identity(java.io.File f) {
        try {
            android.system.StructStat st = android.system.Os.stat(f.getPath());
            return st.st_ino + ":" + st.st_size + ":" + st.st_mtime;
        } catch (Exception e) {
            return f.exists() ? f.length() + ":" + f.lastModified() : "";
        }
    }

    /**
     * A key of a controller: one of its buttons, or its d-pad (a keyboard's arrows are not), not one Android made of a
     * stick the app did not take (FLAG_FALLBACK). The runtime's from_controller says the same.
     */
    static boolean fromController(KeyEvent e) {
        if ((e.getFlags() & KeyEvent.FLAG_FALLBACK) != 0) {
            return false;
        }
        int source = e.getSource();
        int button = InputDevice.SOURCE_CLASS_BUTTON;
        return (source & (InputDevice.SOURCE_GAMEPAD & ~button)) != 0 || (source & (InputDevice.SOURCE_DPAD & ~button)) != 0
                || (source & InputDevice.SOURCE_JOYSTICK) == InputDevice.SOURCE_JOYSTICK;
    }

    /**
     * A d-pad key Android made of a stick or the hat that the app did not take (android.view.ViewRootImpl's joystick
     * keys): FLAG_FALLBACK, from a joystick.
     */
    static boolean madeOfStick(KeyEvent e) {
        int code = e.getKeyCode();
        return (e.getFlags() & KeyEvent.FLAG_FALLBACK) != 0 && (e.getSource() & InputDevice.SOURCE_CLASS_JOYSTICK) != 0
                && code >= KeyEvent.KEYCODE_DPAD_UP && code <= KeyEvent.KEYCODE_DPAD_RIGHT;
    }

    /** A controller's event with the axes a mapping takes at rest, and without its history. */
    static MotionEvent rested(MotionEvent e, int taken) {
        int n = e.getPointerCount();
        MotionEvent.PointerProperties[] props = new MotionEvent.PointerProperties[n];
        MotionEvent.PointerCoords[] coords = new MotionEvent.PointerCoords[n];
        for (int i = 0; i < n; i++) {
            props[i] = new MotionEvent.PointerProperties();
            e.getPointerProperties(i, props[i]);
            coords[i] = new MotionEvent.PointerCoords();
            e.getPointerCoords(i, coords[i]);
            for (int axis : axes(taken)) {
                coords[i].setAxisValue(axis, 0);
            }
        }
        return MotionEvent.obtain(e.getDownTime(), e.getEventTime(), e.getAction(), n, props, coords, e.getMetaState(), e.getButtonState(),
                e.getXPrecision(), e.getYPrecision(), e.getDeviceId(), e.getEdgeFlags(), e.getSource(), e.getFlags());
    }

    /** Android's axes of those a mapping takes (Controls.AXIS_*), a trigger's on both of the axes it may be read on. */
    private static int[] axes(int taken) {
        int[][] of = {
            {MotionEvent.AXIS_X}, {MotionEvent.AXIS_Y}, {MotionEvent.AXIS_Z}, {MotionEvent.AXIS_RZ}, {MotionEvent.AXIS_HAT_X},
            {MotionEvent.AXIS_HAT_Y}, {MotionEvent.AXIS_LTRIGGER, MotionEvent.AXIS_BRAKE}, {MotionEvent.AXIS_RTRIGGER, MotionEvent.AXIS_GAS},
        };
        int[] all = new int[10];
        int n = 0;
        for (int i = 0; i < of.length; i++) {
            if ((taken & 1 << i) != 0) {
                for (int axis : of[i]) {
                    all[n++] = axis;
                }
            }
        }
        return java.util.Arrays.copyOf(all, n);
    }
}
