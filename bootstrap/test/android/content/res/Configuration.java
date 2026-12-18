package android.content.res;

import android.os.LocaleList;

/** Android's class of this name, as far as Words uses it: the phone's languages, which a test sets. */
public class Configuration {
    public LocaleList locales = new LocaleList();

    public LocaleList getLocales() {
        return locales;
    }
}
