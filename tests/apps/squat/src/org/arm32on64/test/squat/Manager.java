package org.arm32on64.test.squat;

import android.app.Activity;
import android.content.Intent;
import android.net.Uri;
import android.os.Bundle;
import android.util.Log;
import android.widget.TextView;

/**
 * A screen that hands a document over as a file manager does: from its own task, without asking for a new one, which a
 * shell's `am start` always does. Its extras name the document (doc) and the app it goes to (to, a component):
 * am start -n org.arm32on64.test.squat/.Manager -e doc content://... -e to PACKAGE/CLASS
 */
public final class Manager extends Activity {
    @Override
    protected void onCreate(Bundle state) {
        super.onCreate(state);
        // Something to see, so a test knows the screen when it is in front.
        TextView t = new TextView(this);
        t.setText("Squat's files");
        setContentView(t);
        // Shown anew by Android, it hands nothing over again.
        if (state == null) {
            open(getIntent());
        }
    }

    @Override
    protected void onNewIntent(Intent i) {
        super.onNewIntent(i);
        open(i);
    }

    /** Hands the document named over, with leave to read it. */
    private void open(Intent i) {
        String doc = i.getStringExtra("doc"), to = i.getStringExtra("to");
        if (doc == null || to == null) {
            return;
        }
        Intent view = new Intent(Intent.ACTION_VIEW).setDataAndType(Uri.parse(doc), "application/vnd.android.package-archive")
                .setComponent(android.content.ComponentName.unflattenFromString(to))
                .addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION);
        try {
            startActivity(view);
        } catch (RuntimeException e) {
            Log.i("a32test", "manager: " + e);
        }
    }
}
