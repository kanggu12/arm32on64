package arm32on64;

import android.content.pm.PackageInstaller;

import java.text.SimpleDateFormat;
import java.util.Date;
import java.util.HashMap;
import java.util.List;
import java.util.Locale;
import java.util.Map;

/**
 * The app's words, in English and in Korean, by the phone's language (or the one Android sets for this app alone).
 * What the command or Android says comes as they say it, in English, under these words.
 */
final class Say {
    /** Whether the words are Korean: the screen sets it from its configuration. */
    static volatile boolean korean;

    private static final Map<String, String[]> WORDS = new HashMap<String, String[]>();

    private Say() {
    }

    private static void w(String key, String en, String ko) {
        WORDS.put(key, new String[] {en, ko});
    }

    static {
        // The bar and the apps.
        w("phone_64", "This phone runs 64-bit code only", "이 폰은 64비트 코드만 돌립니다");
        w("phone_32", "This phone runs 32-bit apps itself", "이 폰은 32비트 앱을 직접 돌립니다");
        w("settings", "Settings", "설정");
        w("back", "Back", "뒤로");
        w("import", "Import app", "앱 가져오기");
        w("packed_apps", "Packed apps", "변환한 앱");
        w("no_apps", "No packed apps on this phone yet", "이 폰에 변환한 앱이 아직 없습니다");
        w("runs_runtime", "With the runtime", "실행층으로");
        w("runs_native", "Natively", "직접 실행");
        w("runs_older", "Older runtime", "옛 실행층");
        // The settings.
        w("key", "Signing key", "서명 키");
        w("fingerprint", "SHA-256", "SHA-256");
        w("here_since", "Here since", "이 폰에 둔 때");
        w("no_key", "None yet: the first pack makes one", "아직 없음: 첫 변환 때 만듭니다");
        w("export", "Export", "내보내기");
        w("export_under", "Into a file, sealed with a password", "암호를 걸어 파일로");
        w("import_key", "Import", "가져오기");
        w("import_under", "A key exported here or on a computer", "여기나 컴퓨터에서 내보낸 키");
        w("language", "Language", "언어");
        w("language_now", "English, as the phone is set", "한국어, 폰 설정을 따름");
        w("version", "Version", "판");
        w("about", "About", "정보");
        w("this_phone", "This phone", "이 폰");
        w("licenses", "Licenses", "라이선스");
        w("licenses_under", "arm32on64's and what it is built from", "arm32on64와 그 재료의 라이선스");
        w("source", "Source code", "소스 코드");
        w("license_title_0", "arm32on64", "arm32on64");
        w("license_0", "MIT License", "MIT 라이선스");
        w("license_title_1", "The command", "명령");
        w("license_1", "The Go modules and Go's standard library", "Go 모듈과 Go 표준 라이브러리");
        w("license_title_2", "The runtime", "실행층");
        w("license_2", "Dynarmic and what the runtime is built from", "Dynarmic과 실행층의 재료");
        w("license_title_3", "Android libraries", "Android 라이브러리");
        w("license_3", "The 32-bit Android 6.0 libraries packing adds", "변환 때 넣는 32비트 Android 6.0 라이브러리");
        w("license_title_4", "Android NDK", "Android NDK");
        w("license_4", "What the runtime is compiled with", "실행층을 컴파일한 도구");
        // Sheets.
        w("close", "Close", "닫기");
        w("done", "Done", "확인");
        w("open", "Open", "열기");
        w("again", "Back to the app", "앱 정보로");
        w("stop", "Stop", "멈추기");
        w("reading", "Reading the file", "파일 읽는 중");
        w("package", "Package", "패키지");
        w("size", "Size", "크기");
        w("native_code", "Native code", "네이티브 코드");
        w("none", "None", "없음");
        w("engine", "Made with", "엔진");
        w("splits", "APKs", "APK");
        w("obbs", "Expansion files", "확장 파일");
        w("verdict_needs", "Needs packing", "변환이 필요합니다");
        w("verdict_as_is", "Runs as it is", "그대로 돕니다");
        w("verdict_packed", "Packed already", "이미 변환한 앱");
        w("verdict_backup", "A backup", "백업 파일");
        w("verdict_cannot", "Cannot be packed", "변환할 수 없습니다");
        w("pack_install", "Pack and install", "변환해서 설치");
        w("save_packed", "Save packed file", "변환한 파일 저장");
        w("install_as_is", "Install as it is", "그대로 설치");
        w("step_reading", "Reading", "읽기");
        w("step_runtime", "Adding the runtime", "실행층 넣기");
        w("step_signing", "Signing", "서명");
        w("step_installing", "Installing", "설치");
        w("step_saving", "Saving", "저장");
        w("step_obbs", "Copying expansion files", "확장 파일 복사");
        w("confirm", "Android asks once whether to install it.", "Android가 설치할지 한 번 묻습니다.");
        w("installed", "Installed", "설치했습니다");
        w("updated", "Updated, with its data kept", "업데이트했습니다. 데이터는 그대로입니다");
        w("saved", "Saved", "저장했습니다");
        w("failed", "Did not work", "하지 못했습니다");
        w("failed_read", "Not read", "읽지 못했습니다");
        w("failed_pack", "Not packed", "변환하지 못했습니다");
        w("failed_install", "Not installed", "설치하지 못했습니다");
        w("failed_obb", "Installed, without its expansion files", "설치했지만 확장 파일은 복사하지 못했습니다");
        // An app installed.
        w("packed_by", "Packed by", "변환한 판");
        w("runs", "Runs", "실행");
        w("signed", "Signed with", "서명 키");
        w("signed_here", "This phone's key", "이 폰의 키");
        w("signed_other", "Another key", "다른 키");
        w("signed_kept", "An earlier key of this phone", "이 폰의 예전 키");
        w("earlier_keys", "Earlier keys", "예전 키");
        w("app_settings", "Settings", "설정");
        w("app_settings_under", "The app's own settings panel", "앱의 설정 판");
        w("report", "Report", "문제 보고");
        w("report_under", "Its session logs, in a zip to share", "세션 로그를 zip으로 묶어 공유");
        w("uninstall", "Uninstall", "제거");
        w("uninstall_under", "With its data", "데이터도 함께");
        w("why_other_key", "Signed with another key: import that key to reach it here", "다른 키로 서명함: 그 키를 가져오면 여기서 열 수 있습니다");
        w("opening", "Opening its settings", "설정 여는 중");
        w("collecting", "Collecting the report", "보고 묶는 중");
        w("report_share", "Share the report", "보고 공유");
        w("no_screen", "The app has no screen to open.", "열 화면이 없는 앱입니다.");
        w("reach_none", "The app did not answer: start it once, then try again.", "앱이 답하지 않았습니다. 한 번 실행한 뒤 다시 해 보세요.");
        // The key.
        w("export_title", "Export the signing key", "서명 키 내보내기");
        w("import_title", "Import a signing key", "서명 키 가져오기");
        w("export_words", "A password of 8 characters or more seals it.", "8자 이상의 암호로 잠급니다.");
        w("import_words", "The password it was exported with.", "내보낼 때 쓴 암호");
        w("password", "Password", "암호");
        w("password_again", "Password again", "암호 확인");
        w("password_short", "The password needs 8 characters or more.", "암호는 8자 이상이어야 합니다.");
        w("password_differ", "The two passwords differ.", "두 암호가 다릅니다.");
        w("exporting", "Exporting the key", "키 내보내는 중");
        w("importing", "Importing the key", "키 가져오는 중");
        w("exported", "Exported", "내보냈습니다");
        w("exported_words", "Keep the file and its password: they update the apps packed with this key, here or on a computer.",
                "파일과 암호를 잘 두세요. 이 키로 변환한 앱을 여기나 컴퓨터에서 업데이트할 때 씁니다.");
        w("failed_export", "Not exported", "내보내지 못했습니다");
        w("export_ended", "Android ended arm32on64 while the file was chosen, and the password went with it: export the key again.",
                "파일을 고르는 동안 Android가 arm32on64를 끝내 암호가 사라졌습니다. 키를 다시 내보내 주세요.");
        w("imported", "Imported", "가져왔습니다");
        w("no_key_file", "There is no signing key on this phone yet.", "이 폰에는 아직 서명 키가 없습니다.");
        // Allowing installs.
        w("allow_title", "Allow installing apps", "앱 설치 허용");
        w("allow_words", "Android lets arm32on64 install apps once this is switched on in its settings.",
                "Android 설정에서 이 앱의 앱 설치를 켜면 설치할 수 있습니다.");
        w("allow", "Open Android's setting", "Android 설정 열기");
        w("busy_title", "Busy", "아직 하는 중");
        // What goes wrong with files.
        w("one_app", "One app at a time: an app file, or the APKs of one app, with its expansion files", "한 번에 앱 하나: 앱 파일 하나나 한 앱의 APK들과 확장 파일");
        w("not_app", "Not an app file (.apk, .apks, .xapk, .apkm) or an expansion file (.obb)", "앱 파일(.apk, .apks, .xapk, .apkm)이나 확장 파일(.obb)이 아닙니다");
        w("no_app", "No app file among them, only expansion files", "앱 파일 없이 확장 파일만 있습니다");
        w("cannot_read", "The file cannot be read", "파일을 읽을 수 없습니다");
        w("not_here", "Not a file this app reads: a file of the shared storage, or a document another app hands over", "이 앱이 읽는 파일이 아닙니다. 공유 저장소의 파일이나 다른 앱이 넘긴 문서만 읽습니다");
        w("too_big", "Larger than any app file, 8 GB", "앱 파일로는 너무 큽니다(8 GB 초과)");
        w("no_room", "Not enough room on this phone", "이 폰에 자리가 모자랍니다");
        w("stopped", "Stopped", "멈췄습니다");
        w("bad_package", "Not an app Android installs: its package name", "Android가 설치하지 않는 앱입니다. 패키지 이름");
        w("cannot_write", "The file cannot be written", "파일을 쓸 수 없습니다");
        w("no_obb_folder", "Android opens the folder for expansion files to arm32on64 from its next start", "Android는 다음 실행부터 arm32on64에 확장 파일 폴더를 엽니다");
    }

