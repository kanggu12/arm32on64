package org.arm32on64.test.jni;

import android.Manifest;
import android.app.Activity;
import android.content.pm.PackageManager;
import android.os.Build;
import android.os.Bundle;
import android.util.Log;
import android.view.InputDevice;
import android.view.KeyEvent;
import android.view.MotionEvent;
import android.view.View;
import android.widget.TextView;

import java.io.BufferedReader;
import java.io.File;
import java.io.FileInputStream;
import java.io.FileReader;
import java.io.FileWriter;
import java.io.InputStream;
import java.util.Arrays;
import java.util.Locale;

/**
 * Calls the app's 32-bit JNI library and shows what came back. Every line also goes to
 * the log under the tag "a32test", where tests read it, and so does every touch, key and
 * controller move the app gets.
 */
public class MainActivity extends Activity {
    /** The log tag the tests look for. */
    private static final String TAG = "a32test";

    static {
        // libjnitest.so: on a 64-bit-only phone, the packed app's proxy of that name.
        System.loadLibrary("jnitest");
    }

    /** Bound by its Java_ name. */
    private static native int add(int a, int b);

    /** Bound by RegisterNatives in JNI_OnLoad. */
    private static native String describe();

    /** Bound by RegisterNatives: a CRC-32 of the bytes, computed in the library. */
    private static native int crc32(byte[] data, int length);

    @Override
    protected void onCreate(Bundle state) {
        super.onCreate(state);
        StringBuilder out = new StringBuilder();
        line(out, "add 2 + 3 = " + add(2, 3));
        line(out, "library: " + describe());
        line(out, "obb: " + readObb());
        // What apps look at before they load 32-bit code of their own.
        line(out, "names armeabi-v7a: " + Arrays.asList(Build.SUPPORTED_ABIS).contains("armeabi-v7a"));
        // Whether it has at its first start what it was given at install before Android 6.
        line(out, "storage: " + (checkCallingOrSelfPermission(Manifest.permission.READ_EXTERNAL_STORAGE)
                == PackageManager.PERMISSION_GRANTED));
        line(out, "runs: " + countRun());
        TextView view = new TextView(this);
        view.setText(out);
        view.setTextSize(18);
        view.setPadding(32, 32, 32, 32);
        setContentView(view);
    }

    /**
     * Every touch the app gets, in a line, so that a test sees what reached it: the action, the finger it is about, the
     * window's size, each finger as id@x,y, and the first finger's place on the screen.
     */
    @Override
    public boolean dispatchTouchEvent(MotionEvent e) {
        View decor = getWindow().getDecorView();
        StringBuilder s = new StringBuilder("input touch " + action(e.getActionMasked()) + " " + e.getActionIndex() + " "
                + decor.getWidth() + "x" + decor.getHeight() + ":");
        for (int i = 0; i < e.getPointerCount(); i++) {
            s.append(String.format(Locale.ROOT, " %d@%.0f,%.0f", e.getPointerId(i), e.getX(i), e.getY(i)));
        }
        // FLAG_CANCELED (Android 13's name): a finger that went without being lifted.
        s.append(String.format(Locale.ROOT, " raw %.0f,%.0f%s", e.getRawX(), e.getRawY(), (e.getFlags() & 0x20) != 0 ? " canceled" : ""));
        Log.i(TAG, s.toString());
        return super.dispatchTouchEvent(e);
    }

    /** A key the app gets, a controller's among them. */
    @Override
    public boolean dispatchKeyEvent(KeyEvent e) {
        Log.i(TAG, "input key " + e.getKeyCode() + " " + (e.getAction() == KeyEvent.ACTION_DOWN ? "down" : "up"));
        return super.dispatchKeyEvent(e);
    }

    /** A controller's move the app gets: its sticks and its d-pad. */
    @Override
    public boolean dispatchGenericMotionEvent(MotionEvent e) {
        if ((e.getSource() & InputDevice.SOURCE_CLASS_JOYSTICK) != 0) {
            Log.i(TAG, String.format(Locale.ROOT, "input joystick x=%.2f y=%.2f z=%.2f rz=%.2f hat=%.0f,%.0f", e.getAxisValue(MotionEvent.AXIS_X),
                    e.getAxisValue(MotionEvent.AXIS_Y), e.getAxisValue(MotionEvent.AXIS_Z), e.getAxisValue(MotionEvent.AXIS_RZ),
                    e.getAxisValue(MotionEvent.AXIS_HAT_X), e.getAxisValue(MotionEvent.AXIS_HAT_Y)));
        }
        return super.dispatchGenericMotionEvent(e);
    }

    /** A motion action's name, as the tests read it. */
    private static String action(int a) {
        switch (a) {
            case MotionEvent.ACTION_DOWN: return "down";
            case MotionEvent.ACTION_UP: return "up";
            case MotionEvent.ACTION_MOVE: return "move";
            case MotionEvent.ACTION_CANCEL: return "cancel";
            case MotionEvent.ACTION_POINTER_DOWN: return "pointer_down";
            case MotionEvent.ACTION_POINTER_UP: return "pointer_up";
            default: return "other";
        }
    }

    /** Adds a line to the screen's text and to the log. */
    private static void line(StringBuilder out, String text) {
        Log.i(TAG, text);
        out.append(text).append('\n');
    }

    /**
     * Counts this start in a file of the app's own: an update that keeps the app's data
     * keeps counting.
     */
    private int countRun() {
        File f = new File(getFilesDir(), "runs.txt");
        int runs = 0;
        try {
            if (f.isFile()) {
                BufferedReader in = new BufferedReader(new FileReader(f));
                try {
                    runs = Integer.parseInt(in.readLine().trim());
                } finally {
                    in.close();
                }
            }
            runs++;
            FileWriter w = new FileWriter(f);
            try {
                w.write(Integer.toString(runs));
            } finally {
                w.close();
            }
        } catch (Exception e) {
            Log.w(TAG, "counting runs", e);
        }
        return runs;
    }

    /** The CRC-32 of the main expansion file's first 64 KiB, or why there is none. */
    @SuppressWarnings("deprecation")
    private String readObb() {
        try {
            File dir = getObbDir();
            int code = getPackageManager().getPackageInfo(getPackageName(), 0).versionCode;
            File obb = new File(dir, "main." + code + "." + getPackageName() + ".obb");
            if (!obb.isFile()) {
                return "none at " + obb;
            }
            byte[] buf = new byte[65536];
            InputStream in = new FileInputStream(obb);
            int n;
            try {
                n = Math.max(0, in.read(buf));
            } finally {
                in.close();
            }
            return String.format("%d bytes read, crc32 %08x", n, crc32(buf, n));
        } catch (Exception e) {
            return "error: " + e;
        }
    }
}
