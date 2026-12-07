/* Goroutines and channels for programs run by nyancc's JIT (docs/GOROUTINES.md).

       #include <nyancc/go.h>

       [[nyancc::go_abi]] void worker(go_chan in, go_chan out) {
           long *v = __nyancc_alloca(sizeof *v);   // C memory, see below
           while (go_chan_recv(in, v))       // false: closed and drained
               if (!go_chan_send(out, v))    // false: the program is closing
                   return;
       }

       [[nyancc::go_abi]] long run(void) {
           go_chan a = go_chan_make(sizeof(long), 0), b = go_chan_make(sizeof(long), 4);
           GO(worker, a, b);                 // starts a goroutine
           ...
       }

   Everything here is a call into Go's runtime, so it can be called only from
   [[nyancc::go_abi]] functions (a C function that calls it is a compile
   error naming the call); a goroutine runs a go_abi function with external
   linkage.  The header exists only in JIT programs (CompileProgram,
   nyancc run): -o, -emit-object, -emit-syso and -emit-go-asm refuse a unit
   that includes it.

   A channel is a 64-bit handle (a word on 32-bit hosts) made of an index and
   a generation; a stale or invalid handle ends the program with a message.
   Elements are fixed-size byte blocks copied by value; no Go pointer can be
   an element.  The element pointer of send, recv, try_send and try_recv must
   point to C memory (a static object, malloc, __nyancc_alloca), never to an
   automatic object: the goroutine stack can move while the call blocks, and
   the compiler refuses the address of a local object.  Sending on a closed channel is fatal: the program ends with
   Go's "send on closed channel" panic.  A blocking call returns false when
   the program is closing (Program.Close): the C code must check the result
   and return so that Close can finish; go_shutdown() tells that case from a
   closed channel. */
#ifndef __NYANCC_GO_H
#define __NYANCC_GO_H

#include <stdbool.h>
#include <stddef.h>

/* A channel handle.  0 is never a channel. */
typedef unsigned long go_chan;

/* Identifies the program that includes this header; the runtime fills it. */
extern unsigned long __nyancc_go_program;

extern "Go" go_chan __nyancc_go_chan_make(unsigned long program, size_t elem_size, size_t cap);
extern "Go" void __nyancc_go_spawn(unsigned long program, const char *name, unsigned long nargs,
                                   unsigned long a0, unsigned long a1, unsigned long a2, unsigned long a3);
extern "Go" bool __nyancc_go_shutdown(unsigned long program);

/* A channel of cap elements of elem_size bytes (0 to 65535); cap 0 is unbuffered. */
#define go_chan_make(elem_size, cap) __nyancc_go_chan_make(__nyancc_go_program, (elem_size), (cap))

/* Blocks until the element at elem is sent.  false: the program is closing.
   Fatal if the channel is closed. */
extern "Go" bool go_chan_send(go_chan ch, const void *elem);

/* Blocks until an element arrives and stores it at elem.  false: the channel is
   closed and drained, or the program is closing (go_shutdown() tells which). */
extern "Go" bool go_chan_recv(go_chan ch, void *elem);

/* Never blocks.  true: sent.  false: the buffer is full or no receiver waits.
   Fatal if the channel is closed. */
extern "Go" bool go_chan_try_send(go_chan ch, const void *elem);

/* Never blocks.  1: an element was stored at elem.  0: none is ready.
   -1: the channel is closed and drained. */
extern "Go" int go_chan_try_recv(go_chan ch, void *elem);

/* Closes the channel.  Fatal if it is already closed. */
extern "Go" void go_chan_close(go_chan ch);

/* The number of buffered elements, and the capacity. */
extern "Go" size_t go_chan_len(go_chan ch);
extern "Go" size_t go_chan_cap(go_chan ch);

/* Forgets the channel; its handle is invalid from now on.  Channels that are
   never freed live until Program.Close.  Blocked goroutines stay blocked. */
extern "Go" void go_chan_free(go_chan ch);

