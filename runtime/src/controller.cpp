// The mapping file and the touches a controller makes (controller.h). Controls.java in the bootstrap does the same for
// apps whose screens are Java views, and the tool reads the file the same way (internal/core/controls.go): the three
// are checked against the same cases (bootstrap/test/controller).
#include "controller.h"

#include <algorithm>
#include <cmath>
#include <cstdio>

namespace arm32::pad {

const char* const kNames[kControls] = {
    "a", "b", "x", "y", "l1", "r1", "l2", "r2", "l3", "r3", "start", "select",
    "up", "down", "left", "right",
    "lstick", "lstick-up", "lstick-down", "lstick-left", "lstick-right",
    "rstick", "rstick-up", "rstick-down", "rstick-left", "rstick-right",
};

const char* const kShapeNames[kShapes] = {"landscape", "portrait"};

int Layout::count() const {
    int n = 0;
    for (const Point& p : at) n += p.set ? 1 : 0;
    return n;
}

namespace {

// The joysticks and the first of their four directions: a stick is one or the other in a layout.
bool is_joystick(int c) { return c == kLStick || c == kRStick; }

// Controllers' numbers, a few at a time: whether one is there, and it put in once or taken out.
bool has(const std::vector<int>& ids, int id) { return std::find(ids.begin(), ids.end(), id) != ids.end(); }
void add(std::vector<int>& ids, int id) {
    if (!has(ids, id)) ids.push_back(id);
}
void drop(std::vector<int>& ids, int id) { ids.erase(std::remove(ids.begin(), ids.end(), id), ids.end()); }
// The joystick a direction belongs to, or -1 for a control that is no stick's direction.
int stick_of(int c) {
    if (c > kLStick && c <= kLStickRight) return kLStick;
    if (c > kRStick && c <= kRStickRight) return kRStick;
    return -1;
}

// A word in lower case: names are read in any case, as a person may write them.
std::string lower(std::string_view s) {
    std::string out(s);
    for (char& c : out) {
        if (c >= 'A' && c <= 'Z') c = static_cast<char>(c - 'A' + 'a');
    }
    return out;
}

// A number as the file has it: digits with a point and more digits, either side may be left out but not both. No sign,
// no exponent and no comma, so that it reads the same in every language and locale. Read digit by digit, as C's own
// readers go by the locale.
bool number(std::string_view s, double& out) {
    if (s.empty()) return false;
    double whole = 0, part = 0, scale = 1;
    bool point = false, digits = false;
    for (char c : s) {
        if (c == '.' && !point) {
            point = true;
            continue;
        }
        if (c < '0' || c > '9') return false;
        digits = true;
        if (point) {
            scale /= 10;
            part += (c - '0') * scale;
        } else {
            whole = whole * 10 + (c - '0');
        }
    }
    out = whole + part;
    return digits;
}

// The line's words: what spaces and tabs part, a carriage return of a file from Windows among them.
std::vector<std::string_view> words(std::string_view line) {
    std::vector<std::string_view> out;
    std::size_t i = 0;
    while (i < line.size()) {
        while (i < line.size() && (line[i] == ' ' || line[i] == '\t' || line[i] == '\r')) ++i;
        std::size_t j = i;
        while (j < line.size() && line[j] != ' ' && line[j] != '\t' && line[j] != '\r') ++j;
        if (j > i) out.push_back(line.substr(i, j - i));
        i = j;
    }
    return out;
}

// "line N: " and what is wrong.
std::string wrong(int line, const std::string& what) { return "line " + std::to_string(line) + ": " + what; }

}  // namespace

std::string parse(std::string_view text, Mapping& out) {
    out = Mapping{};
    if (text.size() > kMostText) return "the mapping is longer than 16 KB";
    // The shape the lines are for now, -1 before the first; and which shapes came, as each comes once.
    int shape = -1;
    bool seen[kShapes] = {};
    int line_no = 0;
    std::size_t at = 0;
    while (at < text.size()) {
        std::size_t end = text.find('\n', at);
        if (end == std::string_view::npos) end = text.size();
        std::string_view line = text.substr(at, end - at);
        at = end + 1;
        ++line_no;
        // A comment runs from # to the line's end.
        const std::size_t hash = line.find('#');
        if (hash != std::string_view::npos) line = line.substr(0, hash);
        const std::vector<std::string_view> w = words(line);
        if (w.empty()) continue;
        const std::string name = lower(w[0]);
        // A shape's line: the lines after it are its places.
        if (w.size() == 1 && (name == kShapeNames[kLandscape] || name == kShapeNames[kPortrait])) {
            shape = name == kShapeNames[kLandscape] ? kLandscape : kPortrait;
            if (seen[shape]) return wrong(line_no, name + " is there twice");
            seen[shape] = true;
            continue;
        }
        int c = 0;
        while (c < kControls && name != kNames[c]) ++c;
        if (c == kControls) return wrong(line_no, std::string(w[0]) + " is not a control of a controller");
        if (shape < 0) return wrong(line_no, "a place before landscape or portrait");
        // A joystick has its radius after its center; the rest a point.
        const std::size_t want = is_joystick(c) ? 4 : 3;
        if (w.size() != want) return wrong(line_no, name + (want == 4 ? " takes x, y and a radius" : " takes x and y"));
        Point p;
        p.set = true;
        double v[3] = {};
        for (std::size_t i = 1; i < want; ++i) {
            const bool radius = i == 3;
            const std::string what = std::string(w[i]) + (radius ? " is not a radius from 0.01 to 0.5" : " is not a number from 0 to 1");
            if (!number(w[i], v[i - 1])) return wrong(line_no, what);
            // More digits than any place needs is a mistake, not a finer place.
            if (w[i].size() > kMostDigits) return wrong(line_no, std::string(w[i]) + " has more than 12 characters");
            // A place on the window, or a radius that is neither a dot nor more than the window.
            if (radius ? v[i - 1] < 0.01 || v[i - 1] > 0.5 : v[i - 1] > 1) return wrong(line_no, what);
        }
        p.x = static_cast<float>(v[0]);
        p.y = static_cast<float>(v[1]);
        p.r = static_cast<float>(v[2]);
        Layout& l = out.shape[shape];
        if (l.at[c].set) return wrong(line_no, name + " is in " + kShapeNames[shape] + " twice");
        // A stick is a joystick or four directions in one layout, not both.
        const int joystick = is_joystick(c) ? c : stick_of(c);
        if (joystick >= 0) {
            for (int o = joystick; o <= joystick + 4; ++o) {
                if (o != c && l.at[o].set && (is_joystick(o) || is_joystick(c))) {
                    return wrong(line_no, name + " goes with " + kNames[o] + " in " + kShapeNames[shape] + ": a stick is a joystick or four directions");
                }
            }
        }
        l.at[c] = p;
    }
    return {};
}

std::string format(const Mapping& m) {
    if (m.count() == 0) return {};
    std::string out = "# arm32on64 controller\n";
    char line[96];
    for (int s = 0; s < kShapes; ++s) {
        // A shape with no places needs no line.
        if (m.shape[s].count() == 0) continue;
        out += kShapeNames[s];
        out += '\n';
        for (int c = 0; c < kControls; ++c) {
            const Point& p = m.shape[s].at[c];
            if (!p.set) continue;
            // Three decimals: a pixel or so on any screen. Rounded to thousandths first, half up, so that a place half way
            // between two (0.0625) is written the same by the bootstrap and the tool, whose formatting rounds ties otherwise.
            auto three = [](float v) { return std::round(static_cast<double>(v) * 1000) / 1000; };
            if (is_joystick(c)) {
                std::snprintf(line, sizeof line, "%s %.3f %.3f %.3f\n", kNames[c], three(p.x), three(p.y), three(p.r));
            } else {
                std::snprintf(line, sizeof line, "%s %.3f %.3f\n", kNames[c], three(p.x), three(p.y));
            }
            out += line;
        }
    }
    return out;
}

int control_of_key(int keycode) {
    switch (keycode) {
    case android::kKeyA: return kA;
    case android::kKeyB: return kB;
    case android::kKeyX: return kX;
    case android::kKeyY: return kY;
    case android::kKeyL1: return kL1;
    case android::kKeyR1: return kR1;
    case android::kKeyL2: return kL2;
    case android::kKeyR2: return kR2;
    case android::kKeyThumbL: return kL3;
    case android::kKeyThumbR: return kR3;
    case android::kKeyStart: return kStart;
    case android::kKeySelect: return kSelect;
    case android::kKeyDpadUp: return kUp;
    case android::kKeyDpadDown: return kDown;
    case android::kKeyDpadLeft: return kLeft;
    case android::kKeyDpadRight: return kRight;
    }
    return -1;
}

// ---- Pad

void Pad::set_mapping(const Mapping& m, std::int64_t time, std::vector<Touch>& out) {
    // Nothing held by the mapping before stays down under the new one.
    release(time, out);
    mapping_ = m;
}

void Pad::set_window(float width, float height, std::int64_t time, std::vector<Touch>& out) {
    if (width == width_ && height == height_) return;
    // Places go by the size: fingers down at the old one lift, and the controls go on from rest.
    release(time, out);
    width_ = width;
    height_ = height;
    shape_ = width > height ? kLandscape : kPortrait;
}

bool Pad::active() const { return width_ > 0 && height_ > 0 && layout().count() > 0; }

void Pad::place(Control c, float& x, float& y) const {
    x = layout().at[c].x * width_;
    y = layout().at[c].y * height_;
}

bool Pad::key(int keycode, bool down, int device, std::int64_t time, std::vector<Touch>& out) {
    const int c = control_of_key(keycode);
    if (c < 0) return false;
    // A key of a controller that went: what it held went with it (unplugged), and what comes of it after (its up read
    // late, a repeat on the way, Android's cancel of a key it still counts down as the focus goes) changes nothing, but
    // where the key's down went to the game, which gets the rest as it would. Android numbers each controller that comes
    // anew, so one that went never comes back under its number.
    if (went(device) && !has(game_[c], device)) return true;
    // A key of this controller's whose down went to the game goes there until it is up, whatever the mapping says by
    // then.
    if (has(game_[c], device)) {
        if (!down) drop(game_[c], device);
        return false;
    }
    // A key of this controller's that the mapping took and let go since (the focus went, or the mapping or the window
    // changed): its repeats and its up change nothing.
    if (has(let_go_[c], device)) {
        if (!down) drop(let_go_[c], device);
        return true;
    }
    // A key the layout has no place for goes to the game, and its up after it.
    if (!active() || !layout().at[c].set) {
        if (down) add(game_[c], device);
        return false;
    }
    if (down) {
        // The place goes down with the first controller that holds it; a repeat, or another controller's key, changes
        // nothing.
        add(holders_[c], device);
        update(static_cast<Control>(c), time, out);
        return true;
    }
    if (has(holders_[c], device)) {
        // The place lifts when the last controller that held it lets go.
        drop(holders_[c], device);
        update(static_cast<Control>(c), time, out);
        return true;
    }
    // Held by another controller: its own up lifts the place.
    if (!holders_[c].empty()) return true;
    // An up without its down: Android took the down before the app saw it (in an app of Java views, the first d-pad
    // press after a touch, which moves the focus to a widget). The place is tapped, so that the press is not lost.
    add(holders_[c], device);
    update(static_cast<Control>(c), time, out);
    drop(holders_[c], device);
    update(static_cast<Control>(c), time, out);
    return true;
}

bool Pad::cancel(int keycode, int device, std::int64_t time, std::vector<Touch>& out) {
    const int c = control_of_key(keycode);
    // A key the mapping did not press a place for with this controller, or one of a controller that went, goes as any up
    // does.
    if (c < 0 || !has(holders_[c], device) || went(device)) return key(keycode, false, device, time, out);
    end(device, time, out);
    // Its up is this one; the controller's other keys still down find nothing to lift when theirs come.
    drop(let_go_[c], device);
    return true;
}
void Pad::unplugged(int device, std::int64_t time, std::vector<Touch>& out) {
    if (went(device)) return;
    gone_.push_back(device);
    // The last few are enough, as each controller that comes has a number of its own.
    if (gone_.size() > 8) gone_.erase(gone_.begin());
    // Its keys still down: as Android's cancel of one would, what they hold goes as an interrupted gesture's does, and
    // what other controllers hold stays.
    end(device, time, out);
    // Its keys counted as let go wait for an up that changes nothing now (key), whether it comes or not.
    for (int c = 0; c < kControls; ++c) drop(let_go_[c], device);
}
void Pad::end(int device, std::int64_t time, std::vector<Touch>& out) {
    // Its keys count as let go, their ups to change nothing.
    bool had = false;
    for (int c = 0; c < kControls; ++c) {
        if (!has(holders_[c], device)) continue;
        drop(holders_[c], device);
        add(let_go_[c], device);
        had = true;
    }
    // None of its keys held anything, and its motion events were not the last read: a stick of it lifts when it comes back
    // to rest, or as the controller goes (gone). Where they were, its d-pad as a hat and its triggers as axes end as its
    // keys would, in one cancel, as on a controller that reports them as keys.
    if (!had && device != sticks_from_) return;
    // Its axes, where its motion events were the last read: they go with its keys, so that its whole hold ends at once.
    const bool axes = device == sticks_from_;
    // The places no other controller holds now: those fingers go. One an axis holds stays, unless the axes go too.
    std::vector<int> going;
    for (int c = 0; c < kControls; ++c) {
        if (!control_slot(c) || !holders_[c].empty() || (moved_[c] && !axes)) continue;
        going.push_back(c);
    }
    if (axes) {
        // From rest, as after the focus went (release).
        std::fill(std::begin(moved_), std::end(moved_), false);
        engaged_[0] = engaged_[1] = false;
        sticks_from_ = -1;
    }
    if (going.empty()) return;
    if (going.size() == slots_.size()) {
        // They are all the fingers down: the gesture ends as Android ends one it interrupts, so that a game acting on a
        // lift (a button that fires as it is let go) does nothing.
        out.push_back(now(android::kCancel, 0, time));
        slots_.clear();
        return;
    }
    // Other fingers stay, the screen's or another controller's: each of these goes up, marked as canceled.
    for (const int c : going) {
        Slot* s = control_slot(c);
        Touch t = now(android::kPointerUp, index_of(s), time);
        t.flags = android::kFlagCanceled;
        out.push_back(std::move(t));
        slots_.erase(slots_.begin() + index_of(s));
    }
}

void Pad::update(Control c, std::int64_t time, std::vector<Touch>& out) {
    const bool want = !holders_[c].empty() || moved_[c];
    const bool has = control_slot(c) != nullptr;
    if (want && !has && layout().at[c].set) {
        float x = 0, y = 0;
        place(c, x, y);
        press(c, x, y, time, out);
    } else if (!want && has) {
        lift(c, time, out);
    }
}

unsigned Pad::axes(const Axes& a, int device, std::int64_t time, std::vector<Touch>& out) {
    // Of a controller that went: its going was told already, and nothing would lift what this pressed. The game reads
    // what the mapping takes at rest all the same.
    if (went(device)) return mask(a);
    // Whose these axes are: its going, or Android's cancel of its key, ends them with its keys (end).
    sticks_from_ = device;
    return sticks(a, time, out);
}

unsigned Pad::axes_canceled(const Axes& a, int device, std::int64_t time, std::vector<Touch>& out) {
    // Its hold ends as with a canceled key of it: its keys' places, and its axes where its motion events were the last
    // read, in one cancel where they are all the fingers down. Of a controller that went, its going ended them already.
    if (!went(device)) end(device, time, out);
    // The game reads what the mapping takes at rest in it all the same.
    return mask(a);
}

unsigned Pad::sticks(const Axes& a, std::int64_t time, std::vector<Touch>& out) {
    if (!active()) return 0;
    const Layout& l = layout();
    // Whether a joystick's finger moved: one move event for all of them.
    bool moved = false;
    auto any = [&](int from) { return l.at[from].set || l.at[from + 1].set || l.at[from + 2].set || l.at[from + 3].set; };
    if (l.at[kLStick].set) {
        stick(kLStick, a.lx, a.ly, time, out, moved);
    } else if (any(kLStickUp)) {
        directions(kLStickUp, a.lx, a.ly, 0.5f, 0.35f, time, out);
    }
    if (l.at[kRStick].set) {
        stick(kRStick, a.rx, a.ry, time, out, moved);
    } else if (any(kRStickUp)) {
        directions(kRStickUp, a.rx, a.ry, 0.5f, 0.35f, time, out);
    }
    // The d-pad as a hat: -1, 0 or 1 on each axis.
    if (any(kUp)) directions(kUp, a.hx, a.hy, 0.5f, 0.5f, time, out);
    if (l.at[kL2].set) trigger(kL2, a.lt, time, out);
    if (l.at[kR2].set) trigger(kR2, a.rt, time, out);
    if (moved) out.push_back(now(android::kMove, 0, time));
    return mask(a);
}

unsigned Pad::mask(const Axes& a) const {
    if (!active()) return 0;
    const Layout& l = layout();
    unsigned m = 0;
    // A stick or the hat as four directions: an axis while it leans toward a direction that has a place. The other way
    // goes to the game as it is.
    auto lean = [&](int up, float x, float y, unsigned bx, unsigned by) {
        if ((y < 0 && l.at[up].set) || (y > 0 && l.at[up + 1].set)) m |= by;
        if ((x < 0 && l.at[up + 2].set) || (x > 0 && l.at[up + 3].set)) m |= bx;
    };
    // A stick as a joystick: both of its axes, wherever it leans.
    if (l.at[kLStick].set) m |= kAxisLX | kAxisLY;
    else lean(kLStickUp, a.lx, a.ly, kAxisLX, kAxisLY);
    if (l.at[kRStick].set) m |= kAxisRX | kAxisRY;
    else lean(kRStickUp, a.rx, a.ry, kAxisRX, kAxisRY);
    lean(kUp, a.hx, a.hy, kAxisHX, kAxisHY);
    if (l.at[kL2].set) m |= kAxisLT;
    if (l.at[kR2].set) m |= kAxisRT;
    return m;
}

void Pad::gone(std::int64_t time, std::vector<Touch>& out) {
    // As if every stick, the hat and the triggers came back to rest.
    sticks(Axes{}, time, out);
}

void Pad::unhandled(const Axes& a) {
    // In Android's order (android.view.ViewRootImpl's joystick keys): the left stick's x and y, then the hat's, each held
    // from half way on.
    const float v[4] = {a.lx, a.ly, a.hx, a.hy};
    for (int i = 0; i < 4; ++i) {
        const int state = v[i] >= 0.5f ? 1 : v[i] <= -0.5f ? -1 : 0;
        if (state == android_[i]) continue;
        android_[i] = state;
        // Back to the middle: Android makes the up of the key it held, which goes as its down went (fallback).
        if (state == 0) continue;
        // An x axis makes left or right, a y axis up or down: Control's order is up, down, left, right.
        const int direction = (i % 2 == 0 ? 2 : 0) + (state > 0 ? 1 : 0);
        const Layout& l = layout();
        const bool take = active() && (i < 2 ? l.at[kLStick].set || l.at[kLStickUp + direction].set : l.at[kUp + direction].set);
        // A few at most wait at once; more means Android made fewer than counted, and the oldest are of no use.
        if (made_.size() >= 16) made_.erase(made_.begin());
        made_.push_back({direction, take});
    }
}

void Pad::handled() { std::fill(std::begin(android_), std::end(android_), 0); }

bool Pad::fallback(int keycode, bool down, bool repeat) {
    // DPAD_UP, DOWN, LEFT and RIGHT are four codes in a row, in Control's order.
    const int d = keycode - android::kKeyDpadUp;
    if (d < 0 || d > 3) return false;
    if (!down) {
        const bool taken = held_[d];
        held_[d] = false;
        return taken;
    }
    if (repeat) return held_[d];
    // The first down made of that direction that has not come yet; any before it did not come at all.
    for (std::size_t i = 0; i < made_.size(); ++i) {
        if (made_[i].direction != d) continue;
        held_[d] = made_[i].take;
        made_.erase(made_.begin(), made_.begin() + static_cast<std::ptrdiff_t>(i) + 1);
        return held_[d];
    }
    held_[d] = false;
    return false;
}

void Pad::stick(Control c, float x, float y, std::int64_t time, std::vector<Touch>& out, bool& moved) {
    const int k = c == kLStick ? 0 : 1;
    const float m = std::sqrt(x * x + y * y);
    float cx = 0, cy = 0;
    place(c, cx, cy);
    // Out of the middle: the finger comes down at the center, as a thumb on a joystick of the screen's does, and moves
    // from there. Back in the middle, by less than it took to start, so that a stick at the edge does not flicker: it lifts.
    if (!engaged_[k] && m > 0.25f) {
        engaged_[k] = moved_[c] = true;
        press(c, cx, cy, time, out);
    } else if (engaged_[k] && m < 0.15f) {
        engaged_[k] = moved_[c] = false;
        lift(c, time, out);
        return;
    }
    Slot* s = engaged_[k] ? control_slot(c) : nullptr;
    if (!s) return;
    // As far from the center as the stick is from its rest, out to the radius, which goes by the window's shorter side.
    const float scale = m > 1 ? 1 / m : 1;
    const float r = layout().at[c].r * std::min(width_, height_);
    const float nx = cx + x * scale * r, ny = cy + y * scale * r;
    if (nx != s->x || ny != s->y) {
        s->x = nx;
        s->y = ny;
        moved = true;
    }
}

void Pad::directions(Control up, float x, float y, float press_at, float let_go, std::int64_t time, std::vector<Touch>& out) {
    // Up, down, left and right, in the order of Control: how far the stick or the hat leans that way.
    const float amount[4] = {-y, y, -x, x};
    for (int i = 0; i < 4; ++i) {
        const Control c = static_cast<Control>(up + i);
        const bool was = moved_[c];
        const bool is = was ? amount[i] > let_go : amount[i] > press_at;
        if (is == was) continue;
        moved_[c] = is;
        update(c, time, out);
    }
}

void Pad::trigger(Control c, float v, std::int64_t time, std::vector<Touch>& out) {
    // Half way pressed, and let go below a third, so that a trigger held at the point does not flicker.
    const bool was = moved_[c];
    const bool is = was ? v > 0.35f : v > 0.5f;
    if (is == was) return;
    moved_[c] = is;
    update(c, time, out);
}

void Pad::release(std::int64_t time, std::vector<Touch>& out) {
    const bool screen = std::any_of(slots_.begin(), slots_.end(), [](const Slot& s) { return s.control < 0; });
    const bool controller = std::any_of(slots_.begin(), slots_.end(), [](const Slot& s) { return s.control >= 0; });
    if (controller && !screen) {
        // Only the controller's fingers: the gesture ends as Android ends one it interrupts, so that a game acting on a
        // lift (a button that fires as it is let go) does nothing.
        out.push_back(now(android::kCancel, 0, time));
        slots_.clear();
    } else if (controller) {
        // The screen's fingers stay: each of the controller's goes up, marked as canceled.
        for (int c = 0; c < kControls; ++c) {
            Slot* s = control_slot(c);
            if (!s) continue;
            Touch t = now(android::kPointerUp, index_of(s), time);
            t.flags = android::kFlagCanceled;
            out.push_back(std::move(t));
            slots_.erase(slots_.begin() + index_of(s));
        }
    }
    for (int c = 0; c < kControls; ++c) {
        // A key still down: its up, when it comes, finds nothing to lift.
        for (const int d : holders_[c]) add(let_go_[c], d);
        holders_[c].clear();
        moved_[c] = false;
    }
    engaged_[0] = engaged_[1] = false;
}

bool Pad::touch(const Touch& real, std::vector<Touch>& out) {
    // The screen's fingers as the event has them: where each is now.
    auto follow = [&] {
        for (const Finger& f : real.fingers) {
            if (Slot* s = real_slot(f.id)) {
                s->x = f.x;
                s->y = f.y;
            }
        }
    };
    // A finger of the screen's that comes down: its own id, or the lowest free one where a finger of the controller's
    // has that.
    auto add = [&](const Finger& f) {
        const bool taken = std::any_of(slots_.begin(), slots_.end(), [&](const Slot& s) { return s.id == f.id; });
        const Slot s{taken ? free_id() : f.id, f.x, f.y, -1, f.id};
        slots_.insert(std::upper_bound(slots_.begin(), slots_.end(), s, [](const Slot& a, const Slot& b) { return a.id < b.id; }), s);
        return real_slot(f.id);
    };
    switch (real.action) {
    case android::kDown: {
        // A gesture of the screen's begins: what is left of one that never ended goes.
        slots_.erase(std::remove_if(slots_.begin(), slots_.end(), [](const Slot& s) { return s.control < 0; }), slots_.end());
        if (real.fingers.empty()) return false;
        if (slots_.empty()) down_time_ = real.down_time;
        Slot* s = add(real.fingers[0]);
        if (!merging()) return false;
        out.push_back(now(slots_.size() == 1 ? android::kDown : android::kPointerDown, index_of(s), real.time));
        return true;
    }
    case android::kPointerDown: {
        if (real.index < 0 || real.index >= static_cast<int>(real.fingers.size())) return merging();
        follow();
        Slot* s = add(real.fingers[real.index]);
        if (!merging()) return false;
        out.push_back(now(android::kPointerDown, index_of(s), real.time));
        return true;
    }
    case android::kMove:
        follow();
        if (!merging()) return false;
        out.push_back(now(android::kMove, 0, real.time));
        return true;
    case android::kPointerUp:
    case android::kUp: {
        if (real.index < 0 || real.index >= static_cast<int>(real.fingers.size())) return merging();
        follow();
        const bool merged = merging();
        Slot* s = real_slot(real.fingers[real.index].id);
        if (s && merged) out.push_back(now(slots_.size() == 1 ? android::kUp : android::kPointerUp, index_of(s), real.time));
        if (s) slots_.erase(slots_.begin() + index_of(s));
        return merged;
    }
    case android::kCancel: {
        const bool merged = merging();
        const bool controller = std::any_of(slots_.begin(), slots_.end(), [](const Slot& s) { return s.control >= 0; });
        if (merged && !controller) {
            // Only the screen's fingers, under other ids: the game hears the gesture end as the screen ended it.
            out.push_back(now(android::kCancel, 0, real.time));
        }
        // With the controller's fingers down, the screen's go up one by one, marked as canceled as Android ended them, and
        // the controller's stay.
        for (std::size_t i = slots_.size(); i-- > 0;) {
            if (slots_[i].control >= 0) continue;
            if (merged && controller) {
                Touch t = now(android::kPointerUp, static_cast<int>(i), real.time);
                t.flags = android::kFlagCanceled;
                out.push_back(std::move(t));
            }
            slots_.erase(slots_.begin() + static_cast<std::ptrdiff_t>(i));
        }
        return merged;
    }
    }
    // Anything else (a hover, say) goes as it is.
    return false;
}

void Pad::press(int control, float x, float y, std::int64_t time, std::vector<Touch>& out) {
    const Slot s{free_id(), x, y, control, -1};
    slots_.insert(std::upper_bound(slots_.begin(), slots_.end(), s, [](const Slot& a, const Slot& b) { return a.id < b.id; }), s);
    if (slots_.size() == 1) {
        // The first finger: a gesture begins.
        down_time_ = time;
        out.push_back(now(android::kDown, 0, time));
        return;
    }
    out.push_back(now(android::kPointerDown, index_of(control_slot(control)), time));
}

void Pad::lift(int control, std::int64_t time, std::vector<Touch>& out) {
    Slot* s = control_slot(control);
    if (!s) return;
    const int i = index_of(s);
    // The last finger ends the gesture; another lifts from it.
    out.push_back(now(slots_.size() == 1 ? android::kUp : android::kPointerUp, i, time));
    slots_.erase(slots_.begin() + i);
}

Touch Pad::now(int action, int index, std::int64_t time) const {
    Touch t;
    t.action = action;
    t.index = index;
    t.down_time = down_time_;
    t.time = time;
    t.fingers.reserve(slots_.size());
    for (const Slot& s : slots_) t.fingers.push_back({s.id, s.x, s.y});
    return t;
}

int Pad::free_id() const {
    int id = 0;
    // The slots are in the order of their ids: the first gap.
    for (const Slot& s : slots_) {
        if (s.id != id) break;
        ++id;
    }
    return id;
}

int Pad::index_of(const Slot* s) const { return static_cast<int>(s - slots_.data()); }

Pad::Slot* Pad::control_slot(int control) {
    for (Slot& s : slots_) {
        if (s.control == control) return &s;
    }
    return nullptr;
}

Pad::Slot* Pad::real_slot(int real) {
    for (Slot& s : slots_) {
        if (s.control < 0 && s.real == real) return &s;
    }
    return nullptr;
}

bool Pad::merging() const {
    return std::any_of(slots_.begin(), slots_.end(), [](const Slot& s) { return s.control >= 0 || s.id != s.real; });
}

bool Pad::went(int device) const { return std::find(gone_.begin(), gone_.end(), device) != gone_.end(); }

// ---- Copies

void Copies::first(const KeyCopy& k) {
    // Where many wait, the oldest goes: its second copy is not coming.
    if (waiting_.size() >= 16) waiting_.erase(waiting_.begin());
    waiting_.push_back(k);
}

bool Copies::second(const KeyCopy& k) {
    // Only the key itself reads alike in every part, Android's copy of the same event.
    const auto it = std::find(waiting_.begin(), waiting_.end(), k);
    if (it == waiting_.end()) return false;
    // Each first copy has one second.
    waiting_.erase(it);
    return true;
}

}  // namespace arm32::pad
