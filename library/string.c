/* Freestanding C23 string handling. */
#include <string.h>

void *memcpy(void * restrict dest, const void * restrict src, size_t n) {
    unsigned char *d = dest;
    const unsigned char *s = src;
    size_t i;
    for (i = 0; i < n; ++i)
        d[i] = s[i];
    return dest;
}

void *memccpy(void * restrict dest, const void * restrict src, int c, size_t n) {
    unsigned char *d = dest;
    const unsigned char *s = src;
    unsigned char ch = (unsigned char)c;
    size_t i;
    for (i = 0; i < n; ++i) {
        d[i] = s[i];
        if (d[i] == ch)
            return d + i + 1;
    }
    return NULL;
}

void *memmove(void *dest, const void *src, size_t n) {
    unsigned char *d = dest;
    const unsigned char *s = src;
    size_t i;
    /* Equality comparisons avoid ordering pointers to unrelated objects. */
    for (i = 0; i < n; ++i) {
        if (d == s + i) {
            while (n != 0) {
                --n;
                d[n] = s[n];
            }
            return dest;
        }
    }
    for (i = 0; i < n; ++i)
        d[i] = s[i];
    return dest;
}

char *strcpy(char * restrict dest, const char * restrict src) {
    char *d = dest;
    while ((*d++ = *src++) != '\0')
        ;
    return dest;
}

char *strncpy(char * restrict dest, const char * restrict src, size_t n) {
    size_t i = 0;
    while (i < n && src[i] != '\0') {
        dest[i] = src[i];
        ++i;
    }
    while (i < n)
        dest[i++] = '\0';
    return dest;
}

char *strcat(char * restrict dest, const char * restrict src) {
    char *d = dest;
    while (*d != '\0')
        ++d;
    while ((*d++ = *src++) != '\0')
        ;
    return dest;
}

char *strncat(char * restrict dest, const char * restrict src, size_t n) {
    char *d = dest;
    size_t i = 0;
    while (*d != '\0')
        ++d;
    while (i < n && src[i] != '\0') {
        d[i] = src[i];
        ++i;
    }
    d[i] = '\0';
    return dest;
}

int memcmp(const void *lhs, const void *rhs, size_t n) {
    const unsigned char *a = lhs;
    const unsigned char *b = rhs;
    size_t i;
    for (i = 0; i < n; ++i) {
        if (a[i] != b[i])
            return a[i] < b[i] ? -1 : 1;
    }
    return 0;
}

void *(memchr)(const void *s, int c, size_t n) {
    const unsigned char *p = s;
    unsigned char ch = (unsigned char)c;
    size_t i;
    for (i = 0; i < n; ++i) {
        if (p[i] == ch)
            return (void *)(p + i);
    }
    return NULL;
}

int strcmp(const char *lhs, const char *rhs) {
    const unsigned char *a = (const unsigned char *)lhs;
    const unsigned char *b = (const unsigned char *)rhs;
    while (*a == *b && *a != 0) {
        ++a;
        ++b;
    }
    return *a < *b ? -1 : *a > *b ? 1 : 0;
}

int strncmp(const char *lhs, const char *rhs, size_t n) {
    const unsigned char *a = (const unsigned char *)lhs;
    const unsigned char *b = (const unsigned char *)rhs;
    size_t i;
    for (i = 0; i < n; ++i) {
        if (a[i] != b[i])
            return a[i] < b[i] ? -1 : 1;
        if (a[i] == 0)
            break;
    }
    return 0;
}

char *(strchr)(const char *s, int c) {
    char ch = (char)c;
    for (;;) {
        if (*s == ch)
            return (char *)s;
        if (*s == '\0')
            return NULL;
        ++s;
    }
}

size_t strcspn(const char *s, const char *reject) {
    size_t i = 0;
    while (s[i] != '\0') {
        const char *p = reject;
        while (*p != '\0' && *p != s[i])
            ++p;
        if (*p != '\0')
            break;
        ++i;
    }
    return i;
}

char *(strpbrk)(const char *s, const char *accept) {
    while (*s != '\0') {
        const char *p = accept;
        while (*p != '\0') {
            if (*s == *p)
                return (char *)s;
            ++p;
        }
        ++s;
    }
    return NULL;
}

char *(strrchr)(const char *s, int c) {
    char ch = (char)c;
    const char *last = NULL;
    for (;;) {
        if (*s == ch)
            last = s;
        if (*s == '\0')
            return (char *)last;
        ++s;
    }
}

size_t strspn(const char *s, const char *accept) {
    size_t i = 0;
    while (s[i] != '\0') {
        const char *p = accept;
        while (*p != '\0' && *p != s[i])
            ++p;
        if (*p == '\0')
            break;
        ++i;
    }
    return i;
}

char *(strstr)(const char *haystack, const char *needle) {
    const char *h = haystack;
    if (*needle == '\0')
        return (char *)haystack;
    while (*h != '\0') {
        const char *a = h;
        const char *b = needle;
        while (*b != '\0' && *a == *b) {
            ++a;
            ++b;
        }
        if (*b == '\0')
            return (char *)h;
        ++h;
    }
    return NULL;
}

void *memset(void *s, int c, size_t n) {
    unsigned char *p = s;
    while (n != 0) {
        *p++ = (unsigned char)c;
        --n;
    }
    return s;
}

size_t strlen(const char *s) {
    const char *p = s;
    while (*p != '\0')
        ++p;
    return (size_t)(p - s);
}
