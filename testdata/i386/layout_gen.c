/* The oracle of the hosted 386 layout tests (-DLAYOUT_HEADER=... -DLAYOUT_DEF=...): gcc -m32 with glibc's headers
   prints the size and alignment of every type of layout.def and the offset of
   every member, as lines of "T name size align" and "M name member offset". */
#include LAYOUT_HEADER
#include <stddef.h>
#include <stdio.h>
int main(void) {
#define T(n, t) printf("T %s %d %d\n", #n, (int)sizeof(t), (int)_Alignof(t));
#define A(n, t) printf("A %s %d\n", #n, (int)_Alignof(t));
#define M(n, t, m) printf("M %s %s %d\n", #n, #m, (int)offsetof(t, m));
#include LAYOUT_DEF
	return 0;
}
