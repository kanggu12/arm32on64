// arm32run: runs a 32-bit ARM Android executable on a 64-bit host.
//
//   arm32run --sysroot DIR [--env NAME=VALUE]... [--fast-fp] [--fp-flags] [--fastmem] [--host-page BYTES] [--keep-blocks DIR]
//            PROGRAM [ARGS]...
//   arm32run --sysroot DIR --agent AGENT --call LIBRARY SYMBOL [--threads N] [--stagger MS] [INT]...
//
// DIR holds the guest's bin/linker and lib/*.so (32-bit bionic). PROGRAM is a host path; the
// guest sees the same path. The second form tests the app bridge: the agent starts the guest,
// N host threads each become guest threads, load LIBRARY and call SYMBOL with the integers.
// With --stagger, host thread n starts n * MS milliseconds after the first, so later ones become
// guest threads while earlier ones already run guest code (creating threads, for one).
// With --keep-blocks the translations are kept in DIR for the next run of the same program with the same speed-ups, as an
// app keeps them in its code_cache folder (ARM32ON64_CODECACHE=off or check as for an app).
#include "gl_bridge.h"
#include "guest.h"
#include "own_fds.h"
#include "settings.h"

#include <chrono>
#include <string>
#include <thread>
#include <utility>

#ifdef __ANDROID__
#include <android/log.h>
#endif
#include <csignal>
#include <dlfcn.h>
#include <fcntl.h>
#include <cstdarg>
#include <cstdio>
#include <cstdlib>
#include <cstring>
#include <unistd.h>

namespace {

int call_mode(const std::string& sysroot, const std::string& agent, int argc, char** argv, int i) {
    using namespace arm32;
    if (i + 2 > argc) return 2;
    std::string library = argv[i++], symbol = argv[i++];
    int threads = 1, stagger_ms = 0;
    std::vector<std::uint32_t> args;
    for (; i < argc; ++i) {
        if (!std::strcmp(argv[i], "--threads") && i + 1 < argc) threads = std::atoi(argv[++i]);
        else if (!std::strcmp(argv[i], "--stagger") && i + 1 < argc) stagger_ms = std::atoi(argv[++i]);
        else args.push_back(static_cast<std::uint32_t>(std::strtol(argv[i], nullptr, 0)));
    }
    Guest& g = Guest::get();
    std::string error;
    if (!g.start(sysroot, agent, {"PATH=/system/bin", "ANDROID_ROOT=/system", "ANDROID_DATA=/data"}, error)) {
        log("arm32: %s", error.c_str());
        return 1;
    }
    std::vector<std::uint64_t> results(static_cast<std::size_t>(threads));
    std::vector<std::thread> workers;
    for (int n = 0; n < threads; ++n) {
        workers.emplace_back([&, n] {
            std::this_thread::sleep_for(std::chrono::milliseconds(n * stagger_ms));
            gaddr h = g.dlopen(library, RTLD_NOW);
            if (!h) {
                log("arm32: dlopen %s: %s", library.c_str(), g.dlerror().c_str());
                return;
            }
            gaddr f = g.dlsym(h, symbol);
            if (!f) {
                log("arm32: dlsym %s: %s", symbol.c_str(), g.dlerror().c_str());
                return;
            }
            results[static_cast<std::size_t>(n)] = g.current().call(f, args.data(), args.size());
        });
    }
    for (auto& w : workers) w.join();
    // r0 only: the test functions return int, r1 is scratch.
    for (int n = 0; n < threads; ++n) std::printf("thread %d: %s returned %u\n", n, symbol.c_str(), static_cast<std::uint32_t>(results[static_cast<std::size_t>(n)]));
    std::fflush(stdout);
    _exit(0);
}

// What the benchmark calls to see what a call of the runtime costs: one function of either kind, and neither does anything;
// and the constructor of the media library, which has nothing to do here.
void register_nothing() {
    using namespace arm32;
    constexpr std::uint32_t kNothing = 0xfff0;  // within kHostRange, above all that the stub libraries use
    register_host_fn(kHostBase + kNothing, [](Thread&) -> std::uint64_t { return 0; });
    register_host_fn(kReentrantBase + kNothing, [](Thread&) -> std::uint64_t { return 0; });
    // The constructor of the guest's libmediandk.so, which programs linked to it run: the runner has no media to hide.
    register_host_fn(kMediaLoaded, [](Thread&) -> std::uint64_t { return 0; });
}

}  // namespace