/* ---- select ---------------------------------------------------------------

   A case names a channel, the element to send or the place to receive into,
   and what to do.  Build the array in C memory (a static array or an
   __nyancc_alloca block: the address of an automatic array is refused):

       go_case *cs = __nyancc_alloca(2 * sizeof *cs);
       cs[0] = GO_RECV_CASE(jobs, &job);          // job: C memory
       cs[1] = GO_SEND_CASE(results, &result);
       switch (go_select(cs, 2, false)) {
       case 0: if (cs[0].ok) ...                  // false: jobs is closed and drained
       case 1: ...
       case GO_SELECT_CLOSING: return;
       }

   go_select blocks until one case is ready and performs it.  When several are
   ready, the choice is uniformly random among them, as with Go's select (it
   is reflect.Select).  A case with channel 0 is never ready.  With
   has_default true, go_select does not block: it returns GO_SELECT_DEFAULT
   if no case is ready.  It returns GO_SELECT_CLOSING when the program is
   closing (Program.Close) and no case is ready (it may also choose it when a
   case is ready too).  Sending on a closed channel is fatal, as with Go.
   Receive cases set their ok field: 1 when an element was stored at elem, 0
   when the channel is closed and drained (elem untouched); the ok field of
   every other case is 0, except a chosen send, which is 1. */
#define GO_CASE_SEND 1
#define GO_CASE_RECV 2
typedef struct go_case {
    go_chan chan;
    void *elem;
    int kind;
    int ok;
} go_case;
#define GO_SEND_CASE(ch, ptr) ((go_case){(ch), (void *)(ptr), GO_CASE_SEND, 0})
#define GO_RECV_CASE(ch, ptr) ((go_case){(ch), (void *)(ptr), GO_CASE_RECV, 0})
#define GO_SELECT_DEFAULT (-1)
#define GO_SELECT_CLOSING (-2)

extern "Go" int __nyancc_go_select(unsigned long program, go_case *cases, size_t n, bool has_default);
#define go_select(cases, n, has_default) __nyancc_go_select(__nyancc_go_program, (cases), (n), (has_default))

/* ---- time ------------------------------------------------------------------ */

/* Nanoseconds on a monotonic clock whose zero is the start of the process.  The
   elements of go_after and go_tick channels are values of it. */
extern "Go" long long go_now_ns(void);

/* Lets other goroutines run (runtime.Gosched). */
extern "Go" void go_yield(void);

extern "Go" bool __nyancc_go_sleep_ns(unsigned long program, long long ns);
/* Sleeps at least ns nanoseconds.  false: the program is closing (the sleep is
   cut short).  ns <= 0 returns at once. */
#define go_sleep_ns(ns) __nyancc_go_sleep_ns(__nyancc_go_program, (ns))

extern "Go" go_chan __nyancc_go_after(unsigned long program, long long ns);
extern "Go" go_chan __nyancc_go_tick(unsigned long program, long long ns);
/* A channel of 8-byte elements (long long: go_now_ns at the time) that receives
   one element ns nanoseconds from now (go_after), or one every ns nanoseconds
   (go_tick: a tick is dropped if the previous one is still unread; ns must be
   positive).  Use it as a case of go_select (timeout) or receive from it.
   Free it with go_chan_free, which also stops the timer; go_timer_stop stops
   it and keeps the channel.  Nothing else is left running: timers that are
   never stopped or freed end at Program.Close. */
#define go_after(ns) __nyancc_go_after(__nyancc_go_program, (ns))
#define go_tick(ns) __nyancc_go_tick(__nyancc_go_program, (ns))

/* true if the timer was still pending (go_after: not yet fired; go_tick: not
   stopped).  An element already sent stays in the channel. */
extern "Go" bool go_timer_stop(go_chan timer);

/* ---- wait group, mutex, once ------------------------------------------------

   Handles of the same table as channels (a stale or wrong-kind handle ends
   the program with a message); each has a make macro and a free function
   (blocked goroutines stay blocked; what a program never frees lives until
   Program.Close). */
typedef unsigned long go_wg;
typedef unsigned long go_mutex;
typedef unsigned long go_once;

