package arm32on64;

import android.content.Context;

import java.util.Locale;

/**
 * What the settings screen on the phone says, in English and in Korean: the settings in the order and with the names,
 * descriptions and choices of the interface on the computer (internal/tui/settings.go), whose test reads these tables
 * and compares the English with its own, and the few words of the screen itself.
 */
final class Words {
    /**
     * Every setting the screen offers, in the order of the interface's tiles. A row is: key, the group whose tile it
     * shares ("" for one with a tile of its own), what kind it is (unity: only for Unity games; rate: a number is frames
     * a second; percent: a number is a percentage), its default, its name, what it does, what else its choices mean
     * ("" for nothing), each of those in English then Korean, and then its choices, three strings each: the value as
     * the runtime reads it, and its words in English and in Korean.
     */
    static final String[][] ITEMS = {
        {"framerate", "", "rate", "auto",
            "Frame rate", "프레임 레이트",
            "How often the app may draw a frame.", "앱이 프레임을 그릴 수 있는 빈도입니다.",
            "Automatic is 60 fps, or the display's own rate in a Unity game set to match it.",
            "자동은 60 fps이고, 디스플레이에 맞추도록 설정한 Unity 게임에서는 디스플레이의 주사율입니다.",
            "auto", "Automatic", "자동", "30", "30 fps", "30 fps", "60", "60 fps", "60 fps", "90", "90 fps", "90 fps",
            "120", "120 fps", "120 fps", "0", "As the app sets", "앱이 정하는 대로"},
        {"pacing", "pacing", "", "on",
            "Frame pacing", "프레임 페이싱",
            "Times each frame to the display, so motion stays even.", "각 프레임을 디스플레이에 맞춰 움직임을 고르게 합니다.",
            "", "",
            "on", "On", "켬", "off", "Off", "끔"},
        {"latency", "pacing", "", "normal",
            "Latency", "지연 시간",
            "How soon a touch shows on the screen.", "터치가 화면에 얼마나 빨리 나타나는지입니다.",
            "Low starts each frame as late as it can. It takes frame pacing.",
            "낮음은 각 프레임을 최대한 늦게 시작합니다. 프레임 페이싱이 켜져 있어야 합니다.",
            "normal", "Normal", "보통", "low", "Low", "낮음"},
        {"unityfps", "", "unity rate", "off",
            "Unity frame rate", "Unity 프레임 레이트",
            "Raises the frame rate a Unity game caps itself at.", "Unity 게임이 스스로 정한 프레임 레이트 상한을 올립니다.",
            "", "",
            "off", "As the game sets", "게임이 정하는 대로", "auto", "Match the display", "디스플레이에 맞춤",
            "60", "60 fps", "60 fps", "120", "120 fps", "120 fps"},
        {"scale", "picture", "percent", "100",
            "Render scale", "렌더 배율",
            "How large the app draws, against the screen.", "앱이 화면에 비해 얼마나 크게 그리는지입니다.",
            "Automatic lowers it where the GPU is late.", "자동은 GPU가 늦을 때 배율을 낮춥니다.",
            "auto", "Automatic", "자동", "50", "50 %", "50 %", "67", "67 %", "67 %", "75", "75 %", "75 %",
            "85", "85 %", "85 %", "100", "100 %", "100 %", "150", "150 %", "150 %", "200", "200 %", "200 %"},
        {"upscale", "picture", "", "fsr",
            "Upscaling", "업스케일링",
            "What enlarges a picture drawn under 100 %.", "100 % 미만으로 그린 화면을 무엇으로 키울지입니다.",
            "FSR and NIS keep its edges sharp.", "FSR과 NIS는 가장자리를 선명하게 유지합니다.",
            "fsr", "FSR", "FSR", "nis", "NIS", "NIS", "linear", "Linear", "선형"},
        {"sharpness", "picture", "percent", "50",
            "Sharpness", "선명도",
            "How much FSR and NIS sharpen what they enlarge.", "FSR과 NIS가 키운 화면을 얼마나 선명하게 할지입니다.",
            "", "",
            "0", "0 %", "0 %", "25", "25 %", "25 %", "50", "50 %", "50 %", "75", "75 %", "75 %", "100", "100 %", "100 %"},
        {"antialias", "picture", "", "off",
            "Anti-aliasing", "안티에일리어싱",
            "Smooths the stairs on slanted edges.", "기울어진 가장자리의 계단 현상을 부드럽게 합니다.",
            "SMAA keeps text sharper and takes longer.", "SMAA는 글자를 더 선명하게 두지만 시간이 더 걸립니다.",
            "off", "Off", "끔", "fxaa", "FXAA", "FXAA", "smaa", "SMAA", "SMAA"},
        {"brightness", "picture", "percent", "100",
            "Brightness", "밝기",
            "Makes the picture brighter or darker.", "화면을 더 밝게 또는 더 어둡게 합니다.",
            "", "",
            "50", "50 %", "50 %", "75", "75 %", "75 %", "90", "90 %", "90 %", "100", "100 %", "100 %",
            "110", "110 %", "110 %", "125", "125 %", "125 %", "150", "150 %", "150 %"},
        {"contrast", "picture", "percent", "100",
            "Contrast", "대비",
            "Sets light and dark further apart, or closer.", "밝은 곳과 어두운 곳의 차이를 넓히거나 좁힙니다.",
            "", "",
            "50", "50 %", "50 %", "75", "75 %", "75 %", "90", "90 %", "90 %", "100", "100 %", "100 %",
            "110", "110 %", "110 %", "125", "125 %", "125 %", "150", "150 %", "150 %"},
        {"saturation", "picture", "percent", "100",
            "Saturation", "채도",
            "Makes the colors stronger or paler.", "색을 더 진하게 또는 더 옅게 합니다.",
            "0 % is gray.", "0 %는 회색입니다.",
            "0", "0 %", "0 %", "50", "50 %", "50 %", "75", "75 %", "75 %", "100", "100 %", "100 %",
            "125", "125 %", "125 %", "150", "150 %", "150 %", "200", "200 %", "200 %"},
        {"accuracy", "cpu", "", "fast",
            "CPU accuracy", "CPU 정확도",
            "Fast takes shortcuts almost every app is fine with.", "빠름은 거의 모든 앱에 문제가 없는 지름길을 씁니다.",
            "Exact takes none.", "정확은 지름길을 쓰지 않습니다.",
            "fast", "Fast", "빠름", "exact", "Exact", "정확"},
        {"codecache", "cpu", "", "on",
            "Code cache", "코드 캐시",
            "Keeps the app's translated code for its next start.", "앱의 번역된 코드를 다음 시작을 위해 남겨 둡니다.",
            "The next start is then sooner.", "그러면 다음 시작이 빨라집니다.",
            "on", "On", "켬", "off", "Off", "끔"},
        {"hud", "", "", "off",
            "Performance HUD", "성능 HUD",
            "Frame rate and frame times drawn over the app.", "프레임 레이트와 프레임 시간을 앱 위에 그립니다.",
            "", "",
            "on", "On", "켬", "off", "Off", "끔"},
        {"stats", "", "", "off",
            "Statistics", "통계",
            "Logs performance every five seconds, kept for a report.", "5초마다 성능을 기록해 보고서에 남깁니다.",
            "", "",
            "on", "On", "켬", "off", "Off", "끔"},
        {"trace", "", "", "off",
            "Trace log", "추적 로그",
            "Logs signals, loads and calls, kept for a report.", "시그널, 라이브러리 로드, 호출을 기록해 보고서에 남깁니다.",
            "", "",
            "on", "On", "켬", "off", "Off", "끔"},
        {"vulkan", "", "", "auto",
            "Vulkan", "Vulkan",
            "Gives the app's 32-bit code the phone's Vulkan.", "앱의 32비트 코드에 휴대폰의 Vulkan을 줍니다.",
            "Automatic gives it to an app that cannot start without it. Frame pacing, the picture and the HUD work on OpenGL ES alone.",
            "자동은 Vulkan 없이 시작할 수 없는 앱에만 줍니다. 프레임 페이싱, 화면 설정, HUD는 OpenGL ES에서만 동작합니다.",
            "auto", "Automatic", "자동", "on", "On", "켬", "off", "Off", "끔"},
    };

