/* glibc's public registration stubs live in libc_nonshared.a. Bao
   resolves the exported registration routines and supplies the DSO identity. */
typedef void (*exit_callback)(void);
typedef void (*glibc_exit_callback)(void *);
extern char __dso_handle;
int __cxa_atexit(glibc_exit_callback, void *, void *);
int __cxa_at_quick_exit(glibc_exit_callback, void *);

/* The supported Linux calling conventions let the callback ignore the
   context argument that glibc passes to it. */
int atexit(exit_callback callback) {
    return __cxa_atexit((glibc_exit_callback)callback, 0, &__dso_handle);
}

int at_quick_exit(exit_callback callback) {
    return __cxa_at_quick_exit((glibc_exit_callback)callback, &__dso_handle);
}
