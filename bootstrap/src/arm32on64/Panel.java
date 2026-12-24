package arm32on64;

import android.annotation.TargetApi;
import android.app.Activity;
import android.app.ActivityManager;
import android.content.Intent;
import android.content.res.Configuration;
import android.graphics.Color;
import android.graphics.Typeface;
import android.graphics.drawable.ColorDrawable;
import android.graphics.drawable.Drawable;
import android.graphics.drawable.GradientDrawable;
import android.graphics.drawable.StateListDrawable;
import android.os.Build;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.os.Process;
import android.text.SpannableStringBuilder;
import android.text.Spanned;
import android.text.TextUtils;
import android.text.style.ForegroundColorSpan;
import android.util.Log;
import android.util.TypedValue;
import android.view.Gravity;
import android.view.KeyEvent;
import android.view.MotionEvent;
import android.view.View;
import android.view.ViewGroup;
import android.view.Window;
import android.view.WindowInsets;
import android.view.WindowInsetsController;
import android.view.WindowManager;
import android.widget.FrameLayout;
import android.widget.ImageView;
import android.widget.LinearLayout;
import android.widget.ScrollView;
import android.widget.TextView;

import java.io.BufferedReader;
import java.io.FileReader;
import java.io.IOException;
import java.lang.ref.WeakReference;
import java.util.ArrayList;
import java.util.Collections;
import java.util.List;
import java.util.function.Consumer;

/**
 * The app's settings on the phone itself: the screen that the shortcut "arm32on64 settings" opens, over the app that
 * runs, with the settings and choices of the interface on the computer. A choice is saved at once where `arm32on64
 * set` saves it (Store), and the runtime reads it at the app's next start, as it reads every setting once.
 *
 * It is a panel of frosted glass along the screen's right edge, or along its bottom when the screen stands upright, and
 * the app stays in sight beside it. It takes the orientation of the app's screen under it (screenOrientation "behind"),
 * and handles turns and changes of size itself, so neither it nor the app starts again. Back, a tap beside it or
 * Close end it, and the app goes on as it was, in full screen if it was.
 */
public final class Panel extends Activity {
    /** The log tag, the same as the runtime's reports go by. */
    private static final String TAG = "arm32on64";
    /**
     * The settings as they were when the app's process started, which the bootstrap keeps: what the runtime runs with
     * when it read them then and could not say so itself (Store.started).
     */
    static volatile Model atStart;

    /** The margin a pill keeps around its face for its shadow, in dp. */
    private static final int PILL_PAD = 5;
    /** How far a switch's track lies inside its view, in dp: the arrows of the rows that open a page end as far in. */
    private static final int TRACK_INSET = 4;
    /** What a tap does: close, go back a page, open a page, choose a value, start the app again. */
    private static final int CLOSE = 0, BACK = 1, OPEN = 2, CHOOSE = 3, RESTART = 4;

    private boolean korean, dark, bottom;
    private Look look;
    private Soft.Glass glass;
    /** The settings set now, and those the app runs with since its start; start is now while the runtime has read none. */
    private Model now, start;
    /**
     * The process the runtime runs the app's game in where that is another one than the panel's (an app whose game
     * screen names a process of its own), while it runs; 0 when there is none.
     */
    private int game;
    /** Whether the runtime runs the app here: else Android runs its 32-bit code itself, and no setting does anything. */
    private boolean runtime;
    /** The pages open, the first on top of the list at the end: a tile's (Model.Tile) or a setting's (String[]). */
    private final ArrayList<Object> pages = new ArrayList<Object>();
    /** How far each page under an open one was scrolled, to come back to it there. */
    private final ArrayList<Integer> scrolled = new ArrayList<Integer>();
    /** The rows of the page shown. */
    private ScrollView scroll;
    /** What went wrong saving the last choice, or null. */
    private String failed;
    /** Whether the app is being started again, which ends this process itself. */
    private boolean restarting;
    /** What keeps the glass's tint with the blur (Android 12 and later), to be let go of with the window. */
    private Object follow;
    /** Which of the two marks the page shows (marked()), for the words at its foot that say what they mean. */
    private boolean showsCustom, showsChanged;
    /** How wide a side of a switch is on this page (side()), 0 until worked out. */
    private int side;
    /** What takes Back to the page under the one shown where the app has the back gesture's preview (Api33), or null. */
    private Object up;
    /** Whether the panel has been in front before: back in front, it reads the settings again. */
    private boolean resumed;
    /** The panel open now, which a change from the computer has read the settings again. */
    private static WeakReference<Panel> open = new WeakReference<Panel>(null);
    /** The game controller's page among the pages (ControllerPage), which takes the whole screen. */
    static final Object CONTROLLER = new Object();
    /** The controller's page shown, which the controller's keys and moves go to; null on the others. */
    private ControllerPage pad;
    /** Whether the window takes the whole screen, for the controller's page, rather than a side. */
    private boolean full;

    @Override
    protected void onCreate(Bundle state) {
        super.onCreate(state);
        // In the app's task, over its screens, where the shortcut and `am start` put it by the app's task affinity; an
        // app whose screens keep a task to themselves has it in a task of its own above theirs, which is translucent as
        // the panel is, so the app stays in sight all the same. Kept over a turn of the screen by
        // onConfigurationChanged; after Android ended the process it starts afresh.
        begin();
    }

    /**
     * Reads the settings and shows them. The panel runs in the app's own process: whatever goes wrong in it ends the
     * panel, never the app.
     */
    private void begin() {
        try {
            // A 64-bit process runs the app's 32-bit code with the runtime, which reads the settings.
            runtime = Process.is64Bit();
            reread();
            setUp();
            // The shortcut in the phone's language, which may have changed since the app started.
            Launcher.publish(this, runtime);
        } catch (Throwable t) {
            gone(t);
        }
    }

    @Override
    protected void onResume() {
        super.onResume();
        open = new WeakReference<Panel>(this);
        // Back in front: the computer may have changed a setting meanwhile. Right after onCreate it has just read them.
        if (resumed) {
            refresh();
        }
        resumed = true;
    }

    /** Reads the settings again and shows them where they were, from a change made elsewhere. */
    void refresh() {
        if (now == null || isFinishing() || isDestroyed()) {
            return;
        }
        try {
            reread();
            show(at());
        } catch (Throwable t) {
            gone(t);
        }
    }

    /** A setting changed over adb, in the provider's thread: the panel open shows it, in its own. */
    static void changed() {
        new Handler(Looper.getMainLooper()).post(new Changed());
    }

    /** Ends the panel after something went wrong in it, which the log keeps. */
    private void gone(Throwable t) {
        Log.w(TAG, "settings screen", t);
        // Nothing to show, and nothing saved to end the process for.
        now = null;
        finish();
    }

    /** The settings as they are now, from the same rows the computer reads and the properties that go over them. */
    private Model read() {
        return Model.of(Store.rows(this), Store.properties(getPackageName()));
    }

    /**
     * Reads the settings set now, and what the app runs with: what the runtime read in this process, which it wrote
     * down then. Where it has read nothing here yet, it reads what is set now when it does, so nothing waits.
     */
    private void reread() {
        now = read();
        game = 0;
        int self = Process.myPid();
        Store.Started ran = Store.started(Store.startedFile(this));
        if (ran != null && ran.of(self, startOf(self))) {
            // The runtime in this process.
            start = Model.ran(ran.values);
        } else if (ran != null && ran.pid != self && ours(ran.pid) && ran.of(ran.pid, startOf(ran.pid))) {
            // The runtime in another process of the app's, which runs its game: what waits is what that one did not read.
            start = Model.ran(ran.values);
            game = ran.pid;
        } else if (runtimeLoaded()) {
            // Loaded, and nothing written down: what was set when the process started, as far as the bootstrap knows.
            Model began = atStart;
            start = start != null ? start : began != null ? began : now.copy();
        } else {
            start = now;
        }
    }

    /** The window and everything in it, for the phone's language, light or dark, and the screen's orientation. */
    private void setUp() {
        Configuration c = getResources().getConfiguration();
        korean = Words.korean(this);
        dark = (c.uiMode & Configuration.UI_MODE_NIGHT_MASK) == Configuration.UI_MODE_NIGHT_YES;
        look = Look.of(dark);
        // Along the bottom on a screen that stands upright, else along the right edge.
        bottom = c.screenHeightDp > c.screenWidthDp;
        window();
        show(at());
    }

