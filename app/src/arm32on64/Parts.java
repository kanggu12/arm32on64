package arm32on64;

import android.app.Activity;
import android.graphics.Canvas;
import android.graphics.ColorFilter;
import android.graphics.Paint;
import android.graphics.Path;
import android.graphics.PixelFormat;
import android.graphics.Rect;
import android.graphics.RectF;
import android.graphics.Typeface;
import android.graphics.drawable.Drawable;
import android.graphics.drawable.GradientDrawable;
import android.graphics.drawable.StateListDrawable;
import android.text.TextUtils;
import android.util.TypedValue;
import android.view.Gravity;
import android.view.View;
import android.view.ViewGroup;
import android.widget.LinearLayout;
import android.widget.TextView;

/**
 * The pieces the app's screens are made of, as the settings panel in packed apps makes them (the bootstrap's Panel, Look
 * and Soft): neutral grays raised and pressed by soft shadows, a frosted bar at the top and a frosted button at the foot,
 * opaque cards for every word that is read, and color only where it means something: the brand's azure for what
 * arm32on64 does and for work under way, green for what runs, amber for what is worth a look, red for what failed.
 */
final class Parts {
    /** The margin a pill keeps around its face for its shadow, in dp. */
    static final int PILL_PAD = 5;

    final Activity a;
    final Look look;
    final boolean dark;
    /** What runs, or is done: the interface's own green on the computer. */
    final int good;
    /** What failed: its red. */
    final int fail;

    Parts(Activity a, boolean dark) {
        this.a = a;
        this.dark = dark;
        look = Look.of(dark);
        good = dark ? 0xFF5CD68A : 0xFF187A43;
        fail = dark ? 0xFFFF6B6B : 0xFFBF2A35;
    }

    /** A density-independent length in pixels. */
    int dp(float v) {
        return Math.round(v * a.getResources().getDisplayMetrics().density);
    }

    /** Words in a size, color and weight of the screens'. */
    TextView text(CharSequence s, float sp, int color, boolean medium) {
        TextView t = new TextView(a);
        t.setText(s);
        t.setTextSize(TypedValue.COMPLEX_UNIT_SP, sp);
        t.setTextColor(color);
        t.setTypeface(Typeface.create(medium ? "sans-serif-medium" : "sans-serif", Typeface.NORMAL));
        t.setIncludeFontPadding(false);
        // Lines a little apart, as the panel's read.
        t.setLineSpacing(0, 1.15f);
        if (Say.korean && android.os.Build.VERSION.SDK_INT >= 33) {
            // Korean lines end between phrases, as it is read.
            t.setLineBreakWordStyle(android.graphics.text.LineBreakConfig.LINE_BREAK_WORD_STYLE_PHRASE);
        }
        return t;
    }

    /** Words on one line, cut with an ellipsis where they do not fit. */
    TextView line(CharSequence s, float sp, int color, boolean medium) {
        TextView t = text(s, sp, color, medium);
        t.setSingleLine(true);
        t.setEllipsize(TextUtils.TruncateAt.END);
        return t;
    }

    /** A raised button of words, a pill; its words in color, the brand's for the action a sheet is for. */
    TextView pill(String words, int color, View.OnClickListener click) {
        Soft back = new Soft(look, Soft.RAISED, look.surface, -1, PILL_PAD * density(), dp(2), dp(5));
        TextView t = text(words, 15, color, true);
        // On one line: where two do not fit side by side, they stand one over the other (Pills).
        t.setSingleLine(true);
        t.setGravity(Gravity.CENTER);
        t.setBackground(back);
        t.setPadding(dp(18) + back.pad(), back.pad(), dp(18) + back.pad(), back.pad());
        t.setMinHeight(dp(44) + 2 * back.pad());
        t.setClickable(true);
        t.setFocusable(true);
        t.setOnClickListener(click);
        t.setLayoutParams(new LinearLayout.LayoutParams(ViewGroup.LayoutParams.WRAP_CONTENT, ViewGroup.LayoutParams.WRAP_CONTENT));
        return t;
    }