    /** The words of a key, in the language set. */
    static String t(String key) {
        String[] w = WORDS.get(key);
        if (w == null) {
            return key;
        }
        return korean ? w[1] : w[0];
    }

    /** Every key there are words for, for the test. */
    static java.util.Set<String> keys() {
        return WORDS.keySet();
    }

    /** Whether there are words for a key, for the test. */
    static boolean has(String key) {
        return WORDS.containsKey(key);
    }

    /** The version as people read it, and Android's number. */
    static String version(String name, long code) {
        String n = name == null || name.isEmpty() ? "-" : name;
        return (korean ? "판 " : "version ") + n + " (" + code + ")";
    }

    /** A package or file name that may end a line after any of its dots, and nowhere inside a word. */
    static String breakable(String pkg) {
        return pkg == null ? "" : pkg.replace(".", ".\u200B");
    }

    /** A size in bytes, in binary units, as the command writes it. */
    static String size(long n) {
        if (n >= 1L << 30) {
            return String.format(Locale.ROOT, "%.1f GB", n / (double) (1L << 30));
        }
        if (n >= 1L << 20) {
            return String.format(Locale.ROOT, "%.1f MB", n / (double) (1L << 20));
        }
        if (n >= 1L << 10) {
            return String.format(Locale.ROOT, "%.0f KB", n / (double) (1L << 10));
        }
        return n + (n == 1 ? " byte" : " bytes");
    }

