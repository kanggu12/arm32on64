// The runtime's settings: a few named switches an app is packed with and a device can change without a new install.
//
// A setting is read, the first found winning, from:
//   1. the environment variable ARM32ON64_<KEY> (the command-line runner's way; an app has none set),
//   2. the system property debug.arm32on64.<package>.<key> (one app on this device),
//   3. the system property debug.arm32on64.<key> (every app on this device),
//   4. the app's saved settings, <app data folder>/files/arm32on64/settings, which the packed app's bootstrap writes on
//      `arm32on64 set` and which, unlike a property, lasts across restarts of the phone,
//   5. the settings file the packer baked next to the runtime, lib/<abi>/libarm32on64-settings.so,
//   6. the default.
// Both files hold plain key=value lines, # starting a comment (the baked file's .so name makes the package installer
// extract it with the libraries).
// The keys and their values are listed in README.md; settings_load logs the ones in effect.
#pragma once

#include <string>
#include <vector>

namespace arm32 {

// Reads the baked settings file from the app's native library folder (none for the command-line runner: "") and the
// app's saved settings, finds the app's package name, sets the switches the rest of the runtime reads as globals (g_trace, g_stats) and logs every
// setting in effect with where it came from. In an app it also keeps them for settings_started. Call once, before
// any other setting is read; the properties and the environment can be read before it, the file only after.
void settings_load(const std::string& lib_dir);

// In an app, writes the settings settings_load read to <app data folder>/files/arm32on64/started, once, for the settings
// screen on the phone, which tells from them what waits for the app's next start. Called when the app's 32-bit code first
// draws to a window (makes an EGL window surface, or posts a frame it drew itself), so that the file is of the process
// that shows the app's screen, where its game runs: another process of the app that loads a 32-bit library for a while,
// or draws only off the screen, leaves it alone. Does nothing in a process that is no app's.
void settings_started();

// A setting's text by its key, from the first source above that has it; "" when none does (the default then).
std::string setting(const char* key);

// A fact the packer wrote in the baked file's comments ("# vulkan: libgame.so links libvulkan.so"), by its name; "" where
// it wrote none, and in the command-line runner, which has no such file.
std::string packed_fact(const char* name);

// An on/off setting: on, 1, true or yes is on; off, 0, false or no is off; anything else, or nothing, is `fallback`.
bool setting_on(const char* key, bool fallback);

// The app's package name, from the process's own name (a package's process is named after it, a second process of it
// "<package>:<name>"); "" in a process that is no app's, such as the command-line runner or app_process.
const std::string& app_package();

// The app's private data folder, where its saved settings are and its code_cache: first the one Android gave the packed
// app's bootstrap, which tells it in ARM32ON64_APP_DATA before the app's code loads a library (an app moved to an SD card
// used as internal storage has it under /mnt/expand/<volume>); then /data/user/<user>/<package> and /data/data/<package>,
// where it is for every other app, for a process that the bootstrap did not start in (a second process of the app). The
// ones there are, in that order; none in a process that is no app's.
std::vector<std::string> app_data_folders();

}  // namespace arm32
