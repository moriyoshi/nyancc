/* glibc's atexit and at_quick_exit live in libc_nonshared.a, which a Go
   assembly package cannot link, so register through the exported routines.
   A null DSO handle ties the callbacks to the process rather than a library. */
typedef void (*exit_callback)(void);
typedef void (*glibc_exit_callback)(void *);
int __cxa_atexit(glibc_exit_callback, void *, void *);
int __cxa_at_quick_exit(glibc_exit_callback, void *);

/* The supported Linux calling conventions let the callback ignore the
   context argument that glibc passes to it. */
int atexit(exit_callback callback) {
    return __cxa_atexit((glibc_exit_callback)callback, 0, 0);
}

int at_quick_exit(exit_callback callback) {
    return __cxa_at_quick_exit((glibc_exit_callback)callback, 0);
}
