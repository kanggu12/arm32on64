// Puts the 32-bit times back into a time zone file that has them in 64 bits only (tzdata.h says why).
#include "tzdata.h"

#include <algorithm>
#include <cstdint>
#include <map>
#include <optional>
#include <utility>
#include <vector>

namespace arm32 {
namespace {

// The numbers in the file are big-endian.
std::uint32_t be32(std::string_view s, std::size_t at) {
    std::uint32_t v = 0;
    for (std::size_t i = 0; i < 4; ++i) v = v << 8 | static_cast<std::uint8_t>(s[at + i]);
    return v;
}
std::int64_t be64(std::string_view s, std::size_t at) {
    return static_cast<std::int64_t>(std::uint64_t{be32(s, at)} << 32 | be32(s, at + 4));
}
void put32(std::string& out, std::uint32_t v) {
    for (int shift = 24; shift >= 0; shift -= 8) out += static_cast<char>(v >> shift);
}

// A kind of local time: its offset from UTC in seconds, whether it is daylight saving time, and its abbreviation.
struct Kind {
    std::int32_t offset;
    bool dst;
    std::string name;
    bool operator==(const Kind&) const = default;
};

// A zone: its kinds of time, and from when on which of them holds. Before the first change it is kind 0.
struct Zone {
    std::vector<Kind> kinds;
    std::vector<std::pair<std::int64_t, std::size_t>> changes;
    // The rule for the time after the last change.
    std::string rule;
};

// The counts in a zone's header, in the file's order.
struct Counts {
    static constexpr std::size_t kHeader = 44;
    std::uint32_t utc, standard, leaps, times, kinds, chars;

    // Whether there is a header at `at`, and the counts it has.
    bool read(std::string_view s, std::size_t at) {
        if (at > s.size() || s.size() - at < kHeader || s.substr(at, 4) != "TZif") return false;
        std::uint32_t* const all[] = {&utc, &standard, &leaps, &times, &kinds, &chars};
        for (std::size_t i = 0; i < 6; ++i) {
            *all[i] = be32(s, at + 20 + 4 * i);
            // No zone has that many of anything, and the sizes below must not wrap round.
            if (*all[i] > 0xffff) return false;
        }
        return true;
    }
    // The bytes after the header, with times of `width` bytes.
    std::size_t size(std::size_t width) const {
        return std::size_t{times} * (width + 1) + std::size_t{kinds} * 6 + chars + std::size_t{leaps} * (width + 4) + standard + utc;
    }
};

// Reads a zone's 64-bit times and its rule.
std::optional<Zone> read_zone(std::string_view s) {
    Counts first, c;
    if (!first.read(s, 0) || s[4] < '2' || !c.read(s, Counts::kHeader + first.size(4))) return std::nullopt;
    const std::size_t times = 2 * Counts::kHeader + first.size(4);
    if (s.size() - times < c.size(8) || c.kinds == 0) return std::nullopt;
    // One after the other: the times, the kind each starts, the kinds, the abbreviations.
    const std::size_t starts = times + 8 * std::size_t{c.times}, kinds = starts + c.times, chars = kinds + 6 * std::size_t{c.kinds};
    Zone z;
    for (std::size_t i = 0; i < c.kinds; ++i) {
        const std::size_t at = kinds + 6 * i, name = static_cast<std::uint8_t>(s[at + 5]);
        if (name >= c.chars) return std::nullopt;
        // Up to the zero that ends it; one may be the end of a longer one ("ST" of "EST").
        const std::string_view rest = s.substr(chars + name, c.chars - name);
        z.kinds.push_back({static_cast<std::int32_t>(be32(s, at)), s[at + 4] != 0, std::string(rest.substr(0, rest.find('\0')))});
    }
    for (std::size_t i = 0; i < c.times; ++i) {
        const std::size_t kind = static_cast<std::uint8_t>(s[starts + i]);
        if (kind >= c.kinds) return std::nullopt;
        z.changes.emplace_back(be64(s, times + 8 * i), kind);
    }
    // The rule is a line of its own at the end.
    const std::string_view tail = s.substr(times + c.size(8));
    const std::size_t end = tail.find('\n', 1);
    if (!tail.empty() && tail[0] == '\n' && end != std::string_view::npos) z.rule = tail.substr(1, end - 1);
    return z;
}

// The days from 1970-01-01 to the first of a month (1 to 12).
std::int64_t month_start(std::int64_t year, int month) {
    // The leap day at the end of the year: years counted from March on.
    const std::int64_t y = month <= 2 ? year - 1 : year;
    const int from_march = (month + 9) % 12;
    return 365 * y + y / 4 - y / 100 + y / 400 + (153 * from_march + 2) / 5 - 719468;
}
bool is_leap(std::int64_t year) { return year % 4 == 0 && (year % 100 != 0 || year % 400 == 0); }

// A day of the year and the time on it when the clocks change, as a rule says it.
struct Moment {
    char form = 0;  // 'M': the week-th weekday of a month; 'J': day 1 to 365, never the leap day; 'D': day 0 to 365
    int month = 0, week = 0, day = 0;
    std::int64_t time = 2 * 3600;

