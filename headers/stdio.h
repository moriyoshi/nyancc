/* N3220 stream I/O for GNU libc on Linux LP64. */
#ifndef __NYANCC_STDIO_H
#define __NYANCC_STDIO_H

#define __STDC_VERSION_STDIO_H__ 202311L
#include <__nyancc_features.h>

typedef __NYANCC_SIZE_TYPE__ size_t;
/* GNU libc's struct _IO_FILE and struct _G_fpos_t, member for member (LP64):
   a program that includes glibc's <stdio.h> instead of this one is linked
   with units that include this one, and the two declarations of FILE must be
   compatible types. The guards are glibc's. */
struct _IO_marker;
struct _IO_codecvt;
struct _IO_wide_data;
typedef void _IO_lock_t;
struct _IO_FILE {
    int _flags;
    char *_IO_read_ptr;
    char *_IO_read_end;
    char *_IO_read_base;
    char *_IO_write_base;
    char *_IO_write_ptr;
    char *_IO_write_end;
    char *_IO_buf_base;
    char *_IO_buf_end;
    char *_IO_save_base;
    char *_IO_backup_base;
    char *_IO_save_end;
    struct _IO_marker *_markers;
    struct _IO_FILE *_chain;
    int _fileno;
    int _flags2;
    long _old_offset;
    unsigned short _cur_column;
    signed char _vtable_offset;
    char _shortbuf[1];
    _IO_lock_t *_lock;
#if defined(__ILP32__)
    long long _offset; /* __off64_t: 8 bytes at a 4-byte alignment */
#else
    long _offset;
#endif
    struct _IO_codecvt *_codecvt;
    struct _IO_wide_data *_wide_data;
    struct _IO_FILE *_freeres_list;
    void *_freeres_buf;
    __NYANCC_SIZE_TYPE__ __pad5;
    int _mode;
    char _unused2[15 * sizeof(int) - 4 * sizeof(void *) - sizeof(__NYANCC_SIZE_TYPE__)];
};
typedef struct _IO_FILE FILE;
#define __struct_FILE_defined 1
#define __FILE_defined 1
typedef struct _G_fpos_t {
    long __pos;
    struct {
        int __count;
        union { unsigned int __wch; char __wchb[4]; } __value;
    } __state;
} fpos_t;
typedef struct _G_fpos_t __fpos_t;
#define _____fpos_t_defined 1

#define NULL ((void *)0)
#define _IOFBF 0
#define _IOLBF 1
#define _IONBF 2
#define BUFSIZ 8192
#define EOF (-1)
#define FOPEN_MAX 16
#define FILENAME_MAX 4096
#define _PRINTF_NAN_LEN_MAX 4
#define L_tmpnam 20
#define TMP_MAX 238328
#define SEEK_SET 0
#define SEEK_CUR 1
#define SEEK_END 2

extern FILE *stdin;
extern FILE *stdout;
extern FILE *stderr;
#define stdin stdin
#define stdout stdout
#define stderr stderr

int remove(const char *);
int rename(const char *, const char *);
FILE *tmpfile(void);
char *tmpnam(char *);
int fclose(FILE *);
int fflush(FILE *);
FILE *fopen(const char * restrict, const char * restrict);
FILE *freopen(const char * restrict, const char * restrict, FILE * restrict);
void setbuf(FILE * restrict, char * restrict);
int setvbuf(FILE * restrict, char * restrict, int, size_t);
int fprintf(FILE * restrict, const char * restrict, ...);
int fscanf(FILE * restrict, const char * restrict, ...);
int printf(const char * restrict, ...);
int scanf(const char * restrict, ...);
int snprintf(char * restrict, size_t, const char * restrict, ...);
int sprintf(char * restrict, const char * restrict, ...);
int sscanf(const char * restrict, const char * restrict, ...);
#if defined(__NYANCC_LONG_DOUBLE_X87__) || defined(__NYANCC_LONG_DOUBLE_BINARY128__)
int vfprintf(FILE * restrict, const char * restrict, __nyancc_va_list);
int vfscanf(FILE * restrict, const char * restrict, __nyancc_va_list);
int vprintf(const char * restrict, __nyancc_va_list);
int vscanf(const char * restrict, __nyancc_va_list);
int vsnprintf(char * restrict, size_t, const char * restrict, __nyancc_va_list);
int vsprintf(char * restrict, const char * restrict, __nyancc_va_list);
int vsscanf(const char * restrict, const char * restrict, __nyancc_va_list);
#endif
int fgetc(FILE *);
char *fgets(char * restrict, int, FILE * restrict);
int fputc(int, FILE *);
int fputs(const char * restrict, FILE * restrict);
int getc(FILE *);
int getchar(void);
int putc(int, FILE *);
int putchar(int);
int puts(const char *);
int ungetc(int, FILE *);
size_t fread(void * restrict, size_t, size_t, FILE * restrict);
size_t fwrite(const void * restrict, size_t, size_t, FILE * restrict);
int fgetpos(FILE * restrict, fpos_t * restrict);
int fseek(FILE *, long, int);
int fsetpos(FILE *, const fpos_t *);
long ftell(FILE *);
void rewind(FILE *);
void clearerr(FILE *);
int feof(FILE *);
int ferror(FILE *);
void perror(const char *);

#ifdef __NYANCC_POSIX_1B
/* The types carry glibc's guards, so its <sys/types.h> does not repeat them. */
typedef long off_t;
typedef long ssize_t;
#define __off_t_defined 1
#define __ssize_t_defined 1
int fileno(FILE *);
FILE *fdopen(int, const char *);
FILE *popen(const char *, const char *);
int pclose(FILE *);
int fseeko(FILE *, off_t, int);
off_t ftello(FILE *);
void flockfile(FILE *);
int ftrylockfile(FILE *);
void funlockfile(FILE *);
int getc_unlocked(FILE *);
int getchar_unlocked(void);
int putc_unlocked(int, FILE *);
int putchar_unlocked(int);
char *ctermid(char *);
#endif
#ifdef __NYANCC_POSIX
FILE *fmemopen(void *, size_t, const char *);
FILE *open_memstream(char **, size_t *);
ssize_t getline(char ** restrict, size_t * restrict, FILE * restrict);
ssize_t getdelim(char ** restrict, size_t * restrict, int, FILE * restrict);
int dprintf(int, const char * restrict, ...);
#endif
#ifdef __NYANCC_MISC
char *tempnam(const char *, const char *);
#endif

#endif
