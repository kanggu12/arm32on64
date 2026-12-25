package android.system;

/** Android's class of this name, as far as AppData and Libraries use it. */
public class StructStat {
    public final int st_mode;
    public final long st_size;

    StructStat(int mode, long size) {
        st_mode = mode;
        st_size = size;
    }
}
