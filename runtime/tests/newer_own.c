// A library with a function of its own that newer C libraries have too, for the test of those (newer.c): its own calls
// must reach its own function, as they do on any phone.
char* strchrnul(const char* s, int c) {
    (void)s, (void)c;
    return (char*)"own";
}
// Through the table of imports, as every call to a function the library exports.
char* own_strchrnul(void) { return strchrnul("a", 'a'); }
