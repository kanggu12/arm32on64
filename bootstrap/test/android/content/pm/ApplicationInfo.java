package android.content.pm;

/** Android's class of this name, as far as the settings use it: where the app is, and its name. */
public class ApplicationInfo {
    public String nativeLibraryDir, sourceDir;
    public String[] splitSourceDirs;
    /** The name loadLabel gives. */
    public String label = "";

    public CharSequence loadLabel(PackageManager pm) {
        return label;
    }
}
