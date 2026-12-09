// The runtime's settings: a few named switches an app is packed with and a device can change without a new install.
//
// A setting is read, the first found winning, from:
//   1. the environment variable ARM32ON64_<KEY> (the command-line runner's way; an app has none set),
//   2. the system property debug.arm32on64.<package>.<key> (one app on this device),
//   3. the system property debug.arm32on64.<key> (every app on this device),
//   4. the settings file the packer baked next to the runtime, lib/<abi>/libarm32on64-settings.so: plain key=value
//      lines, # starting a comment (the .so name makes the package installer extract it with the libraries),
//   5. the default.
// The keys and their values are listed in README.md; settings_load logs the ones in effect.
#pragma once

#include <string>

namespace arm32 {

// Reads the settings file from the app's native library folder (none for the command-line runner: ""), finds the
// app's package name, sets the switches the rest of the runtime reads as globals (g_trace, g_stats) and logs every
// setting in effect with where it came from. Call once, before any other setting is read; the properties and the
// environment can be read before it, the file only after.
void settings_load(const std::string& lib_dir);

// A setting's text by its key, from the first source above that has it; "" when none does (the default then).
std::string setting(const char* key);

// An on/off setting: on, 1, true or yes is on; off, 0, false or no is off; anything else, or nothing, is `fallback`.
bool setting_on(const char* key, bool fallback);

// The app's package name, from the process's own name (a package's process is named after it, a second process of it
// "<package>:<name>"); "" in a process that is no app's, such as the command-line runner or app_process.
const std::string& app_package();

}  // namespace arm32