    /** How far the page shown is scrolled. */
    private int at() {
        return scroll == null ? 0 : scroll.getScrollY();
    }

    @Override
    public void onConfigurationChanged(Configuration c) {
        super.onConfigurationChanged(c);
        // A turn, a new size, dark mode or another language: drawn anew, on the same page.
        if (now != null) {
            try {
                setUp();
            } catch (Throwable t) {
                gone(t);
            }
        }
    }

    // ---- the window

    /** The panel's window: its size and side, the glass, the dimmed app beside it, its edges and the app's bars. */
    private void window() {
        Window w = getWindow();
        // The window's views, made now: the blur below is set on them.
        w.getDecorView();
        glass = new Soft.Glass(look, bottom, dp(28), Math.max(1, dp(1) / 2f));
        // The controller's page draws its own surfaces over the whole screen, the game dimmed and sharp under them.
        w.setBackgroundDrawable(full ? new ColorDrawable(Color.TRANSPARENT) : glass);
        WindowManager.LayoutParams lp = w.getAttributes();
        Configuration c = getResources().getConfiguration();
        if (full) {
            lp.width = ViewGroup.LayoutParams.MATCH_PARENT;
            lp.height = ViewGroup.LayoutParams.MATCH_PARENT;
            lp.gravity = Gravity.FILL;
        } else if (bottom) {
            // At most as wide as a phone, at the foot of the screen.
            lp.width = c.screenWidthDp > 600 ? dp(600) : ViewGroup.LayoutParams.MATCH_PARENT;
            lp.height = Math.round(c.screenHeightDp * 0.66f * density());
            lp.gravity = Gravity.BOTTOM | Gravity.CENTER_HORIZONTAL;
        } else {
            // Beside the app, which keeps more than half of the screen.
            lp.width = Math.min(dp(400), Math.round(c.screenWidthDp * 0.5f * density()));
            lp.height = ViewGroup.LayoutParams.MATCH_PARENT;
            lp.gravity = Gravity.END | Gravity.TOP;
        }
        // The bars' own backgrounds clear, so that the glass and the foot go on under them.
        w.addFlags(WindowManager.LayoutParams.FLAG_DRAWS_SYSTEM_BAR_BACKGROUNDS);
        w.setStatusBarColor(Color.TRANSPARENT);
        w.setNavigationBarColor(Color.TRANSPARENT);
        if (Build.VERSION.SDK_INT >= 29) {
            Api29.clearBars(w);
        }
        // Dimmer under the controller's page, whose places stand on the game itself.
        lp.dimAmount = full ? Math.min(0.6f, look.dim + 0.25f) : look.dim;
        w.addFlags(WindowManager.LayoutParams.FLAG_DIM_BEHIND);
        // A tap beside the panel ends it, as it does a sheet; the controller's page has nothing beside it.
        setFinishOnTouchOutside(!full);
        // Out to the screen's edges, under bars and into a cut-out, with what is in it kept clear of them (Insets).
        if (Build.VERSION.SDK_INT >= 30) {
            Api30.edges(w, lp);
        } else {
            if (Build.VERSION.SDK_INT >= 28) {
                Api28.edges(lp);
            }
            w.addFlags(WindowManager.LayoutParams.FLAG_LAYOUT_IN_SCREEN);
        }
        w.setAttributes(lp);
        // The blur behind the glass, where the phone has it on (Android 12 and later); the tint is fainter then.
        if (Build.VERSION.SDK_INT >= 31) {
            // No blur under the controller's page: the game's buttons are what the places go on.
            follow = Api31.blur(this, w, glass, full ? 0 : dp(24), follow);
        }
    }

    /** Hides the bars the app's own screen hides, so that the screen does not change under the panel. */
    @SuppressWarnings("deprecation")
    private void bars(View decor) {
        Activity app = Live.app(this);
        Window under = app == null ? null : app.getWindow();
        try {
            if (Build.VERSION.SDK_INT >= 30) {
                Api30.bars(under, getWindow(), dark, bottom);
                return;
            }
            int flags = under == null ? 0 : under.getDecorView().getSystemUiVisibility();
            // The bar along the panel's foot, or its side, takes dark icons on a light panel.
            int lightStatus = View.SYSTEM_UI_FLAG_LIGHT_STATUS_BAR, lightNav = Build.VERSION.SDK_INT >= 26 ? 0x10 : 0;
            flags = dark ? flags & ~lightNav : flags | lightNav;
            // Laid out under the bars, which take nothing off its views: the panel pads them itself.
            flags |= View.SYSTEM_UI_FLAG_LAYOUT_STABLE | View.SYSTEM_UI_FLAG_LAYOUT_HIDE_NAVIGATION | View.SYSTEM_UI_FLAG_LAYOUT_FULLSCREEN;
            if (!bottom) {
                flags = dark ? flags & ~lightStatus : flags | lightStatus;
            }
            decor.setSystemUiVisibility(flags);
        } catch (Throwable t) {
            // The bars show, and come back to what the app has when the panel ends.
            Log.w(TAG, "bars", t);
        }
    }

    /** The system's bars that lie over a game's window hidden on the panel's, coming back with a swipe, before Android 11. */
    @SuppressWarnings("deprecation")
    private static void hideBarsOver(View game, View decor) {
        WindowInsets in = game.getRootWindowInsets();
        if (in == null) {
            return;
        }
        int flags = 0;
        if (in.getSystemWindowInsetTop() > 0) {
            flags |= View.SYSTEM_UI_FLAG_FULLSCREEN;
        }
        if (in.getSystemWindowInsetBottom() > 0 || in.getSystemWindowInsetLeft() > 0 || in.getSystemWindowInsetRight() > 0) {
            flags |= View.SYSTEM_UI_FLAG_HIDE_NAVIGATION;
        }
        if (flags != 0) {
            decor.setSystemUiVisibility(decor.getSystemUiVisibility() | View.SYSTEM_UI_FLAG_IMMERSIVE_STICKY | flags);
        }
    }

    // ---- the pages