extern "Go" go_wg __nyancc_go_wg_make(unsigned long program);
extern "Go" go_mutex __nyancc_go_mutex_make(unsigned long program);
extern "Go" go_once __nyancc_go_once_make(unsigned long program);
#define go_wg_make() __nyancc_go_wg_make(__nyancc_go_program)
#define go_mutex_make() __nyancc_go_mutex_make(__nyancc_go_program)
#define go_once_make() __nyancc_go_once_make(__nyancc_go_program)

/* Wait group (sync.WaitGroup).  A counter that would become negative is fatal. */
extern "Go" void go_wg_add(go_wg wg, long delta);
extern "Go" void go_wg_done(go_wg wg);
/* Blocks until the counter is zero.  false: the program is closing. */
extern "Go" bool go_wg_wait(go_wg wg);
extern "Go" void go_wg_free(go_wg wg);

/* Mutex (not recursive; any goroutine may unlock).  go_mutex_lock blocks until
   the lock is held and returns true, or returns false if the program is
   closing before it could be taken (a free mutex is taken even then); do not
   unlock after false.  Unlocking an unlocked mutex is fatal. */
extern "Go" bool go_mutex_lock(go_mutex m);
extern "Go" bool go_mutex_trylock(go_mutex m);
extern "Go" void go_mutex_unlock(go_mutex m);
extern "Go" void go_mutex_free(go_mutex m);

/* Once.  go_once_begin returns 1 to exactly one caller, which runs the
   initializer and then calls go_once_end; every other caller blocks until
   go_once_end and returns 0 (also when the initializer finished long ago).
   -1: the program is closing while it waited.  A callback would need a
   second Go entry on a goroutine that already holds the program's read lock,
   so the pair is used instead:

       if (go_once_begin(o) == 1) { init(); go_once_end(o); }

   An initializer that never reaches go_once_end blocks the others until
   Program.Close. */
extern "Go" int go_once_begin(go_once o);
extern "Go" void go_once_end(go_once o);
extern "Go" void go_once_free(go_once o);

/* true once Program.Close has started. */
#define go_shutdown() __nyancc_go_shutdown(__nyancc_go_program)

/* GO(f, a, b) starts a goroutine that runs f(a, b): f is a go_abi function
   with external linkage and at most four parameters, each an integer or a
   pointer (not a floating-point value), and the number of arguments must be
   its parameter count.  The result of f is ignored. */
#define __NYANCC_GO_CAT2(a, b) a##b
#define __NYANCC_GO_CAT(a, b) __NYANCC_GO_CAT2(a, b)
#define __NYANCC_GO_WORD(x) ((unsigned long)(x))
#define __NYANCC_GO_PICK(_1, _2, _3, _4, n, ...) n
#define __NYANCC_GO_COUNT(...) __NYANCC_GO_PICK(__VA_ARGS__ __VA_OPT__(,) 4, 3, 2, 1, 0)
#define __NYANCC_GO_ARGS0() 0, 0, 0, 0
#define __NYANCC_GO_ARGS1(a) __NYANCC_GO_WORD(a), 0, 0, 0
#define __NYANCC_GO_ARGS2(a, b) __NYANCC_GO_WORD(a), __NYANCC_GO_WORD(b), 0, 0
#define __NYANCC_GO_ARGS3(a, b, c) __NYANCC_GO_WORD(a), __NYANCC_GO_WORD(b), __NYANCC_GO_WORD(c), 0
#define __NYANCC_GO_ARGS4(a, b, c, d) __NYANCC_GO_WORD(a), __NYANCC_GO_WORD(b), __NYANCC_GO_WORD(c), __NYANCC_GO_WORD(d)
#define GO(f, ...) \
    __nyancc_go_spawn(__nyancc_go_program, #f, __NYANCC_GO_COUNT(__VA_ARGS__), \
                      __NYANCC_GO_CAT(__NYANCC_GO_ARGS, __NYANCC_GO_COUNT(__VA_ARGS__))(__VA_ARGS__))

#endif