    // In seconds since 1970, by a clock that shows the local time.
    std::int64_t in(std::int64_t year) const {
        std::int64_t d;
        if (form == 'M') {
            d = month_start(year, month);
            // 1970-01-01 was a Thursday, day 4 of the week.
            const std::int64_t weekday = ((d + 4) % 7 + 7) % 7;
            const std::int64_t next = month == 12 ? month_start(year + 1, 1) : month_start(year, month + 1);
            d += (day - weekday + 7) % 7 + 7 * (week - 1);
            // The fifth is the last there is.
            if (d >= next) d -= 7;
        } else {
            d = month_start(year, 1) + day;
            if (form == 'J') d += is_leap(year) && day >= 60 ? 0 : -1;
        }
        return d * 86400 + time;
    }
};

// A rule: the standard time, and where there is one the daylight saving time with the moments it starts and ends.
struct Rule {
    Kind standard, saving;
    bool saves = false;
    Moment start, end;
};

// Reads a rule ("IST-2IDT,M3.4.4/26,M10.5.0") from front to back.
class RuleReader {
public:
    explicit RuleReader(std::string_view s) : s_(s) {}

    std::optional<Rule> read() {
        Rule r;
        std::int64_t offset;
        if (!name(r.standard.name) || !clock(offset)) return std::nullopt;
        // A rule has the hours to add for UTC, the file those to add to it.
        r.standard.offset = static_cast<std::int32_t>(-offset);
        r.standard.dst = false;
        if (s_.empty()) return r;
        r.saves = true;
        if (!name(r.saving.name)) return std::nullopt;
        // An hour ahead, when it does not say.
        offset = -std::int64_t{r.standard.offset} - 3600;
        if (!s_.empty() && s_[0] != ',' && !clock(offset)) return std::nullopt;
        r.saving.offset = static_cast<std::int32_t>(-offset);
        r.saving.dst = true;
        if (!take(',') || !moment(r.start) || !take(',') || !moment(r.end) || !s_.empty()) return std::nullopt;
        return r;
    }

private:
    std::string_view s_;

