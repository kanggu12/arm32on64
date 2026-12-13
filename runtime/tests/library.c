// One of the small libraries that libraries.c loads: TEXT pages of constants and DATA pages of data that can be written, so
// that the sizes, and with them the addresses the linker gives the next ones, take many turns.
const char text_pages[TEXT * 4096] = {1};
char data_pages[DATA * 4096] = {2};
// Which of them it is.
int id(void) { return ID; }
