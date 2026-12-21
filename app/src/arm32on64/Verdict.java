package arm32on64;

import java.util.Map;

/**
 * What an app file means for this phone, as the command decides it (core.ApkInfo.Verdict): it needs packing, runs as it
 * is, was packed already, is a backup, or cannot be packed. The command's JSON has the facts; the order of the checks is
 * the command's, and a test compares the two.
 */
final class Verdict {
    static final String NEEDS = "needs", AS_IS = "as_is", PACKED = "packed", BACKUP = "backup", CANNOT = "cannot";

    private Verdict() {
    }

    /** The verdict for what inspect said of a file. */
    static String of(Map<String, Object> info) {
        // In this order: a packed app has 64-bit code too, and that is not why it needs nothing.
        if (info.get("backup") instanceof Map) {
            return BACKUP;
        }
        if (Json.flag(info, "packed")) {
            return PACKED;
        }
        if (Json.flag(info, "has64")) {
            return AS_IS;
        }
        if (Json.flag(info, "partial")) {
            return CANNOT;
        }
        java.util.List<String> abis = Json.texts(info, "abis");
        if (abis.isEmpty()) {
            return AS_IS;
        }
        for (String abi : abis) {
            if (abi.equals("armeabi-v7a") || abi.equals("armeabi")) {
                return NEEDS;
            }
        }
        return CANNOT;
    }
}
