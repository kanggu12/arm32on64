// Checks that a time zone file without 32-bit times gets them back right (src/tzdata.cpp) on the build machine:
//   c++ -std=c++20 -Isrc tests/host/tzdata_test.cpp src/tzdata.cpp -o tzdata_test && ./tzdata_test
// The zones are made here, in the format of Android 15's file, with rules of every form there is. The moments their clocks
// must change at come from the IANA database as other programs read it.
#include "tzdata.h"

#include <cstdint>
#include <cstdio>
#include <string>
#include <utility>
#include <vector>

namespace {

int g_checks = 0, g_failures = 0;
void check(bool ok, const std::string& what) {
    ++g_checks;
    if (ok) return;
    ++g_failures;
    std::printf("FAIL %s\n", what.c_str());
}

void put(std::string& out, std::uint64_t v, int bytes) {
    while (bytes-- > 0) out += static_cast<char>(v >> (8 * bytes));
}
std::uint32_t get32(const std::string& s, std::size_t at) {
    std::uint32_t v = 0;
    for (std::size_t i = 0; i < 4; ++i) v = v << 8 | static_cast<std::uint8_t>(s.at(at + i));
    return v;
}

struct Kind {
    int offset;
    bool dst;
    std::string name;
};
using Changes = std::vector<std::pair<std::int64_t, int>>;

// One block of a zone: its header and data, with times of `width` bytes.
std::string block(char version, int width, const Changes& changes, const std::vector<Kind>& kinds) {
    std::string chars, types;
    for (const Kind& k : kinds) {
        put(types, static_cast<std::uint32_t>(k.offset), 4);
        types += static_cast<char>(k.dst);
        types += static_cast<char>(chars.size());
        chars += k.name + '\0';
    }
    std::string out = std::string("TZif") + version + std::string(15, '\0');
    for (std::size_t n : {std::size_t{0}, std::size_t{0}, std::size_t{0}, changes.size(), kinds.size(), chars.size()}) put(out, n, 4);
    for (const auto& c : changes) put(out, static_cast<std::uint64_t>(c.first), width);
    for (const auto& c : changes) out += static_cast<char>(c.second);
    return out + types + chars;
}
// A zone as newer Android has it: nothing where the 32-bit times were, the 64-bit ones, and the rule.
std::string slim(const Changes& changes, const std::vector<Kind>& kinds, const std::string& rule) {
    return block('2', 4, {}, {{0, false, ""}}) + block('2', 8, changes, kinds) + "\n" + rule + "\n";
}

// The file: every name with the number of its zone.
std::string file_of(const std::vector<std::pair<std::string, int>>& names, const std::vector<std::string>& zones, const std::string& after = "") {
    std::string data, index;
    std::vector<std::size_t> at;
    for (const std::string& z : zones) {
        at.push_back(data.size());
        data += z;
    }
    for (const auto& [name, zone] : names) {
        index += name + std::string(40 - name.size(), '\0');
        put(index, at[static_cast<std::size_t>(zone)], 4);
        put(index, zones[static_cast<std::size_t>(zone)].size(), 4);
        put(index, 0, 4);
    }
    std::string out = std::string("tzdata2024a") + '\0';
    put(out, 24, 4);
    put(out, 24 + index.size(), 4);
    put(out, 24 + index.size() + data.size(), 4);
    return out + index + data + after;
}

// The bytes of a name's zone in a file.
std::string zone_in(const std::string& file, const std::string& name) {
    const std::size_t index = get32(file, 12), data = get32(file, 16);
    for (std::size_t at = index; at < data; at += 52) {
        if (std::string(file.c_str() + at) == name) return file.substr(data + get32(file, at + 40), get32(file, at + 44));
    }
    return {};
}

// The local time at `when` as a C library with a 32-bit time reads it from the zone's first block: "EST -18000 std".
std::string local(const std::string& zone, std::int32_t when) {
    const std::uint32_t times = get32(zone, 32), kinds = get32(zone, 36);
    std::uint32_t kind = 0;
    for (std::uint32_t i = 0; i < times; ++i) {
        if (static_cast<std::int32_t>(get32(zone, 44 + 4 * i)) <= when) kind = static_cast<std::uint8_t>(zone.at(44 + 4 * times + i));
    }
    const std::size_t at = 44 + 5 * times + 6 * kind;
    const std::size_t name = 44 + 5 * times + 6 * kinds + static_cast<std::uint8_t>(zone.at(at + 5));
    return std::string(zone.c_str() + name) + " " + std::to_string(static_cast<std::int32_t>(get32(zone, at))) + (zone.at(at + 4) ? " dst" : " std");
}
// Whether the clock changes from one to the other at just that moment.
void changes_at(const std::string& zone, std::int32_t when, const std::string& before, const std::string& after, const std::string& what) {
    const std::string was = local(zone, when - 1), is = local(zone, when);
    check(was == before && is == after, what + " at " + std::to_string(when) + ": from " + was + " to " + is + ", not from " + before + " to " + after);
}

// A zone with nothing but a rule, after the conversion.
std::string by_rule(const std::string& rule, const std::vector<Kind>& kinds) {
    return zone_in(arm32::with_short_times(file_of({{"Zone", 0}}, {slim({}, kinds, rule)})), "Zone");
}

void rules() {
    std::string z = by_rule("EST5EDT,M3.2.0,M11.1.0", {{-18000, false, "EST"}, {-14400, true, "EDT"}});
    check(z.substr(0, 5) == std::string("TZif\0", 5), "the zone is of the first version: no 64-bit times follow");
    changes_at(z, 1772953200, "EST -18000 std", "EDT -14400 dst", "the second Sunday of March");
    changes_at(z, 1793512800, "EDT -14400 dst", "EST -18000 std", "the first Sunday of November");
    changes_at(z, 2120108400, "EST -18000 std", "EDT -14400 dst", "the same in 2037");
    changes_at(z, 2140668000, "EDT -14400 dst", "EST -18000 std", "the last change there is");
    check(local(z, INT32_MAX) == "EST -18000 std", "the last second of 32 bits");

    // The fifth Sunday is the last; here the winter is the saving time, one hour less.
    z = by_rule("IST-1GMT0,M10.5.0,M3.5.0/1", {{3600, false, "IST"}, {0, true, "GMT"}});
    changes_at(z, 1774746000, "GMT 0 dst", "IST 3600 std", "a saving time behind the standard time, its end");
    changes_at(z, 1792890000, "IST 3600 std", "GMT 0 dst", "its start");

    // Names that are numbers, half an hour, and the summer over the turn of the year.
    z = by_rule("<+1030>-10:30<+11>-11,M10.1.0,M4.1.0", {{37800, false, "+1030"}, {39600, true, "+11"}});
    changes_at(z, 1775314800, "+11 39600 dst", "+1030 37800 std", "half an hour back");
    changes_at(z, 1791041400, "+1030 37800 std", "+11 39600 dst", "half an hour ahead");

    // Times that are not on the day itself: 26 hours after it starts, and one before.
    z = by_rule("IST-2IDT,M3.4.4/26,M10.5.0", {{7200, false, "IST"}, {10800, true, "IDT"}});
    changes_at(z, 1774569600, "IST 7200 std", "IDT 10800 dst", "a day and two hours after the fourth Thursday");
    z = by_rule("<-02>2<-01>,M3.5.0/-1,M10.5.0/0", {{-7200, false, "-02"}, {-3600, true, "-01"}});
    changes_at(z, 1774746000, "-02 -7200 std", "-01 -3600 dst", "an hour before the last Sunday");

    // Days by their number: J60 is the first of March in every year, 59 the 29th of February in a leap year.
    z = by_rule("AAA0BBB,J60/0,J300/1", {{0, false, "AAA"}, {3600, true, "BBB"}});
    changes_at(z, 1803859200, "AAA 0 std", "BBB 3600 dst", "J60 in 2027");
    changes_at(z, 1835481600, "AAA 0 std", "BBB 3600 dst", "J60 in 2028, a leap year");
    changes_at(z, 1824595200, "BBB 3600 dst", "AAA 0 std", "J300");
    z = by_rule("AAA0BBB,59/0,300/1", {{0, false, "AAA"}, {3600, true, "BBB"}});
    changes_at(z, 1803859200, "AAA 0 std", "BBB 3600 dst", "day 59 in 2027");
    changes_at(z, 1835395200, "AAA 0 std", "BBB 3600 dst", "day 59 in 2028");

    // Saving time all year, which ends at the moment it starts again.
    z = by_rule("XXX3EDT4,0/0,J365/23", {{-10800, false, "XXX"}, {-14400, true, "EDT"}});
    check(local(z, 1767236400) == "EDT -14400 dst" && local(z, 1784073600) == "EDT -14400 dst", "all year: " + local(z, 1767236400) + ", " + local(z, 1784073600));

    // A kind that only the rule has.
    z = by_rule("CCC-1DDD,M3.5.0,M10.5.0/3", {{3600, false, "CCC"}});
    check(local(z, 1784073600) == "DDD 7200 dst", "a kind of time from the rule: " + local(z, 1784073600));
}

void times() {
    const std::vector<Kind> kinds{{100, false, "LMT"}, {3600, false, "CET"}, {7200, true, "CEST"}};
    // Before 32-bit times start, at 0, and after their end.
    std::string z = zone_in(arm32::with_short_times(file_of({{"Zone", 0}}, {slim({{-3000000000, 1}, {-2500000000, 2}, {-2400000000, 1}, {0, 2}, {1000000000, 1}, {4000000000, 2}}, kinds, "CET-1")})), "Zone");
    check(local(z, INT32_MIN) == "CET 3600 std", "the first second of 32 bits is what it was since before: " + local(z, INT32_MIN));
    changes_at(z, 0, "CET 3600 std", "CEST 7200 dst", "a change in the table");
    changes_at(z, 1000000000, "CEST 7200 dst", "CET 3600 std", "the last in it");
    check(local(z, INT32_MAX) == "CET 3600 std", "one after 32 bits is none");

    // The rule takes over after the last change, and not before: that year's March is past.
    z = zone_in(arm32::with_short_times(file_of({{"Zone", 0}}, {slim({{1780000000, 1}}, kinds, "CET-1CEST,M3.5.0,M10.5.0/3")})), "Zone");
    check(local(z, 1775000000) == "LMT 100 std", "before the last change the rule says nothing: " + local(z, 1775000000));
    changes_at(z, 1792890000, "CET 3600 std", "CET 3600 std", "what the rule says is so already");
    changes_at(z, 1806195600, "CET 3600 std", "CEST 7200 dst", "the rule's first change");
}

void whole_file() {
    const std::string east = slim({{500, 0}}, {{32400, false, "KST"}}, "KST-9");
    // One with its 32-bit times, whose bytes say nothing else of it.
    const std::string fat = block('2', 4, {{500, 0}}, {{3600, false, "CET"}}) + block('2', 8, {{500, 0}}, {{3600, false, "CET"}}) + "\nCET-1\n";
    const std::string utc = slim({}, {{0, false, "UTC"}}, "UTC0"), odd = block('2', 4, {}, {{0, false, ""}}) + "what is this";
    const std::string made = arm32::with_short_times(file_of({{"Asia/Seoul", 0}, {"CET", 1}, {"ROK", 0}, {"UTC", 2}, {"Zzz", 3}}, {east, fat, utc, odd}, "the places"));
    check(made.substr(0, 12) == std::string("tzdata2024a\0", 12), "the file's version stays");
    check(local(zone_in(made, "Asia/Seoul"), 1784073600) == "KST 32400 std", "a zone without daylight saving time");
    check(zone_in(made, "ROK") == zone_in(made, "Asia/Seoul") && get32(made, 24 + 40) == get32(made, 24 + 2 * 52 + 40), "its other name leads to the same bytes");
    check(zone_in(made, "CET") == fat, "a zone that has its times stays as it is");
    check(local(zone_in(made, "UTC"), 0) == "UTC 0 std", "UTC has its name again");
    check(zone_in(made, "Zzz") == odd, "one that cannot be read stays too");
    check(made.substr(get32(made, 20)) == "the places", "what comes after the zones is found");

    check(arm32::with_short_times(file_of({{"CET", 0}}, {fat})).empty(), "nothing to do: no new file");
    check(arm32::with_short_times("").empty() && arm32::with_short_times("tzdata").empty() && arm32::with_short_times(std::string(4096, 'x')).empty(), "no time zone file");
    // Cut off anywhere, or with any byte of it wrong, it is read to no harm (the sanitizers see to that).
    const std::string whole = file_of({{"Zone", 0}}, {slim({{0, 1}}, {{-18000, false, "EST"}, {-14400, true, "EDT"}}, "EST5EDT,M3.2.0,M11.1.0")});
    std::size_t some = 0;
    for (std::size_t n = 0; n < whole.size(); ++n) {
        some += arm32::with_short_times(whole.substr(0, n)).size();
        for (int v : {0, 1, 0x7f, 0xff}) {
            std::string wrong = whole;
            wrong[n] = static_cast<char>(v);
            some += arm32::with_short_times(wrong).size();
        }
    }
    check(some > 0, "cut and broken files");
}

}  // namespace

int main() {
    rules();
    times();
    whole_file();
    std::printf("%d checks\n%s\n", g_checks, g_failures ? "SOME CHECKS FAILED" : "ALL CHECKS PASSED");
    return g_failures != 0;
}
