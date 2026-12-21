package arm32on64;

import android.content.Context;
import android.net.Uri;
import android.os.ParcelFileDescriptor;
import android.provider.DocumentsContract;

/**
 * The document a person picked for the app to write a file into. Android's picker makes it, empty, before the app writes
 * a byte: when the file does not come about, the empty one would pass for it, a key's above all. The person may also
 * have picked a file that was there, to write over: that one stays as long as nothing of it was written over.
 */
final class Picked implements Runnable {
    private final Context app;
    private final Uri doc;

    private Picked(Context c, Uri doc) {
        app = c.getApplicationContext();
        this.doc = doc;
    }

    /** Removes a document that nothing will be written into, if it is empty; off the screen's thread. */
    static void unused(Context c, Uri doc) {
        new Thread(new Picked(c, doc), "arm32on64 picked").start();
    }

    @Override
    public void run() {
        gone(app, doc, false);
    }

    /** Removes the document of a file that did not come about: one it was begun in, or an empty one. */
    static void gone(Context c, Uri doc, boolean begun) {
        try {
            if (begun || empty(c, doc)) {
                DocumentsContract.deleteDocument(c.getContentResolver(), doc);
            }
        } catch (Exception e) {
            // A provider that cannot say or remove it keeps it.
        }
    }

    /** Whether a document has no bytes; one that cannot say how many counts as having some. */
    private static boolean empty(Context c, Uri doc) throws java.io.IOException {
        ParcelFileDescriptor fd = c.getContentResolver().openFileDescriptor(doc, "r");
        if (fd == null) {
            return false;
        }
        try {
            return fd.getStatSize() == 0;
        } finally {
            fd.close();
        }
    }
}
