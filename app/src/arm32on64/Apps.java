package arm32on64;

import android.content.Context;
import android.content.pm.ApplicationInfo;
import android.content.pm.PackageInfo;
import android.content.pm.PackageManager;
import android.content.pm.Signature;
import android.graphics.drawable.Drawable;
import android.os.Bundle;

import java.io.ByteArrayInputStream;
import java.security.PublicKey;
import java.security.cert.CertificateFactory;
import java.util.ArrayList;
import java.util.Arrays;
import java.util.Collections;
import java.util.Comparator;
import java.util.List;

/**
 * The packed apps on this phone, found as the command finds them on a device: by the meta-data packing puts in each
 * (arm32on64.version, with the version that packed it). Android shows this app every app with a screen to start, which a
 * packed app has, and those it installed itself.
 */
final class Apps {
    /** The meta-data that marks a packed app (apk.MarkerKey). */
    static final String MARKER = "arm32on64.version";
    /** What follows the package in the name of the provider that lets in the holder of the app's key (bootstrap.OwnerSuffix). */
    static final String OWNER = ".arm32on64.owner";

    private Apps() {
    }

    /** One packed app. */
    static final class App {
        String pkg = "", label = "", version = "", packedBy = "";
        Drawable icon;
        /** It runs its own 32-bit code here; it has the provider for its key's holder; a key of this app signed it. */
        boolean native32, owner, ours;
        /** The key of this app's that signed it, or null; whether that is the one in use for new apps. */
        java.io.File key;
        boolean current;
    }

    /** The packed apps, by their names; ours says which this phone's key signed, with its public key (null for none yet). */
    static List<App> list(Context c) {
        java.io.File now = Key.file(c);
        PackageManager pm = c.getPackageManager();
        List<App> out = new ArrayList<App>();
        for (ApplicationInfo ai : pm.getInstalledApplications(PackageManager.GET_META_DATA)) {
            Bundle meta = ai.metaData;
            if (meta == null || meta.get(MARKER) == null) {
                continue;
            }
            App a = new App();
            a.pkg = ai.packageName;
            a.label = String.valueOf(ai.loadLabel(pm));
            a.icon = ai.loadIcon(pm);
            a.packedBy = String.valueOf(meta.get(MARKER));
            try {
                PackageInfo pi = pm.getPackageInfo(ai.packageName, 0);
                a.version = pi.versionName == null ? "" : pi.versionName;
            } catch (PackageManager.NameNotFoundException e) {
                continue;
            }
            // A phone that runs 32-bit ARM code itself runs the app's own, as packing asks it to (use32bitAbi).
            a.native32 = Phone.runs32();
            a.owner = Reach.has(c, ai.packageName);
            a.key = Key.forApp(c, ai.packageName);
            a.ours = a.key != null;
            a.current = a.ours && a.key.equals(now);
            out.add(a);
        }
        sort(out);
        return out;
    }

    /** Apps by their names. Of the raw type: d8 34 trips over the bridge method javac writes for a typed one. */
    @SuppressWarnings("rawtypes")
    private static final class ByName implements Comparator {
        @Override
        public int compare(Object a, Object b) {
            return ((App) a).label.compareToIgnoreCase(((App) b).label);
        }
    }

    @SuppressWarnings("unchecked")
    private static void sort(List<App> apps) {
        Collections.sort(apps, new ByName());
    }

    /** Whether the app is signed, now, with a certificate of this public key: one this phone's key made for it. */
    static boolean signedWith(Context c, String pkg, PublicKey key) {
        if (key == null) {
            return false;
        }
        try {
            PackageInfo pi = c.getPackageManager().getPackageInfo(pkg, PackageManager.GET_SIGNING_CERTIFICATES);
            if (pi.signingInfo == null) {
                return false;
            }
            Signature[] signers = pi.signingInfo.getApkContentsSigners();
            CertificateFactory x509 = CertificateFactory.getInstance("X.509");
            for (Signature s : signers) {
                PublicKey k = x509.generateCertificate(new ByteArrayInputStream(s.toByteArray())).getPublicKey();
                if (Arrays.equals(k.getEncoded(), key.getEncoded())) {
                    return true;
                }
            }
        } catch (Exception e) {
            return false;
        }
        return false;
    }
}
