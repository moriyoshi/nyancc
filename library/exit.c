/* Program-owned termination callbacks.  Indices are never reused, avoiding
   ABA when a registration interrupts or races with termination. */
#include <stdatomic.h>

#define EXIT_CALLBACK_LIMIT 256
#define EXIT_CLOSED (-1)

typedef void (*exit_callback)(void);
struct exit_node {
    exit_callback callback;
    int next;
};
struct exit_callbacks {
    atomic_int allocated;
    atomic_int head;
    struct exit_node nodes[EXIT_CALLBACK_LIMIT];
};
static struct exit_callbacks normal_callbacks;
static struct exit_callbacks quick_callbacks;

_Noreturn void __nyancc_host_exit(int);
_Noreturn void _Exit(int);

static int register_callback(struct exit_callbacks *list, exit_callback callback) {
    int index = atomic_load(&list->allocated);
    for (;;) {
        if (index >= EXIT_CALLBACK_LIMIT)
            return 1;
        if (atomic_compare_exchange_weak(&list->allocated, &index, index + 1))
            break;
    }
    list->nodes[index].callback = callback;
    int head = atomic_load(&list->head);
    for (;;) {
        if (head == EXIT_CLOSED)
            return 1;
        list->nodes[index].next = head;
        if (atomic_compare_exchange_weak(&list->head, &head, index + 1))
            return 0;
    }
}

static void run_callbacks(struct exit_callbacks *list) {
    int head = atomic_load(&list->head);
    for (;;) {
        if (head == 0) {
            if (atomic_compare_exchange_weak(&list->head, &head, EXIT_CLOSED))
                return;
        } else {
            int next = list->nodes[head - 1].next;
            if (atomic_compare_exchange_weak(&list->head, &head, next)) {
                list->nodes[head - 1].callback();
                head = atomic_load(&list->head);
            }
        }
    }
}

int atexit(void (*callback)(void)) {
    return register_callback(&normal_callbacks, callback);
}

int at_quick_exit(void (*callback)(void)) {
    return register_callback(&quick_callbacks, callback);
}

_Noreturn void exit(int status) {
    run_callbacks(&normal_callbacks);
    __nyancc_host_exit(status);
}

_Noreturn void quick_exit(int status) {
    run_callbacks(&quick_callbacks);
    _Exit(status);
}
