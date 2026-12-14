// What the functions with nothing behind them have in common (tools/gen_absent.py, and the .c files here).
#include <stdatomic.h>

// Called by each such function before it answers, with its name and a word that is 0 until the log was told of the part
// of Android it belongs to: the cameras, or the codecs.
__attribute__((visibility("hidden"))) void arm32_absent_used(const char* name, atomic_int* told);
