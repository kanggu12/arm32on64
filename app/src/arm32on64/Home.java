package arm32on64;

import android.app.Activity;
import android.app.ActivityOptions;
import android.app.PendingIntent;
import android.content.ClipData;
import android.content.Intent;
import android.content.pm.PackageInfo;
import android.content.res.Configuration;
import android.graphics.Color;
import android.graphics.drawable.ColorDrawable;
import android.graphics.drawable.Drawable;
import android.net.Uri;
import android.os.Build;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.provider.Settings;
import android.text.InputType;
import android.text.method.PasswordTransformationMethod;
import android.util.Log;
import android.view.Gravity;
import android.view.View;
import android.view.ViewGroup;
import android.view.Window;
import android.view.WindowInsets;
import android.view.WindowInsetsController;
import android.view.WindowManager;
import android.view.inputmethod.EditorInfo;
import android.widget.EditText;
import android.widget.FrameLayout;
import android.widget.ImageView;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;

import java.io.File;
import java.util.ArrayList;
import java.util.List;
import java.util.Map;

/**
 * arm32on64 on the phone: the apps packed and installed here, with a button at the foot to bring another in; a sheet
 * along the bottom edge for an app on its way in (what it is, then its steps) and one for an app installed (open it, its
 * settings, a report, uninstall); and the settings of the app itself, with the signing key. One activity, which draws
 * all of it the way the settings panel in packed apps draws itself.
 */
public final class Home extends Activity implements Job.Listener {
    private static final String TAG = "arm32on64";
    /** Requests of documents and of Android's settings. */
    private static final int PICK = 1, SAVE = 2, EXPORT = 3, IMPORT = 4;
    /** The pages: the apps, the settings, the licenses, and one license's text. */
    private static final int APPS = 0, SETTINGS = 1, LICENSES = 2, TEXT = 3;

    private Parts p;
    private Look look;
    private int page = APPS;
    /** The license file the text page shows. */
    private String license;
    /** The sheet open: a Job, an installed app (Apps.App), a question (Ask), or null. */
    private Object sheet;
    /** Whether the sheet open was shown already: a sheet slides in once. */
    private boolean slid;
    /** The pills at the foot of the sheet being drawn, under its rows: in reach however far those scroll. */
    private View foot;
    /** The views of the import sheet's steps, which progress changes in place. */
    private final List<StepRow> stepRows = new ArrayList<StepRow>();
    /** The stage the import sheet shows, to tell a new stage from progress within one. */
    private int shownStage = -1;
    private FrameLayout root;
    private FrameLayout sheetLayer;
    /** What lies under a sheet, blurred while one is open: the page, the bar and the button. */
    private final List<View> under = new ArrayList<View>();
    /** What the bars and a cut-out take off the screen: left, top, right, bottom. */
    private int[] insets = {0, 0, 0, 0};
    /** Whether the keyboard is up, which the lowest of them is then the height of. */
    private boolean keyboard;
    private final Handler main = new Handler(Looper.getMainLooper());

    @Override
    protected void onCreate(Bundle state) {
        super.onCreate(state);
        Window w = getWindow();
        // The window's views, made now: its bars are set on them.
        w.getDecorView();
        // Out to the screen's edges, under the bars, with what is drawn kept clear of them (insets).
        w.setDecorFitsSystemWindows(false);
        w.setStatusBarColor(Color.TRANSPARENT);
        w.setNavigationBarColor(Color.TRANSPARENT);
        w.setNavigationBarContrastEnforced(false);
        w.getAttributes().layoutInDisplayCutoutMode = WindowManager.LayoutParams.LAYOUT_IN_DISPLAY_CUTOUT_MODE_SHORT_EDGES;
        // Whether this process may install apps from its start: Android opens other apps' folders of expansion files
        // to an installer only from its first start after it was allowed.
        Phone.started(getPackageManager().canRequestPackageInstalls());
        // An install that the end of the app's process cut short is given up before a file handed over looks for a job
        // that runs.
        Job j = Job.current(this);
        if (j != null && j.cut()) {
            j.abandon();
        }
        Job.sweep(this);
        setUp();
        // Made anew by Android, or opened from the recent apps, the screen has the intent it was first opened with once
        // more: its file was taken then, and what became of it is the job's.
        if (state == null && (getIntent().getFlags() & Intent.FLAG_ACTIVITY_LAUNCHED_FROM_HISTORY) == 0) {
            handle(getIntent());
        } else if (state != null && Job.current(this) == null) {
            // Files whose reading the end of the app cut short, though: nobody closed them, and they are read again.
            ArrayList<Uri> cut = reading(state);
            if (cut != null && !cut.isEmpty()) {
                begin(cut);
            }
        }
    }

    /** The state's list of the files that were being read. */
    private static final String READING = "reading";

    @SuppressWarnings("deprecation")
    private static ArrayList<Uri> reading(Bundle state) {
        return state.getParcelableArrayList(READING);
    }

    @Override
    protected void onSaveInstanceState(Bundle state) {
        super.onSaveInstanceState(state);
        Job j = Job.current(this);
        if (j != null && j.stage == Job.READING) {
            state.putParcelableArrayList(READING, new ArrayList<Uri>(j.given));
        }
    }

    @Override
    protected void onNewIntent(Intent intent) {
        super.onNewIntent(intent);
        handle(intent);
    }

    @Override
    protected void onResume() {
        super.onResume();
        Done.front = new java.lang.ref.WeakReference<Home>(this);
        Job.listen(this);
        // A job kept from before the app ended, or one that went on while this was away.
        Job j = Job.current(this);
        // The sheet of a job that is gone, or gave way to another, goes with it.
        if (sheet instanceof Job && sheet != j) {
            sheet = null;
        }
        if (j != null && sheet == null) {
            sheet = j;
            slid = false;
        }
        if (j != null && j.stage == Job.INSTALLING) {
            resumeInstall(j);
        }
        // Back from Android's setting: the pack or install of this file that waited for it, once allowed; nothing
        // when it was not.
        if (j != null && j.afterAllow >= 0) {
            int mode = j.afterAllow;
            j.afterAllow = -1;
            if (j.stage == Job.READY && getPackageManager().canRequestPackageInstalls()) {
                sheet = j;
                slid = true;
                if (allowed(mode)) {
                    j.go(mode, null);
                }
            }
        }
        // Apps may have been installed or removed meanwhile.
        show();
    }

    /**
     * An install that waits for Android's question: asked again when the person left it unanswered and came back (the
     * launcher closes it with the rest of the task), and ready again when Android has no such session any more. One
     * that ended with the app's process was given up as the screen was made (onCreate).
     */
    private void resumeInstall(Job j) {
        if (j.asked != null && j.left) {
            j.left = false;
            // A moment for an answer on its way, which ends the session.
            main.postDelayed(new AskAgain(this, j), 700);
        } else if (j.asked == null && j.sent && !j.sessionThere()) {
            j.again();
        }
    }

    /** Asks Android's question again, while it still has no answer. */
    private static final class AskAgain implements Runnable {
        private final Home home;
        private final Job job;

        AskAgain(Home home, Job job) {
            this.home = home;
            this.job = job;
        }

        @Override
        public void run() {
            android.content.Intent ask = job.asked;
            if (job.stage == Job.INSTALLING && ask != null && job.sessionWaiting() && !home.isFinishing()) {
                home.confirm(ask);
            }
        }
    }

    @Override
    protected void onStop() {
        super.onStop();
        // Left while Android's question was out: asked again when the app comes back.
        Job j = Job.current(this);
        if (j != null && j.stage == Job.INSTALLING && j.asked != null) {
            j.left = true;
        }
    }

    @Override
    protected void onPause() {
        super.onPause();
        Job.listen(null);
        Done.front = new java.lang.ref.WeakReference<Home>(null);
    }

    @Override
    public void onConfigurationChanged(Configuration c) {
        super.onConfigurationChanged(c);
        // Dark or light, another language or size: drawn anew where it was.
        slid = true;
        setUp();
    }

    /** The look for the phone's language, light or dark, and everything drawn with it. */
    private void setUp() {
        Configuration c = getResources().getConfiguration();
        Say.korean = c.getLocales().get(0).getLanguage().equals("ko");
        boolean dark = (c.uiMode & Configuration.UI_MODE_NIGHT_MASK) == Configuration.UI_MODE_NIGHT_YES;
        p = new Parts(this, dark);
        look = p.look;
        getWindow().setBackgroundDrawable(new ColorDrawable(look.glass));
        WindowInsetsController bars = getWindow().getInsetsController();
        if (bars != null) {
            int light = WindowInsetsController.APPEARANCE_LIGHT_STATUS_BARS | WindowInsetsController.APPEARANCE_LIGHT_NAVIGATION_BARS;
            bars.setSystemBarsAppearance(dark ? 0 : light, light);
        }
        show();
    }

    // ---- what comes in

    /** Takes an app file from "open with", a share, or several from a share of many. */
    private void handle(Intent i) {
        if (i == null) {
            return;
        }
        List<Uri> uris = new ArrayList<Uri>();
        String action = i.getAction();
        if (Intent.ACTION_VIEW.equals(action) && i.getData() != null) {
            uris.add(i.getData());
        } else if (Intent.ACTION_SEND.equals(action)) {
            Uri u = stream(i);
            if (u != null) {
                uris.add(u);
            }
        } else if (Intent.ACTION_SEND_MULTIPLE.equals(action)) {
            uris.addAll(streams(i));
        }
        if (uris.isEmpty()) {
            return;
        }
        // Taken once: the app shown again later does not take it again.
        setIntent(new Intent(Intent.ACTION_MAIN));
        begin(uris);
    }

    @SuppressWarnings("deprecation")
    private static Uri stream(Intent i) {
        Object o = i.getParcelableExtra(Intent.EXTRA_STREAM);
        return o instanceof Uri ? (Uri) o : null;
    }

    @SuppressWarnings("deprecation")
    private static List<Uri> streams(Intent i) {
        List<Uri> out = new ArrayList<Uri>();
        ArrayList<?> list = i.getParcelableArrayListExtra(Intent.EXTRA_STREAM);
        if (list != null) {
            for (Object o : list) {
                if (o instanceof Uri) {
                    out.add((Uri) o);
                }
            }
        }
        return out;
    }

