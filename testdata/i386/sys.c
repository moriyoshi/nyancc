/* The gcc -m32 build of the differential programs: raw system calls and the
   process entry. Not used by nyancc. */
long __nyancc_syscall(long n, long a, long b, long c, long d, long e) {
    long r;
    __asm__ volatile("int $0x80" : "=a"(r) : "0"(n), "b"(a), "c"(b), "d"(c), "S"(d), "D"(e) : "memory");
    return r;
}
extern int run(void);
__asm__(".text\n.globl _start\n_start:\n xor %ebp,%ebp\n and $-16,%esp\n call run\n mov %eax,%ebx\n mov $1,%eax\n int $0x80\n");
