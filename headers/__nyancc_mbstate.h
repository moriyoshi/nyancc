/* glibc multibyte conversion state for Linux LP64. */
#ifndef __NYANCC_MBSTATE_H
#define __NYANCC_MBSTATE_H

typedef struct {
    int __count;
    union {
        unsigned int __wch;
        char __wchb[4];
    } __value;
} mbstate_t;

#endif
