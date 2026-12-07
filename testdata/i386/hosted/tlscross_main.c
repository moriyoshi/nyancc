/* Thread-local cross-ABI test: this unit and tlscross_lib.c are built by
   nyancc or gcc -m32 in every combination; each refers to the other's
   _Thread_local objects by name (local-exec, R_386_TLS_LE across objects). */
#include <stdio.h>

extern _Thread_local int lib_tv;
extern _Thread_local char lib_zero[6];
_Thread_local int main_tv = 3;
_Thread_local long long main_wide = 0x7766554433221100LL;

int lib_get(void);
void lib_set(int v);
int lib_zero_sum(void);
int lib_reads_main(void);
int *lib_address_of_main(void);

int main(void) {
	printf("%d %d\n", lib_tv, lib_get());
	lib_tv += 5;
	lib_set(lib_tv * 2);
	printf("%d %d %d %d\n", lib_tv, lib_get(), lib_zero[2], lib_zero_sum());
	main_tv = 9;
	main_wide >>= 8;
	printf("%d %d\n", lib_reads_main(), lib_address_of_main() == &main_tv);
	return 0;
}
