package android.system;

/** Android's class of this name, as far as AppData uses it. */
public class StructStat {
    public final int st_mode;

    StructStat(int mode) {
        st_mode = mode;
    }
}
