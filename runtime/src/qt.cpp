// Qt draws its widgets after Android's: at an app's first start its Java class ExtractStyle saves the pictures and
// measures of the system's look. A picture that stretches (a nine-patch) carries a table of where, and the class hands
// the address of Android's own copy of it to native code, which returns it as numbers. Here that address is one of the
// 64-bit process, and the 32-bit code would read and write at what is left of it: so this does it instead.
#include "qt.h"

#include <jni.h>

#include <cstdint>
#include <cstring>
#include <vector>

namespace arm32 {

namespace {

// int[] ExtractStyle.extractNativeChunkInfo20(long): the counts of the table's columns, rows and colours, then each.
// The table is Android's Res_png_9patch, as it is in memory since Android 4.4: a head of 32 bytes, whose second to
// fourth bytes are the counts, and the three lists of 32-bit numbers after it.
jintArray JNICALL nine_patch(JNIEnv* e, jobject, jlong address) {
    constexpr std::size_t kHead = 32;
    // The address may carry a tag in its top byte (Android 11 and later on arm64), which reading through it passes over.
    const auto* table = reinterpret_cast<const std::uint8_t*>(static_cast<std::uintptr_t>(address));
    if (!table) return nullptr;
    const std::size_t counts = std::size_t{table[1]} + table[2] + table[3];
    std::vector<jint> out(3 + counts);
    for (int i = 0; i < 3; ++i) out[static_cast<std::size_t>(i)] = table[1 + i];
    std::memcpy(out.data() + 3, table + kHead, counts * sizeof(jint));
    // Null with an exception pending when there is no memory: the caller sees it.
    jintArray result = e->NewIntArray(static_cast<jsize>(out.size()));
    if (result) e->SetIntArrayRegion(result, 0, static_cast<jsize>(out.size()), out.data());
    return result;
}

}  // namespace

void* qt_host_native(const std::string& name, const std::string& sig) {
    // The same in Qt 5 and Qt 6, whose packages differ; no other library has a method of this name.
    if (name == "extractNativeChunkInfo20" && sig == "(J)[I") return reinterpret_cast<void*>(nine_patch);
    return nullptr;
}

}  // namespace arm32