    /** How far a step is: a size of a size, a count of a count, or nothing where it cannot tell. */
    static String amount(long done, long total, boolean bytes) {
        if (total <= 0) {
            return bytes && done > 0 ? size(done) : "";
        }
        if (bytes) {
            return Math.min(100, done * 100 / total) + "%";
        }
        return korean ? done + "/" + total : done + " of " + total;
    }

    /** A count of things, such as APKs or expansion files copied. */
    static String count(int n, String what) {
        if (what.equals("apks")) {
            return korean ? n + "개" : n + (n == 1 ? " APK" : " APKs");
        }
        if (what.equals("obbs_copied")) {
            return korean ? "확장 파일 " + n + "개 복사함" : (n == 1 ? "copied 1 expansion file" : "copied " + n + " expansion files");
        }
        return Integer.toString(n);
    }

    /** What the app's native code was made with, in words. */
    static String engine(String e) {
        if (e == null || e.isEmpty()) {
            return t("none");
        }
        switch (e) {
            case "unity-il2cpp":
                return "Unity (IL2CPP)";
            case "unity-mono":
                return "Unity (Mono)";
            case "unreal":
                return "Unreal Engine";
            case "godot":
                return "Godot";
            case "cocos2d":
                return "Cocos2d-x";
            case "libgdx":
                return "libGDX";
            case "flutter":
                return "Flutter";
            case "qt":
                return "Qt";
            case "sdl":
                return "SDL";
            case "apportable":
                return "Apportable";
            case "native":
                return korean ? "네이티브 코드" : "Native code";
            default:
                return e;
        }
    }

