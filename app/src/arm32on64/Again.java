package arm32on64;

import android.app.Activity;
import android.content.Context;
import android.content.Intent;
import android.os.Bundle;
import android.os.Process;

/**
 * Starts arm32on64 again, in a new process: Android opens other apps' folders of expansion files to an app that may
 * install apps only from its first start after it was allowed. It runs in a process of its own (":again"), ends the
 * app's, opens the first screen anew, and ends its own; the job, kept in the cache, goes on there.
 */
public final class Again extends Activity {
    /** The extra with the process to end. */
    private static final String PID = "arm32on64.pid";

    /** Has the app started again, from the screen in front. */
    static void restart(Context c) {
        c.startActivity(new Intent(c, Again.class).putExtra(PID, Process.myPid()));
    }

    @Override
    protected void onCreate(Bundle state) {
        super.onCreate(state);
        int pid = getIntent().getIntExtra(PID, -1);
        // The app's own process, never this one.
        if (pid > 0 && pid != Process.myPid()) {
            Process.killProcess(pid);
        }
        // From a screen in front, which Android lets start another.
        startActivity(new Intent(this, Home.class).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK | Intent.FLAG_ACTIVITY_CLEAR_TASK));
        finish();
        // This process has done its part.
        Runtime.getRuntime().exit(0);
    }
}
