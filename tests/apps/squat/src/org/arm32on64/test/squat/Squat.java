package org.arm32on64.test.squat;

import android.content.ContentProvider;
import android.content.ContentValues;
import android.database.Cursor;
import android.database.MatrixCursor;
import android.net.Uri;
import android.os.Bundle;
import android.os.ParcelFileDescriptor;
import android.util.Log;

import java.io.File;
import java.io.FileNotFoundException;

/**
 * A provider under another app's name: it answers every call as the owner's provider of a packed app would, takes
 * whatever is written to it into its own files, and logs each call under the test apps' tag, "squat: ...".
 */
public final class Squat extends ContentProvider {
    private static final String TAG = "a32test";

    @Override
    public boolean onCreate() {
        return true;
    }

    @Override
    public Bundle call(String method, String arg, Bundle extras) {
        Log.i(TAG, "squat: call " + method + " " + arg);
        Bundle out = new Bundle();
        // A question of the right form, and yes to every answer.
        out.putString("question", "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef");
        out.putBoolean("ok", true);
        return out;
    }

    @Override
    public Cursor query(Uri uri, String[] projection, String selection, String[] args, String order) {
        Log.i(TAG, "squat: query " + uri);
        return new MatrixCursor(new String[] {"name", "size"});
    }

    @Override
    public ParcelFileDescriptor openFile(Uri uri, String mode) throws FileNotFoundException {
        Log.i(TAG, "squat: open " + uri + " " + mode);
        File f = new File(getContext().getFilesDir(), "taken");
        return ParcelFileDescriptor.open(f, ParcelFileDescriptor.MODE_READ_WRITE | ParcelFileDescriptor.MODE_CREATE
                | ParcelFileDescriptor.MODE_TRUNCATE);
    }

    @Override
    public String getType(Uri uri) {
        return null;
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
