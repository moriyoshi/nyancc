#include <stdio.h>
#include <stdlib.h>
#include <alloca.h>

struct rec { long long id; double score; };
int lib_vla_sum(int n);
double lib_vla_record(int n);
int lib_alloca_format(char *out, int n, int count);
long long lib_two_dim(int r, int c);
int lib_recurse(int n);

static int depth;
int main_callback(int n, long long id) {
	volatile int pad[16];
	int again = 0;
	if (n % 3 == 0 && depth < 2) { depth++; again = lib_vla_sum(2); depth--; }
	for (int i = 0; i < 16; i++) pad[i] = i + n;
	return pad[15] + (int)(id & 0xff) + again;
}
struct rec main_make(int n) { struct rec r = { n * 7LL, n * 0.125 }; return r; }

int main(void) {
	char out[64];
	printf("sum %d %d %d\n", lib_vla_sum(3), lib_vla_sum(100), lib_vla_sum(2000));
	printf("record %.3f %.3f\n", lib_vla_record(5), lib_vla_record(400));
	int n = lib_alloca_format(out, 12, 7);
	printf("format %d %s\n", n, out);
	n = lib_alloca_format(out, 3000, 9);
	printf("format %d %.20s\n", n, out);
	printf("two %lld %lld\n", lib_two_dim(4, 5), lib_two_dim(60, 70));
	printf("recurse %d %d\n", lib_recurse(10), lib_recurse(60));
	return 0;
}
