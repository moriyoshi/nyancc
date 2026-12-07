/* Hosted half of the thread-exit guard (docs/DESIGN-unwind.md, 2.3).  The
   first time a thread pushes an unwind record, library/unwind.c calls
   __nyancc_thread_guard with its checker and its thread block; a pthread key destructor then runs
   the checker when the thread ends (return, pthread_exit, cancellation).
   Freestanding programs have no pthreads and get a no-op stub. */
#include <stdatomic.h>

int pthread_key_create(unsigned int *, void (*)(void *));
int pthread_setspecific(unsigned int, const void *);

static atomic_int key_state; /* 0 none, 1 creating, 2 ready */
static unsigned int guard_key;
static void (*guard_function)(void *);

static void __nyancc_thread_destructor(void *value) {
    guard_function(value);
}

void __nyancc_thread_guard(void (*check)(void *), void *thread) {
    int state = atomic_load_explicit(&key_state, memory_order_acquire);
    if (state != 2) {
        int expected = 0;
        if (atomic_compare_exchange_strong(&key_state, &expected, 1)) {
            guard_function = check;
            if (pthread_key_create(&guard_key, __nyancc_thread_destructor) != 0)
                guard_key = ~0u;
            atomic_store_explicit(&key_state, 2, memory_order_release);
        } else {
            while (atomic_load_explicit(&key_state, memory_order_acquire) != 2)
                ;
        }
    }
    if (guard_key != ~0u)
        pthread_setspecific(guard_key, thread);
}
