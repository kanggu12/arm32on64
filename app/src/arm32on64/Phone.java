package arm32on64;

import android.os.Build;

/** What this phone runs: 32-bit ARM code itself or not, and what the command packs an app for here. */
final class Phone {
    private Phone() {
    }

    /** Whether this process could install apps when it started; null until the first screen says. */
    private static Boolean allowedAtStart;

    /** Takes whether the process may install apps at its first screen, and keeps the first answer. */
    static synchronized void started(boolean allowed) {
        if (allowedAtStart == null) {
            allowedAtStart = allowed;
        }
    }

    /**
     * Whether Android let this process install apps from its start: only then does it open other apps' folders of
     * expansion files to it, which an install of an app as it is writes into.
     */
    static synchronized boolean allowedAtStart() {
        return Boolean.TRUE.equals(allowedAtStart);
    }

    /** Whether the phone runs 32-bit ARM code itself, as phones made before 2023 do: packed apps run without the runtime. */
    static boolean runs32() {
        return runs32(Build.SUPPORTED_32_BIT_ABIS);
    }

    static boolean runs32(String[] abis32) {
        for (String abi : abis32) {
            if (abi.equals("armeabi-v7a") || abi.equals("armeabi")) {
                return true;
            }
        }
        return false;
    }

    /**
     * What an app is packed for here, as the command's install picks it for a device (core.PackABIFor): the first of
     * arm64-v8a and x86_64 that the phone runs, x86_64 being an emulator's test build. arm64-v8a where it runs neither.
     */
    static String packAbi() {
        return packAbi(Build.SUPPORTED_64_BIT_ABIS);
    }

    static String packAbi(String[] abis64) {
        for (String abi : abis64) {
            if (abi.equals("arm64-v8a") || abi.equals("x86_64")) {
                return abi;
            }
        }
        return "arm64-v8a";
    }
}
