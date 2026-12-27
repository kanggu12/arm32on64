// Exercises the arm32 JNI bridge from ART: native methods implemented in a 32-bit library,
// called from Java with every kind of argument, calling back into Java.
//
//   app_process -cp test.dex /system/bin Arm32JniTest <folder with libarm32.so and libjnitest.so> [hud | picture | textures | vulkan | media | media-native | plain]
//
// With "hud", only the performance overlay's check, for a run with the setting hud on. With "picture", only what an app
// finds in a window, for runs with the picture's settings (scale and the like) as their properties have them. With
// "textures", only the compressed textures of older GPUs, uploaded, drawn and read back. With "media", only the phone's
// codecs, with the clips in the folder; with "media-native", the same checks built for the phone itself
// (libcodec-native.so), to compare with. With "plain", no library is loaded at all: whether the phone's own Java holds.
import java.io.BufferedReader;
import java.io.File;
import java.io.FileReader;
import java.io.IOException;
import java.io.RandomAccessFile;
import java.nio.ByteBuffer;
import java.nio.ByteOrder;
import java.nio.FloatBuffer;
import java.nio.channels.FileChannel;
import java.util.Arrays;

// Compiled but left out of the dex: stands for a class of an Android newer than the one the test runs on.
class Arm32JniTestMissing {}

// Natives found by their Java_ names in a class with one method whose signature cannot be resolved, as apps have for newer
// Androids behind a version check. Their names begin with '_', which JNI writes as "_1".
class Arm32JniTestNewer {
    static native int _plain(int v);
    static native int _over(int v);
    static native int _over(int[] v);
    static native int _both(int v);
    static native int missing(Arm32JniTestMissing m);
}

// Two classes with one method each, of the same name and other types: what an app loads for a while as a plugin.
class Arm32JniTestPluginA {
    static int f(int a) { return a + 1; }
}
class Arm32JniTestPluginB {
    static int f(long a, double b, String s) { return (int) (a >> 32) * 1000 + (int) b * 10 + s.length(); }
}

public class Arm32JniTest {
    static int failures = 0;

    static void check(String name, boolean ok) {
        System.out.println((ok ? "ok   " : "FAIL ") + name);
        if (!ok) failures++;
    }

    // The table of a nine-patch as Android keeps it, with 2 columns, 2 rows and a colour, at an address of this process.
    static int[] ninePatch() {
        try {
            return readNinePatch();
        } catch (ReflectiveOperationException e) {
            // No Unsafe here: the check says so.
            System.out.println(e);
            return null;
        }
    }

    static int[] readNinePatch() throws ReflectiveOperationException {
        Class<?> c = Class.forName("sun.misc.Unsafe");
        java.lang.reflect.Field f = c.getDeclaredField("theUnsafe");
        f.setAccessible(true);
        Object unsafe = f.get(null);
        java.lang.reflect.Method putInt = c.getMethod("putInt", long.class, int.class);
        long at = (Long) c.getMethod("allocateMemory", long.class).invoke(unsafe, 64L);
        // The head: the counts in its second to fourth bytes, and nothing else that is read.
        putInt.invoke(unsafe, at, 2 << 8 | 2 << 16 | 1 << 24);
        int[] lists = {10, 20, 30, 40, -2};
        for (int i = 0; i < lists.length; i++) putInt.invoke(unsafe, at + 32 + 4 * i, lists[i]);
        return extractNativeChunkInfo20(at);
    }

    // Implemented in the 32-bit library.
    static native int add(int a, int b);
    static native long mix(int a, long b, int c, double d, float e, long f, byte g, short h, char i, boolean j);
    static native double average(double[] values);
    static native String greet(String name);
    native int instanceSum(int extra);
    static native int callbacks();
    static native int[] reverse(int[] in);
    static native void fill(ByteBuffer direct, byte value);
    static native ByteBuffer wrap();
    static native void raise(String message);
    static native Object echo(Object o);
    static native int threads(int n);
    static native int gl();
    static native int audio(int callbacks);
    static native String wrongCalls();
    static native String players(String file);
    static native int aaudioPlay(int callbacks, boolean record);
    static native int aaudioWrite();
    static native int hud();
    static native String picture(android.view.Surface s, int es, int samples, int[] colours);
    static native int gles1();
    static native String textures(android.view.Surface s, int es);
    static native String vulkan(android.view.Surface s);
    static native String codecs(String folder, int api);
    static native String codecChurn(String folder, int cycles, int api);
    static native int bitmap(android.graphics.Bitmap b);
    static native int window(android.view.Surface s);
    static native int androidRest(android.content.res.AssetManager a);
    static native int androidNewer(android.view.Surface s);
    static native int androidLoopers();
    static native void prepareSignal();
    static native int signalPrepared(int tid);
    static native int askedAndStopped(int times);
    static native int stackCheck();
    static native int localSymbols(String plugin);
    static native int libraryFile(String path, boolean remove);
    static native boolean isLink(String path);
    static native int frameProbe();
    static native void fillFloats(FloatBuffer b, float v);
    static native float swapAtPosition(FloatBuffer b, float v);
    static native void keepBuffer(int slot, ByteBuffer b);
    static native int keptSwap(int slot, int at, int v);
    static native boolean keptElsewhere(int slot, int at);
    static native boolean roomFor(int megabytes);
    static native int heapInUse();
    // Not registered: the VM finds these by their Java_ names.
    static native int byName(int v);
    static native int[] extractNativeChunkInfo20(long address);
    static native int over(int v);
    static native int over(String s);
    static native int readCutFile(String folder);
    static native int[] plugged(Class<?> c, java.lang.reflect.Method m, boolean a);

