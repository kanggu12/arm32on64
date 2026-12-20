package arm32on64;

import android.graphics.Bitmap;
import android.graphics.Canvas;
import android.graphics.ColorFilter;
import android.graphics.Outline;
import android.graphics.Paint;
import android.graphics.Path;
import android.graphics.PixelFormat;
import android.graphics.Rect;
import android.graphics.RectF;
import android.graphics.drawable.Drawable;

/**
 * A surface of the settings screen, drawn as neumorphism draws it: the same gray as what it stands on, raised by a soft
 * shadow away from the light and a soft light on the lit side, or pressed into it by the same two inside its edge. The
 * shadows lie in a margin of pad around the shape, and past it by room(), which the view's parent leaves free.
 *
 * It is drawn by the CPU into a picture of its own, once for each size and state, and the screen's canvas only shows that
 * picture. A soft shadow drawn by the GPU needs a blur that the GPU compiles first, on the app's main thread, which is also
 * the game's: on a software GPU that took seconds, long enough for Android to call the game unresponsive. The CPU's
 * blur takes a few milliseconds, and every Android draws it, so phones before Android 9 have the shadows too.
 */
final class Soft extends Drawable {
    /** Raised from what it stands on, or pressed into it. */
    static final int RAISED = 0, SUNKEN = 1;

    private final Look look;
    private final int kind;
    private final int color;
    /** The corners' radius, or below 0 for half the height: a pill. */
    private final float radius;
    /** The margin around the shape that its shadow takes. */
    private final float pad;
    /** How far the shadows lie from the shape, and how soft they are. */
    private final float depth, blur;
    private final Paint fill = new Paint(Paint.ANTI_ALIAS_FLAG);
    private final Paint shadow = new Paint(Paint.ANTI_ALIAS_FLAG);
    private final RectF shape = new RectF();
    private final RectF part = new RectF();
    /** The hole of the frame whose shadows press a shape in. */
    private final RectF hole = new RectF();
    private final Path clip = new Path();
    private final Path ring = new Path();
    /** A raised part of a pressed surface, the switch's thumb: from and to, in the view's pixels; none while to <= from. */
    private float thumbFrom, thumbTo;
    /** Whether a finger is on it now: a raised surface goes down. */
    private boolean pressed;
    /** The picture of it that the screen shows, with room() around the bounds; drawn again while stale. */
    private Bitmap picture;
    private boolean stale = true;

    Soft(Look look, int kind, int color, float radius, float pad, float depth, float blur) {
        this.look = look;
        this.kind = kind;
        this.color = color;
        this.radius = radius;
        this.pad = pad;
        this.depth = depth;
        this.blur = blur;
    }

    /** Raises the part from..to of a pressed surface, a switch's chosen side, and draws again. */
    void thumb(float from, float to) {
        thumbFrom = from;
        thumbTo = to;
        stale = true;
        invalidateSelf();
    }

    /** The margin around the shape, which a view adds to its padding. */
    int pad() {
        return Math.round(pad);
    }

    /**
     * How far past the view's edge the shadows reach, in pixels: their offset and three times the blur's spread (the
     * sigma Android takes for a shadow's radius), less the margin. What holds the view gives it that much room, and
     * does not cut it off at the view's edge, so that the shadows fade out whole.
     */
    int room() {
        float sigma = blur * 0.57735f + 0.5f;
        return Math.max(0, (int) Math.ceil(depth + 3 * sigma - pad));
    }

    @Override
    public boolean isStateful() {
        // A raised one shows a finger on it.
        return kind == RAISED;
    }

    @Override
    protected boolean onStateChange(int[] state) {
        boolean now = false;
        for (int s : state) {
            now |= s == android.R.attr.state_pressed;
        }
        if (now == pressed) {
            return false;
        }
        pressed = now;
        stale = true;
        invalidateSelf();
        return true;
    }

    @Override
    protected void onBoundsChange(Rect bounds) {
        // Another size: the picture is made again at the next draw.
        stale = true;
    }

