package android.os;

import java.util.HashMap;
import java.util.Map;

/** Android's class of this name, as far as AppData uses it. */
public class Bundle {
    private final Map<String, Object> values = new HashMap<String, Object>();

    public void putString(String key, String value) {
        values.put(key, value);
    }

    public void putLong(String key, long value) {
        values.put(key, value);
    }

    public String getString(String key) {
        return (String) values.get(key);
    }

    public long getLong(String key, long otherwise) {
        return values.containsKey(key) ? (Long) values.get(key) : otherwise;
    }
}