int main(int argc, char** argv) {
    using namespace arm32;
    // A copy of stderr of the runtime's own, for its lines after the guest's C library has closed stderr on its way out.
    // High, where it takes no number that the guest would get first.
    if (const int err = fcntl(2, F_DUPFD_CLOEXEC, 1000); err >= 0) {
        own_fd(err, true);
        log_fallback(err);
    }
    // The settings from the environment (ARM32ON64_TRACE=on and the rest) and, on Android, the system properties.
    settings_load("");
    Process proc;
    std::string agent, keep_blocks;
    std::size_t host_page = 0;
    int i = 1;
    for (; i < argc && argv[i][0] == '-'; ++i) {
        if (!std::strcmp(argv[i], "--sysroot") && i + 1 < argc) proc.sysroot = argv[++i];
        else if (!std::strcmp(argv[i], "--env") && i + 1 < argc) proc.envp.emplace_back(argv[++i]);
        else if (!std::strcmp(argv[i], "--fast-fp")) proc.fast_fp = true;
        else if (!std::strcmp(argv[i], "--fp-flags")) proc.fp_flags = true;
        else if (!std::strcmp(argv[i], "--fast-neon")) proc.fast_neon = true;
        else if (!std::strcmp(argv[i], "--fast-atomics")) proc.fast_atomics = true;
        else if (!std::strcmp(argv[i], "--fastmem")) proc.fastmem = true;
        // As on a phone with pages of this size (16384), a multiple of this host's.
        else if (!std::strcmp(argv[i], "--host-page") && i + 1 < argc) host_page = std::strtoul(argv[++i], nullptr, 10);
        // For a test of what happens at the limit, which takes a second a hundred threads to reach otherwise.
        else if (!std::strcmp(argv[i], "--max-threads") && i + 1 < argc) proc.max_threads = std::strtoul(argv[++i], nullptr, 10);
        // In MB, for a test of what happens when it is full.
        else if (!std::strcmp(argv[i], "--code-cache") && i + 1 < argc) proc.code_cache = std::strtoul(argv[++i], nullptr, 10) << 20;
        else if (!std::strcmp(argv[i], "--agent") && i + 1 < argc) agent = argv[++i];
        // The folder of the translations kept from one run for the next.
        else if (!std::strcmp(argv[i], "--keep-blocks") && i + 1 < argc) keep_blocks = argv[++i];
        else if (!std::strcmp(argv[i], "--call")) {
            ++i;
            break;
        }
        else {
            std::fprintf(stderr, "usage: %s --sysroot DIR [--env NAME=VALUE]... PROGRAM [ARGS]...\n", argv[0]);
            return 2;
        }
    }
    if (!agent.empty()) return call_mode(proc.sysroot, agent, argc, argv, i);
    if (i >= argc || proc.sysroot.empty()) {
        std::fprintf(stderr, "usage: %s --sysroot DIR [--env NAME=VALUE]... PROGRAM [ARGS]...\n", argv[0]);
        return 2;
    }
    proc.exe_path = argv[i];
    for (; i < argc; ++i) proc.argv.emplace_back(argv[i]);
    // A minimal Android environment unless the caller gave one.
    if (proc.envp.empty()) {
        proc.envp = {"PATH=/system/bin", "ANDROID_ROOT=/system", "ANDROID_DATA=/data"};
    }

    register_nothing();
    // The Vulkan bridge, which the guest tests run against the host's driver; the runner offers the guest's libvulkan.so
    // unless vulkan=off says otherwise.
    vk_register();
    proc.vulkan = setting("vulkan") != "off";
    // Interrupts blocked host system calls of a guest thread that has a signal to handle.
    install_interrupt_handler();

    // Without the page table in the way, guard pages fault only if the host closes them too.
    proc.mem.host_guards = proc.fastmem;
    if (!proc.mem.init(host_page)) return 1;
    proc.mem.on_code_change = &invalidate_code;
    // Before the first thread, which translates the loader. Named after the program, as an app's after its process, and
    // after the speed-ups and the page size, which an app has one of: runs with others keep files of their own.
    const bool check = setting("codecache") == "check";
    if (!keep_blocks.empty() && (check || setting_on("codecache", true))) {
        std::string name = proc.exe_path.substr(proc.exe_path.rfind('/') + 1);
        for (const auto& [on, word] : {std::pair{proc.fastmem, ".fastmem"}, {proc.fast_neon, ".neon"}, {proc.fast_atomics, ".atomics"},
                                       {proc.fast_fp, ".fastfp"}, {proc.fp_flags, ".fpflags"}}) {
            if (on) name += word;
        }
        if (host_page) name += ".page" + std::to_string(host_page);
        // A program run here ends before ten quiet seconds: what an app's quiet moment merges is merged when it ends.
        open_kept_blocks(proc, keep_blocks, name, check, true);
    }
    EntryState entry;
    std::string error;
    if (!load_program(proc, entry, error)) {
        log("arm32: %s", error.c_str());
        return 1;
    }
    Thread& main_thread = *Thread::start(proc, static_cast<int>(gettid()));  // the first one: there is room
    // The guest's C library takes its main thread's id for the process id (set_tid_address's answer), which here is the
    // host's process id too; calls that name this process (kill, tgkill) know it by this.
    proc.guest_pid.store(main_thread.tid);
    main_thread.regs()[13] = entry.sp;
    main_thread.regs()[15] = entry.pc;
    // User mode, ARM or Thumb state as the entry address says.
    main_thread.jit().SetCpsr(0x10 | (entry.thumb ? 0x20 : 0));
    main_thread.publish();
    main_thread.run();
    // The main thread called exit() on its own; the process ends when the guest ends it.
    while (!proc.exiting.load()) pause();
    return proc.exit_code;
}
