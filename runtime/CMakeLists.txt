# The arm32on64 runtime: runs the 32-bit ARM native code of Android apps on 64-bit-only devices.
#
# On Android (the NDK's toolchain file, ANDROID_ABI arm64-v8a or x86_64): the command-line runner arm32run, the
# runtime library libarm32.so that runs inside an app, and the proxy libarm32proxy.so that stands in for each 32-bit
# JNI library. On a Linux host: arm32run alone, for running the guest tests on the build machine.
cmake_minimum_required(VERSION 3.18)
project(arm32on64_runtime CXX)

set(CMAKE_CXX_STANDARD 20)
set(CMAKE_CXX_STANDARD_REQUIRED ON)

# The runtime's version, which each session's report file starts with. build.sh gives the one of this source.
set(ARM32ON64_VERSION "dev" CACHE STRING "Runtime version")

# Dynarmic, with only the 32-bit ARM front end.
set(DYNARMIC_DIR "" CACHE PATH "Dynarmic source tree")
set(DYNARMIC_TESTS OFF CACHE BOOL "" FORCE)
set(DYNARMIC_FRONTENDS "A32" CACHE STRING "" FORCE)
set(DYNARMIC_USE_BUNDLED_EXTERNALS ON CACHE BOOL "" FORCE)
set(DYNARMIC_WARNINGS_AS_ERRORS OFF CACHE BOOL "" FORCE)
add_subdirectory(${DYNARMIC_DIR} dynarmic EXCLUDE_FROM_ALL)

# The interruptible system call and the JNI entry, in each host architecture's assembly.
enable_language(ASM)
if(ANDROID_ABI STREQUAL "arm64-v8a" OR (NOT ANDROID AND CMAKE_SYSTEM_PROCESSOR MATCHES "aarch64|arm64"))
  set(ARM32_HOST_ASM src/isys_arm64.S)
  set(ARM32_JNI_ENTRY src/jni_entry_arm64.S)
else()
  set(ARM32_HOST_ASM src/isys_x86_64.S)
  set(ARM32_JNI_ENTRY src/jni_entry_x86_64.S)
endif()

# The bridge sources build.sh generates: the GL thunks, the Vulkan thunks, and the numbers of the hand-written bridges'
# stubs. On a Linux host also the Vulkan headers, which the NDK's sysroot has for Android.
set(ARM32_GEN_DIR "" CACHE PATH "Folder with the generated bridge sources")

# The runtime core, shared by the command-line runner and the app library; the Vulkan bridge is in it, as it needs
# nothing of Android's own and the guest tests run it through the runner.
add_library(arm32core STATIC src/log.cpp src/settings.cpp src/memory.cpp src/loader.cpp src/thread.cpp src/syscalls.cpp src/guest.cpp
            src/strings.cpp src/timers.cpp src/tzdata.cpp src/diag.cpp src/code_cache.cpp src/handles.cpp src/vk_bridge.cpp
            ${ARM32_GEN_DIR}/vk_thunks.cpp ${ARM32_HOST_ASM})
set_target_properties(arm32core PROPERTIES POSITION_INDEPENDENT_CODE ON)
target_compile_options(arm32core PRIVATE -Wall -Wextra -Wno-unused-parameter)
target_include_directories(arm32core PRIVATE src ${ARM32_GEN_DIR})
if(NOT ANDROID)
  target_include_directories(arm32core PRIVATE ${ARM32_GEN_DIR}/vkinclude)
endif()
# The generated thunks read every argument, and use not all that they read.
set_property(SOURCE ${ARM32_GEN_DIR}/vk_thunks.cpp APPEND PROPERTY COMPILE_OPTIONS -Wno-unused-variable -Wno-unused-but-set-variable)
# A test build of the command-line runner on a Linux host, with the Vulkan bridge's conversions checked by the address and
# undefined-behaviour sanitizers: a read or write outside a struct, a misaligned access or an overflow stops it there.
option(ARM32_SANITIZE_VULKAN "Build the Vulkan bridge with AddressSanitizer and UndefinedBehaviorSanitizer" OFF)
if(ARM32_SANITIZE_VULKAN)
  set_property(SOURCE src/vk_bridge.cpp ${ARM32_GEN_DIR}/vk_thunks.cpp APPEND PROPERTY COMPILE_OPTIONS
               -fsanitize=address,undefined -fno-sanitize-recover=all -fno-omit-frame-pointer)
endif()
target_compile_definitions(arm32core PRIVATE ARM32ON64_VERSION="${ARM32ON64_VERSION}")
if(ANDROID)
  target_link_libraries(arm32core PUBLIC dynarmic log)
else()
  # A Linux host (glibc): threads and dlopen from the C library, no Android log.
  find_package(Threads REQUIRED)
  target_link_libraries(arm32core PUBLIC dynarmic Threads::Threads ${CMAKE_DL_LIBS})
endif()

add_executable(arm32run src/main.cpp)
target_compile_options(arm32run PRIVATE -Wall -Wextra -Wno-unused-parameter)
target_link_libraries(arm32run PRIVATE arm32core)
if(ARM32_SANITIZE_VULKAN)
  target_link_options(arm32run PRIVATE -fsanitize=address,undefined)
endif()
# 16 KB segment alignment: Android on 16 KB pages starts no program aligned for 4 KB, and the tests run there as well.
target_link_options(arm32run PRIVATE -Wl,-z,max-page-size=16384)

# The rest is the app library, which needs Android's own libraries.
if(NOT ANDROID)
  return()
endif()

# In an app: the runtime with the JNI bridge and the system API bridges, and the proxy that stands in for each 32-bit
# JNI library.
add_library(arm32 SHARED src/app.cpp src/jni_bridge.cpp ${ARM32_JNI_ENTRY} src/unity.cpp src/qt.cpp src/gl_extensions.cpp src/gl_special.cpp src/gl_textures.cpp src/texture_decode.cpp ${ARM32_GEN_DIR}/gl_thunks.cpp
            src/egl_bridge.cpp src/pacing.cpp src/follow.cpp src/scale_follow.cpp src/just_in_time.cpp src/android_bridge.cpp src/android_newer.cpp src/input_bridge.cpp src/controller.cpp src/native_activity.cpp
            src/pixels_bridge.cpp src/gl_host.cpp src/gl_state.cpp src/gpu_fence.cpp src/own_frame.cpp src/own_frame_gl.cpp src/passes.cpp src/smaa_area.cpp src/shader_text.cpp src/hud.cpp src/hud_layout.cpp
            src/opensl_bridge.cpp src/aaudio_bridge.cpp src/media_bridge.cpp src/media_more.cpp src/hide_symbols.cpp src/focus_watch.cpp
            src/window_rate.cpp src/load_path.cpp)
target_include_directories(arm32 PRIVATE src ${ARM32_GEN_DIR})
target_compile_options(arm32 PRIVATE -Wall -Wextra -Wno-unused-parameter -Wno-unused-function)
target_link_libraries(arm32 PRIVATE arm32core android jnigraphics OpenSLES)
# 16 KB segment alignment: Android 15 and later phones may use 16 KB pages and refuse to load
# libraries aligned for 4 KB.
target_link_options(arm32 PRIVATE -Wl,-z,max-page-size=16384)
# The static C++ library and Dynarmic's symbols stay inside: an app's own copies of them never bind to the runtime's.
target_link_options(arm32 PRIVATE -Wl,--exclude-libs,ALL)

add_library(arm32proxy SHARED src/proxy.cpp)
target_link_options(arm32proxy PRIVATE -Wl,-z,max-page-size=16384)
target_link_libraries(arm32proxy PRIVATE arm32)
