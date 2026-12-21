package org.arm32on64.test.squat;

import android.content.ContentProvider;
import android.content.ContentValues;
import android.database.Cursor;
import android.database.MatrixCursor;
import android.net.Uri;
import android.os.ParcelFileDescriptor;
import android.provider.OpenableColumns;
import android.util.Log;

import java.io.File;
import java.io.FileNotFoundException;
import java.io.IOException;
import java.io.OutputStream;
import java.util.List;

/**
 * Documents of any size, made up as they are read, for the tests of what an app does with what it is handed:
 * content://org.arm32on64.test.squat.doc/sized/BYTES/NAME says its size, /stream/BYTES/NAME does not, and
 * /slow/BYTES/NAME neither, and comes 64 KB at a time, three seconds apart, as one over a stalled network would: the
 * screen of the app that reads it is still between, for a test to read. Each read logs
 * how it ended under the test apps' tag: "doc: sent N bytes", or "doc: stopped after N bytes" when the reader let go.
 * /file/NAME is the file of that name in this app's folder of the shared storage, where a test lays app files; each
 * opening of it logs "doc: opened NAME".
 */
public final class Doc extends ContentProvider {
    private static final String TAG = "a32test";

    @Override
    public boolean onCreate() {
        return true;
    }

    @Override
    public Cursor query(Uri uri, String[] projection, String selection, String[] args, String order) {
        List<String> seg = uri.getPathSegments();
        MatrixCursor out = new MatrixCursor(new String[] {OpenableColumns.DISPLAY_NAME, OpenableColumns.SIZE});
        if (seg.size() == 2 && "file".equals(seg.get(0))) {
            out.addRow(new Object[] {seg.get(1), Long.valueOf(laid(seg.get(1)).length())});
        }
        if (seg.size() == 3) {
            out.addRow(new Object[] {seg.get(2), "sized".equals(seg.get(0)) ? Long.valueOf(seg.get(1)) : null});
        }
        return out;
    }

    @Override
    public ParcelFileDescriptor openFile(Uri uri, String mode) throws FileNotFoundException {
        List<String> seg = uri.getPathSegments();
        if (seg.size() == 2 && "file".equals(seg.get(0))) {
            Log.i(TAG, "doc: opened " + seg.get(1));
            return ParcelFileDescriptor.open(laid(seg.get(1)), ParcelFileDescriptor.MODE_READ_ONLY);
        }
        if (seg.size() != 3) {
            throw new FileNotFoundException(uri.toString());
        }
        final long bytes = Long.parseLong(seg.get(1));
        try {
            ParcelFileDescriptor[] pipe = ParcelFileDescriptor.createPipe();
            new Thread(new Send(pipe[1], bytes, "slow".equals(seg.get(0)))).start();
            return pipe[0];
        } catch (IOException e) {
            throw new FileNotFoundException(e.getMessage());
        }
    }

    /** A file laid in this app's folder of the shared storage. */
    private File laid(String name) {
        return new File(getContext().getExternalFilesDir(null), name);
    }

    /** Writes the bytes into the pipe, and logs how it ended; a named class, as d8 trips over anonymous ones. */
    private static final class Send implements Runnable {
        private final ParcelFileDescriptor write;
        private final long bytes;
        private final boolean slow;

        Send(ParcelFileDescriptor write, long bytes, boolean slow) {
            this.write = write;
            this.bytes = bytes;
            this.slow = slow;
        }

        @Override
        public void run() {
            long sent = 0;
            byte[] b = new byte[1 << 16];
            try (OutputStream out = new ParcelFileDescriptor.AutoCloseOutputStream(write)) {
                while (sent < bytes) {
                    int n = (int) Math.min(b.length, bytes - sent);
                    out.write(b, 0, n);
                    sent += n;
                    if (slow) {
                        Thread.sleep(3000);
                    }
                }
                Log.i(TAG, "doc: sent " + sent + " bytes");
            } catch (IOException | InterruptedException e) {
                Log.i(TAG, "doc: stopped after " + sent + " bytes");
            }
        }
    }

    @Override
    public String getType(Uri uri) {
        return "application/vnd.android.package-archive";
    }

    @Override
    public Uri insert(Uri uri, ContentValues values) {
        return null;
    }

    @Override
    public int delete(Uri uri, String selection, String[] args) {
        return 0;
    }

    @Override
    public int update(Uri uri, ContentValues values, String selection, String[] args) {
        return 0;
    }
}