    bool take(char c) {
        if (s_.empty() || s_[0] != c) return false;
        s_.remove_prefix(1);
        return true;
    }
    static bool digit(char c) { return c >= '0' && c <= '9'; }
    static bool letter(char c) { return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z'); }

    // Letters, or anything between < and > ("<+0330>").
    bool name(std::string& out) {
        std::size_t n = 0;
        if (take('<')) {
            n = s_.find('>');
            if (n == std::string_view::npos) return false;
            out = s_.substr(0, n++);
        } else {
            while (n < s_.size() && letter(s_[n])) ++n;
            out = s_.substr(0, n);
        }
        s_.remove_prefix(n);
        return !out.empty();
    }
    bool number(int most, int& out) {
        if (s_.empty() || !digit(s_[0])) return false;
        for (out = 0; !s_.empty() && digit(s_[0]); s_.remove_prefix(1)) {
            out = out * 10 + (s_[0] - '0');
            if (out > most) return false;
        }
        return true;
    }
    // Hours, minutes and seconds, the last two left out when there are none. A change can be days off its day: 167 hours.
    bool clock(std::int64_t& seconds) {
        const bool negative = take('-');
        if (!negative) take('+');
        int h = 0, m = 0, sec = 0;
        if (!number(167, h)) return false;
        if (take(':') && (!number(59, m) || (take(':') && !number(59, sec)))) return false;
        seconds = h * 3600 + m * 60 + sec;
        if (negative) seconds = -seconds;
        return true;
    }
    bool moment(Moment& out) {
        if (take('M')) {
            out.form = 'M';
            if (!number(12, out.month) || !take('.') || !number(5, out.week) || !take('.') || !number(6, out.day)) return false;
            if (out.month < 1 || out.week < 1) return false;
        } else {
            out.form = take('J') ? 'J' : 'D';
            if (!number(365, out.day) || (out.form == 'J' && out.day < 1)) return false;
        }
        return !take('/') || clock(out.time);
    }
};

// The number of `kind` among the zone's, which gets it when it has no such one.
std::size_t kind_number(Zone& z, const Kind& kind) {
    const auto number = static_cast<std::size_t>(std::find(z.kinds.begin(), z.kinds.end(), kind) - z.kinds.begin());
    if (number == z.kinds.size()) z.kinds.push_back(kind);
    return number;
}

// Writes out the changes that the zone's rule stands for, up to the last a 32-bit time can have.
void apply_rule(Zone& z) {
    const std::optional<Rule> r = RuleReader(z.rule).read();
    // Without daylight saving time nothing changes any more.
    if (!r || !r->saves) return;
    const std::size_t standard = kind_number(z, r->standard), saving = kind_number(z, r->saving);
    // From the year of the last change on, or that of the first 32-bit time. Months and leap days do not matter here: a
    // year too early only gives changes that are left out again.
    std::int64_t after = z.changes.empty() ? INT64_MIN : z.changes.back().first;
    const std::int64_t from = std::max<std::int64_t>(1901, after < 0 ? 1901 : 1969 + after / (366 * 86400));
    std::vector<std::pair<std::int64_t, std::size_t>> more;
    for (std::int64_t year = from; year <= 2038; ++year) {
        // Each by the clock as it is until then.
        more.emplace_back(r->start.in(year) - r->standard.offset, saving);
        more.emplace_back(r->end.in(year) - r->saving.offset, standard);
    }
    // In the south a year ends with daylight saving time. Of two at one moment, daylight saving time that goes on from one
    // year into the next, the one that starts it counts.
    std::sort(more.begin(), more.end(), [&](const auto& a, const auto& b) {
        return a.first != b.first ? a.first < b.first : a.second == standard && b.second == saving;
    });
    for (std::size_t i = 0; i < more.size(); ++i) {
        if (more[i].first <= after || (i + 1 < more.size() && more[i + 1].first == more[i].first)) continue;
        // No change when it is that kind already.
        if (!z.changes.empty() && z.changes.back().second == more[i].second) continue;
        z.changes.push_back(more[i]);
    }
}

// The zone in the format's first version, which has 32-bit times and no rule. Empty when its numbers do not fit.
std::string write_zone(const Zone& z) {
    std::vector<std::pair<std::int32_t, std::size_t>> changes;
    for (const auto& [when, kind] : z.changes) {
        if (when > INT32_MAX) break;
        // Of those before the first 32-bit time the last counts, from that time on.
        if (when <= INT32_MIN) changes.clear();
        changes.emplace_back(static_cast<std::int32_t>(std::max<std::int64_t>(when, INT32_MIN)), kind);
    }
    // Every abbreviation once.
    std::string chars, kinds;
    for (const Kind& k : z.kinds) {
        const std::string name = k.name + '\0';
        std::size_t at = chars.find(name);
        if (at == std::string::npos) {
            at = chars.size();
            chars += name;
        }
        if (at > 0xff) return {};
        put32(kinds, static_cast<std::uint32_t>(k.offset));
        kinds += static_cast<char>(k.dst);
        kinds += static_cast<char>(at);
    }
    // What Android 6's C library has room for (TZ_MAX_TYPES, TZ_MAX_CHARS, TZ_MAX_TIMES): it refuses a zone with more.
    if (z.kinds.size() > 256 || chars.size() > 50 || changes.size() > 1200) return {};
    // Version 0, and no leap seconds, as Android has none.
    std::string out("TZif", 4);
    out.resize(20);
    for (const std::size_t n : {std::size_t{0}, std::size_t{0}, std::size_t{0}, changes.size(), z.kinds.size(), chars.size()}) put32(out, static_cast<std::uint32_t>(n));
    for (const auto& c : changes) put32(out, static_cast<std::uint32_t>(c.first));
    for (const auto& c : changes) out += static_cast<char>(c.second);
    return out + kinds + chars;
}

// Whether a zone has nothing but the least the format asks for where the 32-bit times were: one nameless kind.
bool lacks_short_times(std::string_view zone) {
    Counts c;
    return c.read(zone, 0) && zone[4] >= '2' && c.times == 0 && c.kinds <= 1 && c.chars <= 1;
}

}  // namespace

std::string with_short_times(std::string_view file) {
    // "tzdata2024a" and a zero, then where the index, the zones and what comes after them start.
    constexpr std::size_t kHeader = 24;
    if (file.size() < kHeader || file.substr(0, 6) != "tzdata") return {};
    const std::size_t index = be32(file, 12), data = be32(file, 16), after = be32(file, 20);
    // A name of 40 bytes, where the zone is among the zones, its length, and a number not used any more.
    constexpr std::size_t kEntry = 52;
    if (index < kHeader || data < index || after < data || after > file.size() || (data - index) % kEntry) return {};

    std::string out(file.substr(0, data));
    // Zones with several names are there once.
    std::map<std::pair<std::uint32_t, std::uint32_t>, std::pair<std::uint32_t, std::uint32_t>> moved;
    bool changed = false;
    for (std::size_t at = index; at < data; at += kEntry) {
        const std::pair<std::uint32_t, std::uint32_t> was{be32(file, at + 40), be32(file, at + 44)};
        if (was.first > after - data || was.second > after - data - was.first) return {};
        auto [it, fresh] = moved.try_emplace(was);
        if (fresh) {
            const std::string_view zone = file.substr(data + was.first, was.second);
            std::string made;
            if (lacks_short_times(zone)) {
                if (std::optional<Zone> z = read_zone(zone)) {
                    apply_rule(*z);
                    made = write_zone(*z);
                }
            }
            changed |= !made.empty();
            it->second.first = static_cast<std::uint32_t>(out.size() - data);
            // One that has them, or cannot be read, stays as it is.
            if (made.empty()) out += zone;
            else out += made;
            it->second.second = static_cast<std::uint32_t>(out.size() - data) - it->second.first;
        }
        std::string place;
        put32(place, it->second.first);
        put32(place, it->second.second);
        out.replace(at + 40, 8, place);
    }
    if (!changed) return {};
    // What came after the zones still does (older files have a table of places there).
    std::string end;
    put32(end, static_cast<std::uint32_t>(out.size()));
    out.replace(20, 4, end);
    return out.append(file.substr(after));
}

}  // namespace arm32