    /** Where the choices begin in a row of ITEMS. */
    static final int CHOICES = 10;

    /**
     * The tiles that stand for several settings: the group, its name, what it does, and what it says with all of them
     * at their defaults ("" for one that says its first setting's value always), each in English then Korean.
     */
    static final String[][] GROUPS = {
        {"pacing", "Frame pacing", "프레임 페이싱", "Times each frame to the display, and to your touches.",
            "각 프레임을 디스플레이와 터치에 맞춥니다.", "", ""},
        {"picture", "Picture", "화면", "Its size, sharpness, edges and colors.", "크기, 선명도, 가장자리, 색입니다.",
            "As the app draws", "앱이 그리는 그대로"},
        {"cpu", "CPU accuracy", "CPU 정확도", "Shortcuts, and translated code kept for the next start.",
            "지름길, 그리고 다음 시작을 위해 남겨 둔 번역 코드입니다.", "", ""},
    };

    /** Values the runtime takes that mean what an offered one does: key, value, the offered one. */
    static final String[][] SAME = {
        {"framerate", "off", "0"},
    };

    /** The screen's own words, by name: English, then Korean. */
    static final String[][] TEXT = {
        {"title", "arm32on64 settings", "arm32on64 설정"},
        {"short", "arm32on64", "arm32on64"},
        {"close", "Close", "닫기"},
        {"back", "Back", "뒤로"},
        {"later", "Changes apply from the app's next start.", "바꾼 설정은 앱을 다음에 시작할 때부터 적용됩니다."},
        {"waiting1", "1 change waits for the app's next start.", "바꾼 설정 1개는 앱을 다음에 시작할 때부터 적용됩니다."},
        {"waitingN", "%d changes wait for the app's next start.", "바꾼 설정 %d개는 앱을 다음에 시작할 때부터 적용됩니다."},
        {"custom", "Not the default", "기본값과 다름"},
        {"waits", "Waits for the next start", "다음 시작부터 적용"},
        {"restart", "Restart", "다시 시작"},
        {"start", "Start", "시작"},
        {"native", "This device runs the app's 32-bit code itself, without the runtime, so there is nothing to set here.",
            "이 기기는 앱의 32비트 코드를 런타임 없이 직접 실행하므로 여기서 바꿀 설정이 없습니다."},
        {"failed", "Could not save the setting: %s", "설정을 저장하지 못했습니다: %s"},
        {"packed", "from packing", "패킹할 때 정한 값"},
        {"device", "set on this phone", "이 휴대폰에서 바꾼 값"},
        {"property", "from a system property, until the device restarts", "시스템 속성 값, 기기를 다시 시작할 때까지"},
        {"nopacing", "no pacing", "페이싱 없음"},
        {"lowlatency", "low latency", "낮은 지연 시간"},
        {"nocache", "no cache", "캐시 없음"},
        // Under a setting that works on OpenGL ES alone, where the app is given Vulkan.
        {"openglOnly", "It works on OpenGL ES alone, not while the app draws with Vulkan.",
            "OpenGL ES에서만 동작하며, 앱이 Vulkan으로 그리는 동안에는 동작하지 않습니다."},
        // The controller's page.
        {"controller", "Controller", "컨트롤러"},
        {"controllerAbout", "Where a game controller's buttons and sticks press the screen.",
            "게임 컨트롤러의 버튼과 스틱이 화면을 누르는 자리입니다."},
        {"none", "None", "없음"},
        {"places1", "1 place", "1곳"},
        {"placesN", "%d places", "%d곳"},
        {"landscape", "sideways", "가로"},
        {"portrait", "upright", "세로"},
        {"press", "Press a button on the controller, then tap where it should press.",
            "컨트롤러의 버튼을 누른 다음, 그 버튼이 누를 곳을 탭하세요."},
        {"connect", "Connect a controller, then press one of its buttons.", "컨트롤러를 연결한 다음 버튼을 하나 누르세요."},
        {"tapFor", "%s: tap where it should press.", "%s: 누를 곳을 탭하세요."},
        {"tapCenter", "%s: tap where its center should be.", "%s: 가운데가 될 곳을 탭하세요."},
        {"moveTo", "%s: tap where it should press instead, or drag it.", "%s: 새로 누를 곳을 탭하거나 끌어서 옮기세요."},
        {"drag", "Drag a place to move it, or tap it for more.", "자리를 끌어서 옮기거나, 탭해서 더 바꾸세요."},
        {"testing", "Press the controller's buttons and move its sticks.", "컨트롤러의 버튼을 누르고 스틱을 움직여 보세요."},
        {"test", "Test", "테스트"},
        {"done", "Done", "완료"},
        {"clear", "Clear", "모두 지우기"},
        {"remove", "Remove", "지우기"},
        {"joystick", "Joystick", "조이스틱"},
        {"directions", "Four directions", "네 방향"},
        {"radius", "Radius %d %%", "반경 %d %%"},
        {"moveUp", "Move up", "위로 옮기기"},
        {"moveDown", "Move down", "아래로 옮기기"},
        {"moveLeft", "Move left", "왼쪽으로 옮기기"},
        {"moveRight", "Move right", "오른쪽으로 옮기기"},
        {"clearAsk", "Remove all %d places for the screen held %s?", "%2$s 화면의 %1$d곳을 모두 지울까요?"},
        {"cancel", "Cancel", "취소"},
        {"saveFailed", "Could not save the mapping: %s", "배치를 저장하지 못했습니다: %s"},
    };