    /** An opaque surface raised from the page, which holds rows. */
    LinearLayout card() {
        Soft back = cardFace();
        LinearLayout s = column();
        s.setBackground(back);
        s.setPadding(back.pad(), back.pad() + dp(2), back.pad(), back.pad() + dp(2));
        return s;
    }

    /** A card's face and shadows: raised 3 dp, its shadows 8 dp soft, in a margin of 8 dp. */
    Soft cardFace() {
        return new Soft(look, Soft.RAISED, look.surface, dp(20), dp(8), dp(3), dp(8));
    }

    /** What a row shows under a finger: pressed into the card. */
    Drawable press() {
        GradientDrawable down = new GradientDrawable();
        down.setColor(look.sunken);
        down.setCornerRadius(dp(14));
        StateListDrawable s = new StateListDrawable();
        s.addState(new int[] {android.R.attr.state_pressed}, down);
        return s;
    }

    /** A line between rows. */
    View rule() {
        View v = new View(a);
        v.setBackgroundColor(look.rule);
        return v;
    }

    /** A rule's place: a pixel high, from the words' left edge to the card's right one. */
    LinearLayout.LayoutParams ruleParams() {
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, Math.max(1, dp(1) / 2));
        lp.leftMargin = dp(16);
        return lp;
    }

    LinearLayout column() {
        LinearLayout l = new LinearLayout(a);
        l.setOrientation(LinearLayout.VERTICAL);
        return l;
    }

    LinearLayout row() {
        LinearLayout l = new LinearLayout(a);
        l.setOrientation(LinearLayout.HORIZONTAL);
        l.setGravity(Gravity.CENTER_VERTICAL);
        return l;
    }

    static LinearLayout.LayoutParams wide() {
        return new LinearLayout.LayoutParams(ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
    }

    /** A gap of some dp in a column or a row. */
    View gap(int dp) {
        View v = new View(a);
        v.setLayoutParams(new LinearLayout.LayoutParams(dp(dp), dp(dp)));
        return v;
    }

    float density() {
        return a.getResources().getDisplayMetrics().density;
    }

    /**
     * A row of a card: a title and the words under it, with an arrow where it opens something. A row that does nothing
     * now is quieter, and its words under say why.
     */
    LinearLayout item(String title, CharSequence under, boolean opens, boolean enabled, View.OnClickListener click) {
        LinearLayout r = row();
        r.setPadding(dp(16), dp(14), dp(12), dp(14));
        r.setMinimumHeight(dp(56));
        LinearLayout words = column();
        TextView t = text(title, 16, enabled ? look.ink : look.muted, true);
        words.addView(t, wide());
        if (under != null && under.length() > 0) {
            TextView u = text(under, 14, look.muted, false);
            u.setPadding(0, dp(5), 0, 0);
            words.addView(u, wide());
        }
        r.addView(words, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 1));
        if (opens && enabled) {
            r.addView(arrow());
        }
        if (click != null && enabled) {
            r.setBackground(press());
            r.setClickable(true);
            r.setFocusable(true);
            r.setOnClickListener(click);
        }
        r.setContentDescription(title + (under == null ? "" : ", " + under));
        return r;
    }

    /** A row of a fact: its name on the left, its value on the right, both read. */
    LinearLayout fact(String name, CharSequence value) {
        LinearLayout r = row();
        r.setPadding(dp(16), dp(12), dp(16), dp(12));
        r.setGravity(Gravity.TOP);
        // Name and value stand on one baseline, and the letters of a Korean name reach lower than a Latin value's: the
        // value moves down by the difference, its last line into the row's margin, which must not cut it.
        r.setClipToPadding(false);
        TextView n = text(name, 15, look.muted, false);
        r.addView(n, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 2));
        TextView v = text(value, 15, look.ink, false);
        v.setGravity(Gravity.END);
        // Package names and file names break anywhere rather than run past the card.
        v.setBreakStrategy(android.text.Layout.BREAK_STRATEGY_SIMPLE);
        r.addView(v, new LinearLayout.LayoutParams(0, ViewGroup.LayoutParams.WRAP_CONTENT, 3));
        return r;
    }

    /** A fact whose value is long: its name, and the value under it, the width of the card, in a face of even letters. */
    LinearLayout factBelow(String name, CharSequence value) {
        LinearLayout r = column();
        r.setPadding(dp(16), dp(12), dp(16), dp(12));
        r.addView(text(name, 15, look.muted, false), wide());
        TextView v = text(value, 15, look.ink, false);
        v.setTypeface(Typeface.MONOSPACE);
        v.setPadding(0, dp(6), 0, 0);
        r.addView(v, wide());
        return r;
    }

    /**
     * The pills at a sheet's foot: side by side at its right, the action it is for last; one over the other, each the
     * row's width, where they do not fit side by side, as on a small screen or with large words.
     */
    static final class Pills extends ViewGroup {
        private final int gap;
        private boolean stacked;

        Pills(android.content.Context c, int gap) {
            super(c);
            this.gap = gap;
        }

        @Override
        protected void onMeasure(int widthSpec, int heightSpec) {
            int room = MeasureSpec.getSize(widthSpec) - getPaddingLeft() - getPaddingRight();
            int want = 0, n = 0;
            for (int i = 0; i < getChildCount(); i++) {
                View v = getChildAt(i);
                v.measure(MeasureSpec.makeMeasureSpec(0, MeasureSpec.UNSPECIFIED), MeasureSpec.makeMeasureSpec(0, MeasureSpec.UNSPECIFIED));
                want += v.getMeasuredWidth() + (n++ > 0 ? gap : 0);
            }
            stacked = n > 1 && want > room;
            int h = 0;
            for (int i = 0; i < getChildCount(); i++) {
                View v = getChildAt(i);
                if (stacked) {
                    v.measure(MeasureSpec.makeMeasureSpec(room, MeasureSpec.EXACTLY), MeasureSpec.makeMeasureSpec(0, MeasureSpec.UNSPECIFIED));
                    h += v.getMeasuredHeight() + (i > 0 ? gap : 0);
                } else {
                    h = Math.max(h, v.getMeasuredHeight());
                }
            }
            setMeasuredDimension(MeasureSpec.getSize(widthSpec), h + getPaddingTop() + getPaddingBottom());
        }

        @Override
        protected void onLayout(boolean changed, int l, int t, int r, int b) {
            int top = getPaddingTop();
            if (stacked) {
                // The action the sheet is for first, nearest the thumb's reach at the top of the pair.
                for (int i = getChildCount() - 1; i >= 0; i--) {
                    View v = getChildAt(i);
                    v.layout(getPaddingLeft(), top, getPaddingLeft() + v.getMeasuredWidth(), top + v.getMeasuredHeight());
                    top += v.getMeasuredHeight() + gap;
                }
                return;
            }
            int right = r - l - getPaddingRight();
            for (int i = getChildCount() - 1; i >= 0; i--) {
                View v = getChildAt(i);
                v.layout(right - v.getMeasuredWidth(), top, right, top + v.getMeasuredHeight());
                right -= v.getMeasuredWidth() + gap;
            }
        }
    }

    /** An arrow pointing right, at a row's end: it opens something. */
    View arrow() {
        View v = new View(a);
        v.setBackground(new Chevron(look.muted, dp(2)));
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(dp(8), dp(14));
        lp.leftMargin = dp(12);
        lp.rightMargin = dp(4);
        v.setLayoutParams(lp);
        return v;
    }

    /** A dot of a color before words, as the interface marks a state. */
    View dot(int color) {
        View v = new View(a);
        GradientDrawable d = new GradientDrawable();
        d.setShape(GradientDrawable.OVAL);
        d.setColor(color);
        v.setBackground(d);
        LinearLayout.LayoutParams lp = new LinearLayout.LayoutParams(dp(8), dp(8));
        lp.rightMargin = dp(8);
        v.setLayoutParams(lp);
        return v;
    }

    /** Words with a dot of their color before them. */
    LinearLayout state(String words, int color, float sp) {
        LinearLayout r = row();
        r.addView(dot(color));
        r.addView(text(words, sp, color == look.muted ? look.muted : ink(color), false));
        return r;
    }

    /** The words beside a dot: in the dot's color where that reads as well as text must, else the ink. */
    int ink(int color) {
        return color;
    }

    /** A chevron pointing right, its point at the right edge, round at its ends and point. */
    static final class Chevron extends Drawable {
        private final Paint paint = new Paint(Paint.ANTI_ALIAS_FLAG);
        private final Path path = new Path();

        Chevron(int color, float width) {
            paint.setColor(color);
            paint.setStyle(Paint.Style.STROKE);
            paint.setStrokeWidth(width);
            paint.setStrokeCap(Paint.Cap.ROUND);
            paint.setStrokeJoin(Paint.Join.ROUND);
        }

        @Override
        public void draw(Canvas c) {
            Rect b = getBounds();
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
        public void setColorFilter(ColorFilter f) {
            paint.setColorFilter(f);
        }

        @Override
        public int getOpacity() {
            return PixelFormat.TRANSLUCENT;
        }
    }

    /**
     * Frosted glass that stands apart from the page: the bar along the top, with a line of light along its foot, or the
     * button at the foot, a pill with its soft shadow and a line of light all around. What scrolls under it shows through
     * the tint a little, which is opaque enough for its words to read on any of it.
     */
    static final class Frost extends Drawable {
        private final Look look;
        private final boolean pill;
        private final float stroke, shadow;
        private final Paint fill = new Paint(Paint.ANTI_ALIAS_FLAG);
        private final Paint edge = new Paint(Paint.ANTI_ALIAS_FLAG);
        private final Paint soft = new Paint(Paint.ANTI_ALIAS_FLAG);
        private final RectF r = new RectF();

        Frost(Look look, boolean pill, float stroke, float shadow) {
            this.look = look;
            this.pill = pill;
            this.stroke = stroke;
            this.shadow = shadow;
            fill.setColor(look.glassFill(false));
            edge.setStyle(Paint.Style.STROKE);
            edge.setStrokeWidth(stroke);
            edge.setColor(look.glassEdge);
            soft.setColor(look.glassFill(false));
            soft.setShadowLayer(shadow, 0, shadow / 3, look.shade);
        }

        @Override
        public void draw(Canvas c) {
            Rect b = getBounds();
            if (!pill) {
                c.drawRect(b, fill);
                c.drawLine(b.left, b.bottom - stroke / 2, b.right, b.bottom - stroke / 2, edge);
                return;
            }
            // Inside the margin its shadow takes.
            r.set(b.left + shadow, b.top + shadow, b.right - shadow, b.bottom - shadow);
            float radius = r.height() / 2;
            c.drawRoundRect(r, radius, radius, soft);
            c.drawRoundRect(r, radius, radius, fill);
            r.inset(stroke / 2, stroke / 2);
            c.drawRoundRect(r, radius, radius, edge);
        }

        @Override
        public void setAlpha(int alpha) {
            // Its own opacity is what keeps the words readable.
        }

        @Override
        public void setColorFilter(ColorFilter f) {
            // Its colors are its own.
        }

        @Override
        public int getOpacity() {
            return PixelFormat.TRANSLUCENT;
        }
    }

    /**
     * Where a step is: a ring pressed into the card while it waits, a dot of the brand's color while it runs, a check in
     * green once done, a cross in red where it failed.
     */
    static final class Mark extends Drawable {
        static final int WAITING = 0, RUNNING = 1, DONE = 2, FAILED = 3;
        private final Parts p;
        private final int state;
        private final Paint paint = new Paint(Paint.ANTI_ALIAS_FLAG);
        private final Path path = new Path();

        Mark(Parts p, int state) {
            this.p = p;
            this.state = state;
        }

        @Override
        public void draw(Canvas c) {
            Rect b = getBounds();
            float cx = b.exactCenterX(), cy = b.exactCenterY(), r = Math.min(b.width(), b.height()) / 2f;
            float w = p.dp(2);
            paint.setStyle(Paint.Style.FILL);
            switch (state) {
                case RUNNING:
                    paint.setColor(p.look.brand);
                    c.drawCircle(cx, cy, r, paint);
                    paint.setColor(p.look.surface);
                    c.drawCircle(cx, cy, r * 0.38f, paint);
                    break;
                case DONE:
                    paint.setColor(p.good);
                    c.drawCircle(cx, cy, r, paint);
                    paint.setColor(p.look.surface);
                    paint.setStyle(Paint.Style.STROKE);
                    paint.setStrokeWidth(w);
                    paint.setStrokeCap(Paint.Cap.ROUND);
                    paint.setStrokeJoin(Paint.Join.ROUND);
                    path.reset();
                    path.moveTo(cx - r * 0.45f, cy + r * 0.02f);
                    path.lineTo(cx - r * 0.1f, cy + r * 0.36f);
                    path.lineTo(cx + r * 0.48f, cy - r * 0.3f);
                    c.drawPath(path, paint);
                    break;
                case FAILED:
                    paint.setColor(p.fail);
                    c.drawCircle(cx, cy, r, paint);
                    paint.setColor(p.look.surface);
                    paint.setStyle(Paint.Style.STROKE);
                    paint.setStrokeWidth(w);
                    paint.setStrokeCap(Paint.Cap.ROUND);
                    float d = r * 0.36f;
                    c.drawLine(cx - d, cy - d, cx + d, cy + d, paint);
                    c.drawLine(cx - d, cy + d, cx + d, cy - d, paint);
                    break;
                default:
                    paint.setColor(p.look.sunken);
                    c.drawCircle(cx, cy, r, paint);
                    paint.setColor(p.look.rule);
                    paint.setStyle(Paint.Style.STROKE);
                    paint.setStrokeWidth(w / 2);
                    c.drawCircle(cx, cy, r - w / 4, paint);
            }
        }

        @Override
        public void setAlpha(int alpha) {
            paint.setAlpha(alpha);
        }

        @Override
        public void setColorFilter(ColorFilter f) {
            paint.setColorFilter(f);
        }

        @Override
        public int getOpacity() {
            return PixelFormat.TRANSLUCENT;
        }
    }

    /** A bar of how far a step is: a track pressed into the card, filled in the brand's color; a moving part while it cannot tell. */
    static final class Bar extends Drawable {
        private final Parts p;
        private float part = -1;
        private final Paint paint = new Paint(Paint.ANTI_ALIAS_FLAG);
        private final RectF r = new RectF();
        private long started = System.nanoTime();

        Bar(Parts p) {
            this.p = p;
        }

        /** How far, from 0 to 1, or below 0 for not known. */
        void set(float part) {
            this.part = part;
            invalidateSelf();
        }

        @Override
        public void draw(Canvas c) {
            Rect b = getBounds();
            float radius = b.height() / 2f;
            r.set(b);
            paint.setColor(p.look.sunken);
            c.drawRoundRect(r, radius, radius, paint);
            paint.setColor(p.look.brand);
            if (part >= 0) {
                r.right = b.left + Math.max(b.height(), b.width() * Math.min(1, part));
                c.drawRoundRect(r, radius, radius, paint);
                return;
            }
            // Not known: a third of the track that goes across, again and again, while it is drawn.
            float t = ((System.nanoTime() - started) / 1e9f) % 1.4f / 1.4f;
            float w = b.width() / 3f;
            float from = b.left - w + t * (b.width() + w);
            r.left = Math.max(b.left, from);
            r.right = Math.min(b.right, from + w);
            if (r.right > r.left) {
                c.drawRoundRect(r, radius, radius, paint);
            }
            invalidateSelf();
        }

        @Override
        public void setAlpha(int alpha) {
            paint.setAlpha(alpha);
        }

        @Override
        public void setColorFilter(ColorFilter f) {
            paint.setColorFilter(f);
        }

        @Override
        public int getOpacity() {
            return PixelFormat.TRANSLUCENT;
        }
    }
}
