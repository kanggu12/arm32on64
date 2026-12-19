package arm32on64;

/**
 * The colors of the settings screen on the phone, for a light and a dark phone: the interface's own on the computer
 * (internal/tui/theme.go), neutral grays with color only where it means something. The panel is frosted glass that
 * lets the app show through; every word stands on a surface that is opaque, or on the glass where its colors read on
 * whatever is behind it (SettingsTest measures both).
 */
final class Look {
    /** Whether these are the dark phone's. */
    final boolean dark;
    /** The two text levels on opaque surfaces, and the quieter level for words on the glass itself. */
    final int ink, muted, onGlass;
    /** The tool's own azure: a value saved here that waits for the app's next start, and the action that starts it. */
    final int brand;
    /** Amber: a system property goes over what is set here. */
    final int warn;
    /** The glass's tint and how opaque it is with the blur behind it and without (no blur on that phone, or turned off). */
    final int glass;
    final float glassBlurred, glassPlain;
    /** A thin line along the glass's free edge, as light catches it. */
    final int glassEdge;
    /**
     * What stands on the glass, raised; what is pressed into it (the track of a switch); and the part of it raised again,
     * a switch's chosen side, in the quieter ink so that it stands out from the track by more than 3 to 1, with words
     * in the surface's color on it.
     */
    final int surface, sunken, thumb, onThumb;
    /**
     * The thin bar beside rows that go on beyond what shows, on the glass: the quieter text level, as solid, which
     * stands out from the glass over any app by more than the 3 to 1 a sign a person needs to see takes.
     */
    final int bar;
    /** The soft shadows of neumorphism: the lit side, and the side away from the light. */
    final int lit, shade;
    /** Lines between rows. */
    final int rule;
    /** How dark the app behind the panel is made, from 0 for not at all. */
    final float dim;

    private Look(boolean dark) {
        this.dark = dark;
        if (!dark) {
            ink = 0xFF15171A;
            muted = 0xFF555C66;
            onGlass = 0xFF41474F;
            brand = 0xFF0A62BF;
            warn = 0xFF975006;
            glass = 0xFFE6EAEF;
            glassBlurred = 0.80f;
            glassPlain = 0.94f;
            glassEdge = 0xB3FFFFFF;
            surface = 0xFFF3F5F8;
            sunken = 0xFFE4E8ED;
            thumb = muted;
            onThumb = surface;
            bar = muted;
            lit = 0xE6FFFFFF;
            shade = 0x8C9AA6B5;
            rule = 0xFFDCE0E5;
            dim = 0.25f;
        } else {
            ink = 0xFFE6E8EB;
            muted = 0xFF9CA3AD;
            onGlass = 0xFFB9BFC7;
            brand = 0xFF62B0FF;
            warn = 0xFFF2B24C;
            glass = 0xFF1B1E23;
            glassBlurred = 0.80f;
            glassPlain = 0.94f;
            glassEdge = 0x24FFFFFF;
            surface = 0xFF272B32;
            sunken = 0xFF1E2127;
            thumb = muted;
            onThumb = surface;
            bar = muted;
            lit = 0x14FFFFFF;
            shade = 0xB3000000;
            rule = 0xFF353A42;
            dim = 0.35f;
        }
    }

    /** The light or the dark colors. */
    static Look of(boolean dark) {
        return new Look(dark);
    }

    /** A color with another opacity, from 0 to 1. */
    static int alpha(int color, float a) {
        return Math.round(Math.max(0, Math.min(1, a)) * 255) << 24 | color & 0xFFFFFF;
    }

    /** The glass as it is drawn over the app: with the blur, or without. */
    int glassFill(boolean blurred) {
        return alpha(glass, blurred ? glassBlurred : glassPlain);
    }

    // The arithmetic of contrast, as the web's guidelines define it: for the test, and for nothing on the phone.

    /** A color over another, the first with its own opacity. */
    static int over(int top, int bottom) {
        float a = (top >>> 24) / 255f;
        int out = 0xFF000000;
        for (int shift = 0; shift <= 16; shift += 8) {
            float t = (top >> shift & 0xFF), b = (bottom >> shift & 0xFF);
            out |= Math.round(t * a + b * (1 - a)) << shift;
        }
        return out;
    }

    /** The relative luminance of an opaque color. */
    static double luminance(int color) {
        double sum = 0;
        double[] weight = {0.0722, 0.7152, 0.2126};
        for (int i = 0; i < 3; i++) {
            double c = (color >> (8 * i) & 0xFF) / 255.0;
            c = c <= 0.03928 ? c / 12.92 : Math.pow((c + 0.055) / 1.055, 2.4);
            sum += weight[i] * c;
        }
        return sum;
    }

    /** The contrast of two opaque colors, from 1 to 21. */
    static double contrast(int a, int b) {
        double x = luminance(a), y = luminance(b);
        return (Math.max(x, y) + 0.05) / (Math.min(x, y) + 0.05);
    }
}
