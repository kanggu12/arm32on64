package arm32on64;

import android.annotation.TargetApi;
import android.app.PendingIntent;
import android.content.ContentProvider;
import android.content.ContentValues;
import android.content.Context;
import android.content.Intent;
import android.content.pm.PackageInfo;
import android.content.pm.PackageManager;
import android.content.pm.Signature;
import android.database.Cursor;
import android.database.MatrixCursor;
import android.net.Uri;
import android.os.Binder;
import android.os.Build;
import android.os.Bundle;
import android.os.ParcelFileDescriptor;
import android.os.SystemClock;
import android.util.Log;

import java.io.ByteArrayInputStream;
import java.io.File;
import java.io.FileNotFoundException;
import java.security.PublicKey;
import java.security.cert.CertificateFactory;
import java.util.ArrayList;
import java.util.List;

/**
 * The packed app's door for whoever holds the key it is signed with: arm32on64's app on the phone, which packs and signs
 * apps there. Any app may knock, as the provider is exported without a permission (an app cannot hold DUMP, which the
 * bootstrap's own provider asks for), and is let in only once it has shown the key (Proof):
 *
 *   call  ask                          a question for this caller, "question" in the result
 *   call  answer   signature:bytes     the question signed with the key; refused when it is not
 *   call  panel                        the settings panel, as a PendingIntent of the app's own under "panel"
 *   query content://PACKAGE.arm32on64.owner/report            lists the reports, as the bootstrap's provider does
 *   read  content://PACKAGE.arm32on64.owner/report/NAME       reads one
 *   call  obb      NAME                what the app has of an expansion file, and the room there is
 *   write content://PACKAGE.arm32on64.owner/obb/NAME.part     a copy of one, beside the file the app has
 *   call  obb-done NAME  size, sha256  puts the copy in that file's place, once it is whole
 *
 * The expansion files go as the bootstrap's provider takes them from adb, through the same code: the app writes them in
 * its own folder, which Android may keep from the app that installed it. Nothing else is here: the app's data and its
 * settings stay with the bootstrap's provider.
 * Whatever goes wrong is the caller's to hear; the app goes on.
 */
@SuppressWarnings("deprecation")
public final class Owner extends ContentProvider {
    /** The log tag, the same as the runtime's reports go by. */
    private static final String TAG = "arm32on64";
    /** The questions and answers of this process: a new process asks again. */
    private static final Proof PROOF = new Proof();

    @Override
    public boolean onCreate() {
        // Nothing to set up: everything is read when it is asked for.
        return true;
    }

    /** The question, the answer, and the panel for a caller that has answered. */
    @Override
    public Bundle call(String method, String arg, Bundle extras) {
        int uid = Binder.getCallingUid();
        long now = SystemClock.elapsedRealtime();
        Context context = getContext();
        if ("ask".equals(method)) {
            Bundle out = new Bundle();
            out.putString("question", PROOF.ask(uid, now));
            return out;
        }
        if ("answer".equals(method)) {
            byte[] signature = extras == null ? null : extras.getByteArray("signature");
            if (context == null || !PROOF.answer(uid, signature, context.getPackageName(), keys(context), now)) {
                Log.w(TAG, "uid " + uid + " did not show the key " + (context == null ? "" : context.getPackageName()) + " is signed with");
                throw new SecurityException("not signed with the key this app is signed with");
            }
            Bundle out = new Bundle();
            out.putBoolean("ok", true);
            return out;
        }
        if ("panel".equals(method)) {
            ownerOnly(uid, now);
            Bundle out = new Bundle();
            out.putParcelable("panel", panel(context));
            return out;
        }
        if ("obb".equals(method) || "obb-done".equals(method)) {
            ownerOnly(uid, now);
            String name = arg == null ? "" : Uri.decode(arg);
            if (context == null || !Bootstrap.isObbName(name)) {
                throw new IllegalArgumentException(name + " is not a name of an expansion file");
            }
            try {
                return "obb".equals(method) ? Bootstrap.findObb(context, name) : Bootstrap.placeObb(context, name, extras);
            } catch (java.io.IOException e) {
                // The caller is told, in the words the computer hears too; the app goes on.
                throw new IllegalStateException(e.getMessage());
            }
        }
        throw new IllegalArgumentException("no method " + method);
    }

