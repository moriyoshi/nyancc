/* Hosted 386 differential: lock-free atomics on 8, 16, 32 and 64 bits. */
#include <stdatomic.h>
#include <stdio.h>
#include <stdint.h>

/* Operands are evaluated in order: the order of function arguments is
   unspecified, and gcc and nyancc differ. */
#define P1(label, a) do { long long v1_ = (a); printf("%s %lld\n", label, v1_); } while (0)
#define P2(label, a, b) do { long long v1_ = (a); long long v2_ = (b); printf("%s %lld %lld\n", label, v1_, v2_); } while (0)
#define P3(label, a, b, c) do { long long v1_ = (a); long long v2_ = (b); long long v3_ = (c); printf("%s %lld %lld %lld\n", label, v1_, v2_, v3_); } while (0)
#define P4(label, a, b, c, d) do { long long v1_ = (a); long long v2_ = (b); long long v3_ = (c); long long v4_ = (d); printf("%s %lld %lld %lld %lld\n", label, v1_, v2_, v3_, v4_); } while (0)

static _Atomic int ai = 5;
static _Atomic unsigned char ab = 250;
static _Atomic short as = -3;
static _Atomic long long al = 1LL << 40;
static _Atomic unsigned long long aul = 7;
static int arr[4] = {10, 20, 30, 40};
static _Atomic(int *) ap = arr;
static atomic_flag flag = ATOMIC_FLAG_INIT;
static atomic_bool abool;

int main(void) {
	P2("fetch_add", atomic_fetch_add(&ai, 3), ai);
	P2("fetch_sub", atomic_fetch_sub(&ai, 10), ai);
	P4("fetch_or/and/xor", atomic_fetch_or(&ai, 0xf0), atomic_fetch_and(&ai, 0x3c), atomic_fetch_xor(&ai, 0xff), ai);
	P3("byte", atomic_fetch_add(&ab, 10), ab, atomic_load(&ab));
	P2("short", atomic_fetch_add(&as, -4), as);
	P2("ll", atomic_fetch_add(&al, 1LL << 33), al);
	P2("ull", atomic_fetch_sub(&aul, 8), aul);
	int expected = (int)ai;
	P2("cas ok", atomic_compare_exchange_strong(&ai, &expected, 1000), ai);
	expected = 5;
	P3("cas fail", atomic_compare_exchange_strong(&ai, &expected, 2000), expected, ai);
	long long le = al;
	P2("cas64", atomic_compare_exchange_strong(&al, &le, -1LL), al);
	P2("xchg", atomic_exchange(&ai, 77), ai);
	atomic_store(&al, 0x1234567890LL);
	P1("store64", atomic_load(&al));
	ai += 5; ai *= 2; ai -= 1; ai <<= 1;
	P1("compound", ai);
	al += 1; al++; --al;
	P1("compound64", al);
	/* atomic_fetch_add on a pointer is scaled in C but gcc adds bytes: not compared. */
	int *p = atomic_exchange(&ap, arr + 1);
	P2("ptr", *p, *(int *)ap);
	P2("flag", atomic_flag_test_and_set(&flag), atomic_flag_test_and_set(&flag));
	atomic_flag_clear(&flag);
	P1("flag", atomic_flag_test_and_set(&flag));
	atomic_store(&abool, 1);
	P1("bool", atomic_load(&abool));
	P3("lockfree", atomic_is_lock_free(&ai), atomic_is_lock_free(&al), atomic_is_lock_free(&ab));
	atomic_thread_fence(memory_order_seq_cst);
	atomic_signal_fence(memory_order_seq_cst);
	return 0;
}
