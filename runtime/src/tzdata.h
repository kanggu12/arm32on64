// The time zone file of a newer Android as the guest's C library reads it.
//
// Android keeps all zones in one file, "tzdata": an index of names, then each zone in the format of RFC 8536. That has the
// times at which a zone's clocks change twice, in 32 bits and in 64, and after them a rule for all years to come
// ("EST5EDT,M3.2.0,M11.1.0"). Android 6's 32-bit C library reads the 32-bit times alone. Android 15 left those out, as the
// format allows, and the rule stands for every change it can: the guest would have no zone but UTC.
#pragma once

#include <string>
#include <string_view>

namespace arm32 {

// `file` with the 32-bit times of every zone put back, up to their end in January 2038; empty when no zone lacks them, or
// when it is no such file.
std::string with_short_times(std::string_view file);

}  // namespace arm32
