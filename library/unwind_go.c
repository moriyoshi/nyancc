/* The gate between a Go-ABI function and C-ABI code that may raise
   (docs/STUDY-go-abi.md, step 8).  A go_abi function that can catch an
   exception calls every nyancc C function that may raise through one of these
   stubs, handing it the function's context block.  The stub is an ordinary nyancc
   function that takes part in the unwind chain: its try statement catches
   whatever the callee (or the C frames below it) raises, after their clean-ups
   ran, copies the exception into the context and returns, and the go_abi
   function then reads the status and unwinds its own frames.  adapter is one of
   the outbound adapters that nyancc generates for calls (it loads the registers
   from the argument block and calls the real function); the stub passes its
   three words on. */
#include <stdunwind.h>

void __nyancc_go_adopt(void *, void *);

long __nyancc_xcall(void *adapter, void *ctx, long a, long b, long c) {
    long r = 0;
    try {
        r = ((long (*)(long, long, long))adapter)(a, b, c);
    } catch (...) {
        __nyancc_go_adopt(&__nyancc_try_frame, ctx);
    }
    return r;
}

double __nyancc_xcall_f(void *adapter, void *ctx, long a, long b, long c) {
    double r = 0;
    try {
        r = ((double (*)(long, long, long))adapter)(a, b, c);
    } catch (...) {
        __nyancc_go_adopt(&__nyancc_try_frame, ctx);
    }
    return r;
}