    /**
     * Each control of a controller, in the order of Controls.NAMES: the label on its place, then its name in English
     * and in Korean. The English names are the tool's (internal/core/controls.go), which a test of it compares.
     */
    static final String[][] CONTROLS = {
        {"A", "A", "A"}, {"B", "B", "B"}, {"X", "X", "X"}, {"Y", "Y", "Y"},
        {"L1", "L1", "L1"}, {"R1", "R1", "R1"}, {"L2", "L2", "L2"}, {"R2", "R2", "R2"}, {"L3", "L3", "L3"}, {"R3", "R3", "R3"},
        {"Start", "Start", "Start"}, {"Select", "Select", "Select"},
        {"\u2191", "D-pad up", "방향 패드 위"}, {"\u2193", "D-pad down", "방향 패드 아래"},
        {"\u2190", "D-pad left", "방향 패드 왼쪽"}, {"\u2192", "D-pad right", "방향 패드 오른쪽"},
        {"L", "Left stick", "왼쪽 스틱"}, {"L\u2191", "Left stick up", "왼쪽 스틱 위"}, {"L\u2193", "Left stick down", "왼쪽 스틱 아래"},
        {"L\u2190", "Left stick left", "왼쪽 스틱 왼쪽"}, {"L\u2192", "Left stick right", "왼쪽 스틱 오른쪽"},
        {"R", "Right stick", "오른쪽 스틱"}, {"R\u2191", "Right stick up", "오른쪽 스틱 위"}, {"R\u2193", "Right stick down", "오른쪽 스틱 아래"},
        {"R\u2190", "Right stick left", "오른쪽 스틱 왼쪽"}, {"R\u2192", "Right stick right", "오른쪽 스틱 오른쪽"},
    };

    private Words() {
    }

    /** Whether the phone's first language is Korean; every other one gets English. */
    static boolean korean(Context context) {
        try {
            Locale locale = context.getResources().getConfiguration().getLocales().get(0);
            return locale != null && "ko".equals(locale.getLanguage());
        } catch (Throwable t) {
            // Nothing to go by: English, as for every other language.
            return "ko".equals(Locale.getDefault().getLanguage());
        }
    }

    /** One of the screen's own words, in Korean or in English. */
    static String text(String name, boolean korean) {
        for (String[] t : TEXT) {
            if (t[0].equals(name)) {
                return korean ? t[2] : t[1];
            }
        }
        // Every name asked for is in the table; a missing one shows as itself rather than as nothing.
        return name;
    }

    /** The row of ITEMS for a key, or null for one the screen does not offer. */
    static String[] item(String key) {
        for (String[] i : ITEMS) {
            if (i[0].equals(key)) {
                return i;
            }
        }
        return null;
    }

    /** The row of GROUPS for a group. */
    static String[] group(String name) {
        for (String[] g : GROUPS) {
            if (g[0].equals(name)) {
                return g;
            }
        }
        return null;
    }
}