    @Override
    public void draw(Canvas canvas) {
        // A canvas of the CPU's own (a capture, an old phone's software drawing) takes it as it is.
        if (!canvas.isHardwareAccelerated()) {
            paint(canvas);
            return;
        }
        Rect b = getBounds();
        int m = room(), w = b.width() + 2 * m, h = b.height() + 2 * m;
        if (w <= 0 || h <= 0) {
            return;
        }
        if (stale || picture == null) {
            // The same picture again where the size is the same, cleared; a new one for another size.
            if (picture == null || picture.getWidth() != w || picture.getHeight() != h) {
                if (picture != null) {
                    picture.recycle();
                }
                picture = Bitmap.createBitmap(w, h, Bitmap.Config.ARGB_8888);
            } else {
                picture.eraseColor(0);
            }
            Canvas c = new Canvas(picture);
            // The bounds' corner at room() from the picture's, so that the shadows past the bounds are in it too.
            c.translate(m - b.left, m - b.top);
            paint(c);
            stale = false;
        }
        canvas.drawBitmap(picture, b.left - m, b.top - m, null);
    }

    /** Draws it on a canvas of the CPU: the shape, its shadows and the switch's raised half. */
    private void paint(Canvas canvas) {
        Rect b = getBounds();
        shape.set(b.left + pad, b.top + pad, b.right - pad, b.bottom - pad);
        float r = radius < 0 ? shape.height() / 2 : radius;
        if (kind == RAISED && !pressed) {
            raise(canvas, shape, r, color, depth, blur);
        } else {
            // Pressed into what it stands on: a little darker, lit from inside at the far edge.
            fill.setColor(kind == RAISED ? look.sunken : color);
            canvas.drawRoundRect(shape, r, r, fill);
            press(canvas, shape, r);
        }
        if (thumbTo > thumbFrom) {
            // Flush with the track's edges: a raised half of the pressed shape.
            part.set(Math.max(shape.left, thumbFrom), shape.top, Math.min(shape.right, thumbTo), shape.bottom);
            raise(canvas, part, r, look.thumb, depth / 2, blur / 2);
        }
    }

    /** Draws a raised shape: a shadow away from the light, a light on the near side, then the shape over both. */
    private void raise(Canvas canvas, RectF where, float r, int surface, float d, float soft) {
        shadow.setColor(surface);
        shadow.setShadowLayer(soft, d, d, look.shade);
        canvas.drawRoundRect(where, r, r, shadow);
        shadow.setShadowLayer(soft, -d, -d, look.lit);
        canvas.drawRoundRect(where, r, r, shadow);
        fill.setColor(surface);
        canvas.drawRoundRect(where, r, r, fill);
    }

    /** Draws the inner shadows of a pressed shape: dark under its near edge, light inside its far one. */
    private void press(Canvas canvas, RectF where, float r) {
        canvas.save();
        clip.reset();
        clip.addRoundRect(where, r, r, Path.Direction.CW);
        canvas.clipPath(clip);
        // A frame around the shape, outside the clip: only its shadows fall inside. Its hole is 2 px wider than the
        // clip, so that the soft pixels of its own edge stay outside too, and draw no dark line along the shape's curve.
        ring.reset();
        ring.setFillType(Path.FillType.EVEN_ODD);
        ring.addRect(where.left - 4 * blur, where.top - 4 * blur, where.right + 4 * blur, where.bottom + 4 * blur, Path.Direction.CW);
        hole.set(where.left - 2, where.top - 2, where.right + 2, where.bottom + 2);
        ring.addRoundRect(hole, r + 2, r + 2, Path.Direction.CW);
        shadow.setColor(0xFF000000);
        shadow.setShadowLayer(blur, depth, depth, look.shade);
        canvas.drawPath(ring, shadow);
        shadow.setShadowLayer(blur, -depth, -depth, look.lit);
        canvas.drawPath(ring, shadow);
        canvas.restore();
    }

    @Override
    public void setAlpha(int alpha) {
        // Always as opaque as its colors say: what stands on it must read.
    }