    /** Reads the files given into a new job, and shows its sheet. */
    private void begin(List<Uri> uris) {
        // One at a time: what another app hands over does not end a pack or an install under way.
        Job now = Job.current(this);
        if (now != null && now.busy()) {
            Ask a = Ask.message(Say.t("busy_title"), Say.busy(now.source), false);
            a.under = now;
            ask(a);
            return;
        }
        Job j = Job.start(this, uris);
        sheet = j;
        slid = false;
        show();
    }

    /** Asks for app files with Android's own picker: one app file, or its APKs, with expansion files. */
    private void pick() {
        Intent i = new Intent(Intent.ACTION_OPEN_DOCUMENT).addCategory(Intent.CATEGORY_OPENABLE).setType("*/*")
                .putExtra(Intent.EXTRA_ALLOW_MULTIPLE, true);
        startActivityForResult(i, PICK);
    }

    @Override
    protected void onActivityResult(int request, int result, Intent data) {
        super.onActivityResult(request, result, data);
        if (result != RESULT_OK || data == null) {
            // No file for the key: nothing was exported, and nothing waits for one.
            if (request == EXPORT) {
                pendingExport = null;
            }
            return;
        }
        List<Uri> uris = new ArrayList<Uri>();
        ClipData clip = data.getClipData();
        if (clip != null) {
            for (int i = 0; i < clip.getItemCount(); i++) {
                uris.add(clip.getItemAt(i).getUri());
            }
        } else if (data.getData() != null) {
            uris.add(data.getData());
        }
        if (uris.isEmpty()) {
            return;
        }
        Job j = Job.current(this);
        switch (request) {
            case PICK:
                begin(uris);
                break;
            case SAVE:
                // The file it was picked for may be gone, as Android empties an app's cache.
                if (j == null || !j.go(Job.TO_FILE, uris.get(0))) {
                    Picked.unused(this, uris.get(0));
                }
                break;
            case EXPORT:
                // The password was asked already; the file is the one Android's picker made for it.
                if (pendingExport != null) {
                    Ask a = pendingExport;
                    pendingExport = null;
                    a.uri = uris.get(0);
                    runKey(a);
                } else {
                    // Android ended the app meanwhile: the password is gone with it, and there is nothing to write.
                    Picked.unused(this, uris.get(0));
                    ask(Ask.message(Say.t("failed_export"), Say.t("export_ended"), false));
                }
                break;
            case IMPORT:
                ask(new Ask(Ask.IMPORT, uris.get(0)));
                break;
            default:
        }
    }

    // ---- drawing