    // Called from the 32-bit library.
    int base = 40;
    int twice(int v) { return v * 2; }
    static long staticMix(int a, long b, float c, double d, String s) { return a + b + (long) c + (long) d + s.length(); }
    static String concat(String a, String b) { return a + b; }
    static int counter = 0;
    static synchronized void bump() { counter++; }

    // Pixels the 32-bit code draws with the CPU, read back here: a bitmap's, then a window's, whose surface is an image
    // reader's (no screen needed).
    static void pixels() {
        android.graphics.Bitmap b = android.graphics.Bitmap.createBitmap(16, 8, android.graphics.Bitmap.Config.ARGB_8888);
        b.eraseColor(0xffff0000);
        int r = bitmap(b);
        // The 32-bit code left x in red and y in green, opaque.
        boolean gradient = true;
        for (int y = 0; y < 8; y++) for (int x = 0; x < 16; x++) gradient &= b.getPixel(x, y) == (0xff000000 | x << 16 | y << 8);
        check("a Java bitmap's pixels read and written by 32-bit code (" + r + "/15)", r == 15 && gradient);
        // An immutable copy: its pixels can be read, and the unlock must not write to them.
        android.graphics.Bitmap fixed = b.copy(android.graphics.Bitmap.Config.ARGB_8888, false);
        check("an immutable bitmap", !fixed.isMutable() && bitmap(fixed) != -1);
        android.media.ImageReader reader = android.media.ImageReader.newInstance(64, 32, android.graphics.PixelFormat.RGBA_8888, 2);
        int w = window(reader.getSurface());
        android.media.Image image = reader.acquireLatestImage();
        boolean drawn = false;
        if (image != null) {
            ByteBuffer p = image.getPlanes()[0].getBuffer();
            int row = image.getPlanes()[0].getRowStride();
            // Little endian RGBA: white in the corner, blue elsewhere.
            p.order(ByteOrder.LITTLE_ENDIAN);
            drawn = p.getInt(3 * row + 3 * 4) == 0xffffffff && p.getInt(3 * row + 4 * 4) == 0xffff0000 && p.getInt(31 * row + 63 * 4) == 0xffff0000;
            image.close();
        }
        int newer = androidNewer(reader.getSurface());
        reader.close();
        check("a window drawn with the CPU by 32-bit code (" + w + "/63)", w == 63 && drawn);
        check("shared memory, frame callbacks and the rest of newer Androids (" + newer + "/255)", newer == 255);
    }

    // The system's own assets, whose AssetManager every process has; the method is not in the SDK.
    static android.content.res.AssetManager systemAssets() {
        try {
            return (android.content.res.AssetManager) android.content.res.AssetManager.class.getMethod("getSystem").invoke(null);
        } catch (ReflectiveOperationException e) {
            return null;
        }
    }

    // What a sound library does with its recorder's buffer: one call takes the address, others on other threads use it.
    static boolean keptBuffers() {
        final int size = 10000;
        final ByteBuffer[] buffers = new ByteBuffer[500];
        for (int i = 0; i < buffers.length; i++) {
            buffers[i] = ByteBuffer.allocateDirect(size).order(ByteOrder.nativeOrder());
            keepBuffer(i, buffers[i]);
        }
        final int[] wrong = new int[1];
        Thread th = new Thread(() -> {
            for (int round = 1; round <= 3; round++) {
                for (int i = 0; i < buffers.length; i++) {
                    // Everywhere in the first one, over the ends of its pages too; in the others at both ends.
                    for (int at = 0; at <= size - 4; at += i == 0 ? 1 : size - 4) {
                        buffers[i].putInt(at, i * round + at);
                        if (keptSwap(i, at, ~(i * round + at)) != i * round + at) wrong[0]++;
                        if (buffers[i].getInt(at) != ~(i * round + at)) wrong[0]++;
                    }
                }
            }
            // System calls, atomic operations and a thread of the native code's own.
            for (int i = 0; i < 20; i++) {
                buffers[i].putInt(5000, 77 + i);
                if (!keptElsewhere(i, 5000) || buffers[i].getInt(5008) != 77 + i || buffers[i].getInt(5000) != 78 + i || buffers[i].getInt(5016) != 5) wrong[0]++;
            }
        });
        th.start();
        try {
            th.join();
        } catch (InterruptedException e) {
            return false;
        }
        if (wrong[0] != 0) System.out.println("     " + wrong[0] + " values wrong");
        return wrong[0] == 0;
    }

