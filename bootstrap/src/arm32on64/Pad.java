package arm32on64;

import android.app.Activity;
import android.app.Application;
import android.app.NativeActivity;
import android.content.Context;
import android.os.Bundle;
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

import java.io.ByteArrayOutputStream;
import java.io.File;
import java.io.FileInputStream;
import java.io.IOException;
import java.io.InputStream;
import java.lang.ref.WeakReference;
import java.nio.charset.StandardCharsets;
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
 */
final class Pad {
    /** The log tag, the same as the runtime's reports go by. */
    private static final String TAG = "arm32on64";
    /** The mapping file in the bootstrap's own folder, which the runtime reads too. */
    private static final String FILE = "controller";

    private Pad() {
    }

    /** The mapping file. */
    static File file(Context context) {
        return Bootstrap.ownFile(context, FILE);
    }

    /** The mapping file's text, at most one byte more than a mapping may have (which parse refuses); "" for none. */
    static String text(Context context) throws IOException {
        File f = file(context);
        if (!f.isFile()) {
            return "";
        }
        InputStream in = new FileInputStream(f);
        try {
            ByteArrayOutputStream out = new ByteArrayOutputStream();
            byte[] buf = new byte[4096];
            for (int n; out.size() <= Controls.MOST && (n = in.read(buf)) > 0;) {
                out.write(buf, 0, n);
            }
            return new String(out.toByteArray(), StandardCharsets.UTF_8);
        } finally {
            in.close();
        }
    }

    /** The mapping as it is now; none where the file cannot be read or is wrong, which the log says. */
    static Controls read(Context context) {
        try {
            return Controls.parse(text(context));
        } catch (Exception e) {
            Log.w(TAG, "controller: the mapping is not used: " + e.getMessage());
            return new Controls();
        }
    }

    /** Keeps a mapping, whole or not at all; one with no places removes the file. */
    static void write(Context context, Controls m) throws IOException {
        File f = file(context);
        if (m.count() == 0) {
            if (f.exists() && !f.delete()) {
                throw new IOException("cannot remove " + f);
            }
            return;
        }
        Bootstrap.replace(f, m.format());
    }