    /** Draws the page, the bar, the button and the sheet, for what is there now. */
    private void show() {
        if (p == null) {
            return;
        }
        root = new FrameLayout(this);
        View content = page();
        root.addView(content, new FrameLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT));
        View bar = bar();
        root.addView(bar, new FrameLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT, Gravity.TOP));
        View button = null;
        if (page == APPS) {
            button = importButton();
            FrameLayout.LayoutParams lp = new FrameLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT,
                    Gravity.BOTTOM | Gravity.END);
            root.addView(button, lp);
        }
        under.clear();
        under.add(content);
        under.add(bar);
        if (button != null) {
            under.add(button);
        }
        sheetLayer = new FrameLayout(this);
        root.addView(sheetLayer, new FrameLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT));
        root.setOnApplyWindowInsetsListener(new Insets(this, bar, content, button));
        setContentView(root);
        showSheet();
    }

    /** Keeps what is drawn clear of the bars and a cut-out. */
    private static final class Insets implements View.OnApplyWindowInsetsListener {
        private final Home home;
        private final View bar, content, button;

        Insets(Home home, View bar, View content, View button) {
            this.home = home;
            this.bar = bar;
            this.content = content;
            this.button = button;
        }

        @Override
        public WindowInsets onApplyWindowInsets(View v, WindowInsets in) {
            android.graphics.Insets i = in.getInsets(WindowInsets.Type.systemBars() | WindowInsets.Type.displayCutout() | WindowInsets.Type.ime());
            home.insets = new int[] {i.left, i.top, i.right, i.bottom};
            home.keyboard = in.isVisible(WindowInsets.Type.ime());
            Parts p = home.p;
            // The mark, or Back's face, and Settings' face where the cards' faces begin and end, 20 dp in.
            int pad = p.dp(Parts.PILL_PAD);
            bar.setPadding(i.left + (home.page == APPS ? p.dp(20) : p.dp(20) - pad), i.top + p.dp(12), i.right + p.dp(20) - pad, p.dp(12));
            // The page starts under the bar and ends above the button, once the bar has its height.
            bar.post(new Pad(home, bar, content, button));
            if (button != null) {
                FrameLayout.LayoutParams lp = (FrameLayout.LayoutParams) button.getLayoutParams();
                // Its face ends with the cards', 20 dp in, past the margin its shadow takes.
                lp.setMargins(0, 0, i.right + p.dp(20) - p.dp(6), i.bottom + p.dp(16));
                button.setLayoutParams(lp);
            }
            home.padSheet();
            return WindowInsets.CONSUMED;
        }
    }

    /** Pads the page by the bar's height and the button's. */
    private static final class Pad implements Runnable {
        private final Home home;
        private final View bar, content, button;

        Pad(Home home, View bar, View content, View button) {
            this.home = home;
            this.bar = bar;
            this.content = content;
            this.button = button;
        }

        @Override
        public void run() {
            // A list pads itself; a scrolling column pads its column.
            View body = content instanceof android.widget.ListView ? content : ((ViewGroup) content).getChildAt(0);
            int bottom = home.insets[3] + (button == null ? home.p.dp(24) : button.getHeight() + home.p.dp(28));
            body.setPadding(home.insets[0] + home.p.dp(12), bar.getHeight() + home.p.dp(4), home.insets[2] + home.p.dp(12), bottom);
        }
    }

    /** The bar along the top: the mark, the name and version, and what this phone runs; Settings, or Back on a page. */
    private View bar() {
        LinearLayout r = p.row();
        r.setBackground(new Parts.Frost(look, false, Math.max(1, p.dp(1) / 2f), 0));
        // The pills' shadows reach out of the bar.
        r.setClipChildren(false);
        r.setClipToPadding(false);
        if (page == APPS) {
            LinearLayout names = p.column();
            LinearLayout title = p.row();
            View mark = new View(this);
            mark.setBackground(new Soft.Mark(look.ink, look.brand));
            title.addView(mark, new LinearLayout.LayoutParams(p.dp(24), p.dp(24)));
            TextView name = p.text("arm32on64", 20, look.ink, true);
            name.setPadding(p.dp(10), 0, 0, 0);
            title.addView(name);
            // The version beside the name, as large as it reads.
            TextView v = p.line(version(), 14, look.onGlass, false);
            v.setPadding(p.dp(8), p.dp(3), 0, 0);
            title.addView(v);
            // Where it does not fit whole, as on a narrow phone: not cut into a few digits, and Settings says it.
            v.post(new Whole(v));
            names.addView(title);
            boolean native32 = Phone.runs32();
            LinearLayout state = p.state(Say.t(native32 ? "phone_32" : "phone_64"), native32 ? p.good : look.brand, 13);
            state.setPadding(0, p.dp(6), 0, 0);
            names.addView(state);
            r.addView(names, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1));
            r.addView(p.pill(Say.t("settings"), look.ink, new Tap(this, Tap.SETTINGS, null)));
        } else {
            r.addView(p.pill("‹  " + Say.t("back"), look.ink, new Tap(this, Tap.BACK, null)));
            TextView title = p.line(Say.t(page == SETTINGS ? "settings" : page == LICENSES ? "licenses" : licenseTitle(license)), 18, look.ink, true);
            title.setPadding(p.dp(12), 0, 0, 0);
            r.addView(title, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1));
        }
        return r;
    }

    /** Takes a line of words away once it is laid out, where they do not fit on it whole. */
    private static final class Whole implements Runnable {
        private final TextView words;

        Whole(TextView words) {
            this.words = words;
        }

        @Override
        public void run() {
            android.text.Layout l = words.getLayout();
            if (l != null && l.getLineCount() > 0 && l.getEllipsisCount(0) > 0) {
                words.setVisibility(View.GONE);
            }
        }
    }

    /** This app's version, which is the command's. */
    private String version() {
        try {
            return getPackageManager().getPackageInfo(getPackageName(), 0).versionName;
        } catch (Exception e) {
            return "";
        }
    }

    /** The frosted button at the foot: what the app is for, in words. */
    private View importButton() {
        LinearLayout b = p.row();
        float shadow = p.dp(6);
        b.setBackground(new Parts.Frost(look, true, Math.max(1, p.dp(1) / 2f), shadow));
        int s = Math.round(shadow);
        b.setPadding(s + p.dp(18), s + p.dp(4), s + p.dp(22), s + p.dp(4));
        b.setMinimumHeight(p.dp(52) + 2 * s);
        View plus = new View(this);
        plus.setBackground(new Plus(look.brand, p.dp(2)));
        b.addView(plus, new LinearLayout.LayoutParams(p.dp(14), p.dp(14)));
        TextView t = p.text(Say.t("import"), 16, look.brand, true);
        t.setPadding(p.dp(10), 0, 0, 0);
        b.addView(t);
        b.setClickable(true);
        b.setFocusable(true);
        b.setContentDescription(Say.t("import"));
        b.setOnClickListener(new Tap(this, Tap.PICK, null));
        return b;
    }

    /** The page: the apps, the settings, the licenses or a license, in a scrolling column. */
    private View page() {
        if (page == TEXT) {
            return licenseText();
        }
        ScrollView scroll = new ScrollView(this);
        scroll.setClipToPadding(false);
        scroll.setFillViewport(true);
        scroll.setVerticalScrollBarEnabled(false);
        scroll.setOverScrollMode(View.OVER_SCROLL_NEVER);
        LinearLayout body = p.column();
        body.setClipChildren(false);
        body.setClipToPadding(false);
        scroll.addView(body, new FrameLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT));
        switch (page) {
            case SETTINGS:
                settings(body);
                break;
            case LICENSES:
                licenses(body);
                break;
            default:
                apps(body);
        }
        return scroll;
    }

    // ---- the apps

    /** The packed apps on this phone, as cards in a grid; a line where there are none. */
    private void apps(LinearLayout body) {
        List<Apps.App> all = Apps.list(this);
        TextView head = p.text(Say.t("packed_apps") + (all.isEmpty() ? "" : "  " + all.size()), 14, look.muted, true);
        head.setPadding(p.dp(12), p.dp(12), p.dp(12), p.dp(4));
        body.addView(head, Parts.wide());
        if (all.isEmpty()) {
            TextView none = p.text(Say.t("no_apps"), 16, look.muted, false);
            none.setGravity(Gravity.CENTER);
            none.setPadding(p.dp(24), p.dp(96), p.dp(24), p.dp(24));
            body.addView(none, Parts.wide());
            return;
        }
        int across = getResources().getConfiguration().screenWidthDp >= 600 ? 3 : 2;
        LinearLayout row = null;
        for (int i = 0; i < all.size(); i++) {
            if (i % across == 0) {
                row = p.row();
                row.setGravity(Gravity.TOP);
                row.setClipChildren(false);
                body.addView(row, Parts.wide());
            }
            LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1);
            row.addView(appCard(all.get(i)), lp);
        }
        // The last row's empty places keep the cards' width.
        while (all.size() % across != 0 && row != null && row.getChildCount() < across) {
            row.addView(new View(this), new LinearLayout.LayoutParams(0, 1, 1));
        }
    }

    /** One app: its icon, name and version, and how it runs here. */
    private View appCard(Apps.App a) {
        LinearLayout c = p.card();
        LinearLayout in = p.column();
        in.setPadding(p.dp(16), p.dp(14), p.dp(16), p.dp(16));
        ImageView icon = new ImageView(this);
        icon.setImageDrawable(a.icon);
        in.addView(icon, new LinearLayout.LayoutParams(p.dp(48), p.dp(48)));
        TextView name = p.line(a.label, 16, look.ink, true);
        name.setPadding(0, p.dp(12), 0, 0);
        in.addView(name, Parts.wide());
        TextView v = p.line(a.version, 14, look.muted, false);
        v.setPadding(0, p.dp(4), 0, 0);
        in.addView(v, Parts.wide());
        LinearLayout st = runs(a, 13);
        st.setPadding(0, p.dp(10), 0, 0);
        in.addView(st, Parts.wide());
        c.addView(in, Parts.wide());
        c.setClickable(true);
        c.setFocusable(true);
        c.setContentDescription(a.label + ", " + a.version);
        c.setOnClickListener(new Tap(this, Tap.APP, a));
        return c;
    }

    /** How an app runs on this phone, as a dot and words. */
    private LinearLayout runs(Apps.App a, float sp) {
        if (a.native32) {
            return p.state(Say.t("runs_native"), p.good, sp);
        }
        if (!a.owner) {
            return p.state(Say.t("runs_older"), look.warn, sp);
        }
        return p.state(Say.t("runs_runtime"), look.brand, sp);
    }

    // ---- the settings

    private void settings(LinearLayout body) {
        Map<String, Object> key = keyInfo();
        LinearLayout k = p.card();
        TextView kt = p.text(Say.t("key"), 14, look.muted, true);
        kt.setPadding(p.dp(16), p.dp(12), p.dp(16), p.dp(2));
        k.addView(kt, Parts.wide());
        if (Json.flag(key, "exists")) {
            // Under its name, the width of the card: four groups of four to a line, however large the words.
            k.addView(p.factBelow(Say.t("fingerprint"), Say.fingerprint(Json.text(key, "fingerprint"))), Parts.wide());
            k.addView(p.rule(), p.ruleParams());
            k.addView(p.fact(Say.t("here_since"), Say.date(Json.text(key, "created"))), Parts.wide());
        } else {
            k.addView(p.fact(Say.t("fingerprint"), Say.t("no_key")), Parts.wide());
        }
        k.addView(p.rule(), p.ruleParams());
        k.addView(p.item(Say.t("export"), Say.t("export_under"), true, true, new Tap(this, Tap.EXPORT, null)), Parts.wide());
        k.addView(p.rule(), p.ruleParams());
        k.addView(p.item(Say.t("import_key"), Say.t("import_under"), true, true, new Tap(this, Tap.IMPORT, null)), Parts.wide());
        body.addView(k, Parts.wide());
        // The keys an import replaced, which still sign the apps installed with them, each to export.
        List<File> keys = Key.all(this);
        if (keys.size() > 1) {
            List<Apps.App> apps = Apps.list(this);
            body.addView(p.gap(4));
            LinearLayout e = p.card();
            TextView et = p.text(Say.t("earlier_keys"), 14, look.muted, true);
            et.setPadding(p.dp(16), p.dp(12), p.dp(16), p.dp(2));
            e.addView(et, Parts.wide());
            for (int i = 1; i < keys.size(); i++) {
                File f = keys.get(i);
                List<String> signs = new ArrayList<String>();
                for (Apps.App a : apps) {
                    if (f.equals(a.key)) {
                        signs.add(a.label);
                    }
                }
                e.addView(p.rule(), p.ruleParams());
                e.addView(p.item(Say.t("export") + "  " + Key.fingerprint(f).substring(0, 16), Say.signs(signs), true, true,
                        new Tap(this, Tap.EXPORT, f)), Parts.wide());
            }
            body.addView(e, Parts.wide());
        }
        body.addView(p.gap(4));
        LinearLayout l = p.card();
        l.addView(p.item(Say.t("language"), Say.t("language_now"), true, true, new Tap(this, Tap.LANGUAGE, null)), Parts.wide());
        body.addView(l, Parts.wide());
        body.addView(p.gap(4));
        LinearLayout ab = p.card();
        TextView at = p.text(Say.t("about"), 14, look.muted, true);
        at.setPadding(p.dp(16), p.dp(12), p.dp(16), p.dp(2));
        ab.addView(at, Parts.wide());
        ab.addView(p.fact(Say.t("version"), version()), Parts.wide());
        ab.addView(p.rule(), p.ruleParams());
        ab.addView(p.fact(Say.t("this_phone"), Say.phone(Phone.packAbi(), Phone.runs32())), Parts.wide());
        ab.addView(p.rule(), p.ruleParams());
        ab.addView(p.item(Say.t("licenses"), Say.t("licenses_under"), true, true, new Tap(this, Tap.LICENSES, null)), Parts.wide());
        ab.addView(p.rule(), p.ruleParams());
        ab.addView(p.item(Say.t("source"), "github.com/kanggu12/arm32on64", true, true, new Tap(this, Tap.SOURCE, null)), Parts.wide());
        body.addView(ab, Parts.wide());
    }

    /** What the command says of the key: whether there is one, its fingerprint and when it was made. */
    private Map<String, Object> keyInfo() {
        try {
            Tool t = new Tool(new File(getApplicationInfo().nativeLibraryDir), getFilesDir(), getCacheDir());
            return t.run(Tool.args("key", "show", "--json"), null, null).json();
        } catch (Exception e) {
            Log.w(TAG, "key show", e);
            return Json.object(null);
        }
    }

    /** The licenses: arm32on64's own, and those of what it carries. */
    private void licenses(LinearLayout body) {
        LinearLayout c = p.card();
        String[] files = Notices.FILES;
        for (int i = 0; i < files.length; i++) {
            if (i > 0) {
                c.addView(p.rule(), p.ruleParams());
            }
            c.addView(p.item(licenseTitle(files[i]), Say.t("license_" + i), true, true, new Tap(this, Tap.LICENSE, files[i])), Parts.wide());
        }
        body.addView(c, Parts.wide());
    }

    private String licenseTitle(String file) {
        String[] files = Notices.FILES;
        for (int i = 0; i < files.length; i++) {
            if (files[i].equals(file)) {
                return Say.t("license_title_" + i);
            }
        }
        return "";
    }

    /**
     * One license's text, as it is, on an opaque surface: a list of its parts, laid out as they come into sight, as the
     * notices of the Android libraries run to many thousand lines.
     */
    private View licenseText() {
        android.widget.ListView list = new android.widget.ListView(this);
        list.setDivider(null);
        list.setClipToPadding(false);
        list.setVerticalScrollBarEnabled(false);
        list.setOverScrollMode(View.OVER_SCROLL_NEVER);
        list.setSelector(new ColorDrawable(Color.TRANSPARENT));
        list.setAdapter(new Text(this, Notices.read(this, license)));
        return list;
    }

    /** The parts of a license, each a block of monospaced words on the card's color. */
    private static final class Text extends android.widget.BaseAdapter {
        private final Home home;
        private final List<String> parts;

        Text(Home home, List<String> parts) {
            this.home = home;
            this.parts = parts;
        }

        @Override
        public int getCount() {
            return parts.size();
        }

        @Override
        public Object getItem(int i) {
            return parts.get(i);
        }

        @Override
        public long getItemId(int i) {
            return i;
        }

        @Override
        public View getView(int i, View old, ViewGroup parent) {
            TextView t = old instanceof TextView ? (TextView) old : home.p.text("", 12, home.look.ink, false);
            t.setTypeface(android.graphics.Typeface.MONOSPACE);
            t.setText(parts.get(i));
            t.setBackgroundColor(home.look.surface);
            t.setPadding(home.p.dp(16), i == 0 ? home.p.dp(16) : 0, home.p.dp(16), i == parts.size() - 1 ? home.p.dp(16) : 0);
            return t;
        }
    }

    // ---- sheets

    /** Opens a question's sheet. */
    void ask(Ask a) {
        sheet = a;
        slid = false;
        showSheet();
    }

    /** Draws the sheet open, if any, over a dim page; it slides in the first time. */
    private void showSheet() {
        if (sheetLayer == null) {
            return;
        }
        sheetLayer.removeAllViews();
        foot = null;
        stepRows.clear();
        shownStage = -1;
        if (sheet == null) {
            sheetLayer.setClickable(false);
            blur(false);
            return;
        }
        blur(true);
        View scrim = new View(this);
        scrim.setBackgroundColor(Look.alpha(0xFF000000, look.dim));
        scrim.setOnClickListener(new Tap(this, Tap.OUTSIDE, null));
        // A tap beside the sheet closes it; for what reads aloud, Close does, which the sheet has.
        scrim.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO);
        sheetLayer.addView(scrim, new FrameLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT));
        // At most most of the screen, the page above in sight; the rows scroll within, under the head, never over it.
        LinearLayout s = new Capped(this);
        s.setOrientation(LinearLayout.VERTICAL);
        Soft.Glass glass = new Soft.Glass(look, true, p.dp(28), Math.max(1, p.dp(1) / 2f));
        // Over a blur: its lighter tint.
        glass.blurred(true);
        s.setBackground(glass);
        // Clicks on the sheet stay on it.
        s.setClickable(true);
        Configuration c = getResources().getConfiguration();
        FrameLayout.LayoutParams lp = new FrameLayout.LayoutParams(c.screenWidthDp > 600 ? p.dp(600) : ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.WRAP_CONTENT, Gravity.BOTTOM | Gravity.CENTER_HORIZONTAL);
        ScrollView scroll = new ScrollView(this);
        scroll.setVerticalScrollBarEnabled(false);
        scroll.setOverScrollMode(View.OVER_SCROLL_NEVER);
        LinearLayout body = p.column();
        body.setClipChildren(false);
        body.setClipToPadding(false);
        // The column of the sheet's rows, whose cards a field over the keyboard brings into sight (Typing).
        body.setTag("rows");
        scroll.addView(body, new FrameLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT));
        if (sheet instanceof Job) {
            importSheet(s, body, (Job) sheet);
        } else if (sheet instanceof Apps.App) {
            appSheet(s, body, (Apps.App) sheet);
        } else if (sheet instanceof Ask) {
            askSheet(s, body, (Ask) sheet);
        }
        // The rows give way when the sheet is at its most.
        LinearLayout.LayoutParams sp = new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT, 1);
        s.addView(scroll, sp);
        // The buttons the sheet is for, under its rows, as its head is over them: on a small screen the rows scroll
        // between the two, and the action is always in sight.
        if (foot != null) {
            s.addView(foot, Parts.wide());
        }
        s.setLayoutParams(lp);
        sheetLayer.addView(s, lp);
        s.setTag("sheet");
        padSheet();
        if (!slid) {
            slid = true;
            // From below its edge, and the dim in with it.
            s.setTranslationY(p.dp(400));
            s.animate().translationY(0).setDuration(260).setInterpolator(new android.view.animation.DecelerateInterpolator(2f)).start();
            scrim.setAlpha(0);
            scrim.animate().alpha(1).setDuration(200).start();
        }
    }

    /**
     * Blurs what lies under the sheet, or not: the sheet is frosted glass, as the panel is over a game, and its words read
     * on the blur. The tint of the glass is the panel's for a blur behind it.
     */
    private void blur(boolean on) {
        android.graphics.RenderEffect e = on ? android.graphics.RenderEffect.createBlurEffect(p.dp(24), p.dp(24),
                android.graphics.Shader.TileMode.CLAMP) : null;
        for (View v : under) {
            v.setRenderEffect(e);
            // Out of reach of what reads the screen aloud while a sheet is over it, as it is of a finger.
            v.setImportantForAccessibility(on ? View.IMPORTANT_FOR_ACCESSIBILITY_NO_HIDE_DESCENDANTS : View.IMPORTANT_FOR_ACCESSIBILITY_AUTO);
        }
    }

    /** The most of the screen's height a sheet takes: the page stays in sight above it, or the status bar over a keyboard. */
    private int most() {
        int screen = getResources().getDisplayMetrics().heightPixels;
        return keyboard && sheetLayer.getHeight() > 0 ? sheetLayer.getHeight() - insets[1] - p.dp(8) : Math.round(screen * 0.88f);
    }

    /** A column no taller than a sheet may be, whose rows scroll within it. */
    private static final class Capped extends LinearLayout {
        private final Home home;

        Capped(Home home) {
            super(home);
            this.home = home;
        }

        @Override
        protected void onMeasure(int width, int height) {
            // As tall as it would be, when padSheet asks.
            if (MeasureSpec.getMode(height) == MeasureSpec.UNSPECIFIED) {
                super.onMeasure(width, height);
                return;
            }
            super.onMeasure(width, MeasureSpec.makeMeasureSpec(Math.min(MeasureSpec.getSize(height), home.most()), MeasureSpec.AT_MOST));
        }
    }

    /**
     * Brings the field that is typed in into sight, once the sheet has its new size over the keyboard, and the rest of
     * its card under it as far as there is room: the second password under the first, and what is said of them.
     */
    private static final class Typing implements Runnable, View.OnFocusChangeListener {
        private final Home home;
        private final View field;

        Typing(Home home, View field) {
            this.home = home;
            this.field = field;
        }

        @Override
        public void run() {
            // The card the field lies in: the column of the sheet's rows holds it.
            View card = field;
            while (card.getParent() instanceof View && !"rows".equals(((View) card.getParent()).getTag())) {
                card = (View) card.getParent();
            }
            android.graphics.Rect r = new android.graphics.Rect();
            field.getDrawingRect(r);
            if (card != field && card.getParent() instanceof View) {
                ((ViewGroup) card).offsetDescendantRectToMyCoords(field, r);
                // From the field down to the card's end; where that is more than there is room for, the field comes first.
                r.bottom = card.getHeight();
                card.requestRectangleOnScreen(r, true);
                return;
            }
            field.requestRectangleOnScreen(r, true);
        }

        /** A field that gets the focus while the keyboard is up, as the second password does from the first. */
        @Override
        public void onFocusChange(View v, boolean has) {
            if (has && home.keyboard) {
                v.post(new Typing(home, v));
            }
        }
    }

    /** Takes the keyboard's own key on a sheet's last field for the sheet's button: Export, or Import. */
    private static final class Go implements TextView.OnEditorActionListener {
        private final Home home;
        private final Ask ask;

        Go(Home home, Ask ask) {
            this.home = home;
            this.ask = ask;
        }

        @Override
        public boolean onEditorAction(TextView v, int action, android.view.KeyEvent e) {
            if (action != EditorInfo.IME_ACTION_DONE) {
                return false;
            }
            home.key(ask);
            return true;
        }
    }

    /**
     * Keeps the sheet's foot clear of the navigation bar and the keyboard. Where the keyboard leaves too little room for a
     * sheet's fields, as on a small screen with large words, what is around them gives way, a step at a time, for as long
     * as the keyboard is up: the words under the title, then the title's second line, then the room around each field,
     * then the head itself, which Back brings back with the keyboard's going. The fields and the button stay.
     */
    void padSheet() {
        if (sheetLayer == null) {
            return;
        }
        View s = sheetLayer.findViewWithTag("sheet");
        if (s != null) {
            // A sheet narrower than the window stands apart from its edges, and from a cut-out there.
            boolean full = getResources().getConfiguration().screenWidthDp <= 600;
            s.setPadding(full ? insets[0] : 0, 0, full ? insets[2] : 0, insets[3] + p.dp(12));
            if (sheet instanceof Ask) {
                roomForFields((ViewGroup) s, full ? sheetLayer.getWidth() : p.dp(600));
            }
            View field = keyboard ? s.findFocus() : null;
            if (field != null) {
                field.post(new Typing(this, field));
            }
        }
    }

    /** Lays a question's sheet out as it is, then, while the keyboard is up and it does not fit, closer, step by step. */
    private void roomForFields(ViewGroup s, int width) {
        View words = s.findViewWithTag("words");
        View title = s.findViewWithTag("title");
        View head = s.findViewWithTag("head");
        List<View> rows = new ArrayList<View>();
        tagged(s, "field", rows);
        // As it is drawn without the keyboard.
        if (head != null) {
            head.setVisibility(View.VISIBLE);
        }
        if (words != null) {
            words.setVisibility(View.VISIBLE);
        }
        if (title instanceof TextView) {
            ((TextView) title).setMaxLines(2);
        }
        for (View f : rows) {
            ((View) f.getParent()).setPadding(p.dp(12), p.dp(10), p.dp(12), p.dp(10));
            f.setPadding(p.dp(14), p.dp(12), p.dp(14), p.dp(12));
        }
        if (!keyboard || width <= 0) {
            return;
        }
        for (int step = 0; step < 4 && tall(s, width); step++) {
            if (step == 0 && words != null) {
                words.setVisibility(View.GONE);
            } else if (step == 1 && title instanceof TextView) {
                ((TextView) title).setMaxLines(1);
            } else if (step == 2) {
                // Closer, and still a touch target's height, which each field keeps.
                for (View f : rows) {
                    ((View) f.getParent()).setPadding(p.dp(12), p.dp(3), p.dp(12), p.dp(3));
                    f.setPadding(p.dp(14), p.dp(6), p.dp(14), p.dp(6));
                }
            } else if (step == 3 && head != null) {
                // The title and Close, seen before the field was tapped: what is typed comes first.
                head.setVisibility(View.GONE);
            }
        }
    }

    /** Whether a sheet as it is laid out now is taller than a sheet may be. */
    private boolean tall(ViewGroup s, int width) {
        s.measure(View.MeasureSpec.makeMeasureSpec(width, View.MeasureSpec.EXACTLY), View.MeasureSpec.makeMeasureSpec(0, View.MeasureSpec.UNSPECIFIED));
        return s.getMeasuredHeight() > most();
    }

    /** The views under one that have a tag, in their order. */
    private static void tagged(View v, String tag, List<View> out) {
        if (tag.equals(v.getTag())) {
            out.add(v);
        }
        if (v instanceof ViewGroup) {
            for (int i = 0; i < ((ViewGroup) v).getChildCount(); i++) {
                tagged(((ViewGroup) v).getChildAt(i), tag, out);
            }
        }
    }

    /** The head of a sheet: an icon, a title and the words under it, and Close. */
    private View sheetHead(Drawable icon, String title, String under, boolean close) {
        LinearLayout r = p.row();
        // Found by roomForFields, which lets it give way over the keyboard where nothing else would make room.
        r.setTag("head");
        int pad = p.dp(Parts.PILL_PAD);
        // The faces of its pills end where the cards' end, 20 dp in.
        r.setPadding(p.dp(20), p.dp(18) - pad, p.dp(20) - pad, p.dp(6));
        r.setClipChildren(false);
        r.setClipToPadding(false);
        if (icon != null) {
            ImageView i = new ImageView(this);
            i.setImageDrawable(icon);
            r.addView(i, new LinearLayout.LayoutParams(p.dp(48), p.dp(48)));
        }
        LinearLayout names = p.column();
        names.setPadding(icon == null ? 0 : p.dp(14), 0, p.dp(12), 0);
        TextView t = p.text(title, 19, look.ink, true);
        t.setTag("title");
        t.setMaxLines(2);
        // Cut with an ellipsis where it is given fewer lines, as over the keyboard on a small screen.
        t.setEllipsize(android.text.TextUtils.TruncateAt.END);
        names.addView(t, Parts.wide());
        if (under != null && !under.isEmpty()) {
            TextView u = p.text(under, 14, look.onGlass, false);
            u.setTag("words");
            u.setMaxLines(3);
            u.setPadding(0, p.dp(5), 0, 0);
            names.addView(u, Parts.wide());
        }
        r.addView(names, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1));
        if (close) {
            r.addView(p.pill(Say.t("close"), look.ink, new Tap(this, Tap.CLOSE, null)));
        }
        return r;
    }

    /** A sheet's cards, with room for their shadows. */
    private LinearLayout sheetBody(LinearLayout body) {
        body.setPadding(p.dp(12), p.cardFace().room(), p.dp(12), p.dp(4));
        return body;
    }

    /** The pills at a sheet's foot, the action it is for last, at the right; the sheet puts them under its rows. */
    private View actions(View... pills) {
        Parts.Pills r = new Parts.Pills(this, p.dp(4));
        // The faces end where the cards' end, 20 dp in, and where the head's Close ends: a pill's face lies its shadow's
        // margin inside it.
        int in = p.dp(20) - p.dp(Parts.PILL_PAD);
        r.setPadding(in, p.dp(6), in, 0);
        r.setClipChildren(false);
        r.setClipToPadding(false);
        for (View v : pills) {
            if (v != null) {
                r.addView(v);
            }
        }
        return r;
    }

    // ---- the import sheet

    /** An app on its way in: what it is, then its steps, then how it ended. */
    private void importSheet(LinearLayout s, LinearLayout body, Job j) {
        shownStage = j.stage;
        Map<String, Object> info = j.info;
        Drawable icon = j.icon != null ? Drawable.createFromPath(j.icon.getPath()) : null;
        if (icon == null && j.installed() != null) {
            // An icon drawn as a vector, which the command cannot give: the one of the app installed.
            try {
                icon = getPackageManager().getApplicationIcon(j.pkg());
            } catch (Exception e) {
                icon = null;
            }
        }
        if (icon == null && j.input != null && Names.kind(j.input.getName()).equals("apk")) {
            // Or Android's reading of the file itself, which draws vectors too.
            icon = archiveIcon(j.input);
        }
        if (info == null) {
            // Still reading the file, or it could not be read.
            boolean failed = j.stage == Job.FAILED;
            s.addView(sheetHead(null, failed ? Say.t("failed_read") : Say.t("reading"), j.source, true));
            sheetBody(body);
            LinearLayout c = p.card();
            if (failed) {
                c.addView(message(j.error, p.fail, true), Parts.wide());
            } else {
                c.addView(stepRow(j, "Reading", Say.t("step_reading")), Parts.wide());
            }
            body.addView(c, Parts.wide());
            update(j);
            return;
        }
        String label = Json.text(info, "label");
        String version = Say.version(Json.text(info, "version_name"), Json.number(info, "version_code"));
        // Close gives up an install that waits for Android's question; a pack has Stop, and a copy goes on to its end.
        s.addView(sheetHead(icon, label.isEmpty() ? j.pkg() : label, version, j.stage != Job.PACKING && j.stage != Job.COPYING));
        sheetBody(body);
        switch (j.stage) {
            case Job.READY:
                about(body, j, info);
                break;
            case Job.DONE:
                done(body, j);
                break;
            case Job.FAILED:
                failed(body, j);
                break;
            default:
                steps(body, j);
        }
        update(j);
    }

    /** The icon of an APK file as Android reads it, or null. */
    private Drawable archiveIcon(File apk) {
        try {
            android.content.pm.PackageInfo pi = getPackageManager().getPackageArchiveInfo(apk.getPath(), 0);
            if (pi == null || pi.applicationInfo == null) {
                return null;
            }
            // Its resources are read from the file.
            pi.applicationInfo.sourceDir = apk.getPath();
            pi.applicationInfo.publicSourceDir = apk.getPath();
            return pi.applicationInfo.loadIcon(getPackageManager());
        } catch (Exception e) {
            return null;
        }
    }

    /** What the app is, what packing will do, and the buttons for it. */
    private void about(LinearLayout body, Job j, Map<String, Object> info) {
        LinearLayout c = p.card();
        c.addView(p.fact(Say.t("package"), Say.breakable(j.pkg())), Parts.wide());
        c.addView(p.rule(), p.ruleParams());
        c.addView(p.fact(Say.t("size"), Say.size(Json.number(info, "size_bytes"))), Parts.wide());
        c.addView(p.rule(), p.ruleParams());
        List<String> abis = Json.texts(info, "abis");
        c.addView(p.fact(Say.t("native_code"), abis.isEmpty() ? Say.t("none") : join(abis)), Parts.wide());
        c.addView(p.rule(), p.ruleParams());
        c.addView(p.fact(Say.t("engine"), Say.engine(Json.text(info, "engine"))), Parts.wide());
        List<String> splits = Json.texts(info, "splits");
        if (!splits.isEmpty()) {
            c.addView(p.rule(), p.ruleParams());
            c.addView(p.fact(Say.t("splits"), Say.count(splits.size(), "apks")), Parts.wide());
        }
        List<String> obbs = Json.texts(info, "obbs");
        if (!obbs.isEmpty()) {
            c.addView(p.rule(), p.ruleParams());
            c.addView(p.fact(Say.t("obbs"), Say.breakable(join(obbs))), Parts.wide());
        }
        body.addView(c, Parts.wide());
        // What it means here, in color.
        String verdict = Verdict.of(info);
        LinearLayout v = p.card();
        int color = Verdict.NEEDS.equals(verdict) || Verdict.PACKED.equals(verdict) ? look.brand
                : Verdict.AS_IS.equals(verdict) ? p.good : Verdict.CANNOT.equals(verdict) ? p.fail : look.muted;
        LinearLayout says = p.row();
        says.setGravity(Gravity.TOP);
        says.setPadding(p.dp(16), p.dp(14), p.dp(16), p.dp(14));
        View d = p.dot(color);
        ((LinearLayout.LayoutParams) d.getLayoutParams()).topMargin = p.dp(6);
        says.addView(d);
        LinearLayout words = p.column();
        words.addView(p.text(Say.t("verdict_" + verdict), 16, look.ink, true), Parts.wide());
        TextView why = p.text(Say.verdict(verdict, Json.text(info, "packed_by"), Phone.runs32()), 14, look.muted, false);
        why.setPadding(0, p.dp(5), 0, 0);
        words.addView(why, Parts.wide());
        says.addView(words, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1));
        v.addView(says, Parts.wide());
        // An app of that name here already: updated with its data, where it was signed with the same key.
        PackageInfo there = j.installed();
        if (there != null && (Verdict.NEEDS.equals(verdict) || Verdict.PACKED.equals(verdict) || Verdict.AS_IS.equals(verdict))) {
            v.addView(p.rule(), p.ruleParams());
            boolean ours = Key.forApp(this, j.pkg()) != null;
            String w = Say.installed(there.versionName, ours, Verdict.AS_IS.equals(verdict));
            LinearLayout row = p.row();
            row.setPadding(p.dp(16), p.dp(12), p.dp(16), p.dp(14));
            row.addView(p.text(w, 14, ours ? look.muted : look.warn, false), Parts.wide());
            v.addView(row, Parts.wide());
        }
        body.addView(v, Parts.wide());
        View primary = null, secondary = null;
        if (Verdict.NEEDS.equals(verdict) || Verdict.PACKED.equals(verdict)) {
            secondary = p.pill(Say.t("save_packed"), look.ink, new Tap(this, Tap.SAVE, j));
            primary = p.pill(Say.t("pack_install"), look.brand, new Tap(this, Tap.PACK, j));
        } else if (Verdict.AS_IS.equals(verdict)) {
            primary = p.pill(Say.t("install_as_is"), look.brand, new Tap(this, Tap.AS_IS, j));
        }
        foot = actions(secondary, primary);
    }

    /** The steps of the work, each with where it is, and a bar under the one that runs. */
    private void steps(LinearLayout body, Job j) {
        LinearLayout c = p.card();
        String[][] all = Steps.of(j.mode, !Json.texts(j.info, "obbs").isEmpty());
        for (int i = 0; i < all.length; i++) {
            if (i > 0) {
                c.addView(p.rule(), p.ruleParams());
            }
            c.addView(stepRow(j, all[i][0], Say.t(all[i][1])), Parts.wide());
        }
        body.addView(c, Parts.wide());
        if (j.stage == Job.PACKING) {
            foot = actions(p.pill(Say.t("stop"), look.ink, new Tap(this, Tap.STOP, j)));
        } else if (j.stage == Job.INSTALLING) {
            TextView w = p.text(Say.t("confirm"), 14, look.onGlass, false);
            w.setPadding(p.dp(20), p.dp(10), p.dp(20), 0);
            body.addView(w, Parts.wide());
        }
    }

    /** A row of a step: its mark, its words, how far it is, and its bar. */
    private View stepRow(Job j, String step, String words) {
        StepRow r = new StepRow(step);
        LinearLayout col = p.column();
        col.setPadding(p.dp(16), p.dp(14), p.dp(16), p.dp(14));
        LinearLayout top = p.row();
        r.mark = new View(this);
        top.addView(r.mark, new LinearLayout.LayoutParams(p.dp(20), p.dp(20)));
        r.words = p.text(words, 16, look.ink, true);
        r.words.setPadding(p.dp(12), 0, p.dp(8), 0);
        top.addView(r.words, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1));
        r.amount = p.text("", 14, look.muted, false);
        top.addView(r.amount);
        col.addView(top, Parts.wide());
        r.bar = new View(this);
        r.barFace = new Parts.Bar(p);
        r.bar.setBackground(r.barFace);
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, p.dp(6));
        lp.topMargin = p.dp(10);
        lp.leftMargin = p.dp(32);
        col.addView(r.bar, lp);
        stepRows.add(r);
        return col;
    }

    /** One step's views. */
    private static final class StepRow {
        final String step;
        View mark, bar;
        TextView words, amount;
        Parts.Bar barFace;
        int state = -1;

        StepRow(String step) {
            this.step = step;
        }
    }

    /** Sets each step's mark, amount and bar to where the job is. */
    private void update(Job j) {
        int at = -1;
        for (int i = 0; i < stepRows.size(); i++) {
            if (Steps.same(stepRows.get(i).step, j.step)) {
                at = i;
            }
        }
        boolean over = j.stage == Job.DONE;
        for (int i = 0; i < stepRows.size(); i++) {
            StepRow r = stepRows.get(i);
            int state = over || i < at ? Parts.Mark.DONE : i == at ? Parts.Mark.RUNNING : Parts.Mark.WAITING;
            if (state != r.state) {
                r.state = state;
                r.mark.setBackground(new Parts.Mark(p, state));
                r.words.setTextColor(state == Parts.Mark.WAITING ? look.muted : look.ink);
            }
            boolean running = state == Parts.Mark.RUNNING;
            r.bar.setVisibility(running ? View.VISIBLE : View.GONE);
            r.amount.setText(running ? Say.amount(j.done, j.total, j.bytes) : "");
            if (running) {
                r.barFace.set(j.total > 0 ? (float) j.done / j.total : -1);
            }
        }
    }

    /** How the work ended well: installed, updated or saved, and what packing changed. */
    private void done(LinearLayout body, Job j) {
        LinearLayout c = p.card();
        String said = j.mode == Job.TO_FILE ? Say.t("saved") : j.updated ? Say.t("updated") : Say.t("installed");
        c.addView(outcome(said, p.good), Parts.wide());
        List<String> changes = j.packed == null ? new ArrayList<String>() : Json.texts(j.packed, "changes");
        for (String ch : changes) {
            c.addView(listed(ch), Parts.wide());
        }
        if (!j.obbsCopied.isEmpty()) {
            c.addView(listed(Say.count(j.obbsCopied.size(), "obbs_copied")), Parts.wide());
        }
        c.addView(p.gap(6));
        body.addView(c, Parts.wide());
        View open = j.mode == Job.TO_FILE ? null : p.pill(Say.t("open"), look.brand, new Tap(this, Tap.OPEN_NEW, j.pkg()));
        foot = actions(p.pill(Say.t("done"), look.ink, new Tap(this, Tap.CLOSE, null)), open);
    }

    /** A line of a list: a dot, and words that wrap under themselves, as far in as the outcome's words. */
    private View listed(String words) {
        LinearLayout r = p.row();
        r.setGravity(Gravity.TOP);
        r.setPadding(p.dp(16), 0, p.dp(16), p.dp(8));
        View d = p.dot(look.muted);
        LinearLayout.LayoutParams lp = (LinearLayout.LayoutParams) d.getLayoutParams();
        lp.width = p.dp(4);
        lp.height = p.dp(4);
        lp.leftMargin = p.dp(9);
        lp.rightMargin = p.dp(21);
        lp.topMargin = p.dp(8);
        r.addView(d);
        r.addView(p.text(words, 14, look.muted, false), new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1));
        return r;
    }

    /** How the work ended badly: where, why, and the way back. */
    private void failed(LinearLayout body, Job j) {
        LinearLayout c = p.card();
        c.addView(outcome(Say.t("failed_" + (j.failedAt.isEmpty() ? "pack" : j.failedAt)), p.fail), Parts.wide());
        c.addView(message(j.error, look.ink, false), Parts.wide());
        body.addView(c, Parts.wide());
        foot = actions(p.pill(Say.t("again"), look.ink, new Tap(this, Tap.AGAIN, j)));
    }

    /** A line of how it ended, with its mark. */
    private View outcome(String words, int color) {
        LinearLayout r = p.row();
        r.setPadding(p.dp(16), p.dp(16), p.dp(16), p.dp(10));
        View m = new View(this);
        m.setBackground(new Parts.Mark(p, color == p.fail ? Parts.Mark.FAILED : Parts.Mark.DONE));
        r.addView(m, new LinearLayout.LayoutParams(p.dp(22), p.dp(22)));
        TextView t = p.text(words, 17, look.ink, true);
        t.setPadding(p.dp(12), 0, 0, 0);
        r.addView(t, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1));
        return r;
    }

    /** Words of the command or of Android, as they said them: alone in their card, or under a line of how it ended. */
    private View message(String words, int color, boolean alone) {
        TextView t = p.text(words, 15, color, false);
        t.setPadding(p.dp(16), p.dp(alone ? 14 : 4), p.dp(16), p.dp(16));
        return t;
    }

    @Override
    public void changed(Job j) {
        if (sheet != j) {
            return;
        }
        // A new stage is a new sheet; progress within one changes its rows.
        if (j.stage != shownStage) {
            showSheet();
        } else {
            update(j);
        }
    }

    /** Android's question whether to install, over this screen. */
    void confirm(Intent ask) {
        try {
            startActivity(ask);
        } catch (Exception e) {
            Log.w(TAG, "the install's question", e);
        }
    }

    // ---- an app installed

    /** An installed app: open it, its settings and a report where this phone's key signed it, or uninstall it. */
    private void appSheet(LinearLayout s, LinearLayout body, Apps.App a) {
        s.addView(sheetHead(a.icon, a.label, a.version, true));
        sheetBody(body);
        LinearLayout info = p.card();
        info.addView(p.fact(Say.t("package"), Say.breakable(a.pkg)), Parts.wide());
        info.addView(p.rule(), p.ruleParams());
        info.addView(p.fact(Say.t("packed_by"), "arm32on64 " + a.packedBy), Parts.wide());
        info.addView(p.rule(), p.ruleParams());
        LinearLayout runs = p.row();
        runs.setPadding(p.dp(16), p.dp(12), p.dp(16), p.dp(12));
        TextView rn = p.text(Say.t("runs"), 15, look.muted, false);
        runs.addView(rn, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 2));
        LinearLayout rs = runs(a, 15);
        rs.setGravity(Gravity.END | Gravity.CENTER_VERTICAL);
        runs.addView(rs, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 3));
        info.addView(runs, Parts.wide());
        info.addView(p.rule(), p.ruleParams());
        info.addView(p.fact(Say.t("signed"), Say.t(a.current ? "signed_here" : a.ours ? "signed_kept" : "signed_other")), Parts.wide());
        body.addView(info, Parts.wide());
        // Its panel and its reports, for the holder of its key, from a pack that lets it in.
        String why = !a.ours ? Say.t("why_other_key") : !a.owner ? Say.older(a.packedBy) : null;
        boolean can = why == null;
        LinearLayout act = p.card();
        act.addView(p.item(Say.t("app_settings"), can ? Say.t("app_settings_under") : why, true, can, new Tap(this, Tap.PANEL, a)), Parts.wide());
        act.addView(p.rule(), p.ruleParams());
        act.addView(p.item(Say.t("report"), can ? Say.t("report_under") : why, true, can, new Tap(this, Tap.REPORT, a)), Parts.wide());
        act.addView(p.rule(), p.ruleParams());
        act.addView(p.item(Say.t("uninstall"), Say.t("uninstall_under"), true, true, new Tap(this, Tap.UNINSTALL, a)), Parts.wide());
        body.addView(act, Parts.wide());
        foot = actions(p.pill(Say.t("open"), look.brand, new Tap(this, Tap.OPEN, a)));
    }

    // ---- questions: passwords, messages, Android's permission

    /** A question of the app's own, in a sheet. */
    static final class Ask {
        static final int EXPORT = 0, IMPORT = 1, MESSAGE = 2, ALLOW = 3, BUSY = 4;
        final int kind;
        /** The key's file chosen in Android's picker: for an import, before the password; for an export, after it. */
        Uri uri;
        /** What is typed in the password fields, kept while the sheet is drawn again. */
        String typed1 = "", typed2 = "";
        /** Whether a busy sheet may be closed, which stops its work, and whether it was. */
        boolean closable;
        volatile boolean cancelled;
        /** The sheet this one lies over, which is back when it is closed: an app's, or that of the file on its way in. */
        Object under;
        /** The key to export, one in use or kept; null for the one in use. And the password once it was given. */
        File key;
        String password;
        String title = "", text = "";
        boolean bad;
        /** What to do once the person allowed installing apps: one of the Job's modes, and the job it is for. */
        int then;
        Job job;

        Ask(int kind, Uri uri) {
            this.kind = kind;
            this.uri = uri;
        }

        static Ask message(String title, String text, boolean bad) {
            Ask a = new Ask(MESSAGE, null);
            a.title = title;
            a.text = text;
            a.bad = bad;
            return a;
        }
    }

    private EditText first, second;
    /** An export whose password was given, which waits for the file Android's picker makes. */
    private Ask pendingExport;

    private void askSheet(LinearLayout s, LinearLayout body, Ask a) {
        sheetBody(body);
        switch (a.kind) {
            case Ask.EXPORT:
            case Ask.IMPORT: {
                boolean export = a.kind == Ask.EXPORT;
                s.addView(sheetHead(null, Say.t(export ? "export_title" : "import_title"), Say.t(export ? "export_words" : "import_words"), true));
                // What an import does to the key in use, and to the apps it signed, before the password.
                if (!export && Key.file(this).isFile()) {
                    List<String> signs = new ArrayList<String>();
                    for (Apps.App app : Apps.list(this)) {
                        if (app.current) {
                            signs.add(app.label);
                        }
                    }
                    LinearLayout k = p.card();
                    k.addView(message(Say.kept(signs), look.ink, true), Parts.wide());
                    body.addView(k, Parts.wide());
                }
                LinearLayout c = p.card();
                first = field(Say.t("password"), a, 0);
                c.addView(fieldRow(first), Parts.wide());
                second = null;
                if (export) {
                    c.addView(p.rule(), p.ruleParams());
                    second = field(Say.t("password_again"), a, 1);
                    c.addView(fieldRow(second), Parts.wide());
                }
                if (a.bad) {
                    TextView t = p.text(a.text, 14, p.fail, false);
                    t.setPadding(p.dp(16), p.dp(4), p.dp(16), p.dp(14));
                    c.addView(t, Parts.wide());
                }
                body.addView(c, Parts.wide());
                foot = actions(p.pill(Say.t(export ? "export" : "import_key"), look.brand, new Tap(this, Tap.KEY_GO, a)));
                // The keyboard's own key goes on to the second field, and on the last one does what the button does.
                EditText last = second != null ? second : first;
                if (second != null) {
                    first.setImeOptions(EditorInfo.IME_FLAG_NO_PERSONALIZED_LEARNING | EditorInfo.IME_ACTION_NEXT);
                }
                last.setImeOptions(EditorInfo.IME_FLAG_NO_PERSONALIZED_LEARNING | EditorInfo.IME_ACTION_DONE);
                last.setOnEditorActionListener(new Go(this, a));
                first.requestFocus();
                break;
            }
            case Ask.ALLOW: {
                s.addView(sheetHead(null, Say.t("allow_title"), null, true));
                LinearLayout c = p.card();
                c.addView(message(Say.t("allow_words"), look.ink, true), Parts.wide());
                body.addView(c, Parts.wide());
                foot = actions(p.pill(Say.t("allow"), look.brand, new Tap(this, Tap.ALLOW, a)));
                break;
            }
            case Ask.BUSY: {
                s.addView(sheetHead(null, a.title, null, a.closable));
                LinearLayout c = p.card();
                View bar = new View(this);
                Parts.Bar face = new Parts.Bar(p);
                bar.setBackground(face);
                LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, p.dp(6));
                lp.setMargins(p.dp(16), p.dp(18), p.dp(16), p.dp(18));
                c.addView(bar, lp);
                body.addView(c, Parts.wide());
                break;
            }
            default: {
                s.addView(sheetHead(null, a.title, null, true));
                LinearLayout c = p.card();
                if (a.bad) {
                    c.addView(outcome(Say.t("failed"), p.fail), Parts.wide());
                }
                c.addView(message(a.text, look.ink, !a.bad), Parts.wide());
                body.addView(c, Parts.wide());
            }
        }
    }

    /** A field pressed into the card, for a password. */
    private EditText field(String hint, Ask a, int which) {
        EditText e = new EditText(this);
        e.setHint(hint);
        e.setTextColor(look.ink);
        e.setHintTextColor(look.muted);
        e.setTextSize(16);
        e.setSingleLine(true);
        e.setInputType(InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_VARIATION_PASSWORD);
        e.setTransformationMethod(PasswordTransformationMethod.getInstance());
        // The face of every other word of the app: a password field takes a typewriter's by itself.
        e.setTypeface(android.graphics.Typeface.create("sans-serif", android.graphics.Typeface.NORMAL));
        // A touch target's height, as every control has.
        e.setMinHeight(p.dp(48));
        // What was typed stays with the question, and comes back when the sheet is drawn again: after a turn of the
        // screen, or a visit to a password manager.
        String typed = which == 0 ? a.typed1 : a.typed2;
        if (!typed.isEmpty()) {
            e.setText(typed);
            e.setSelection(typed.length());
        }
        e.addTextChangedListener(new Typed(a, which));
        e.setImeOptions(EditorInfo.IME_FLAG_NO_PERSONALIZED_LEARNING);
        // Found by padSheet, which brings it and its card into sight over the keyboard, and lays it closer there.
        e.setTag("field");
        e.setOnFocusChangeListener(new Typing(this, e));
        android.graphics.drawable.GradientDrawable well = new android.graphics.drawable.GradientDrawable();
        well.setColor(look.sunken);
        well.setCornerRadius(p.dp(14));
        e.setBackground(well);
        e.setPadding(p.dp(14), p.dp(12), p.dp(14), p.dp(12));
        e.setContentDescription(hint);
        return e;
    }

    /** Keeps what is typed in a password field with its question. */
    private static final class Typed implements android.text.TextWatcher {
        private final Ask ask;
        private final int which;

        Typed(Ask ask, int which) {
            this.ask = ask;
            this.which = which;
        }

        @Override
        public void beforeTextChanged(CharSequence s, int start, int count, int after) {
        }

        @Override
        public void onTextChanged(CharSequence s, int start, int before, int count) {
        }

        @Override
        public void afterTextChanged(android.text.Editable s) {
            if (which == 0) {
                ask.typed1 = s.toString();
            } else {
                ask.typed2 = s.toString();
            }
        }
    }

    private View fieldRow(EditText e) {
        FrameLayout f = new FrameLayout(this);
        f.setPadding(p.dp(12), p.dp(10), p.dp(12), p.dp(10));
        f.addView(e, new FrameLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT));
        return f;
    }

    // ---- taps

    /** A tap's work; a named class, as d8 trips over anonymous ones. */
    private static final class Tap implements View.OnClickListener {
        static final int SETTINGS = 0, BACK = 1, PICK = 2, APP = 3, CLOSE = 4, OUTSIDE = 5, PACK = 6, SAVE = 7, AS_IS = 8,
                STOP = 9, AGAIN = 10, OPEN = 11, OPEN_NEW = 12, PANEL = 13, REPORT = 14, UNINSTALL = 15, EXPORT = 16,
                IMPORT = 17, KEY_GO = 18, ALLOW = 19, LANGUAGE = 20, LICENSES = 21, LICENSE = 22, SOURCE = 23;
        private final Home home;
        private final int what;
        private final Object arg;

        Tap(Home home, int what, Object arg) {
            this.home = home;
            this.what = what;
            this.arg = arg;
        }

        @Override
        public void onClick(View v) {
            try {
                home.tap(what, arg);
            } catch (Exception e) {
                Log.w(TAG, "tap", e);
                home.ask(Ask.message(Say.t("failed"), String.valueOf(e.getMessage()), true));
            }
        }
    }

    private void tap(int what, Object arg) throws Exception {
        Job j = Job.current(this);
        // A button of a file's sheet works on that file alone: where another took its place, that one's sheet comes.
        Object of = arg instanceof Ask && ((Ask) arg).job != null ? ((Ask) arg).job : arg;
        if (of instanceof Job && of != j) {
            sheet = j;
            slid = false;
            show();
            return;
        }
        switch (what) {
            case Tap.SETTINGS:
                page = SETTINGS;
                show();
                break;
            case Tap.BACK:
                back();
                break;
            case Tap.PICK:
                pick();
                break;
            case Tap.APP:
                sheet = arg;
                slid = false;
                showSheet();
                break;
            case Tap.CLOSE:
            case Tap.OUTSIDE:
                closeSheet();
                break;
            case Tap.PACK:
                if (allowed(Job.INSTALL) && j != null) {
                    j.go(Job.INSTALL, null);
                }
                break;
            case Tap.AS_IS:
                if (allowed(Job.AS_IS) && j != null) {
                    j.go(Job.AS_IS, null);
                }
                break;
            case Tap.SAVE:
                if (j != null && j.info != null) {
                    // A bundle has no type of its own: with an APK's, Android's picker adds an APK's ending to its name.
                    boolean bundle = !Json.texts(j.info, "splits").isEmpty();
                    Intent i = new Intent(Intent.ACTION_CREATE_DOCUMENT).addCategory(Intent.CATEGORY_OPENABLE)
                            .setType(bundle ? "application/octet-stream" : "application/vnd.android.package-archive")
                            .putExtra(Intent.EXTRA_TITLE, Names.packed(Json.text(j.info, "label"), j.pkg(), bundle));
                    startActivityForResult(i, SAVE);
                }
                break;
            case Tap.STOP:
                if (j != null) {
                    j.stop();
                }
                break;
            case Tap.AGAIN:
                if (j != null) {
                    j.again();
                }
                break;
            case Tap.OPEN:
                open(((Apps.App) arg).pkg);
                break;
            case Tap.OPEN_NEW:
                open((String) arg);
                break;
            case Tap.PANEL:
                panel((Apps.App) arg);
                break;
            case Tap.REPORT:
                report((Apps.App) arg);
                break;
            case Tap.UNINSTALL:
                closeSheet();
                startActivity(new Intent(Intent.ACTION_DELETE, Uri.parse("package:" + ((Apps.App) arg).pkg)));
                break;
            case Tap.EXPORT: {
                // The password first: the file is made only once there is a key to write into it.
                Ask a = new Ask(Ask.EXPORT, null);
                a.key = (File) arg;
                ask(a);
                break;
            }
            case Tap.IMPORT:
                startActivityForResult(new Intent(Intent.ACTION_OPEN_DOCUMENT).addCategory(Intent.CATEGORY_OPENABLE).setType("*/*"), IMPORT);
                break;
            case Tap.KEY_GO:
                key((Ask) arg);
                break;
            case Tap.ALLOW:
                // Android's own switch for this app; the job waits for it, kept, should Android end the app meanwhile.
                if (j != null) {
                    j.afterAllow = ((Ask) arg).then;
                    j.changed();
                    sheet = j;
                    slid = true;
                    showSheet();
                }
                startActivity(new Intent(Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES, Uri.parse("package:" + getPackageName())));
                break;
            case Tap.LANGUAGE:
                language();
                break;
            case Tap.LICENSES:
                page = LICENSES;
                show();
                break;
            case Tap.LICENSE:
                license = (String) arg;
                page = TEXT;
                show();
                break;
            case Tap.SOURCE:
                startActivity(new Intent(Intent.ACTION_VIEW, Uri.parse("https://github.com/kanggu12/arm32on64")));
                break;
            default:
        }
    }

    /** Whether this app may install apps; if not, a sheet that leads to Android's switch for it. */
    private boolean allowed(int mode) {
        Job j = Job.current(this);
        if (!getPackageManager().canRequestPackageInstalls()) {
            Ask a = new Ask(Ask.ALLOW, null);
            a.then = mode;
            a.job = j;
            a.under = j;
            ask(a);
            return false;
        }
        // An app installed as it is, with expansion files to copy into its folder, which this process may reach only
        // from its next start: the app starts again first, and the install goes on there.
        if (j != null && mode == Job.AS_IS && !Json.texts(j.info, "obbs").isEmpty() && !Phone.allowedAtStart()) {
            j.afterAllow = mode;
            j.changed();
            Again.restart(this);
            return false;
        }
        return true;
    }

    /** Closes the sheet; an import that is over or not begun ends with it, one under way goes on. */
    private void closeSheet() {
        if (sheet instanceof Ask && ((Ask) sheet).kind == Ask.BUSY) {
            // A report or a panel on its way stops, and the app's sheet is back; a key's work goes on to its end.
            Ask busy = (Ask) sheet;
            if (!busy.closable) {
                return;
            }
            busy.cancelled = true;
            sheet = busy.under;
            showSheet();
            return;
        }
        if (sheet instanceof Job) {
            Job j = (Job) sheet;
            // An install that waits: given up, and the file is ready to go again.
            if (j.stage == Job.INSTALLING) {
                j.abandon();
                return;
            }
            // A pack has Stop, and a copy of expansion files goes on to its end; a reading ends with the job.
            if (j.stage == Job.PACKING || j.stage == Job.COPYING) {
                return;
            }
            Job.clear(this);
            sheet = null;
            // The app that came in is in the list now.
            show();
            return;
        }
        // The file on its way in, which the words lay over, is in sight again, at where it is by now.
        Object under = sheet instanceof Ask ? ((Ask) sheet).under : null;
        sheet = under instanceof Job && under == Job.current(this) ? under : null;
        showSheet();
        if (page == SETTINGS) {
            // A key imported or exported shows.
            show();
        }
    }

    private void back() {
        if (page == TEXT) {
            page = LICENSES;
        } else if (page == LICENSES) {
            page = SETTINGS;
        } else {
            page = APPS;
        }
        show();
    }

    @Override
    @SuppressWarnings("deprecation")
    public void onBackPressed() {
        if (sheet != null) {
            closeSheet();
            return;
        }
        if (page != APPS) {
            back();
            return;
        }
        super.onBackPressed();
    }

    /** Opens an app. */
    private void open(String pkg) {
        Intent i = getPackageManager().getLaunchIntentForPackage(pkg);
        if (i == null) {
            ask(Ask.message(Say.t("failed"), Say.t("no_screen"), true));
            return;
        }
        startActivity(i);
    }

    /** The app's own settings panel, which it hands out once this app has shown its key. */
    private void panel(Apps.App a) {
        Ask busy = new Ask(Ask.BUSY, null);
        busy.title = Say.t("opening");
        busy.closable = true;
        busy.under = a;
        ask(busy);
        new Thread(new Reaching(this, a, false, busy), "arm32on64 reach").start();
    }

    /** Collects the app's session logs into a zip, and shares it. */
    private void report(Apps.App a) {
        Ask busy = new Ask(Ask.BUSY, null);
        busy.title = Say.t("collecting");
        busy.closable = true;
        busy.under = a;
        ask(busy);
        new Thread(new Reaching(this, a, true, busy), "arm32on64 reach").start();
    }

    /** Reaches a packed app in a thread of its own, and ends the busy sheet with what came. */
    private static final class Reaching implements Runnable, Report.Stop {
        private final Home home;
        private final Apps.App app;
        private final boolean report;
        private final Ask busy;

        Reaching(Home home, Apps.App app, boolean report, Ask busy) {
            this.home = home;
            this.app = app;
            this.report = report;
            this.busy = busy;
        }

        @Override
        public boolean stopped() {
            return busy.cancelled;
        }

        @Override
        public void run() {
            Object got;
            try {
                Reach r = new Reach(home, app.pkg, app.key);
                got = report ? Report.make(home, app, r, this) : r.panel();
            } catch (Throwable e) {
                // Whatever it is, a lack of memory too: said in the sheet, not by Android's words that the app stopped.
                Log.w(TAG, "reaching " + app.pkg, e);
                got = e;
            }
            // Closed meanwhile: what came goes unshown.
            if (!busy.cancelled) {
                home.main.post(new Reached(home, app, got));
            }
        }
    }

    private static final class Reached implements Runnable {
        private final Home home;
        private final Apps.App app;
        private final Object got;

        Reached(Home home, Apps.App app, Object got) {
            this.home = home;
            this.app = app;
            this.got = got;
        }

        @Override
        public void run() {
            home.reached(app, got);
        }
    }

    private void reached(Apps.App a, Object got) {
        sheet = a;
        slid = true;
        showSheet();
        if (got instanceof Throwable) {
            ask(Ask.message(Say.t("failed"), Say.reach((Throwable) got), true));
        } else if (got instanceof PendingIntent) {
            try {
                ActivityOptions o = ActivityOptions.makeBasic();
                if (Build.VERSION.SDK_INT >= 34) {
                    // Started as this app starts it, from its screen in front: the app it belongs to is in the background.
                    o.setPendingIntentBackgroundActivityStartMode(ActivityOptions.MODE_BACKGROUND_ACTIVITY_START_ALLOWED);
                }
                ((PendingIntent) got).send(this, 0, null, null, null, null, o.toBundle());
            } catch (Exception e) {
                ask(Ask.message(Say.t("failed"), String.valueOf(e.getMessage()), true));
            }
        } else if (got instanceof File) {
            Intent share = new Intent(Intent.ACTION_SEND).setType("application/zip");
            Uri u = Files.uri(this, (File) got);
            share.putExtra(Intent.EXTRA_STREAM, u);
            share.setClipData(ClipData.newRawUri(((File) got).getName(), u));
            share.addFlags(Intent.FLAG_GRANT_READ_URI_PERMISSION);
            Intent choose = Intent.createChooser(share, Say.t("report_share"));
            // Not to this app itself, which takes zips for bundles.
            choose.putExtra(Intent.EXTRA_EXCLUDE_COMPONENTS, new android.content.ComponentName[] {new android.content.ComponentName(this, Home.class)});
            startActivity(choose);
        }
    }

    /** Exports or imports the key with the password given, through the command. */
    private void key(Ask a) {
        String pw = first == null ? "" : first.getText().toString();
        if (pw.length() < 8) {
            a.bad = true;
            a.text = Say.t("password_short");
            ask(a);
            return;
        }
        if (a.kind == Ask.EXPORT && second != null && !pw.equals(second.getText().toString())) {
            a.bad = true;
            a.text = Say.t("password_differ");
            ask(a);
            return;
        }
        a.password = pw;
        if (a.kind == Ask.EXPORT && a.uri == null) {
            // Where it goes, in Android's picker; the export runs once the file is there.
            pendingExport = a;
            String fp = a.key == null ? "" : "-" + Key.fingerprint(a.key).substring(0, 8);
            startActivityForResult(new Intent(Intent.ACTION_CREATE_DOCUMENT).addCategory(Intent.CATEGORY_OPENABLE)
                    .setType("application/json").putExtra(Intent.EXTRA_TITLE, "arm32on64-signing-key" + fp + ".json"), EXPORT);
            return;
        }
        runKey(a);
    }

    /** Exports or imports, in a thread of its own, under a busy sheet. */
    private void runKey(Ask a) {
        Ask busy = new Ask(Ask.BUSY, null);
        busy.title = Say.t(a.kind == Ask.EXPORT ? "exporting" : "importing");
        ask(busy);
        new Thread(new Keys(this, a, a.password), "arm32on64 key").start();
    }

    private static final class Keys implements Runnable {
        private final Home home;
        private final Ask ask;
        private final String password;

        Keys(Home home, Ask ask, String password) {
            this.home = home;
            this.ask = ask;
            this.password = password;
        }

        @Override
        public void run() {
            Ask said;
            try {
                said = Key.move(home, ask.kind == Ask.EXPORT, ask.uri, password, ask.key);
            } catch (Exception e) {
                Log.w(TAG, "key", e);
                said = Ask.message(Say.t("failed"), String.valueOf(e.getMessage()), true);
            }
            home.main.post(new Said(home, said));
        }
    }

    private static final class Said implements Runnable {
        private final Home home;
        private final Ask said;

        Said(Home home, Ask said) {
            this.home = home;
            this.said = said;
        }

        @Override
        public void run() {
            home.sheet = null;
            home.show();
            home.ask(said);
        }
    }

    /** Android's choice of this app's language, where it has one (13 and later); else its languages. */
    private void language() {
        Intent i = Build.VERSION.SDK_INT >= 33 ? new Intent(Settings.ACTION_APP_LOCALE_SETTINGS, Uri.parse("package:" + getPackageName()))
                : new Intent(Settings.ACTION_LOCALE_SETTINGS);
        startActivity(i);
    }

    /** A list as words. */
    private static String join(List<String> l) {
        StringBuilder s = new StringBuilder();
        for (String x : l) {
            if (s.length() > 0) {
                s.append(", ");
            }
            s.append(x);
        }
        return s.toString();
    }

    /** A plus, the button's sign, in round strokes. */
    private static final class Plus extends Drawable {
        private final android.graphics.Paint paint = new android.graphics.Paint(android.graphics.Paint.ANTI_ALIAS_FLAG);

        Plus(int color, float width) {
            paint.setColor(color);
            paint.setStrokeWidth(width);
            paint.setStrokeCap(android.graphics.Paint.Cap.ROUND);
        }

        @Override
        public void draw(android.graphics.Canvas c) {
            android.graphics.Rect b = getBounds();
            float h = paint.getStrokeWidth() / 2;
            c.drawLine(b.exactCenterX(), b.top + h, b.exactCenterX(), b.bottom - h, paint);
            c.drawLine(b.left + h, b.exactCenterY(), b.right - h, b.exactCenterY(), paint);
        }

        @Override
        public void setAlpha(int alpha) {
            paint.setAlpha(alpha);
        }

        @Override
        public void setColorFilter(android.graphics.ColorFilter f) {
            paint.setColorFilter(f);
        }

        @Override
        public int getOpacity() {
            return android.graphics.PixelFormat.TRANSLUCENT;
        }
    }
}