    // A buffer whose address the native code was given by way of a view that is gone by now, and for the buffer itself only
    // after that. Gone: the collector has taken it.
    static boolean keepThroughView(int slot, ByteBuffer b) {
        ByteBuffer view = b.slice();
        keepBuffer(slot, view);
        final java.lang.ref.WeakReference<ByteBuffer> left = new java.lang.ref.WeakReference<>(view);
        view = null;
        keepBuffer(slot, b);
        for (int i = 0; i < 100 && left.get() != null; i++) {
            Runtime.getRuntime().gc();
            android.os.SystemClock.sleep(10);
        }
        return left.get() == null;
    }

    // More direct buffers, one after the other, than a 32-bit program has addresses for. The ones still in use keep theirs.
    // dir is a folder the test may write.
    static boolean moreThanFits(String dir) throws Exception {
        final int size = 64 << 20, rounds = 100;
        final ByteBuffer first = ByteBuffer.allocateDirect(8192).order(ByteOrder.nativeOrder());
        boolean right = keepThroughView(0, first);
        // Memory of one size and the same every time, which each mapping shows at another address: shared memory, or on
        // Android 8.0, which has none for Java, a file of that size, its pages only as they are written.
        final boolean shared = android.os.Build.VERSION.SDK_INT >= 27;
        final android.os.SharedMemory memory = shared ? android.os.SharedMemory.create("test", size) : null;
        final File file = new File(dir, "mapped.bin");
        final RandomAccessFile bytes = shared ? null : new RandomAccessFile(file, "rw");
        if (bytes != null) bytes.setLength(size);
        final ByteBuffer[] held = new ByteBuffer[4];
        for (int i = 0; i < rounds && right; i++) {
            // The last element is each time another's.
            final int slot = Math.min(i, held.length - 1);
            held[slot] = (shared ? memory.mapReadWrite() : bytes.getChannel().map(FileChannel.MapMode.READ_WRITE, 0, size))
                    .order(ByteOrder.nativeOrder());
            keepBuffer(1 + slot, held[slot]);
            held[slot].putInt(4 * i, i);
            right = keptSwap(1 + slot, 4 * i, ~i) == i && held[0].getInt(4 * i) == ~i;
            first.putInt(4 * i, i);
            right &= keptSwap(0, 4 * i, -i) == i && first.getInt(4 * i) == -i;
            if (!right) System.out.println("     wrong at the buffer number " + i);
        }
        // What the buffers had is there for the 32-bit code as well, once they are gone.
        held[held.length - 1] = null;
        Runtime.getRuntime().gc();
        final boolean room = roomFor(2048);
        if (!room) System.out.println("     no room for 2 GB");
        for (int slot = 0; slot < held.length - 1 && right; slot++) {
            held[slot].putInt(4096, slot);
            right = keptSwap(1 + slot, 4096, 7) == slot && held[0].getInt(4096) == 7;
        }
        // The file's mappings stay until the collector takes them; its name goes now.
        if (shared) {
            memory.close();
        } else {
            bytes.close();
            file.delete();
        }
        first.putInt(0, 5);
        return right && room && keptSwap(0, 0, 6) == 5 && first.getInt(0) == 6;
    }

    // The size in KB of the calling thread's own stack, as the C library mapped it for the VM: the mappings that carry the
    // thread's number ("[anon:stack_and_tls:TID]" from Android 10, "[stack:TID]" from older kernels), or -1 where none does.
    static int ownStack() {
        final String tid;
        try {
            // /proc/thread-self is /proc/PID/task/TID.
            tid = new File("/proc/thread-self").getCanonicalFile().getName();
        } catch (IOException e) {
            return -1;
        }
        long bytes = 0;
        try (BufferedReader r = new BufferedReader(new FileReader("/proc/self/maps"))) {
            for (String l; (l = r.readLine()) != null; ) {
                // The guard page below the stack carries the name too, without access.
                if (!l.endsWith(":" + tid + "]") || !l.contains("stack") || l.contains(" ---p ")) continue;
                String[] at = l.substring(0, l.indexOf(' ')).split("-");
                bytes += Long.parseUnsignedLong(at[1], 16) - Long.parseUnsignedLong(at[0], 16);
            }
        } catch (IOException e) {
            return -1;
        }
        return bytes > 0 ? (int) (bytes >> 10) : -1;
    }

