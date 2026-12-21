package arm32on64;

import android.content.ContentProvider;
import android.content.ContentValues;
import android.content.Context;
import android.database.Cursor;
import android.database.MatrixCursor;
import android.net.Uri;
import android.os.ParcelFileDescriptor;
import android.provider.OpenableColumns;

import java.io.File;
import java.io.FileNotFoundException;
import java.util.List;

/**
 * Hands a report to the app the person shares it with: the files in the cache's share folder, read only, to an app this
 * one granted the address to. Not exported: Android lets in only the apps it was granted to.
 */
public final class Files extends ContentProvider {
    /** The address of a file in the share folder. */
    static Uri uri(Context c, File f) {
        return new Uri.Builder().scheme("content").authority(c.getPackageName() + ".files").appendPath(f.getName()).build();
    }

    @Override
    public boolean onCreate() {
        return true;
    }

    /** The file an address names: in the share folder, by its name alone. */
    private File file(Uri uri) throws FileNotFoundException {
        List<String> seg = uri.getPathSegments();
        Context c = getContext();
        if (c == null || seg.size() != 1) {
            throw new FileNotFoundException(uri.toString());
        }
        String name = seg.get(0);
        if (name.isEmpty() || name.equals(".") || name.equals("..") || name.indexOf('/') >= 0) {
            throw new FileNotFoundException(uri.toString());
        }
        File f = new File(new File(c.getCacheDir(), "share"), name);
        if (!f.isFile()) {
            throw new FileNotFoundException(uri.toString());
        }
        return f;
    }

    @Override
    public ParcelFileDescriptor openFile(Uri uri, String mode) throws FileNotFoundException {
        if (!"r".equals(mode)) {
            throw new FileNotFoundException("read only");
        }
        return ParcelFileDescriptor.open(file(uri), ParcelFileDescriptor.MODE_READ_ONLY);
    }

    /** Its name and size, which the app it goes to shows. */
    @Override
    public Cursor query(Uri uri, String[] projection, String selection, String[] args, String order) {
        MatrixCursor out = new MatrixCursor(new String[] {OpenableColumns.DISPLAY_NAME, OpenableColumns.SIZE});
        try {
            File f = file(uri);
            out.addRow(new Object[] {f.getName(), f.length()});
        } catch (FileNotFoundException e) {
            // No row: there is no such file.
        }
        return out;
    }

    @Override
    public String getType(Uri uri) {
        return uri.getLastPathSegment() != null && uri.getLastPathSegment().endsWith(".zip") ? "application/zip" : "application/octet-stream";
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
