// What a Qt app's own native code cannot do in a 64-bit process.
#pragma once

#include <string>

namespace arm32 {

// The 64-bit function to bind to a Java native method in place of the app's, or null when the app's does: name and
// signature as they are registered. Qt reads Android's look at an app's first start, from a 64-bit address that its
// 32-bit code would cut short.
void* qt_host_native(const std::string& name, const std::string& sig);

}  // namespace arm32
