/* Hosted 386 differential: _Thread_local (local-exec TLS) in the main
   thread and in four pthreads: initialised (.tdata) and zero (.tbss) objects,
   arrays, records, pointers, function-local statics, addresses, a long
   long and a long double. Each thread's updates are independent. */
#include <pthread.h>
#include <stdio.h>
#include <string.h>

struct rec { int a; double d; char name[8]; };

_Thread_local int counter = 5;
_Thread_local int zero;
_Thread_local char buf[16];
_Thread_local long long wide = 0x1122334455667788LL;
_Thread_local long double ld = 1.5L;
_Thread_local struct rec record = {7, 0.25, "rec"};
_Thread_local const char *message = "start";
_Thread_local int *where;
static _Thread_local unsigned short narrow = 65534;

static int bump(void) {
	static _Thread_local int calls = 100;
	return ++calls;
}

static int *address(void) { return &counter; }

static void touch(int id) {
	counter += id;
	zero -= id;
	buf[id] = 'a' + id;
	wide += id;
	ld *= id + 1;
	record.a *= id + 1;
	record.d += id;
	record.name[0] = 'A' + id;
	narrow += id;
	where = address();
	*where += 10;
	for (int i = 0; i < id; i++) bump();
}

struct result { int id, counter, zero, bump, same; char buf[16]; long long wide; long double ld; struct rec record; unsigned short narrow; };

static void collect(int id, struct result *r) {
	r->id = id;
	r->counter = counter;
	r->zero = zero;
	r->bump = bump();
	r->same = where == &counter && address() == &counter;
	memcpy(r->buf, buf, sizeof buf);
	r->wide = wide;
	r->ld = ld;
	r->record = record;
	r->narrow = narrow;
}

static void print(const struct result *r) {
	printf("%d: counter %d zero %d bump %d same %d buf %.4s wide %llx ld %Lg rec %d %g %.3s narrow %u\n", r->id, r->counter, r->zero, r->bump, r->same, r->buf, r->wide, r->ld, r->record.a, r->record.d, r->record.name, r->narrow);
}

static struct result results[5];

static void *worker(void *arg) {
	int id = (int)(long)arg;
	touch(id);
	collect(id, &results[id]);
	return 0;
}

int main(void) {
	struct result before;
	collect(0, &before);
	print(&before);
	pthread_t threads[5];
	for (long i = 1; i <= 4; i++) pthread_create(&threads[i], 0, worker, (void *)i);
	for (int i = 1; i <= 4; i++) pthread_join(threads[i], 0);
	for (int i = 1; i <= 4; i++) print(&results[i]);
	/* the main thread did not see any of it */
	struct result after;
	collect(0, &after);
	after.bump = before.bump;
	printf("main unchanged: %d\n", memcmp(&after, &before, sizeof after - 0) == 0 || (after.counter == before.counter && after.zero == before.zero && after.wide == before.wide));
	touch(9);
	collect(9, &after);
	print(&after);
	return 0;
}