    @Override
    public void setColorFilter(ColorFilter filter) {
        // Its colors are its own.
    }

    @Override
    public int getOpacity() {
        return PixelFormat.TRANSLUCENT;
    }

    /**
     * The panel's frosted glass: the tint, rounded at the side away from the screen's edge that it lies against, with a
     * thin line of light along that side. The blur behind it is the window's (Android 12 and later), which takes the
     * corners' radius from the outline given here.
     */
    static final class Glass extends Drawable {
        private final Look look;
        private final boolean bottom;
        private final float radius;
        private final Paint fill = new Paint(Paint.ANTI_ALIAS_FLAG);
        private final Paint edge = new Paint(Paint.ANTI_ALIAS_FLAG);
        private final Path path = new Path();
        private final Path line = new Path();
        private boolean blurred;

        /** A panel along the bottom edge (its top corners round), or else along the right one (its left corners). */
        Glass(Look look, boolean bottom, float radius, float stroke) {
            this.look = look;
            this.bottom = bottom;
            this.radius = radius;
            edge.setStyle(Paint.Style.STROKE);
            edge.setStrokeWidth(stroke);
            edge.setColor(look.glassEdge);
            blurred(false);
        }

        /** Whether the app behind is blurred: the tint is lighter then, as the blur keeps the words readable. */
        void blurred(boolean on) {
            blurred = on;
            fill.setColor(look.glassFill(on));
            invalidateSelf();
        }

        @Override
        public void draw(Canvas canvas) {
            Rect b = getBounds();
            float r = radius, h = edge.getStrokeWidth() / 2;
            // The two round corners on the free side, the others square against the screen's edge.
            float[] radii = bottom ? new float[] {r, r, r, r, 0, 0, 0, 0} : new float[] {r, r, 0, 0, 0, 0, r, r};
            path.reset();
            path.addRoundRect(new RectF(b), radii, Path.Direction.CW);
            canvas.drawPath(path, fill);
            // The line along the free side only, half its width inside.
            line.reset();
            if (bottom) {
                line.moveTo(b.left + h, b.top + r);
                line.arcTo(new RectF(b.left + h, b.top + h, b.left + 2 * r - h, b.top + 2 * r - h), 180, 90);
                line.lineTo(b.right - r, b.top + h);
                line.arcTo(new RectF(b.right - 2 * r + h, b.top + h, b.right - h, b.top + 2 * r - h), 270, 90);
            } else {
                line.moveTo(b.left + r, b.bottom - h);
                line.arcTo(new RectF(b.left + h, b.bottom - 2 * r + h, b.left + 2 * r - h, b.bottom - h), 90, 90);
                line.lineTo(b.left + h, b.top + r);
                line.arcTo(new RectF(b.left + h, b.top + h, b.left + 2 * r - h, b.top + 2 * r - h), 180, 90);
            }
            canvas.drawPath(line, edge);
        }

        @Override
        public void getOutline(Outline outline) {
            // One radius for the blur's corners: the square ones lie at the screen's edge, mostly under its own round corners.
            outline.setRoundRect(getBounds(), radius);
        }

        @Override
        public void setAlpha(int alpha) {
            // The tint's own opacity is what keeps the words readable.
        }

        @Override
        public void setColorFilter(ColorFilter filter) {
            // Its colors are its own.
        }

        @Override
        public int getOpacity() {
            return PixelFormat.TRANSLUCENT;
        }
    }