    // The sizes in KB of the 32-bit stack of a thread made with this much of Java's (0: the usual), and of that thread's
    // own stack (ownStack).
    static int[] stackOf(long size) {
        int[] got = {0, -1};
        Thread t = new Thread(null, () -> {
            got[0] = stackCheck();
            got[1] = ownStack();
        }, "stack", size);
        t.start();
        try {
            t.join();
        } catch (InterruptedException e) {
            return new int[] {-3, -1};
        }
        return got;
    }

    // Whether a 32-bit stack is as large as its thread's own: give or take the pages each C library keeps for the thread's
    // data. Where the thread's own is not known, the VM's usual sizes stand for it.
    static boolean asLarge(int[] sizes, int least, int most) {
        if (sizes[1] < 0) return sizes[0] >= least && sizes[0] < most;
        return Math.abs(sizes[0] - sizes[1]) <= 64;
    }

    // Calls a plugin's method from 32-bit code, then lets its class loader go. The method is asked for by its name, or
    // given as reflection has it. The result is the call's, and the ID the 32-bit code was given.
    static int[] plugin(String dex, boolean a, boolean reflected) throws ReflectiveOperationException {
        // Of this test's own file, but none of its classes: the loader above is Android's own.
        ClassLoader l = new dalvik.system.PathClassLoader(dex, ClassLoader.getSystemClassLoader().getParent());
        Class<?> c = l.loadClass(a ? "Arm32JniTestPluginA" : "Arm32JniTestPluginB");
        return plugged(c, reflected ? c.getDeclaredMethods()[0] : null, a);
    }

    // How many calls went to the wrong method or with the wrong arguments, of plugins loaded one after the other. The VM
    // gives the memory of a class whose loader has gone to the next one, and with it the same method ID.
    static int plugins(String dex, boolean reflected) {
        int wrong = 0;
        java.util.HashSet<Integer> ids = new java.util.HashSet<>();
        for (int i = 0; i < 40; i++) {
            final boolean a = (i & 1) == 0;
            try {
                int[] r = plugin(dex, a, reflected);
                ids.add(r[1]);
                if (r[0] != (a ? 8 : 3045)) wrong++;
            } catch (ReflectiveOperationException e) {
                System.out.println("     " + e);
                wrong++;
            }
            Runtime.getRuntime().gc();
            System.runFinalization();
            Runtime.getRuntime().gc();
        }
        System.out.println("     40 plugins, " + ids.size() + " method IDs");
        return wrong;
    }

    static android.media.ImageReader reader;

    // The newest frame handed over to the reader's window, a pixel an int, or null when none came.
    static int[] frame() {
        android.media.Image image = null;
        // The swap returns before the frame is in the reader's queue on some devices.
        for (int i = 0; i < 100 && image == null; i++) {
            image = reader.acquireLatestImage();
            if (image == null) android.os.SystemClock.sleep(10);
        }
        if (image == null) return null;
        final int w = image.getWidth(), h = image.getHeight();
        final android.media.Image.Plane plane = image.getPlanes()[0];
        final ByteBuffer bytes = plane.getBuffer();
        final int[] out = new int[w * h];
        for (int i = 0; i < out.length; i++) {
            final int at = i / w * plane.getRowStride() + i % w * plane.getPixelStride();
            out[i] = (bytes.get(at) & 255) << 16 | (bytes.get(at + 1) & 255) << 8 | (bytes.get(at + 2) & 255) | bytes.get(at + 3) << 24;
        }
        image.close();
        return out;
    }

    // Each kind of context with and without samples in a window of its own. The run's colours go along, which 32-bit code
    // cannot ask for: it has only the phone's usual properties.
    static void pictures() throws ReflectiveOperationException {
        final String[] names = {"brightness", "contrast", "saturation"};
        final int[] colours = new int[names.length];
        for (int i = 0; i < names.length; i++) {
            final String value = (String) Class.forName("android.os.SystemProperties").getMethod("get", String.class)
                    .invoke(null, "debug.arm32on64.com.example.arm32on64test." + names[i]);
            colours[i] = value.isEmpty() ? 100 : Integer.parseInt(value);
        }
        for (int es = 2; es <= 3; es++) {
            for (int samples = 0; samples <= 4; samples += 4) {
                reader = android.media.ImageReader.newInstance(320, 240, android.graphics.PixelFormat.RGBA_8888, 3);
                final String text = picture(reader.getSurface(), es, samples, colours);
                reader.close();
                final String name = "OpenGL ES " + es + ", " + samples + " samples: ";
                if (text == null) {
                    System.out.println("skip " + name + "no such window here");
                    continue;
                }
                final String[] said = text.split("\\|", -1);
                check(name + (said[0].isEmpty() ? "all of the window" : said[0]), said.length == 2 && said[0].isEmpty());
                // Edges smoothed over several samples come out a little different in a buffer than in the window on some GPUs
                // (Adreno), so these frames are told apart: only the others are the same to the last bit.
                if (said.length == 2) System.out.println((samples == 0 ? "     frames " : "     smoothed frames ") + said[1]);
            }
        }
    }

