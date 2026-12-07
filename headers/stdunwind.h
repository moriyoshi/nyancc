/* nyancc's structured unwinding: tags, raise, try and catch.
   See docs/DESIGN-unwind.md.  try, catch, raise and reraise are macros built
   from the clean-up attribute, [[nyancc::scope]] and two compiler built-ins;
   nothing here is a keyword.

       unwind_tag(int) io_error;
       unwind_tag(struct parse) parse_error;
       unwind_tag(void) cancelled;

       try {
           load("x");                       // may raise(&io_error, errno)
       } catch (&io_error, int err) {
           ...
       } catch (&cancelled, unwind_none) {  // a tag without payload
           ...
       } catch (...) {
           reraise;
       }

   A tag is an object whose address names a failure class and whose type fixes
   the payload type (at most 256 bytes).  Include <signal.h> before this
   header if you use the C library's raise(int): the macro below replaces the
   name, and (raise)(SIGINT) still reaches the function.

   A catch clause names the payload type with a declaration, which must
   convert from the tag's type.  A try statement has at most 8 catch clauses.
   break and continue in a try body or in a handler refer to the loop around
   the whole statement.  The handler of a clause runs after the clean-ups
   between the raise and the try; a raise inside a handler is not caught by
   its own try; a handler that ends normally continues after the statement.

   Including this header also makes qsort, bsearch and call_once of this
   translation unit the bundled, unwind-safe versions: a comparator or a
   once-function that raises passes through them and the handler of the
   caller runs (docs/DESIGN-unwind.md, 3.1). */
#ifndef __NYANCC_STDUNWIND_H
#define __NYANCC_STDUNWIND_H

#include <signal.h>

#define NYANCC_UNWIND_PAYLOAD_MAX 256

#define NYANCC_TRY_IDLE 0
#define NYANCC_TRY_ACTIVE 1
#define NYANCC_TRY_HANDLING 2

/* The record of a function with clean-up scopes (in its own frame).  The
   layout is known to the compiler; do not change it without changing
   lowering.go (unwindRecord* constants). */
struct __nyancc_rec {
    unsigned long prev;
    unsigned long self;
    unsigned long check;
    unsigned long kind;
    unsigned long headp;
    const char *name;
    unsigned long resume[3];
    long state;
    long stop;
    unsigned long uw_rec;
    unsigned long uw_try;
    long uw_slot;
    unsigned long trys;
    unsigned long padding;
};

/* The frame object of a try statement. */
struct __nyancc_try {
    unsigned long prev;
    unsigned long rec;
    unsigned long self;
    unsigned long check;
    unsigned long resume[3];
    long stop;
    long mode;
    long slot;
    long pass;
    long ntags;
    long match;
    long cursor;
    long handled;
    long once;
    unsigned long payload;
    unsigned long tags[8];
};

struct __nyancc_none { char __c; };

/* Built-in: link the frame into its function's record, then checkpoint.
   Returns 0, and again non-zero when a raise unwinds into the frame. */
int __nyancc_try_enter(struct __nyancc_try *);

void __nyancc_try_leave(void *);
[[noreturn]] void __nyancc_try_nomatch(void *);
[[noreturn]] long __nyancc_try_too_many(void);
[[noreturn]] long __nyancc_try_bad_catch(void);
[[noreturn]] void __nyancc_raise(const void *, const char *, const void *, unsigned long);
[[noreturn]] void __nyancc_reraise(void *);
void *__nyancc_unwind_head(void);

/* The status form of a raise, for Go-ABI functions (library/unwind.c). */
void __nyancc_go_raise(void *, const void *, const char *, const void *, unsigned long);
void __nyancc_go_reraise(void *);
void __nyancc_go_ctx_done(void *);
[[noreturn]] void __nyancc_go_try_overflow(void);
[[noreturn]] void __nyancc_go_try_nomatch(void);

/* Declared only to tell the compiler that this unit wants the unwind-safe
   qsort, bsearch and call_once (library/unwind_safe.c): their declarations
   in <stdlib.h> and <threads.h> are renamed after the whole unit is read,
   so the order of the includes does not matter.  Never call it. */
void __nyancc_unwind_safe_library(void);

