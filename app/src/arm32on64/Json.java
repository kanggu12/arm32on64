package arm32on64;

import java.util.ArrayList;
import java.util.LinkedHashMap;
import java.util.List;
import java.util.Map;

/**
 * Reads the JSON that the command prints (--json, --steps): objects as maps in their order, arrays as lists, strings,
 * numbers as Double, true, false and null. Android has a reader of its own, which a test on a computer has not; this
 * one is small and reads what the command writes, which is JSON as Go's encoder writes it.
 */
final class Json {
    private final String s;
    private int at;

    private Json(String s) {
        this.s = s;
    }

    /** The value in the text, which must hold that one value and nothing else but spaces. */
    static Object parse(String text) {
        Json j = new Json(text);
        Object v = j.value();
        j.space();
        if (j.at != text.length()) {
            throw j.wrong("text after the value");
        }
        return v;
    }

    /** The value as an object, or an empty one when it is something else. */
    @SuppressWarnings("unchecked")
    static Map<String, Object> object(Object v) {
        return v instanceof Map ? (Map<String, Object>) v : new LinkedHashMap<String, Object>();
    }

    /** A field of an object as text, or "" when there is none or it is no text. */
    static String text(Map<String, Object> o, String key) {
        Object v = o.get(key);
        return v instanceof String ? (String) v : "";
    }

    /** A field as a whole number, or 0. */
    static long number(Map<String, Object> o, String key) {
        Object v = o.get(key);
        return v instanceof Double ? (long) (double) (Double) v : 0;
    }

    /** A field as true or false, false when it is not there. */
    static boolean flag(Map<String, Object> o, String key) {
        return Boolean.TRUE.equals(o.get(key));
    }

    /** A field as a list of texts, those of its items that are text. */
    static List<String> texts(Map<String, Object> o, String key) {
        List<String> out = new ArrayList<String>();
        Object v = o.get(key);
        if (v instanceof List) {
            for (Object x : (List<?>) v) {
                if (x instanceof String) {
                    out.add((String) x);
                }
            }
        }
        return out;
    }

    /** Writes a value as JSON: maps, lists, text, numbers, true, false and null, as parse reads them. */
    static String write(Object v) {
        StringBuilder out = new StringBuilder();
        write(v, out);
        return out.toString();
    }

    private static void write(Object v, StringBuilder out) {
        if (v == null) {
            out.append("null");
        } else if (v instanceof String) {
            quote((String) v, out);
        } else if (v instanceof Double) {
            double d = (Double) v;
            // Whole numbers as such: the sizes and counts the command gives.
            if (d == Math.rint(d) && Math.abs(d) < 1e15) {
                out.append((long) d);
            } else {
                out.append(d);
            }
        } else if (v instanceof Boolean || v instanceof Number) {
            out.append(v);
        } else if (v instanceof Map) {
            out.append('{');
            boolean first = true;
            for (Map.Entry<?, ?> e : ((Map<?, ?>) v).entrySet()) {
                if (!first) {
                    out.append(',');
                }
                first = false;
                quote(String.valueOf(e.getKey()), out);
                out.append(':');
                write(e.getValue(), out);
            }
            out.append('}');
        } else if (v instanceof List) {
            out.append('[');
            boolean first = true;
            for (Object x : (List<?>) v) {
                if (!first) {
                    out.append(',');
                }
                first = false;
                write(x, out);
            }
            out.append(']');
        } else {
            quote(v.toString(), out);
        }
    }

    /** Text as a JSON string, with what JSON has to escape escaped. */
    private static void quote(String s, StringBuilder out) {
        out.append('"');
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            if (c == '"' || c == '\\') {
                out.append('\\').append(c);
            } else if (c < 0x20) {
                out.append(String.format("\\u%04x", (int) c));
            } else {
                out.append(c);
            }
        }
        out.append('"');
    }

    private IllegalArgumentException wrong(String what) {
        return new IllegalArgumentException("not JSON: " + what + " at " + at);
    }

    private void space() {
        while (at < s.length() && " \t\r\n".indexOf(s.charAt(at)) >= 0) {
            at++;
        }
    }

    private Object value() {
        space();
        if (at >= s.length()) {
            throw wrong("no value");
        }
        char c = s.charAt(at);
        switch (c) {
            case '{':
                return object();
            case '[':
                return array();
            case '"':
                return string();
            case 't':
                return word("true", Boolean.TRUE);
            case 'f':
                return word("false", Boolean.FALSE);
            case 'n':
                return word("null", null);
            default:
                return number();
        }
    }

    private Object word(String w, Object v) {
        if (!s.startsWith(w, at)) {
            throw wrong("a word that is not " + w);
        }
        at += w.length();
        return v;
    }

    private Map<String, Object> object() {
        Map<String, Object> out = new LinkedHashMap<String, Object>();
        at++;
        space();
        if (at < s.length() && s.charAt(at) == '}') {
            at++;
            return out;
        }
        while (true) {
            space();
            if (at >= s.length() || s.charAt(at) != '"') {
                throw wrong("a name that is no string");
            }
            String key = string();
            space();
            if (at >= s.length() || s.charAt(at) != ':') {
                throw wrong("no colon");
            }
            at++;
            out.put(key, value());
            space();
            if (at < s.length() && s.charAt(at) == ',') {
                at++;
                continue;
            }
            if (at < s.length() && s.charAt(at) == '}') {
                at++;
                return out;
            }
            throw wrong("an object that does not end");
        }
    }

    private List<Object> array() {
        List<Object> out = new ArrayList<Object>();
        at++;
        space();
        if (at < s.length() && s.charAt(at) == ']') {
            at++;
            return out;
        }
        while (true) {
            out.add(value());
            space();
            if (at < s.length() && s.charAt(at) == ',') {
                at++;
                continue;
            }
            if (at < s.length() && s.charAt(at) == ']') {
                at++;
                return out;
            }
            throw wrong("an array that does not end");
        }
    }

    private String string() {
        StringBuilder out = new StringBuilder();
        at++;
        while (at < s.length()) {
            char c = s.charAt(at++);
            if (c == '"') {
                return out.toString();
            }
            if (c != '\\') {
                out.append(c);
                continue;
            }
            if (at >= s.length()) {
                break;
            }
            char e = s.charAt(at++);
            switch (e) {
                case 'n':
                    out.append('\n');
                    break;
                case 't':
                    out.append('\t');
                    break;
                case 'r':
                    out.append('\r');
                    break;
                case 'b':
                    out.append('\b');
                    break;
                case 'f':
                    out.append('\f');
                    break;
                case 'u':
                    if (at + 4 > s.length()) {
                        throw wrong("a short \\u");
                    }
                    out.append((char) Integer.parseInt(s.substring(at, at + 4), 16));
                    at += 4;
                    break;
                default:
                    // \" \\ \/ stand for themselves.
                    out.append(e);
            }
        }
        throw wrong("a string that does not end");
    }

    private Double number() {
        int from = at;
        while (at < s.length() && "+-0123456789.eE".indexOf(s.charAt(at)) >= 0) {
            at++;
        }
        if (from == at) {
            throw wrong("no value");
        }
        try {
            return Double.valueOf(s.substring(from, at));
        } catch (NumberFormatException e) {
            throw wrong("a number that is none");
        }
    }
}
