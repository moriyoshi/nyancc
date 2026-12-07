/* Freestanding programs have no threads that nyancc can see end: the thread-exit
   guard is not available. */
void __nyancc_thread_guard(void (*check)(void *), void *thread) {
    (void)check;
    (void)thread;
}