    /** Lists the report folder's files, name and size, for a caller that has answered. */
    @Override
    public Cursor query(Uri uri, String[] projection, String selection, String[] args, String order) {
        ownerOnly(Binder.getCallingUid(), SystemClock.elapsedRealtime());
        MatrixCursor out = new MatrixCursor(new String[] {"name", "size"});
        List<String> seg = uri.getPathSegments();
        try {
            if (seg.size() == 1 && "report".equals(seg.get(0))) {
                Bootstrap.list(Bootstrap.reportFolder(getContext()), "", out);
            }
        } catch (Throwable t) {
            Log.w(TAG, "listing reports", t);
        }
        return out;
    }

    /**
     * Opens a report to read, or a copy of an expansion file to write beside the file of its name, for a caller that has
     * answered. Nothing else is written here, and an expansion file only under its own name and PART, which obb-done
     * puts in place once its bytes are those that were sent.
     */
    @Override
    public ParcelFileDescriptor openFile(Uri uri, String mode) throws FileNotFoundException {
        ownerOnly(Binder.getCallingUid(), SystemClock.elapsedRealtime());
        List<String> seg = uri.getPathSegments();
        Context context = getContext();
        if ("r".equals(mode) && !seg.isEmpty() && "report".equals(seg.get(0))) {
            File f = Bootstrap.under(Bootstrap.reportFolder(context), seg);
            if (f != null && f.isFile()) {
                return ParcelFileDescriptor.open(f, ParcelFileDescriptor.MODE_READ_ONLY);
            }
        }
        if (context != null && mode.startsWith("w") && seg.size() == 2 && "obb".equals(seg.get(0)) && seg.get(1).endsWith(Bootstrap.PART)
                && Bootstrap.isObbName(Bootstrap.withoutPart(seg.get(1)))) {
            File f;
            try {
                f = new File(Bootstrap.obbFolder(context), seg.get(1));
            } catch (java.io.IOException e) {
                throw new FileNotFoundException(e.getMessage());
            }
            Log.i(TAG, "writing " + f);
            // Always from the start: a copy written again must not keep an old tail.
            return ParcelFileDescriptor.open(f, ParcelFileDescriptor.MODE_WRITE_ONLY | ParcelFileDescriptor.MODE_CREATE
                    | ParcelFileDescriptor.MODE_TRUNCATE);
        }
        throw new FileNotFoundException(uri.toString());
    }

    /** Turns away a caller that has not shown the key lately, before anything is read. */
    private static void ownerOnly(int uid, long now) {
        if (!PROOF.trusted(uid, now)) {
            throw new SecurityException("uid " + uid + " has not shown the key this app is signed with: call ask, then answer");
        }
    }

    /** The settings panel, to be started by the caller as if the app started it: Android lets only the app open it. */
    private static PendingIntent panel(Context context) {
        Intent open = new Intent().setClassName(context, "arm32on64.Panel").addFlags(Intent.FLAG_ACTIVITY_NEW_TASK);
        // Unchangeable by whoever holds it: it opens the panel and nothing else.
        return PendingIntent.getActivity(context, 0, open, PendingIntent.FLAG_IMMUTABLE | PendingIntent.FLAG_UPDATE_CURRENT);
    }

    /** The public keys of the certificates the app is signed with now, not those of keys it rotated away from. */
    private static List<PublicKey> keys(Context context) {
        List<PublicKey> out = new ArrayList<PublicKey>();
        try {
            Signature[] signers = Build.VERSION.SDK_INT >= 28 ? Api28.signers(context) : context.getPackageManager()
                    .getPackageInfo(context.getPackageName(), PackageManager.GET_SIGNATURES).signatures;
            CertificateFactory x509 = CertificateFactory.getInstance("X.509");
            for (Signature s : signers == null ? new Signature[0] : signers) {
                out.add(x509.generateCertificate(new ByteArrayInputStream(s.toByteArray())).getPublicKey());
            }
        } catch (Exception e) {
            // No keys: no answer is right.
            Log.w(TAG, "the app's own certificates", e);
        }
        return out;
    }

    // The rest of a provider: no types, nothing to write. Android asks getType of any app, before anyone is let in.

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

    /** The calls of Android 9 and later, in a class of their own that an older phone never loads. */
    @TargetApi(28)
    private static final class Api28 {
        /** The signers of the app's files now, which Android checks an update against. */
        static Signature[] signers(Context context) throws PackageManager.NameNotFoundException {
            PackageInfo p = context.getPackageManager().getPackageInfo(context.getPackageName(), PackageManager.GET_SIGNING_CERTIFICATES);
            return p.signingInfo == null ? null : p.signingInfo.getApkContentsSigners();
        }
    }
}