    // The compressed textures in a context of each version on a pbuffer, and of versions 2 and 3 in a window. Each run
    // says what went wrong, the number for its pixels (on a pbuffer, where they are exact) and the formats the GPU takes.
    static void textureChecks() {
        for (int es = 1; es <= 3; es++) {
            for (int window = 0; window <= (es == 1 ? 0 : 1); window++) {
                if (window == 1) reader = android.media.ImageReader.newInstance(320, 240, android.graphics.PixelFormat.RGBA_8888, 3);
                final String text = textures(window == 1 ? reader.getSurface() : null, es);
                if (window == 1) reader.close();
                final String name = "compressed textures, OpenGL ES " + es + (window == 1 ? " in a window: " : " on a pbuffer: ");
                if (text == null) {
                    System.out.println("skip " + name + "no such context here");
                    continue;
                }
                final String[] said = text.split("\\|", -1);
                check(name + (said[0].isEmpty() ? "every format" : said[0]), said.length == 3 && said[0].isEmpty());
                if (said.length == 3 && window == 0) System.out.println("     pixels " + said[1]);
                if (said.length == 3) System.out.println("     takes " + said[2]);
            }
        }
    }

    // Whether a pixel as frame() gives it has a colour, within the rounding of a driver's.
    static boolean near(int pixel, int r, int g, int b) {
        return Math.abs((pixel >> 16 & 255) - r) <= 2 && Math.abs((pixel >> 8 & 255) - g) <= 2 && Math.abs((pixel & 255) - b) <= 2;
    }

    // Vulkan in a window, with the run's vulkan setting as its property has it. Given Vulkan, three frames cleared to
    // colours of their own come to an ImageReader's window through a swapchain, and the last is the one read back. Not
    // given it, as an app that packing did not find to need it, the 32-bit code finds no library to open.
    static void vulkanWindow() throws ReflectiveOperationException {
        final String given = (String) Class.forName("android.os.SystemProperties").getMethod("get", String.class)
                .invoke(null, "debug.arm32on64.com.example.arm32on64test.vulkan");
        reader = android.media.ImageReader.newInstance(64, 64, android.graphics.PixelFormat.RGBA_8888, 3);
        final String text = vulkan(reader.getSurface());
        if (!given.equals("on")) {
            check("no Vulkan to open with vulkan=" + (given.isEmpty() ? "auto" : given) + ", in an app that does not need it", "absent".equals(text));
        } else if ("no driver".equals(text)) {
            // A device without Vulkan: the instance says so to 32-bit code, and that is all there is to see.
            System.out.println("no Vulkan driver on this device: 32-bit code finds no instance or no GPU");
        } else {
            final String[] said = text.split("\\|", -1);
            check("Vulkan frames presented to a window" + (said[0].isEmpty() ? "" : ": " + said[0]), said.length == 2 && said[0].isEmpty());
            if (said.length == 2) System.out.println("     " + said[1]);
            final int[] f = frame();
            check("the last frame read back from the window", f != null && near(f[32 * 64 + 32], 255, 128, 64));
            if (f != null) System.out.println(String.format("     the window's middle pixel %08x", f[32 * 64 + 32]));
        }
        reader.close();
    }

    // What the 32-bit code said: what went wrong, a bar, and the lines of numbers it measured, each printed.
    static void said(String name, String text) {
        final String[] parts = text.split("\\|", -1);
        check(name + (parts[0].isEmpty() ? "" : ": " + parts[0]), parts.length == 2 && parts[0].isEmpty());
        if (parts.length == 2) for (String line : parts[1].split("\n")) if (!line.isEmpty()) System.out.println("     " + line);
    }

    // Three seconds of what the window checks do in Java, with nothing of the runtime's in the process: readers of a
    // window's frames opened and closed, lists walked, and garbage, while another thread collects it all along. ART alone
    // runs this, and an Android whose collector loses a class's methods ends here as it does in the checks above.
    static void plain() {
        final Thread collector = new Thread(() -> {
            // Something to collect each time.
            for (byte[] garbage = null; garbage == null || garbage.length > 0; garbage = new byte[100000]) Runtime.getRuntime().gc();
        });
        // It must not keep the process when the checks are over.
        collector.setDaemon(true);
        collector.start();
        final long end = android.os.SystemClock.elapsedRealtime() + 3000;
        int walked = 0;
        while (android.os.SystemClock.elapsedRealtime() < end) {
            final java.util.List<int[]> frames = new java.util.concurrent.CopyOnWriteArrayList<>();
            // As large as a frame of the window's.
            frames.add(new int[320 * 240]);
            for (int[] pixels : frames) walked += pixels.length / (320 * 240);
            // Its close walks a list of its own.
            android.media.ImageReader.newInstance(320, 240, android.graphics.PixelFormat.RGBA_8888, 3).close();
        }
        check("lists walked and image readers closed while garbage is collected", walked > 0);
    }

