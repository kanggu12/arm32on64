// Takes functions out of a 32-bit library that the guest's linker has loaded, so that neither the linker, when it binds
// an app's library, nor dlsym finds them there any more: those of the guest's libmediandk.so that the phone's own library
// lacks (media_bridge.cpp). And finds a symbol of such a library, and one of the linker's own for libdl. Apart from the
// rest of the runtime, so that the host tests can build it.
#pragma once

#include <cstddef>
#include <cstdint>
#include <functional>
#include <set>
#include <string>

namespace arm32 {

// Whether `length` bytes from `offset` on, counted from the library's first byte, can be read and written.
using ImageReadable = std::function<bool(std::uint64_t offset, std::uint64_t length)>;

// The library's bytes as the linker laid them out start at `image`, its first loaded segment there; `readable` says which
// of them may be touched, as some between its segments are not memory at all. Each symbol whose name is in `names`, and
// which the library defines, becomes one that it does not define: the linker of every Android version skips such an
// entry. The number of symbols so taken out, or -1, with none of them changed, when the bytes are no 32-bit ARM library
// that a linker loaded or some part of its tables cannot be read.
int hide_symbols(std::uint8_t* image, const ImageReadable& readable, const std::set<std::string>& names);

// The place in such a library of the symbol `name` that it defines (its address less that of the library's first loaded
// byte), or -1 when it has none or its tables cannot be read.
std::int64_t symbol_place(const std::uint8_t* image, const ImageReadable& readable, const std::string& name);

// The place, in `size` bytes at `image`, of the entry of the symbol table that the Android 6 linker keeps for a function
// of libdl.so, which it offers by itself: global, of no type and no size, defined, with the value `value` (the function's
// address). -1 when there is none.
std::int64_t linker_symbol_entry(const std::uint8_t* image, std::size_t size, std::uint32_t value);

}  // namespace arm32