    /** Why the verdict is what it is, for this phone. */
    static String verdict(String v, String packedBy, boolean runs32) {
        if (Verdict.NEEDS.equals(v)) {
            if (runs32) {
                return korean ? "이 폰은 그대로 돌립니다. 변환하면 32비트를 못 돌리는 폰에서도 돕니다."
                        : "This phone runs it as it is; packed, it also runs on phones without 32-bit support.";
            }
            return korean ? "32비트 ARM 코드만 있어 변환하면 이 폰에서 돕니다." : "It has 32-bit ARM code only, and runs on this phone once packed.";
        }
        if (Verdict.PACKED.equals(v)) {
            String by = packedBy == null || packedBy.isEmpty() ? "" : " " + packedBy;
            return korean ? "arm32on64" + by + "에서 변환한 파일입니다. 다시 변환하면 이 판의 실행층이 들어갑니다."
                    : "arm32on64" + by + " packed it; packed again, it gets this version's runtime.";
        }
        if (Verdict.AS_IS.equals(v)) {
            return korean ? "64비트 코드가 있거나 네이티브 코드가 없어 변환 없이 돕니다." : "It has 64-bit code, or no native code, and needs no packing.";
        }
        if (Verdict.BACKUP.equals(v)) {
            return korean ? "arm32on64 backup으로 만든 백업입니다. 컴퓨터의 arm32on64 restore로 폰에 넣습니다."
                    : "A backup that arm32on64 backup made: arm32on64 restore on a computer puts it on a phone.";
        }
        return korean ? "돌릴 ARM 코드가 없어 변환해도 돌지 않습니다." : "It has no ARM code that packing could make run.";
    }

    /** What the app of that name on this phone is to an install of this file. */
    static String installed(String versionName, boolean ours, boolean asIs) {
        String v = versionName == null ? "" : " " + versionName;
        if (ours || asIs) {
            return korean ? "이미 설치되어 있습니다(판" + v + "). 데이터는 그대로 두고 업데이트합니다." : "Installed already (version" + v + "): it is updated, with its data kept.";
        }
        return korean ? "다른 키로 서명되어 이미 설치되어 있습니다(판" + v + "). 그 키를 가져오거나 앱을 제거해야 설치됩니다."
                : "Installed already (version" + v + "), signed with another key: it installs once that key is imported, or the app is uninstalled.";
    }

    /** Why an app packed by an older version has no settings or report here. */
    static String older(String packedBy) {
        return korean ? "arm32on64 " + packedBy + "에서 변환함: 여기서 다시 변환하면 열 수 있습니다"
                : "Packed by arm32on64 " + packedBy + ": packed again here, it opens";
    }

    /** What this phone runs, in a line. */
    static String phone(String abi, boolean runs32) {
        if (abi.equals("x86_64")) {
            return korean ? "x86_64 에뮬레이터, 시험용 변환" : "An x86_64 emulator: test builds";
        }
        return runs32 ? (korean ? "arm64, 32비트도 직접 돌림" : "arm64, and 32-bit itself") : (korean ? "arm64, 64비트만" : "arm64, 64-bit only");
    }

    /** A key's fingerprint, in groups of four, two groups to a block. */
    static String fingerprint(String hex) {
        StringBuilder s = new StringBuilder();
        for (int i = 0; i < hex.length(); i += 4) {
            if (i > 0) {
                s.append(i % 16 == 0 ? '\n' : ' ');
            }
            s.append(hex, i, Math.min(hex.length(), i + 4));
        }
        return s.toString();
    }

    /** A time the command wrote (RFC 3339), as a date in this phone's zone. */
    static String date(String rfc3339) {
        try {
            Date d = new SimpleDateFormat("yyyy-MM-dd'T'HH:mm:ssXXX", Locale.ROOT).parse(rfc3339);
            return new SimpleDateFormat(korean ? "yyyy. M. d. HH:mm" : "d MMMM yyyy, HH:mm", korean ? Locale.KOREAN : Locale.ENGLISH).format(d);
        } catch (Exception e) {
            return rfc3339;
        }
    }