    /**
     * arm32on64's mark: the blue tile rising from the gray slab, as in docs/assets/icon.svg (a square of 100 units),
     * drawn in a square of any size. The shortcut has it as its icon, and the panel beside its own name.
     */
    static final class Mark extends Drawable {
        /** The slab and the tile: M x y, then Q (control, end) and L (end) as the SVG has them, closed at the end. */
        private static final float[][] SHAPES = {
            {'M', 23.0f, 47.11f, 'Q', 23.0f, 42.92f, 27.18f, 42.92f, 'L', 43.72f, 42.92f, 'Q', 47.91f, 42.92f, 47.91f, 47.11f,
                'L', 47.91f, 56.29f, 'Q', 47.91f, 60.48f, 52.09f, 60.48f, 'L', 72.81f, 60.48f, 'Q', 77.0f, 60.48f, 77.0f, 64.66f,
                'L', 77.0f, 71.81f, 'Q', 77.0f, 76.0f, 72.81f, 76.0f, 'L', 27.18f, 76.0f, 'Q', 23.0f, 76.0f, 23.0f, 71.81f},
            {'M', 52.09f, 26.18f, 'Q', 52.09f, 22.0f, 56.28f, 22.0f, 'L', 72.81f, 22.0f, 'Q', 77.0f, 22.0f, 77.0f, 26.18f,
                'L', 77.0f, 52.1f, 'Q', 77.0f, 56.29f, 72.81f, 56.29f, 'L', 56.28f, 56.29f, 'Q', 52.09f, 56.29f, 52.09f, 52.1f},
        };

        private final int slab, tile;
        private final Paint paint = new Paint(Paint.ANTI_ALIAS_FLAG);

        Mark(int slab, int tile) {
            this.slab = slab;
            this.tile = tile;
        }

        /** The two shapes, in units of 100, scaled by k and moved by dx, dy. */
        static Path shape(int which, float k, float dx, float dy) {
            Path p = new Path();
            float[] s = SHAPES[which];
            for (int i = 0; i < s.length;) {
                char op = (char) s[i];
                if (op == 'M') {
                    p.moveTo(dx + k * s[i + 1], dy + k * s[i + 2]);
                    i += 3;
                } else if (op == 'L') {
                    p.lineTo(dx + k * s[i + 1], dy + k * s[i + 2]);
                    i += 3;
                } else {
                    p.quadTo(dx + k * s[i + 1], dy + k * s[i + 2], dx + k * s[i + 3], dy + k * s[i + 4]);
                    i += 5;
                }
            }
            p.close();
            return p;
        }

        @Override
        public void draw(Canvas canvas) {
            Rect b = getBounds();
            // The shapes take 23 to 77 of the 100 units: they fill the bounds' smaller side.
            float side = Math.min(b.width(), b.height());
            float k = side / 54f;
            float dx = b.exactCenterX() - 50 * k, dy = b.exactCenterY() - 49 * k;
            paint.setColor(slab);
            canvas.drawPath(shape(0, k, dx, dy), paint);
            paint.setColor(tile);
            canvas.drawPath(shape(1, k, dx, dy), paint);
        }

        /**
         * The shortcut's icon, size pixels square: the mark on the dark square of icon.svg. For an adaptive icon
         * (Android 8 and later) the square fills the whole and the mark keeps within the middle 66 of its 108 units,
         * which every mask leaves.
         */
        static Bitmap icon(int size, boolean adaptive) {
            Bitmap out = Bitmap.createBitmap(size, size, Bitmap.Config.ARGB_8888);
            Canvas c = new Canvas(out);
            Paint p = new Paint(Paint.ANTI_ALIAS_FLAG);
            p.setColor(0xFF15171A);
            if (adaptive) {
                c.drawRect(0, 0, size, size, p);
            } else {
                c.drawRoundRect(new RectF(0, 0, size, size), size * 0.22f, size * 0.22f, p);
            }
            // The mark at icon.svg's size: 54 of 100 units; in an adaptive icon 46 of 108, inside the 66 every mask keeps.
            int inner = Math.round(size * (adaptive ? 46f / 108f : 0.54f));
            Mark m = new Mark(0xFFE6E8EB, 0xFF62B0FF);
            int at = (size - inner) / 2;
            m.setBounds(at, at, at + inner, at + inner);
            m.draw(c);
            return out;
        }

        @Override
        public void setAlpha(int alpha) {
            paint.setAlpha(alpha);
        }

        @Override
        public void setColorFilter(ColorFilter filter) {
            paint.setColorFilter(filter);
        }

        @Override
        public int getOpacity() {
            return PixelFormat.TRANSLUCENT;
        }
    }
}