    /** Draws the page on top, scrolled to y: the settings, a tile's settings, or a setting's choices. */
    private void show(int y) {
        Object top = pages.isEmpty() ? null : pages.get(pages.size() - 1);
        if (top == CONTROLLER && runtime) {
            controller();
            return;
        }
        // Back from the controller's page: the panel's side again.
        pad = null;
        if (full) {
            full = false;
            window();
        }
        // The text size may have changed since the last page.
        side = 0;
        showsCustom = false;
        showsChanged = false;
        FrameLayout root = new FrameLayout(this);
        LinearLayout sheet = column();
        // The pills' shadows go past the head's edge, which the rows below leave room for.
        sheet.setClipChildren(false);
        sheet.setClipToPadding(false);
        root.addView(sheet, new FrameLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT));
        Object page = pages.isEmpty() ? null : pages.get(pages.size() - 1);
        sheet.addView(header(page), wide());
        scroll = new Rows(this, look.bar, dp(3), dp(4));
        // Where it was, once its rows have their places.
        scroll.post(new ScrollTo(scroll, y));
        scroll.setFillViewport(true);
        // Android's own bar is that of its oldest look in this theme: Rows draws one of the panel's.
        scroll.setVerticalScrollBarEnabled(false);
        // Rows that go on under the head or the foot fade out there, rather than end at a cut.
        scroll.setVerticalFadingEdgeEnabled(true);
        scroll.setFadingEdgeLength(dp(20));
        scroll.setOverScrollMode(View.OVER_SCROLL_NEVER);
        LinearLayout body = column();
        // Room above the first card and below the last for their shadows, which are drawn past each card's edge.
        int room = card().room();
        body.setPadding(dp(8), room, dp(8), room);
        // Neither the cards' edges nor the rows' padding cut them off.
        body.setClipChildren(false);
        body.setClipToPadding(false);
        scroll.addView(body, new FrameLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT));
        sheet.addView(scroll, new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, 0, 1));
        if (!runtime) {
            // Android runs the app's 32-bit code itself: nothing here is read.
            body.addView(nativeWords(), wide());
        } else if (page == null) {
            main(body);
        } else if (page instanceof Model.Tile) {
            tile(body, (Model.Tile) page);
        } else {
            setting(body, (String[]) page);
        }
        View last = body;
        if (runtime) {
            last = footer();
            sheet.addView(last, wide());
        }
        root.setOnApplyWindowInsetsListener(new Insets(last, last.getPaddingBottom()));
        setContentView(root);
        bars(getWindow().getDecorView());
        if (Build.VERSION.SDK_INT >= 33) {
            // On a page under the first, Back goes up to it, also where Android calls no onBackPressed.
            up = Api33.up(this, up, !pages.isEmpty());
        }
    }

    /** The controller's page, over the whole screen. */
    private void controller() {
        if (!full) {
            full = true;
            window();
        }
        pad = new ControllerPage(this, look, korean);
        setContentView(pad);
        bars(getWindow().getDecorView());
        // The system's bars that lie over the game's window hidden, where a game's own buttons may be under them, so
        // that its places there can be picked up; they come back with a swipe from an edge, as in a game. A bar beside
        // the game's window stays: hidden, it would make the window larger behind the page than in play.
        Activity app = Live.app(this);
        View game = app == null || app.getWindow() == null ? null : app.getWindow().getDecorView();
        if (game != null) {
            if (Build.VERSION.SDK_INT >= 30) {
                Api30.hideBarsOver(game.getRootWindowInsets(), getWindow());
            } else {
                hideBarsOver(game, getWindow().getDecorView());
            }
        }
        if (Build.VERSION.SDK_INT >= 33) {
            // Back goes up to the first page, also where Android calls no onBackPressed.
            up = Api33.up(this, up, true);
        }
    }

    @Override
    public boolean dispatchKeyEvent(KeyEvent e) {
        // On the controller's page its keys are for the page; elsewhere they go as on any screen.
        if (pad != null) {
            try {
                if (pad.key(e)) {
                    return true;
                }
            } catch (Throwable t) {
                gone(t);
                return true;
            }
        }
        return super.dispatchKeyEvent(e);
    }

    @Override
    public boolean dispatchGenericMotionEvent(MotionEvent e) {
        if (pad != null) {
            try {
                if (pad.motion(e)) {
                    return true;
                }
            } catch (Throwable t) {
                gone(t);
                return true;
            }
        }
        return super.dispatchGenericMotionEvent(e);
    }

    /** The head of a page: on the first, the app with its icon and whose settings these are; on the others, Back. */
    private View header(Object page) {
        LinearLayout row = row();
        // The icon and the pills' faces 16 dp from the sheet's edges, as the surfaces under them; a pill's shadow
        // takes its margin inside that.
        int pad = dp(PILL_PAD);
        // The first card 16 dp below, as far as the room its shadow takes at its top allows.
        row.setPadding(page == null ? dp(16) : dp(16) - pad, dp(16) - pad, dp(16) - pad, Math.max(0, dp(8) - card().room()));
        // The pills' shadows reach past their views and into the head's padding: the head does not cut them off.
        row.setClipChildren(false);
        row.setClipToPadding(false);
        if (page == null) {
            ImageView icon = new ImageView(this);
            try {
                icon.setImageDrawable(getPackageManager().getApplicationIcon(getPackageName()));
            } catch (Throwable t) {
                // Without its icon the name says which app it is.
                icon.setVisibility(View.GONE);
            }
            icon.setContentDescription(null);
            row.addView(icon, new LinearLayout.LayoutParams(dp(40), dp(40)));
            LinearLayout names = column();
            names.setPadding(dp(12), 0, dp(12), 0);
            TextView title = text(now.label.isEmpty() ? getPackageName() : now.label, 17, look.ink, true);
            title.setSingleLine(true);
            title.setEllipsize(TextUtils.TruncateAt.END);
            names.addView(title, wide());
            LinearLayout whose = row();
            View mark = new View(this);
            mark.setBackground(new Soft.Mark(look.ink, look.brand));
            whose.addView(mark, new LinearLayout.LayoutParams(dp(14), dp(14)));
            TextView sub = text(Words.text("title", korean), 13, look.onGlass, false);
            sub.setPadding(dp(6), 0, 0, 0);
            sub.setSingleLine(true);
            whose.addView(sub);
            names.addView(whose, wide());
            row.addView(names, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1));
        } else {
            row.addView(pill("‹  " + Words.text("back", korean), look.ink, new Click(this, BACK, null, null)));
            row.addView(new View(this), new LinearLayout.LayoutParams(0, 1, 1));
        }
        row.addView(pill(Words.text("close", korean), look.ink, new Click(this, CLOSE, null, null)));
        return row;
    }

    /** The first page: the tiles of the interface as rows, those that change how the app runs, then those that look inside. */
    private void main(LinearLayout body) {
        LinearLayout runs = surface(), looks = surface();
        for (Model.Tile t : now.tiles()) {
            String key = t.parts.get(0)[0];
            // The HUD, the statistics and the trace log show what goes on, and change nothing of it.
            LinearLayout into = key.equals("hud") || key.equals("stats") || key.equals("trace") ? looks : runs;
            if (into.getChildCount() > 0) {
                into.addView(rule(), ruleParams());
            }
            into.addView(t.group == null ? settingRow(t.parts.get(0)) : tileRow(t));
        }
        body.addView(runs, wide());
        body.addView(looks, wide());
        LinearLayout pads = surface();
        pads.addView(controllerRow());
        body.addView(pads, wide());
    }

    /** The controller's row: how many places its mapping has, and an arrow to its page. */
    private View controllerRow() {
        int n = Store.controller(this).count();
        String said = n == 0 ? Words.text("none", korean) : n == 1 ? Words.text("places1", korean) : String.format(Words.text("placesN", korean), n);
        LinearLayout row = row();
        row.setMinimumHeight(dp(60));
        row.setPadding(dp(16), dp(10), dp(12), dp(10));
        LinearLayout words = column();
        String name = Words.text("controller", korean);
        words.addView(text(name, 15, look.ink, true), wide());
        TextView v = text(said, 13, look.muted, false);
        v.setPadding(0, dp(2), 0, 0);
        words.addView(v, wide());
        row.addView(words, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1));
        row.addView(arrow());
        opens(row, CONTROLLER, name + ", " + said);
        return row;
    }

    /** A tile's page: what its settings do together, and a row for each. */
    private void tile(LinearLayout body, Model.Tile t) {
        LinearLayout s = surface();
        s.addView(heading(t.name(korean), null, withVulkan(t.group[0], korean ? t.group[4] : t.group[3])));
        for (String[] p : t.parts) {
            s.addView(rule(), ruleParams());
            s.addView(settingRow(p));
        }
        body.addView(s, wide());
    }

    /** A setting's page: what it does, its choices with the one it has marked, and where that value comes from. */
    private void setting(LinearLayout body, String[] item) {
        LinearLayout s = surface();
        String more = korean ? item[9] : item[8];
        String about = (korean ? item[7] : item[6]) + (more.isEmpty() ? "" : " " + more);
        s.addView(heading(korean ? item[5] : item[4], item[0], withVulkan(item[0], about)));
        // A system property goes over the value: the choices show what the app keeps beneath it.
        String chosen = Model.orDefault(item, Model.PROPERTY.equals(now.source(item[0])) ? now.kept(item[0]) : now.effective(item[0]));
        for (String[] c : Model.having(item, chosen, korean)) {
            s.addView(rule(), ruleParams());
            s.addView(choiceRow(item, c, c[0].equals(chosen)));
        }
        View from = source(item);
        if (from != null) {
            s.addView(rule(), ruleParams());
            s.addView(from);
        }
        body.addView(s, wide());
    }

    /**
     * What a setting or a group's tile does, and, where the app is given Vulkan and it works on OpenGL ES alone (frame
     * pacing, the picture, the HUD), that it does not while the app draws with Vulkan.
     */
    private String withVulkan(String key, String about) {
        return now.vulkanOffered() && Model.openGLOnly(key) ? about + " " + Words.text("openglOnly", korean) : about;
    }

    /** The name of a page, the key the command line takes beside it, and what it does. */
    private View heading(String name, String key, String about) {
        LinearLayout h = column();
        h.setPadding(dp(16), dp(14), dp(16), dp(14));
        SpannableStringBuilder title = new SpannableStringBuilder(name);
        TextView t = text("", 18, look.ink, true);
        if (key != null) {
            // The key is what `arm32on64 set` takes: quiet, for whoever came to change the setting here.
            title.append("  ");
            int at = title.length();
            title.append(key);
            title.setSpan(new ForegroundColorSpan(look.muted), at, title.length(), Spanned.SPAN_EXCLUSIVE_EXCLUSIVE);
            title.setSpan(new android.text.style.TypefaceSpan("monospace"), at, title.length(), Spanned.SPAN_EXCLUSIVE_EXCLUSIVE);
            title.setSpan(new android.text.style.RelativeSizeSpan(0.75f), at, title.length(), Spanned.SPAN_EXCLUSIVE_EXCLUSIVE);
        }
        t.setText(title);
        h.addView(t, wide());
        TextView a = text(about, 14, look.muted, false);
        a.setPadding(0, dp(4), 0, 0);
        a.setLineSpacing(0, 1.15f);
        h.addView(a, wide());
        return h;
    }

    /**
     * A setting's row: its name, and with two choices what it does beside a switch of the two; with more, its value
     * beside an arrow to its page.
     */
    private View settingRow(String[] item) {
        List<String[]> choices = Model.choices(item);
        String value = now.value(item);
        boolean changed = now.differs(item, start), custom = !value.equals(Model.def(item));
        LinearLayout row = row();
        row.setMinimumHeight(dp(60));
        row.setPadding(dp(16), dp(10), dp(12), dp(10));
        LinearLayout words = column();
        String name = korean ? item[5] : item[4];
        if (choices.size() == 2 && Model.having(item, value, korean).size() == 2) {
            TextView n = text(marked(name, look.ink, changed, custom), 15, look.ink, true);
            // The mark said in words, not as a bullet.
            n.setContentDescription(name + state(changed, custom));
            words.addView(n, wide());
            TextView about = text(withVulkan(item[0], korean ? item[7] : item[6]), 12.5f, look.muted, false);
            about.setPadding(0, dp(2), 0, 0);
            words.addView(about, wide());
            row.addView(words, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1));
            row.addView(segments(item, choices, value, name));
            View from = Model.PROPERTY.equals(now.source(item[0])) ? source(item) : null;
            if (from == null) {
                return row;
            }
            // Only a property's word stands under a switch: it goes over whatever is chosen there.
            LinearLayout both = column();
            both.addView(row, wide());
            both.addView(from, wide());
            return both;
        }
        words.addView(text(name, 15, look.ink, true), wide());
        TextView v = text(marked(Model.words(item, value, korean), changed ? look.brand : look.muted, changed, custom), 13, look.muted, false);
        v.setPadding(0, dp(2), 0, 0);
        words.addView(v, wide());
        row.addView(words, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1));
        row.addView(arrow());
        opens(row, item, name + ", " + Model.words(item, value, korean) + state(changed, custom));
        return row;
    }

    /** A tile of several settings as a row: its name, what it says of them, and an arrow to its page. */
    private View tileRow(Model.Tile t) {
        boolean changed = false, custom = false;
        for (String[] p : t.parts) {
            changed |= now.differs(p, start);
            custom |= !now.value(p).equals(Model.def(p));
        }
        LinearLayout row = row();
        row.setMinimumHeight(dp(60));
        row.setPadding(dp(16), dp(10), dp(12), dp(10));
        LinearLayout words = column();
        words.addView(text(t.name(korean), 15, look.ink, true), wide());
        String said = now.words(t, korean);
        TextView v = text(marked(said, changed ? look.brand : look.muted, changed, custom), 13, look.muted, false);
        v.setPadding(0, dp(2), 0, 0);
        words.addView(v, wide());
        row.addView(words, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1));
        row.addView(arrow());
        opens(row, t, t.name(korean) + ", " + said + state(changed, custom));
        return row;
    }

    /** Words with the interface's marks after them: a dot in the brand's color for one changed since the app started, a quiet one for one not the default. */
    private SpannableStringBuilder marked(String words, int color, boolean changed, boolean custom) {
        SpannableStringBuilder s = new SpannableStringBuilder(words);
        s.setSpan(new ForegroundColorSpan(color), 0, s.length(), Spanned.SPAN_EXCLUSIVE_EXCLUSIVE);
        // The foot says what a mark means while the page shows one.
        showsChanged |= changed;
        showsCustom |= custom && !changed;
        if (changed || custom) {
            s.append("  ");
            int at = s.length();
            s.append("•");
            s.setSpan(new ForegroundColorSpan(changed ? look.brand : look.muted), at, s.length(), Spanned.SPAN_EXCLUSIVE_EXCLUSIVE);
        }
        return s;
    }

    /** A mark in words, for what reads the screen aloud: the one marked() shows, or none. */
    private String state(boolean changed, boolean custom) {
        return changed ? ", " + Words.text("waits", korean) : custom ? ", " + Words.text("custom", korean) : "";
    }

    /** What the marks the page shows mean, each after its own dot; null where it shows none. */
    private CharSequence legend() {
        if (!showsChanged && !showsCustom) {
            return null;
        }
        SpannableStringBuilder s = new SpannableStringBuilder();
        if (showsChanged) {
            dot(s, look.brand, Words.text("waits", korean));
        }
        if (showsCustom) {
            if (s.length() > 0) {
                // Two words apart, as two entries.
                s.append("    ");
            }
            dot(s, look.muted, Words.text("custom", korean));
        }
        return s;
    }

    /**
     * A dot in a color, as marked() draws it, and what it means, joined by spaces a line does not break at: an entry
     * that does not fit moves to the next line whole, its dot with it.
     */
    private static void dot(SpannableStringBuilder s, int color, String meaning) {
        int at = s.length();
        s.append("•");
        s.setSpan(new ForegroundColorSpan(color), at, s.length(), Spanned.SPAN_EXCLUSIVE_EXCLUSIVE);
        s.append('\u00a0').append(meaning.replace(' ', '\u00a0'));
    }

    /** Makes a row open a page, with a soft press under the finger. */
    private void opens(LinearLayout row, Object page, String said) {
        row.setClickable(true);
        row.setFocusable(true);
        row.setBackground(press());
        row.setContentDescription(said);
        row.setOnClickListener(new Click(this, OPEN, page, null));
    }

    /**
     * A switch of two choices: a track pressed into the surface, the chosen one raised out of it. Each side is as wide
     * as the widest words of any switch, so that the switches of a page line up; each is 48 dp high to the finger, the
     * track 40 dp of it.
     */
    private View segments(String[] item, List<String[]> choices, String value, String name) {
        // The track 4 dp in from the view's edges, where the thumb's shadow falls.
        Soft track = new Soft(look, Soft.SUNKEN, look.sunken, -1, dp(TRACK_INSET), dp(2), dp(3));
        Segments s = new Segments(this, track);
        s.setPadding(track.pad(), 0, track.pad(), 0);
        int side = side();
        for (int i = 0; i < choices.size(); i++) {
            String[] c = choices.get(i);
            boolean on = c[0].equals(value);
            // The chosen one's words on the thumb, the other's on the track.
            TextView t = text(korean ? c[2] : c[1], 14, on ? look.onThumb : look.muted, on);
            t.setGravity(Gravity.CENTER);
            t.setSelected(on);
            t.setClickable(true);
            t.setContentDescription(name + ": " + (korean ? c[2] : c[1]));
            t.setOnClickListener(new Click(this, CHOOSE, item, c[0]));
            // The whole height to the finger, the track's and the margin around it.
            s.addView(t, new LinearLayout.LayoutParams(side, ViewGroup.LayoutParams.MATCH_PARENT));
            if (on) {
                s.chosen = i;
            }
        }
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, dp(48));
        // The track's face 12 dp from the words, as before, and 16 dp from the surface's edge, as the words are from
        // the other one.
        lp.leftMargin = dp(12) - track.pad();
        // The 4 dp above and below the track take taps, and no room: the row keeps its height.
        lp.topMargin = -track.pad();
        lp.bottomMargin = -track.pad();
        s.setLayoutParams(lp);
        return s;
    }

    /**
     * How wide a side of every switch is: the widest of their words, in the chosen side's weight and the phone's text
     * size, with 14 dp on either side; at least 60 dp. Worked out once a page.
     */
    private int side() {
        if (side > 0) {
            return side;
        }
        android.graphics.Paint p = new android.graphics.Paint();
        p.setTypeface(Typeface.create("sans-serif-medium", Typeface.NORMAL));
        p.setTextSize(TypedValue.applyDimension(TypedValue.COMPLEX_UNIT_SP, 14, getResources().getDisplayMetrics()));
        float widest = 0;
        for (String[] item : Words.ITEMS) {
            List<String[]> choices = Model.choices(item);
            if (choices.size() == 2) {
                for (String[] c : choices) {
                    widest = Math.max(widest, p.measureText(korean ? c[2] : c[1]));
                }
            }
        }
        side = Math.max(dp(60), (int) Math.ceil(widest) + 2 * dp(14));
        return side;
    }

    /** One choice on a setting's page: a round mark, filled for the one it has, and its words. */
    private View choiceRow(String[] item, String[] c, boolean on) {
        LinearLayout row = row();
        row.setMinimumHeight(dp(52));
        row.setPadding(dp(16), dp(6), dp(16), dp(6));
        View mark = new View(this);
        mark.setBackground(new Dot(look, on));
        row.addView(mark, new LinearLayout.LayoutParams(dp(22), dp(22)));
        TextView t = text(korean ? c[2] : c[1], 15, look.ink, on);
        t.setPadding(dp(14), 0, 0, 0);
        row.addView(t, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1));
        row.setClickable(true);
        row.setFocusable(true);
        row.setSelected(on);
        row.setBackground(press());
        row.setContentDescription(korean ? c[2] : c[1]);
        row.setOnClickListener(new Click(this, CHOOSE, item, c[0]));
        return row;
    }

    /**
     * Where a setting's value comes from, as the interface says it: packed, set on this phone, or a system property
     * that goes over both until the device restarts; none for the default.
     */
    private View source(String[] item) {
        String from = now.source(item[0]);
        String value = now.value(item);
        if (from.isEmpty() || value.equals(Model.def(item)) && !from.equals(Model.PROPERTY)) {
            return null;
        }
        // A property is worth a second look: it holds whatever is chosen here until the device restarts.
        boolean property = from.equals(Model.PROPERTY);
        TextView t = text(Model.words(item, value, korean) + ", " + Words.text(from, korean), 13, property ? look.warn : look.muted, false);
        t.setPadding(dp(16), dp(10), dp(16), dp(12));
        return t;
    }

    /** What the panel says where the runtime does not run the app. */
    private View nativeWords() {
        LinearLayout s = surface();
        TextView t = text(Words.text("native", korean), 15, look.ink, false);
        t.setPadding(dp(16), dp(16), dp(16), dp(16));
        t.setLineSpacing(0, 1.15f);
        s.addView(t, wide());
        return s;
    }

    /**
     * The panel's foot: that changes apply from the app's next start, or how many wait for it, and the button that
     * starts the app again, or starts it where it is not running.
     */
    private View footer() {
        LinearLayout row = row();
        row.setBackground(new Foot(look, Math.max(1, dp(1) / 2)));
        row.setPadding(dp(16), dp(10), dp(16) - dp(PILL_PAD), dp(10));
        // Restart's shadow reaches past its view, into the foot's padding.
        row.setClipChildren(false);
        row.setClipToPadding(false);
        row.setMinimumHeight(dp(60));
        int waiting = now.differences(start);
        // The app's screen under the panel, or its game in a process of its own.
        boolean running = Live.app(this) != null || game != 0;
        // An app without a launcher screen is started by another app, with what it needs: the panel cannot.
        boolean startable = getPackageManager().getLaunchIntentForPackage(getPackageName()) != null;
        String said;
        int color;
        if (failed != null) {
            said = String.format(Words.text("failed", korean), failed);
            color = look.warn;
        } else if (waiting > 0) {
            said = waiting == 1 ? Words.text("waiting1", korean) : String.format(Words.text("waitingN", korean), waiting);
            color = look.brand;
        } else {
            said = Words.text("later", korean);
            color = look.muted;
        }
        LinearLayout words = column();
        TextView t = text(said, 13, color, false);
        t.setLineSpacing(0, 1.1f);
        words.addView(t, wide());
        CharSequence legend = legend();
        if (legend != null) {
            // Under it, what the dots on the page mean. The rows say it in words to what reads the screen aloud.
            TextView l = text(legend, 12, look.muted, false);
            l.setPadding(0, dp(4), 0, 0);
            l.setImportantForAccessibility(View.IMPORTANT_FOR_ACCESSIBILITY_NO);
            words.addView(l, wide());
        }
        row.addView(words, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1));
        // Where the app runs, to start it again for what waits; where it does not, to start it.
        if (startable && (waiting > 0 || !running)) {
            TextView go = pill(Words.text(running ? "restart" : "start", korean), look.brand, new Click(this, RESTART, null, null));
            LinearLayout.LayoutParams lp = (LinearLayout.LayoutParams) go.getLayoutParams();
            lp.leftMargin = dp(8);
            row.addView(go, lp);
        }
        return row;
    }

    // ---- what a tap does

    /** A tap's work. */
    void tap(int what, Object page, String value) {
        if (what == CLOSE) {
            finish();
        } else if (what == BACK) {
            back();
        } else if (what == OPEN) {
            scrolled.add(at());
            pages.add(page);
            show(0);
        } else if (what == CHOOSE) {
            choose((String[]) page, value);
        } else if (what == RESTART) {
            restart();
        }
    }

    @Override
    public void onBackPressed() {
        // Back goes up a page, and from the first one ends the panel. An app that has the back gesture's preview (it says
        // so in its manifest, or targets Android 16) gets no call here on Android 13 and later: Api33 does it there.
        if (!pages.isEmpty()) {
            back();
            return;
        }
        super.onBackPressed();
    }

    /** Up one page. */
    private void back() {
        int y = 0;
        if (!pages.isEmpty()) {
            pages.remove(pages.size() - 1);
            y = scrolled.remove(scrolled.size() - 1);
        }
        show(y);
    }

    /** Saves a choice where `arm32on64 set` saves it, then shows it; on a setting's own page, goes back after it. */
    private void choose(String[] item, String value) {
        try {
            // The default too is saved as a value: without one, the value the app was packed with would come back.
            Store.set(this, Collections.singletonMap(item[0], value));
            failed = null;
            Log.i(TAG, "settings set on the phone: " + item[0] + "=" + value);
        } catch (Exception e) {
            failed = e.getMessage();
            Log.w(TAG, "saving " + item[0], e);
        }
        reread();
        boolean own = !pages.isEmpty() && pages.get(pages.size() - 1) == item;
        show(at());
        if (own && failed == null) {
            // The filled mark stays in sight for a moment, then the page it was chosen from comes back.
            new Handler(Looper.getMainLooper()).postDelayed(new Click(this, BACK, null, null), 180);
        }
    }

    /**
     * Starts the app again, so that it runs with what was saved: its processes end, this one last, and Android starts
     * its first screen afresh. Where the app is not running and the runtime is not loaded, it only starts it.
     */
    private void restart() {
        Intent launch = getPackageManager().getLaunchIntentForPackage(getPackageName());
        if (launch == null || launch.getComponent() == null) {
            finish();
            return;
        }
        restarting = true;
        boolean running = Live.app(this) != null || game != 0;
        // This process ends where it runs the app's code; a game in another one ends with the app's other processes.
        boolean end = Live.app(this) != null || runtimeLoaded();
        try {
            ActivityManager am = (ActivityManager) getSystemService(ACTIVITY_SERVICE);
            List<ActivityManager.RunningAppProcessInfo> procs = am == null ? null : am.getRunningAppProcesses();
            for (ActivityManager.RunningAppProcessInfo p : procs == null ? new ArrayList<ActivityManager.RunningAppProcessInfo>() : procs) {
                // The app's other processes, which may run its code too.
                if (p.uid == Process.myUid() && p.pid != Process.myPid()) {
                    Process.killProcess(p.pid);
                }
            }
        } catch (Throwable t) {
            Log.w(TAG, "ending the app's other processes", t);
        }
        Log.i(TAG, end ? "starting the app again for its settings" : "starting the app");
        Intent go;
        if (isTaskRoot() && !running) {
            // Opened alone, the panel is the first screen of a task of the app's, which would keep the panel's intent
            // with the app's screens in it: out of Recents, and taken for the panel by its shortcut. The task goes, and
            // the app starts as its icon starts it, in a task of its own.
            go = new Intent(launch);
            go.addFlags(Intent.FLAG_ACTIVITY_NEW_TASK | Intent.FLAG_ACTIVITY_RESET_TASK_IF_NEEDED);
            finishAndRemoveTask();
        } else {
            // Its first screen, in its task emptied of the screens there; a panel in a task of its own above an app's
            // that keeps one to itself takes its task along.
            go = Intent.makeRestartActivityTask(launch.getComponent());
            if (isTaskRoot()) {
                finishAndRemoveTask();
            }
        }
        // From the app rather than the panel, which may be ending already.
        getApplicationContext().startActivity(go);
        if (end) {
            // Android starts that screen in a new process, which reads the settings afresh.
            Process.killProcess(Process.myPid());
        } else if (!isFinishing()) {
            finish();
        }
    }

    @Override
    protected void onDestroy() {
        super.onDestroy();
        if (follow != null && Build.VERSION.SDK_INT >= 31) {
            Api31.end(this, follow);
        }
        // A panel opened without the app: where the runtime came along all the same, the process ends with the panel,
        // so that the app's next start reads what was saved.
        if (!restarting && isFinishing() && now != null && start != null && now.differences(start) > 0
                && Live.app(this) == null && runtimeLoaded()) {
            Log.i(TAG, "the process ends, so that the app's next start reads its settings");
            new Handler(Looper.getMainLooper()).postDelayed(new End(), 300);
        }
    }

    /** Whether the runtime is loaded in this process: then it has read its settings already. */
    /** Whether a process runs now, and is one of this app's. */
    private boolean ours(int pid) {
        try {
            ActivityManager am = (ActivityManager) getSystemService(ACTIVITY_SERVICE);
            List<ActivityManager.RunningAppProcessInfo> procs = am == null ? null : am.getRunningAppProcesses();
            for (ActivityManager.RunningAppProcessInfo p : procs == null ? new ArrayList<ActivityManager.RunningAppProcessInfo>() : procs) {
                if (p.pid == pid && p.uid == Process.myUid()) {
                    return true;
                }
            }
        } catch (Throwable t) {
            Log.w(TAG, "the app's processes", t);
        }
        return false;
    }

    /**
     * When a process of the app's started, in milliseconds of the wall clock: this one as Android says, another from
     * /proc/PID/stat, whose 22nd field is its start in clock ticks since the boot, the clock elapsedRealtime counts
     * too. 0 where that cannot be read, which takes the runtime's file as it is.
     */
    private static long startOf(int pid) {
        long since;
        if (pid == Process.myPid()) {
            since = Process.getStartElapsedRealtime();
        } else {
            try {
                BufferedReader in = new BufferedReader(new FileReader("/proc/" + pid + "/stat"));
                String stat;
                try {
                    stat = in.readLine();
                } finally {
                    in.close();
                }
                // After the name in parentheses, which may hold spaces: the 3rd field on, so the 22nd is the 20th.
                String[] f = stat.substring(stat.lastIndexOf(')') + 2).split(" ");
                since = Long.parseLong(f[19]) * 1000 / android.system.Os.sysconf(android.system.OsConstants._SC_CLK_TCK);
            } catch (Throwable t) {
                Log.w(TAG, "when process " + pid + " started", t);
                return 0;
            }
        }
        return System.currentTimeMillis() - (android.os.SystemClock.elapsedRealtime() - since);
    }

    private static boolean runtimeLoaded() {
        try {
            BufferedReader in = new BufferedReader(new FileReader("/proc/self/maps"));
            try {
                String line;
                while ((line = in.readLine()) != null) {
                    if (line.endsWith("/libarm32.so")) {
                        return true;
                    }
                }
            } finally {
                in.close();
            }
        } catch (IOException e) {
            Log.w(TAG, "maps", e);
        }
        return false;
    }

    // ---- parts

    /** A density-independent length in pixels. */
    private int dp(float v) {
        return Math.round(v * density());
    }

    private float density() {
        return getResources().getDisplayMetrics().density;
    }

    /** Words in a size, color and weight of the screen's. */
    private TextView text(CharSequence s, float sp, int color, boolean medium) {
        TextView t = new TextView(this);
        t.setText(s);
        t.setTextSize(TypedValue.COMPLEX_UNIT_SP, sp);
        t.setTextColor(color);
        t.setTypeface(medium ? Typeface.create("sans-serif-medium", Typeface.NORMAL) : Typeface.create("sans-serif", Typeface.NORMAL));
        t.setIncludeFontPadding(false);
        if (korean && Build.VERSION.SDK_INT >= 33) {
            // Korean lines end between words, not inside one; Android 12 and before end them between any two syllables.
            Api33.phrases(t);
        }
        return t;
    }

    /** A raised button of words, a pill. */
    private TextView pill(String words, int color, Click click) {
        Soft back = new Soft(look, Soft.RAISED, look.surface, -1, PILL_PAD * density(), dp(2), dp(5));
        TextView t = text(words, 14, color, true);
        t.setGravity(Gravity.CENTER);
        t.setBackground(back);
        t.setPadding(dp(16) + back.pad(), back.pad(), dp(16) + back.pad(), back.pad());
        t.setMinHeight(dp(40) + 2 * back.pad());
        t.setClickable(true);
        t.setFocusable(true);
        t.setOnClickListener(click);
        t.setLayoutParams(new LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT));
        return t;
    }

    /** An opaque surface raised from the glass, which holds rows. */
    private LinearLayout surface() {
        Soft back = card();
        LinearLayout s = column();
        s.setBackground(back);
        s.setPadding(back.pad(), back.pad() + dp(2), back.pad(), back.pad() + dp(2));
        return s;
    }

    /** A card's face and shadows: raised 3 dp from the glass, its shadows 8 dp soft, in a margin of 8 dp. */
    private Soft card() {
        return new Soft(look, Soft.RAISED, look.surface, dp(20), dp(8), dp(3), dp(8));
    }

    /** What a row shows under a finger: pressed into the surface. */
    private Drawable press() {
        GradientDrawable down = new GradientDrawable();
        down.setColor(look.sunken);
        down.setCornerRadius(dp(14));
        StateListDrawable s = new StateListDrawable();
        s.addState(new int[] {android.R.attr.state_pressed}, down);
        return s;
    }

    /** A line between rows. */
    private View rule() {
        View v = new View(this);
        v.setBackgroundColor(look.rule);
        return v;
    }

    /** A rule's place: a pixel high, from the words' left edge to the surface's right one. */
    private LinearLayout.LayoutParams ruleParams() {
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, Math.max(1, dp(1) / 2));
        lp.leftMargin = dp(16);
        return lp;
    }

    private LinearLayout column() {
        LinearLayout l = new LinearLayout(this);
        l.setOrientation(LinearLayout.VERTICAL);
        return l;
    }

    private LinearLayout row() {
        LinearLayout l = new LinearLayout(this);
        l.setOrientation(LinearLayout.HORIZONTAL);
        l.setGravity(Gravity.CENTER_VERTICAL);
        return l;
    }

    private static LinearLayout.LayoutParams wide() {
        return new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
    }

    /** A tap, or the step back after a choice; a named class, as d8 34 trips over anonymous ones from javac 21. */
    private static final class Click implements View.OnClickListener, Runnable {
        private final WeakReference<Panel> panel;
        private final int what;
        private final Object page;
        private final String value;

        Click(Panel panel, int what, Object page, String value) {
            this.panel = new WeakReference<Panel>(panel);
            this.what = what;
            this.page = page;
            this.value = value;
        }

        @Override
        public void onClick(View v) {
            run();
        }

        @Override
        public void run() {
            Panel p = panel.get();
            if (p != null && !p.isFinishing()) {
                try {
                    p.tap(what, page, value);
                } catch (Throwable t) {
                    p.gone(t);
                }
            }
        }
    }

    /**
     * The rows, with a thin bar at their side while they go on beyond what shows: where it lies and how long it is say
     * how much more there is, above and below. It stays, as a side sheet's first view may end at a card's edge.
     */
    private static final class Rows extends ScrollView {
        private final android.graphics.Paint paint = new android.graphics.Paint(android.graphics.Paint.ANTI_ALIAS_FLAG);
        private final android.graphics.RectF bar = new android.graphics.RectF();
        /** The bar's width, and how far it lies from the sheet's edge and the rows' top and bottom. */
        private final float width, inset;

        Rows(Panel p, int color, float width, float inset) {
            super(p);
            this.width = width;
            this.inset = inset;
            paint.setColor(color);
        }

        @Override
        protected void onSizeChanged(int w, int h, int oldw, int oldh) {
            super.onSizeChanged(w, h, oldw, oldh);
            // Rows scrolled out of sight end at the top and bottom edges, not over the head: the sheet lets its parts draw
            // past their edges, for the cards' shadows at the sides, which stay.
            setClipBounds(new android.graphics.Rect(-w, 0, 2 * w, h));
        }

        @Override
        public void onDrawForeground(android.graphics.Canvas c) {
            // Over the rows' fading edges, which would fade the bar's ends too.
            super.onDrawForeground(c);
            View rows = getChildCount() > 0 ? getChildAt(0) : null;
            int all = rows == null ? 0 : rows.getHeight(), shown = getHeight();
            if (all <= shown) {
                // Everything shows: no bar.
                return;
            }
            float track = shown - 2 * inset;
            // As long against the track as what shows against all of it, and never too short to see.
            float length = Math.max(4 * width, track * shown / all);
            float from = (track - length) * getScrollY() / (all - shown);
            // The canvas moves with the rows: the bar stays where the view is.
            float top = getScrollY() + inset + from;
            float right = getWidth() - inset;
            bar.set(right - width, top, right, top + length);
            c.drawRoundRect(bar, width / 2, width / 2, paint);
        }
    }

    /** Scrolls the rows to where they were. */
    private static final class ScrollTo implements Runnable {
        private final ScrollView view;
        private final int y;

        ScrollTo(ScrollView view, int y) {
            this.view = view;
            this.y = y;
        }

        @Override
        public void run() {
            view.scrollTo(0, y);
        }
    }

    /** Has the panel open read the settings again. */
    private static final class Changed implements Runnable {
        @Override
        public void run() {
            Panel p = open.get();
            if (p != null) {
                p.refresh();
            }
        }
    }

    /** Ends the process. */
    private static final class End implements Runnable {
        @Override
        public void run() {
            Process.killProcess(Process.myPid());
        }
    }

    /** Keeps what is in the panel clear of the bars and a cut-out it reaches under. */
    private static final class Insets implements View.OnApplyWindowInsetsListener {
        /** What goes down to the bottom edge (the foot, or the rows where there is none), and its own padding there. */
        private final View last;
        private final int pad;

        Insets(View last, int pad) {
            this.last = last;
            this.pad = pad;
        }

        @Override
        @SuppressWarnings("deprecation")
        public WindowInsets onApplyWindowInsets(View v, WindowInsets in) {
            int[] i = Build.VERSION.SDK_INT >= 30 ? Api30.insets(in)
                    : new int[] {in.getSystemWindowInsetLeft(), in.getSystemWindowInsetTop(), in.getSystemWindowInsetRight(),
                        in.getSystemWindowInsetBottom()};
            // The sides and the top clear of the bars; the last part goes on under the bottom one, its words above it.
            v.setPadding(i[0], i[1], i[2], 0);
            last.setPadding(last.getPaddingLeft(), last.getPaddingTop(), last.getPaddingRight(), pad + i[3]);
            return in;
        }
    }

    /** A switch's track, whose chosen side the track's drawable raises once the sides have their places. */
    static final class Segments extends LinearLayout {
        private final Soft track;
        int chosen = -1;

        Segments(Panel p, Soft track) {
            super(p);
            this.track = track;
            setOrientation(HORIZONTAL);
            setBackground(track);
        }

        @Override
        protected void onLayout(boolean changed, int l, int t, int r, int b) {
            super.onLayout(changed, l, t, r, b);
            View c = chosen >= 0 && chosen < getChildCount() ? getChildAt(chosen) : null;
            track.thumb(c == null ? 0 : c.getLeft(), c == null ? 0 : c.getRight());
        }
    }

    /**
     * The arrow of a row that opens a page, drawn, so that its ink ends at its view's right edge whatever the phone's
     * font, and the view as far in as a switch's track: the arrows and the switches of the first page end flush.
     */
    private View arrow() {
        View v = new View(this);
        v.setBackground(new Chevron(look.muted, dp(1.5f)));
        // About the size the arrow character had at 22 sp.
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(dp(5), dp(10));
        lp.leftMargin = dp(12);
        lp.rightMargin = dp(TRACK_INSET);
        v.setLayoutParams(lp);
        return v;
    }

    /** A chevron pointing right, its point at the right edge, round at its ends and point. */
    private static final class Chevron extends Drawable {
        private final android.graphics.Paint paint = new android.graphics.Paint(android.graphics.Paint.ANTI_ALIAS_FLAG);
        private final android.graphics.Path path = new android.graphics.Path();

        Chevron(int color, float stroke) {
            paint.setColor(color);
            paint.setStyle(android.graphics.Paint.Style.STROKE);
            paint.setStrokeWidth(stroke);
            paint.setStrokeCap(android.graphics.Paint.Cap.ROUND);
            paint.setStrokeJoin(android.graphics.Paint.Join.ROUND);
        }

        @Override
        public void draw(android.graphics.Canvas c) {
            android.graphics.Rect b = getBounds();
            // Half a stroke in from every edge, as the round ends and point reach that far past the lines.
            float h = paint.getStrokeWidth() / 2;
            path.reset();
            path.moveTo(b.left + h, b.top + h);
            path.lineTo(b.right - h, b.exactCenterY());
            path.lineTo(b.left + h, b.bottom - h);
            c.drawPath(path, paint);
        }

        @Override
        public void setAlpha(int alpha) {
            paint.setAlpha(alpha);
        }

        @Override
        public void setColorFilter(android.graphics.ColorFilter filter) {
            paint.setColorFilter(filter);
        }

        @Override
        public int getOpacity() {
            return android.graphics.PixelFormat.TRANSLUCENT;
        }
    }

    /** A choice's round mark: pressed into the surface, with a raised dot in it for the one chosen. */
    private static final class Dot extends Drawable {
        private final Look look;
        private final boolean on;
        private final android.graphics.Paint paint = new android.graphics.Paint(android.graphics.Paint.ANTI_ALIAS_FLAG);

        Dot(Look look, boolean on) {
            this.look = look;
            this.on = on;
        }

        @Override
        public void draw(android.graphics.Canvas c) {
            android.graphics.Rect b = getBounds();
            float r = Math.min(b.width(), b.height()) / 2f, x = b.exactCenterX(), y = b.exactCenterY();
            paint.setStyle(android.graphics.Paint.Style.FILL);
            paint.setColor(look.sunken);
            c.drawCircle(x, y, r, paint);
            paint.setStyle(android.graphics.Paint.Style.STROKE);
            paint.setStrokeWidth(Math.max(1, r / 7));
            paint.setColor(on ? look.ink : look.muted);
            c.drawCircle(x, y, r - paint.getStrokeWidth() / 2, paint);
            if (on) {
                paint.setStyle(android.graphics.Paint.Style.FILL);
                c.drawCircle(x, y, r * 0.45f, paint);
            }
        }

        @Override
        public void setAlpha(int alpha) {
            paint.setAlpha(alpha);
        }

        @Override
        public void setColorFilter(android.graphics.ColorFilter filter) {
            paint.setColorFilter(filter);
        }

        @Override
        public int getOpacity() {
            return android.graphics.PixelFormat.TRANSLUCENT;
        }
    }

    /** The foot's surface: opaque, with a line along its top where it meets the glass. */
    private static final class Foot extends Drawable {
        private final Look look;
        private final int line;
        private final android.graphics.Paint paint = new android.graphics.Paint();

        Foot(Look look, int line) {
            this.look = look;
            this.line = line;
        }

        @Override
        public void draw(android.graphics.Canvas c) {
            android.graphics.Rect b = getBounds();
            paint.setColor(look.surface);
            c.drawRect(b, paint);
            paint.setColor(look.rule);
            c.drawRect(b.left, b.top, b.right, b.top + line, paint);
        }

        @Override
        public void setAlpha(int alpha) {
            // Opaque: the words on it must read.
        }

        @Override
        public void setColorFilter(android.graphics.ColorFilter filter) {
            // Its colors are its own.
        }

        @Override
        public int getOpacity() {
            return android.graphics.PixelFormat.OPAQUE;
        }
    }

    /**
     * The app's screens that are alive in this process, which the bootstrap follows from the app's start: the panel
     * knows from them whether the app runs, and which bars its screen hides.
     */
    static final class Live extends Bootstrap.Screens {
        private static final ArrayList<WeakReference<Activity>> ALIVE = new ArrayList<WeakReference<Activity>>();

        @Override
        public void onActivityCreated(Activity activity, Bundle state) {
            synchronized (ALIVE) {
                ALIVE.add(new WeakReference<Activity>(activity));
            }
        }

        /** Whether the shortcut was looked at again after the app's first screen showed. */
        private boolean looked;

        @Override
        public void onActivityResumed(Activity activity) {
            // The one last in front at the end, which is the one the panel goes over to.
            synchronized (ALIVE) {
                remove(activity);
                ALIVE.add(new WeakReference<Activity>(activity));
            }
            if (!looked && !(activity instanceof Panel)) {
                // A while after the app's first screen came up: an app adds its own dynamic shortcuts by then, and the
                // settings shortcut goes after them, or gives its place back.
                looked = true;
                new Handler(Looper.getMainLooper()).postDelayed(new Recheck(activity.getApplicationContext()), 3000);
            }
        }

        @Override
        public void onActivityDestroyed(Activity activity) {
            synchronized (ALIVE) {
                remove(activity);
            }
        }

        /** Takes one out, with those gone already. */
        private static void remove(Activity activity) {
            for (int i = ALIVE.size() - 1; i >= 0; i--) {
                Activity a = ALIVE.get(i).get();
                if (a == null || a == activity) {
                    ALIVE.remove(i);
                }
            }
        }

        /** The app's screen last in front that is alive and not a panel, or null when the app has none. */
        static Activity app(Activity self) {
            synchronized (ALIVE) {
                for (int i = ALIVE.size() - 1; i >= 0; i--) {
                    Activity a = ALIVE.get(i).get();
                    if (a != null && a != self && !(a instanceof Panel) && !a.isFinishing()) {
                        return a;
                    }
                }
            }
            return null;
        }
    }

    /** Has the shortcut looked at again (Launcher), in the app's process. */
    private static final class Recheck implements Runnable {
        private final android.content.Context context;

        Recheck(android.content.Context context) {
            this.context = context;
        }

        @Override
        public void run() {
            Launcher.publish(context, Process.is64Bit());
        }
    }

    // ---- the calls of newer Android, each in a class of its own that an older phone never loads

    @TargetApi(28)
    private static final class Api28 {
        static void edges(WindowManager.LayoutParams lp) {
            lp.layoutInDisplayCutoutMode = WindowManager.LayoutParams.LAYOUT_IN_DISPLAY_CUTOUT_MODE_SHORT_EDGES;
        }
    }

    @TargetApi(29)
    private static final class Api29 {
        /** No scrim of Android's own behind the bars: what is under them is the panel's. */
        static void clearBars(Window w) {
            w.setNavigationBarContrastEnforced(false);
            w.setStatusBarContrastEnforced(false);
        }

    }

    @TargetApi(30)
    private static final class Api30 {
        /** Laid out over the whole screen, cut-out included, as the bars take nothing off the window. */
        static void edges(Window w, WindowManager.LayoutParams lp) {
            // Nor do they take anything off its views: the panel pads them itself.
            w.setDecorFitsSystemWindows(false);
            lp.setFitInsetsTypes(0);
            lp.setFitInsetsSides(0);
            lp.layoutInDisplayCutoutMode = WindowManager.LayoutParams.LAYOUT_IN_DISPLAY_CUTOUT_MODE_ALWAYS;
        }

        /** The bars the app's window hides, hidden here too, coming back with a swipe as in a game. */
        static void bars(Window app, Window panel, boolean dark, boolean bottom) {
            WindowInsetsController c = panel.getInsetsController();
            if (c == null) {
                return;
            }
            // Dark icons on a light panel: the navigation bar's along its foot or side, the status bar's where the
            // panel runs up the side under it; above a sheet at the foot, the app's own.
            int lightNav = WindowInsetsController.APPEARANCE_LIGHT_NAVIGATION_BARS;
            int lightStatus = WindowInsetsController.APPEARANCE_LIGHT_STATUS_BARS;
            WindowInsetsController own = app == null ? null : app.getInsetsController();
            int appStatus = own == null ? 0 : own.getSystemBarsAppearance() & lightStatus;
            int status = bottom ? appStatus : dark ? 0 : lightStatus;
            c.setSystemBarsAppearance((dark ? 0 : lightNav) | status, lightNav | lightStatus);
            WindowInsets in = app == null ? null : app.getDecorView().getRootWindowInsets();
            if (in == null) {
                // No app under the panel: the bars show, as they do for any screen, also after the controller's page.
                c.show(WindowInsets.Type.systemBars());
                return;
            }
            c.setSystemBarsBehavior(WindowInsetsController.BEHAVIOR_SHOW_TRANSIENT_BARS_BY_SWIPE);
            // As the app has them: back from the controller's page, which hides both, those it shows come back.
            for (int type : new int[] {WindowInsets.Type.statusBars(), WindowInsets.Type.navigationBars()}) {
                if (in.isVisible(type)) {
                    c.show(type);
                } else {
                    c.hide(type);
                }
            }
        }

        /** The system's bars that lie over a game's window, which takes insets for them, hidden, coming back with a swipe. */
        static void hideBarsOver(WindowInsets game, Window panel) {
            WindowInsetsController c = panel.getInsetsController();
            if (c == null || game == null) {
                return;
            }
            int types = 0;
            for (int type : new int[] {WindowInsets.Type.statusBars(), WindowInsets.Type.navigationBars()}) {
                android.graphics.Insets i = game.getInsets(type);
                if (i.left > 0 || i.top > 0 || i.right > 0 || i.bottom > 0) {
                    types |= type;
                }
            }
            if (types != 0) {
                c.setSystemBarsBehavior(WindowInsetsController.BEHAVIOR_SHOW_TRANSIENT_BARS_BY_SWIPE);
                c.hide(types);
            }
        }

        /** What the bars that show and a cut-out take of the panel: left, top, right, bottom. */
        static int[] insets(WindowInsets in) {
            android.graphics.Insets i = in.getInsets(WindowInsets.Type.systemBars() | WindowInsets.Type.displayCutout());
            return new int[] {i.left, i.top, i.right, i.bottom};
        }
    }

    @TargetApi(33)
    private static final class Api33 {
        /** Lines that end between phrases, as Korean is read, rather than between any two syllables. */
        static void phrases(TextView t) {
            t.setLineBreakWordStyle(android.graphics.text.LineBreakConfig.LINE_BREAK_WORD_STYLE_PHRASE);
        }

        /**
         * Has Back go up a page while wanted, by a callback of the panel's ahead of Android's own; returns it, or null
         * once it is let go of. Android calls it only for an app with the back gesture's preview, which gets no
         * onBackPressed; the others keep onBackPressed.
         */
        static Object up(Panel p, Object before, boolean wanted) {
            android.window.OnBackInvokedDispatcher d = p.getOnBackInvokedDispatcher();
            if (wanted && before == null) {
                Up u = new Up(p);
                d.registerOnBackInvokedCallback(android.window.OnBackInvokedDispatcher.PRIORITY_DEFAULT, u);
                return u;
            }
            if (!wanted && before != null) {
                d.unregisterOnBackInvokedCallback((android.window.OnBackInvokedCallback) before);
                return null;
            }
            return before;
        }
    }

    /** Back, from Android 13's dispatcher: up a page, as the Back pill goes. */
    @TargetApi(33)
    private static final class Up implements android.window.OnBackInvokedCallback {
        private final Click back;

        Up(Panel p) {
            back = new Click(p, BACK, null, null);
        }

        @Override
        public void onBackInvoked() {
            back.run();
        }
    }

    @TargetApi(31)
    private static final class Api31 {
        /**
         * Blurs what is behind the glass where the phone allows it now, and follows when that changes; returns what
         * follows, in place of the one before (before), which goes.
         */
        @SuppressWarnings("unchecked")
        static Object blur(Activity a, Window w, Soft.Glass glass, int radius, Object before) {
            w.setBackgroundBlurRadius(radius);
            WindowManager wm = a.getWindowManager();
            if (before != null) {
                wm.removeCrossWindowBlurEnabledListener((Consumer<Boolean>) before);
            }
            glass.blurred(wm.isCrossWindowBlurEnabled());
            Follow f = new Follow(glass);
            wm.addCrossWindowBlurEnabledListener(a.getMainExecutor(), f);
            return f;
        }

        /** Lets go of what follows the blur. */
        @SuppressWarnings("unchecked")
        static void end(Activity a, Object follow) {
            a.getWindowManager().removeCrossWindowBlurEnabledListener((Consumer<Boolean>) follow);
        }
    }

    /**
     * Keeps the glass's tint with the blur, which a power saver turns off and on. Of the raw type: d8 34 trips over the
     * bridge method javac writes for a typed one.
     */
    @SuppressWarnings("rawtypes")
    private static final class Follow implements Consumer {
        private final Soft.Glass glass;

        Follow(Soft.Glass glass) {
            this.glass = glass;
        }

        @Override
        public void accept(Object on) {
            glass.blurred(Boolean.TRUE.equals(on));
        }
    }
}