    /** A key imported: its fingerprint, and where the one before went. */
    static String imported(String fingerprint, boolean replaced) {
        String fp = fingerprint.length() > 16 ? fingerprint.substring(0, 16) : fingerprint;
        if (korean) {
            return "SHA-256 " + fp + "… 키로 새 앱을 서명합니다." + (replaced ? " 전에 쓰던 키는 예전 키로 남아 그 키로 서명한 앱을 계속 업데이트하고, 설정에서 내보낼 수 있습니다." : "");
        }
        return "New apps are signed with the key " + fp + "… now." + (replaced ? " The one before stays as an earlier key, which goes on updating the apps it signed, and Settings exports it." : "");
    }

    /** Android's answer to an install, in words, with its own after them where it gave some. */
    static String install(int status, String message) {
        String m = message == null ? "" : message;
        String w;
        switch (status) {
            case PackageInstaller.STATUS_SUCCESS:
                return "";
            case PackageInstaller.STATUS_FAILURE_ABORTED:
                w = korean ? "설치를 취소했습니다." : "The install was cancelled.";
                break;
            case PackageInstaller.STATUS_FAILURE_BLOCKED:
                w = korean ? "이 폰이 설치를 막았습니다." : "This phone blocked the install.";
                break;
            case PackageInstaller.STATUS_FAILURE_CONFLICT:
                w = m.contains("UPDATE_INCOMPATIBLE") || m.contains("signatures do not match")
                        ? (korean ? "같은 앱이 다른 키로 서명되어 설치되어 있습니다. 그 키를 가져오거나 앱을 제거한 뒤 다시 하세요."
                                : "The app is installed already, signed with another key: import that key, or uninstall the app first.")
                        : (korean ? "이 폰의 다른 앱과 겹칩니다." : "It clashes with an app on this phone.");
                break;
            case PackageInstaller.STATUS_FAILURE_INCOMPATIBLE:
                w = korean ? "이 폰과 맞지 않는 앱입니다." : "The app does not fit this phone.";
                break;
            case PackageInstaller.STATUS_FAILURE_STORAGE:
                w = korean ? "이 폰에 자리가 모자랍니다." : "There is not enough room on this phone.";
                break;
            case PackageInstaller.STATUS_FAILURE_INVALID:
                w = korean ? "Android가 받지 않는 APK입니다." : "Android does not take the APK.";
                break;
            default:
                w = korean ? "Android가 설치하지 않았습니다." : "Android did not install it.";
        }
        return m.isEmpty() ? w : w + "\n" + m;
    }

    /** What the app says of a file handed to it while another is under way. */
    static String busy(String name) {
        if (name.isEmpty()) {
            // Handed over by an app that has not said its name yet.
            return korean ? "다른 파일 작업이 끝나지 않았습니다. 끝난 뒤 새 파일을 다시 넘겨 주세요."
                    : "arm32on64 is still busy with another file: hand the new file over again once it is done.";
        }
        return korean ? name + " 작업이 끝나지 않았습니다. 끝난 뒤 새 파일을 다시 넘겨 주세요."
                : "arm32on64 is still busy with " + name + ": hand the new file over again once it is done.";
    }

    /** The apps a key signs, in a line under it. */
    static String signs(List<String> apps) {
        if (apps.isEmpty()) {
            return korean ? "이 폰의 앱에는 쓰이지 않음" : "Signs no app on this phone";
        }
        return (korean ? "서명한 앱: " : "Signs ") + String.join(", ", apps);
    }

    /** What an import does to the key in use: kept, with the apps it signed, which go on updating with it. */
    static String kept(List<String> apps) {
        String names = String.join(", ", apps);
        if (korean) {
            return "지금 키는 이 앱에 예전 키로 남고, 그 키로 서명한 앱은 계속 그 키로 업데이트됩니다"
                    + (apps.isEmpty() ? "." : ": " + names + ".") + " 설정에서 내보낼 수 있습니다. 이 앱을 지우면 키도 함께 지워집니다.";
        }
        return "The key in use stays in this app as an earlier key, and the apps it signed go on updating with it"
                + (apps.isEmpty() ? "." : ": " + names + ".") + " Settings exports it. Uninstalling this app removes its keys with it.";
    }

    /** Why reaching an app failed. */
    static String reach(Throwable e) {
        if (e instanceof SecurityException) {
            return t("why_other_key");
        }
        String m = e.getMessage();
        return m == null || m.isEmpty() ? t("reach_none") : m;
    }
}
