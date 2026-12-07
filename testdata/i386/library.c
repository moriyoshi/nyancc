#include "prelude.h"
/* Declared by hand: the gcc build has no libc headers, and nyancc links its
   bundled implementations for the undefined references. */
void *memcpy(void *, const void *, size_t);
void *memmove(void *, const void *, size_t);
void *memset(void *, int, size_t);
int memcmp(const void *, const void *, size_t);
size_t strlen(const char *);
char *strcpy(char *, const char *);
char *strncpy(char *, const char *, size_t);
char *strcat(char *, const char *);
int strcmp(const char *, const char *);
int strncmp(const char *, const char *, size_t);
char *strchr(const char *, int);
char *strstr(const char *, const char *);

static char a[64], b[64];

int run(void) {
    strcpy(a, "hello, world");
    put((unsigned)strlen(a));
    memcpy(b, a, 13);
    put((unsigned)strcmp(a, b));
    memset(b + 5, 'x', 4);
    put((unsigned)(strcmp(a, b) > 0));
    put((unsigned)(memcmp(a, b, 5)));
    put((unsigned)(strchr(a, 'w') - a));
    put((unsigned)(strstr(a, "wor") - a));
    memmove(a + 2, a, 10);
    put((unsigned)a[2]); put((unsigned)a[11]);
    strncpy(b, "abc", 8);
    put((unsigned)strlen(b));
    strcat(b, "def");
    put((unsigned)strlen(b));
    put((unsigned)strncmp(b, "abcdeg", 5));
    return 0;
}