/* Helpers the compiler calls on behalf of every function that registers. */
unsigned long __nyancc_unwind_push(void *, const char *, unsigned long);
unsigned long __nyancc_unwind_enter(void *, const char *, unsigned long, unsigned long);
unsigned long __nyancc_unwind_caller_kind(unsigned long);
void __nyancc_unwind_pop(void *);
[[noreturn]] void __nyancc_unwind_next(void *);
unsigned long __nyancc_try_link(void *, void *);

#define unwind_none struct __nyancc_none __nyancc_unused
#define __NYANCC_TAG_BODY(T) \
    { char __tag; typeof(_Generic((T *)0, void *: (struct __nyancc_none *)0, default: (T *)0)) __type; }
#define unwind_tag(T) struct __NYANCC_TAG_BODY(T)
/* A tag shared between translation units: declare it in a header and define
   it in exactly one source file.
       unwind_tag_declare(io_error, int);   // header
       unwind_tag_define(io_error);         // one .c file, after the header */
#define unwind_tag_declare(name, T) extern struct __nyancc_tag_##name __NYANCC_TAG_BODY(T) name
#define unwind_tag_define(name) struct __nyancc_tag_##name name

#define __NYANCC_PAYLOAD_TYPE(tag) typeof(*(tag)->__type)

#define raise(tag, ...) \
    do { \
        __NYANCC_PAYLOAD_TYPE(tag) __nyancc_v = {0}; \
        static_assert(sizeof __nyancc_v <= NYANCC_UNWIND_PAYLOAD_MAX, "raise: the payload is larger than 256 bytes"); \
        __VA_OPT__(__nyancc_v = __VA_ARGS__;) \
        __nyancc_raise((tag), #tag, &__nyancc_v, sizeof __nyancc_v); \
    } while (0)

#define try \
    [[nyancc::scope]] for (struct __nyancc_try __nyancc_try_frame [[nyancc::cleanup(__nyancc_try_leave)]] = {0}; \
                        __nyancc_try_frame.pass < 2; \
                        __nyancc_try_frame.pass += 1 + (__nyancc_try_frame.mode == NYANCC_TRY_HANDLING && !__nyancc_try_frame.handled ? (__nyancc_try_nomatch(&__nyancc_try_frame), 0) : 0)) \
        if (__nyancc_try_frame.pass == 1 && !__nyancc_try_enter(&__nyancc_try_frame))

/* While the statement is entered the first time (pass 0, mode idle) every
   clause registers its tag; when a handler is entered the clauses are tested
   in order and the one phase one chose runs. */
#define __NYANCC_CLAUSE(tagvalue) \
    ((__nyancc_try_frame.mode == NYANCC_TRY_IDLE) \
         ? (__nyancc_try_frame.tags[__nyancc_try_frame.ntags < 8 ? __nyancc_try_frame.ntags++ : __nyancc_try_too_many()] = (unsigned long)(tagvalue), 0) \
         : (__nyancc_try_frame.cursor++ == __nyancc_try_frame.match && (__nyancc_try_frame.handled = 1)))
#define __NYANCC_CATCH_PICK(_1, _2, name, ...) name
/* catch (x) with one argument is only meant for catch (...): a tag alone is
   refused (by length at translation time, and by its spelling when the
   clause runs). */
#define __NYANCC_ELLIPSIS(x) \
    _Generic(&#x, char (*)[4]: (#x[0] == '.' && #x[1] == '.' && #x[2] == '.' ? 0L : __nyancc_try_bad_catch()))
#define __NYANCC_CATCH_ALL(ignored) \
    else if (__NYANCC_CLAUSE(~0UL)) \
        [[nyancc::scope]] for (long __nyancc_all = __NYANCC_ELLIPSIS(ignored); __nyancc_try_frame.once == 0; __nyancc_try_frame.once = 1)
#define __NYANCC_CATCH_TAG(tag, declaration) \
    else if (__NYANCC_CLAUSE(tag)) \
        [[nyancc::scope]] for (declaration = *(__NYANCC_PAYLOAD_TYPE(tag) *)__nyancc_try_frame.payload; __nyancc_try_frame.once == 0; __nyancc_try_frame.once = 1)
#define catch(...) __NYANCC_CATCH_PICK(__VA_ARGS__, __NYANCC_CATCH_TAG, __NYANCC_CATCH_ALL)(__VA_ARGS__)

#define reraise __nyancc_reraise(&__nyancc_try_frame)

#endif