    public static void main(String[] args) throws java.io.IOException, ReflectiveOperationException {
        if (args.length > 1 && args[1].equals("plain")) {
            plain();
            System.out.println(failures == 0 ? "ALL CHECKS PASSED" : "SOME CHECKS FAILED");
            System.exit(failures == 0 ? 0 : 1);
        }
        // The codecs' checks built for the phone itself, without the runtime, to compare with.
        if (args.length > 1 && args[1].equals("media-native")) {
            System.load(args[0] + "/libcodec-native.so");
            final int api = android.os.Build.VERSION.SDK_INT;
            said("the phone's codecs, extractor, muxer and image reader from code of the phone's own", codecs(args[0], api));
            said("60 codecs one after the other, from code of the phone's own", codecChurn(args[0], 60, api));
            System.out.println(failures == 0 ? "ALL CHECKS PASSED" : "SOME CHECKS FAILED");
            System.exit(failures == 0 ? 0 : 1);
        }
        System.load(args[0] + "/libarm32.so");
        // The library exports a thousand names beside its natives: what Java allocates while they are looked up shows
        // whether a class's methods are listed once or again for every name.
        final long allocated = Long.parseLong(android.os.Debug.getRuntimeStat("art.gc.bytes-allocated"));
        System.load(args[0] + "/libjnitest.so");
        final long listing = Long.parseLong(android.os.Debug.getRuntimeStat("art.gc.bytes-allocated")) - allocated;
        if (args.length > 1 && args[1].equals("hud")) {
            int h = hud();
            check("overlay drawn into a pbuffer frame", (h & 1) != 0);
            check("GL state as set before the swap, the overlay drawn in between", (h & 2) != 0);
            check("the same after other calls for that state", (h & 4) != 0);
            check("no GL error from the overlay", (h & 8) != 0);
            System.out.println(failures == 0 ? "ALL CHECKS PASSED" : "SOME CHECKS FAILED");
            System.exit(failures == 0 ? 0 : 1);
        }
        if (args.length > 1 && args[1].equals("textures")) {
            textureChecks();
            System.out.println(failures == 0 ? "ALL CHECKS PASSED" : "SOME CHECKS FAILED");
            System.exit(failures == 0 ? 0 : 1);
        }
        if (args.length > 1 && args[1].equals("media")) {
            final int api = android.os.Build.VERSION.SDK_INT;
            said("the phone's codecs, extractor, muxer and image reader from 32-bit code", codecs(args[0], api));
            said("60 codecs one after the other leave nothing of the runtime's behind", codecChurn(args[0], 60, api));
            System.out.println(failures == 0 ? "ALL CHECKS PASSED" : "SOME CHECKS FAILED");
            System.exit(failures == 0 ? 0 : 1);
        }
        if (args.length > 1 && args[1].equals("vulkan")) {
            vulkanWindow();
            System.out.println(failures == 0 ? "ALL CHECKS PASSED" : "SOME CHECKS FAILED");
            System.exit(failures == 0 ? 0 : 1);
        }
        if (args.length > 1 && args[1].equals("picture")) {
            pictures();
            System.out.println(failures == 0 ? "ALL CHECKS PASSED" : "SOME CHECKS FAILED");
            System.exit(failures == 0 ? 0 : 1);
        }
        check("int arguments", add(2, 3) == 5);
        long want = 1 + (2L << 33) + 3 + (long) 4.5 + (long) 5.25f + (-6L) + (-7) + (-8) + 'A' + 1;
        check("ten mixed arguments", mix(1, 2L << 33, 3, 4.5, 5.25f, -6L, (byte) -7, (short) -8, 'A', true) == want);
        check("double array elements and double result", average(new double[] {1, 2, 3, 4.5}) == 2.625);
        check("strings both ways", "hello phone from arm32".equals(greet("phone")));
        Arm32JniTest t = new Arm32JniTest();
        check("fields and an instance callback", t.instanceSum(2) == 84 && t.base == 41);
        check("callbacks with ..., va_list and jvalue[] arguments", callbacks() == 4);
        check("int array regions and elements", Arrays.equals(reverse(new int[] {1, 2, 3, 4, 5}), new int[] {5, 4, 3, 2, 1}));
        ByteBuffer b = ByteBuffer.allocateDirect(64);
        fill(b, (byte) 0x5a);
        boolean all = true;
        for (int i = 0; i < 64; i++) all &= b.get(i) == 0x5a;
        check("Java direct buffer written by 32-bit code", all);
        ByteBuffer w = wrap();
        check("direct buffer over 32-bit memory", w.capacity() == 16 && w.get(0) == 1 && w.get(15) == 16);
        boolean thrown = false;
        try {
            raise("boom");
        } catch (IllegalStateException e) {
            thrown = "boom".equals(e.getMessage());
        }
        check("exception thrown from 32-bit code", thrown);
        Object o = new Object();
        check("references round trip", echo(o) == o);
        counter = 0;
        threads(4);
        check("four 32-bit threads attach and call Java", counter == 400);
        int g = gl();
        check("EGL and OpenGL ES from 32-bit code (" + g + "/32767)", g == 32767);
        // The fixed-function pipeline of ES 1, which older engines draw with: its own library, functions ES 2/3 do
        // not have, client arrays and fixed-point arguments.
        int g1 = gles1();
        check("OpenGL ES 1 from 32-bit code (" + g1 + "/511)", g1 == 511);
        pixels();
        int rest = androidRest(systemAssets());
        check("assets, configurations, sensors and tracing (" + rest + "/31)", rest == 31);
        int loopers = androidLoopers();
        check("callbacks of loopers and of sensors (" + loopers + "/7)", loopers == 7);
        String wrong = wrongCalls();
        check("a thread that waits for the GPU, a window, the sound system or Java can be stopped " + wrong, wrong.isEmpty());
        int a = audio(20);
        check("OpenSL ES buffer queue callbacks on the audio thread (" + a + ")", a >= 20);
        // A second engine and player after the first were destroyed: interfaces of destroyed
        // objects must not be taken for the new ones.
        a = audio(10);
        check("OpenSL ES again after Destroy (" + a + ")", a >= 10);
        // In the shared storage, where Android's media service reads files of every app.
        String unlike = players("/sdcard/arm32jnitest-" + android.os.Process.myPid() + ".wav");
        check("sound from a file and from buffers through OpenSL ES, with all that a player offers " + unlike, unlike.isEmpty());
        // Twice, as above: the second stream must not get the first one's state.
        a = aaudioPlay(20, false);
        check("AAudio data callbacks on the audio thread (" + a + ")", a >= 20);
        a = aaudioPlay(10, false);
        check("AAudio again after the stream was closed (" + a + ")", a >= 10);
        // Recording, where this process may record.
        a = aaudioPlay(10, true);
        if (a == -2) System.out.println("skip AAudio recording (the device gives this process no recording stream)");
        else check("AAudio recording callbacks (" + a + ")", a >= 10);
        a = aaudioWrite();
        check("AAudio written to without a callback (" + a + "/31)", a == 31);
        // This is the process's main thread (its thread id is the process id), as an app's UI
        // thread is: pthread_getattr_np must describe its own stack, which the garbage collector
        // scans from the stack pointer up to the top it reports.
        int s = stackCheck();
        check("pthread_getattr_np on the main thread gives its own stack (" + s + " KB)", s >= 7 * 1024);
        // Other threads have as much stack as their Java thread: the guest's 4 GB do not hold 8 MB for each of hundreds.
        // How much that is depends on the VM: about 1 MB for the usual size, 4 MB on some newer ones, and about one
        // more than is asked for. A thread made with 3 MB has at least that.
        int[][] sizes = {stackOf(0), stackOf(3 << 20)};
        check("a thread's stack is as large as Java's (" + sizes[0][0] + " KB for " + sizes[0][1] + " KB, and " + sizes[1][0]
                + " KB for " + sizes[1][1] + " KB when 3 MB is asked for)",
                asLarge(sizes[0], 1024, 2048) && asLarge(sizes[1], 3072, 6144) && sizes[1][0] >= 3072);
        // A library loaded later binds nothing of this one's (Android 6's linker keeps
        // System.loadLibrary's libraries out of other libraries' symbol lookups).
        int l = localSymbols(args[0] + "/libplugin.so");
        check("a later library does not bind to this library's symbols (" + l + ")", l == 1);
        // A library that the app copies to a folder of its own under another name, as Qt does with its plugins: Java loads
        // the copy, and to 32-bit code it is the 32-bit library, until it is deleted.
        String folder = args[0] + "/plugins-" + android.os.Process.myPid();
        java.nio.file.Path own = java.nio.file.Paths.get(folder, "libown.so"), link = java.nio.file.Paths.get(folder, "liblink.so");
        java.nio.file.Files.createDirectories(own.getParent());
        java.nio.file.Files.copy(java.nio.file.Paths.get(args[0], "libcopied.so"), own);
        java.nio.file.Files.createSymbolicLink(link, java.nio.file.Paths.get(args[0], "libcopied.so"));
        System.load(own.toString());
        check("a copied library is the 32-bit one to 32-bit code", localSymbols(own.toString()) == 1
                && libraryFile(own.toString(), false) == 1 && !isLink(own.toString()));
        check("so is one behind a link", isLink(link.toString()) && localSymbols(link.toString()) == 1
                && libraryFile(link.toString(), true) == 1);
        check("deleting a copy deletes the copy", libraryFile(own.toString(), true) == 1
                && !java.nio.file.Files.exists(own) && new java.io.File(args[0], "libarm32g-libcopied.so").exists()
                && new java.io.File(args[0], "libcopied.so").exists());
        java.nio.file.Files.delete(own.getParent());
        // A native method that returns with a local frame still pushed: the VM ends the frame
        // with the call, and the next call starts with the same local references as the first.
        int f1 = frameProbe(), f2 = frameProbe(), f3 = frameProbe();
        check("local frames left open end with the native call (" + Integer.toHexString(f1) + " " + Integer.toHexString(f2) + " "
                + Integer.toHexString(f3) + ")", f1 == f2 && f2 == f3);
        check("native methods found by name, overloads included", byName(41) == 42 && over(21) == 42 && over("abc") == 3);
        check("a native exported by its short and its long name is the short one, as ART chooses", Arm32JniTestNewer._both(40) == 45);
        check("a library of many natives lists a class's methods once (" + listing / 1024 + " KB allocated)", listing < 1 << 20);
        check("native methods found by name beside one with a class this Android lacks",
              Arm32JniTestNewer._plain(40) == 43 && Arm32JniTestNewer._over(21) == 63 && Arm32JniTestNewer._over(new int[5]) == 5);
        check("a nine-patch table read by its 64-bit address, as Qt does", Arrays.equals(ninePatch(), new int[] {2, 2, 1, 10, 20, 30, 40, -2}));
        check("a page that a file no longer has raises the app's own SIGBUS handler", readCutFile(args[0]) == 3);
        int wrongPlugins = plugins(args[0] + "/test.dex", false);
        check("methods of classes loaded after others have gone (" + wrongPlugins + " wrong)", wrongPlugins == 0);
        wrongPlugins = plugins(args[0] + "/test.dex", true);
        check("the same for methods that reflection gives (" + wrongPlugins + " wrong)", wrongPlugins == 0);
        prepareSignal();
        final int myTid = android.os.Process.myTid();
        final int[] result = new int[1];
        Thread sender = new Thread(() -> result[0] = signalPrepared(myTid));
        sender.start();
        try {
            sender.join();
        } catch (InterruptedException e) {
            result[0] = -100;
        }
        check("signal and restart for a thread waiting in Java (" + result[0] + ")", result[0] == 1);
        int stopped = askedAndStopped(200);
        check("a thread that asks the VM about itself on the spot is stopped and goes on (" + stopped + "/200)", stopped == 200);
        // Java threads that call native code once and end, as audio, video and pool threads do over
        // an app's session: each gets a guest thread, which must end with it. Left behind, each would
        // keep one of the runtime's 256 processor slots and an 8 MB guest stack for good.
        int churned = 0;
        for (int i = 0; i < 300; i++) {
            final int v = i;
            final int[] out = new int[1];
            Thread th = new Thread(() -> out[0] = add(v, 1));
            th.start();
            try {
                th.join();
            } catch (InterruptedException e) {
                break;
            }
            if (out[0] == v + 1) churned++;
        }
        check("300 short-lived Java threads call native code (" + churned + ")", churned == 300);
        // Each thread hands a native method a direct buffer of its own, as Unity's web requests
        // do: nothing of it may stay in the guest heap.
        int heapBefore = heapInUse();
        for (int i = 0; i < 32; i++) {
            Thread th = new Thread(() -> fill(ByteBuffer.allocateDirect(256 << 10), (byte) 1));
            th.start();
            try {
                th.join();
            } catch (InterruptedException e) {
                break;
            }
        }
        int grown = heapInUse() - heapBefore;
        check("32 threads with a direct buffer each leave nothing behind (" + (grown >> 10) + " KB)", grown < (2 << 20));
        check("a direct buffer's memory through an address kept from an earlier call", keptBuffers());
        boolean fits = false;
        try {
            fits = moreThanFits(args[0]);
        } catch (Exception e) {
            System.out.println("     " + e);
        }
        check("6 GB of direct buffers, one after the other, and those in use keep their addresses", fits);
        // A float view of a direct buffer: its capacity counts floats, of four bytes each.
        FloatBuffer fb = ByteBuffer.allocateDirect(64).order(ByteOrder.nativeOrder()).asFloatBuffer();
        fillFloats(fb, 2.5f);
        boolean floats = fb.capacity() == 16;
        for (int i = 0; i < 16; i++) floats &= fb.get(i) == 2.5f;
        check("direct float buffer written whole", floats);
        // By the other way to its memory, which gives the place of the buffer's position.
        fb.put(3, 7.5f);
        fb.position(3);
        float was = swapAtPosition(fb, 9.5f);
        check("direct buffer found by NIOAccess", was == 7.5f && fb.get(3) == 9.5f && fb.get(2) == 2.5f && Float.isNaN(swapAtPosition(FloatBuffer.allocate(4), 1)));
        System.out.println(failures == 0 ? "ALL CHECKS PASSED" : "SOME CHECKS FAILED");
        System.exit(failures == 0 ? 0 : 1);
    }
}