    /** Has every screen of the app that opens from now on take the controller, where the runtime runs the app. */
    static void follow(Context context) {
        Context app = context.getApplicationContext();
        if (app instanceof Application) {
            ((Application) app).registerActivityLifecycleCallbacks(new Screens());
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
        /** The screen's device, from its last touch: what the touches made say of themselves. */
        private int device = -1;

        Callback(Window.Callback inner, Activity activity) {
            this.inner = inner;
            this.activity = new WeakReference<Activity>(activity);
        }

        /** The mapping and the window's size, read where they may have changed; whether the mapping has places for it. */
        private boolean ready(long time, ArrayList<Controls.Touch> out) {
            Activity a = activity.get();
            if (a == null) {
                return false;
            }
            if (!read) {
                read = true;
                fingers.mapping(Pad.read(a), time, out);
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
                // A key held down repeats as more downs, which change nothing; a key of several at once is no controller's.
                if (fromController(e) && (action == KeyEvent.ACTION_DOWN || action == KeyEvent.ACTION_UP) && ready(e.getEventTime(), out)
                        && fingers.key(e.getKeyCode(), action == KeyEvent.ACTION_DOWN, e.getEventTime(), out)) {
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
            MotionEvent rest = null;
            try {
                if ((e.getSource() & InputDevice.SOURCE_JOYSTICK) == InputDevice.SOURCE_JOYSTICK && e.getAction() == MotionEvent.ACTION_MOVE) {
                    ArrayList<Controls.Touch> out = new ArrayList<Controls.Touch>();
                    int parts = 0;
                    if (ready(e.getEventTime(), out)) {
                        Controls.Axes a = new Controls.Axes();
                        a.lx = e.getAxisValue(MotionEvent.AXIS_X);
                        a.ly = e.getAxisValue(MotionEvent.AXIS_Y);
                        a.rx = e.getAxisValue(MotionEvent.AXIS_Z);
                        a.ry = e.getAxisValue(MotionEvent.AXIS_RZ);
                        a.hx = e.getAxisValue(MotionEvent.AXIS_HAT_X);
                        a.hy = e.getAxisValue(MotionEvent.AXIS_HAT_Y);
                        a.lt = Math.max(e.getAxisValue(MotionEvent.AXIS_LTRIGGER), e.getAxisValue(MotionEvent.AXIS_BRAKE));
                        a.rt = Math.max(e.getAxisValue(MotionEvent.AXIS_RTRIGGER), e.getAxisValue(MotionEvent.AXIS_GAS));
                        parts = fingers.axes(a, e.getEventTime(), out);
                    }
                    send(out);
                    if (parts != 0) {
                        // The app gets the event with those parts at rest, for a game that reads the rest; it counts as
                        // handled, as Android would otherwise make d-pad keys of the parts it did not see.
                        rest = rested(e, parts);
                        inner.dispatchGenericMotionEvent(rest);
                        return true;
                    }
                }
            } catch (Throwable t) {
                Log.w(TAG, "controller", t);
            } finally {
                if (rest != null) {
                    rest.recycle();
                }
            }
            return inner.dispatchGenericMotionEvent(e);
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
                        Controls m = Pad.read(a);
                        if (!m.format().equals(fingers.mapping().format())) {
                            fingers.mapping(m, now, out);
                        }
                    }
                } else {
                    // What the controller held goes: its key ups now go to another window.
                    fingers.release(now, out);
                }
                send(out);
            } catch (Throwable t) {
                Log.w(TAG, "controller", t);
            }
            inner.onWindowFocusChanged(hasFocus);
        }

        /** The touches made, to the app as the screen's would come. */
        private void send(ArrayList<Controls.Touch> out) {
            for (Controls.Touch t : out) {
                int n = t.ids.length;
                MotionEvent.PointerProperties[] props = new MotionEvent.PointerProperties[n];
                MotionEvent.PointerCoords[] coords = new MotionEvent.PointerCoords[n];
                for (int i = 0; i < n; i++) {
                    props[i] = new MotionEvent.PointerProperties();
                    props[i].id = t.ids[i];
                    props[i].toolType = MotionEvent.TOOL_TYPE_FINGER;
                    coords[i] = new MotionEvent.PointerCoords();
                    coords[i].x = t.xs[i];
                    coords[i].y = t.ys[i];
                    // Pressed fully, as `input tap` presses.
                    coords[i].pressure = 1;
                }
                MotionEvent m = MotionEvent.obtain(t.downTime, t.time, t.action | t.index << MotionEvent.ACTION_POINTER_INDEX_SHIFT, n,
                        props, coords, 0, 0, 1, 1, device(), 0, InputDevice.SOURCE_TOUCHSCREEN, 0);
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

    /** A controller's event with the parts a mapping takes at rest, and without its history. */
    static MotionEvent rested(MotionEvent e, int parts) {
        int n = e.getPointerCount();
        MotionEvent.PointerProperties[] props = new MotionEvent.PointerProperties[n];
        MotionEvent.PointerCoords[] coords = new MotionEvent.PointerCoords[n];
        for (int i = 0; i < n; i++) {
            props[i] = new MotionEvent.PointerProperties();
            e.getPointerProperties(i, props[i]);
            coords[i] = new MotionEvent.PointerCoords();
            e.getPointerCoords(i, coords[i]);
            for (int axis : axes(parts)) {
                coords[i].setAxisValue(axis, 0);
            }
        }
        return MotionEvent.obtain(e.getDownTime(), e.getEventTime(), e.getAction(), n, props, coords, e.getMetaState(), e.getButtonState(),
                e.getXPrecision(), e.getYPrecision(), e.getDeviceId(), e.getEdgeFlags(), e.getSource(), e.getFlags());
    }

    /** The axes of the parts a mapping takes. */
    private static int[] axes(int parts) {
        int[] all = new int[10];
        int n = 0;
        if ((parts & Controls.PART_LEFT_STICK) != 0) {
            all[n++] = MotionEvent.AXIS_X;
            all[n++] = MotionEvent.AXIS_Y;
        }
        if ((parts & Controls.PART_RIGHT_STICK) != 0) {
            all[n++] = MotionEvent.AXIS_Z;
            all[n++] = MotionEvent.AXIS_RZ;
        }
        if ((parts & Controls.PART_HAT) != 0) {
            all[n++] = MotionEvent.AXIS_HAT_X;
            all[n++] = MotionEvent.AXIS_HAT_Y;
        }
        if ((parts & Controls.PART_LEFT_TRIGGER) != 0) {
            all[n++] = MotionEvent.AXIS_LTRIGGER;
            all[n++] = MotionEvent.AXIS_BRAKE;
        }
        if ((parts & Controls.PART_RIGHT_TRIGGER) != 0) {
            all[n++] = MotionEvent.AXIS_RTRIGGER;
            all[n++] = MotionEvent.AXIS_GAS;
        }
        return java.util.Arrays.copyOf(all, n);
    }
}
