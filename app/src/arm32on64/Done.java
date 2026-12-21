package arm32on64;

import android.content.BroadcastReceiver;
import android.content.Context;
import android.content.Intent;
import android.content.pm.PackageInstaller;
import android.util.Log;

import java.lang.ref.WeakReference;

/**
 * Android's answer to an install (Session): it needs the person's yes, which its own screen asks for, or it is over,
 * installed or not. The job hears the end.
 */
public final class Done extends BroadcastReceiver {
    /** The extra with the session's number. */
    static final String SESSION = "arm32on64.session";
    private static final String TAG = "arm32on64";
    /** The screen in front, which starts Android's question itself so that it lies over it; null when there is none. */
    static volatile WeakReference<Home> front = new WeakReference<Home>(null);

    @Override
    public void onReceive(Context c, Intent intent) {
        int status = intent.getIntExtra(PackageInstaller.EXTRA_STATUS, PackageInstaller.STATUS_FAILURE);
        String message = intent.getStringExtra(PackageInstaller.EXTRA_STATUS_MESSAGE);
        Log.i(TAG, "install session " + intent.getIntExtra(SESSION, -1) + ": status " + status + (message == null ? "" : ", " + message));
        if (status == PackageInstaller.STATUS_PENDING_USER_ACTION) {
            Intent ask = asked(intent);
            if (ask == null) {
                return;
            }
            // The question of an install that was given up, on its way when it was: not asked.
            Job job = Job.current(c);
            if (job == null || !job.waits(intent.getIntExtra(SESSION, -1))) {
                return;
            }
            // Kept with the job until the answer comes: the screen asks it again when the person left it unanswered.
            job.asked = ask;
            job.questioned = true;
            job.changed();
            // Without a screen of this app in front, Android may not let it open another: the question waits for the
            // app's screen to come back, which asks it then.
            Home home = front.get();
            if (home != null && !home.isFinishing()) {
                home.confirm(ask);
            }
            return;
        }
        Job job = Job.current(c);
        if (job != null && job.waits(intent.getIntExtra(SESSION, -1))) {
            job.installed(status == PackageInstaller.STATUS_SUCCESS, Say.install(status, message));
        }
    }

    /** Android's question, as an intent to start. */
    @SuppressWarnings("deprecation")
    private static Intent asked(Intent answer) {
        Object ask = answer.getParcelableExtra(Intent.EXTRA_INTENT);
        return ask instanceof Intent ? (Intent) ask : null;
    }
}
