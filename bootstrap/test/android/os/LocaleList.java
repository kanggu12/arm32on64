package android.os;

import java.util.Locale;

/** Android's class of this name, as far as Words uses it: the phone's languages, the first first. */
public class LocaleList {
    private final Locale[] list;

    public LocaleList(Locale... list) {
        this.list = list;
    }

    public Locale get(int i) {
        return i < list.length ? list[i] : null;
    }
}
