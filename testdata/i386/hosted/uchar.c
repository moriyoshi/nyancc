/* Hosted 386: mbrtoc8 and c8rtomb from the bundled library/c23_uchar.c, whose
   internal conversion states are thread-local (glibc before 2.41 has none).
   Self-checking: prints "ok" and exits 0 when every check holds. */
#include <errno.h>
#include <locale.h>
#include <stdio.h>
#include <string.h>
#include <uchar.h>
#include <wchar.h>

#define CHECK(x, n) do { if (!(x)) { printf("check %d failed\n", n); return n; } } while (0)

int main(void) {
	mbstate_t s = {0}, copy = {0};
	char8_t ch = 0;
	char out[16] = {0};
	const char *u = "\xf0\x9f\x98\x80";
	CHECK(setlocale(LC_CTYPE, "C.UTF-8") != 0, 90);
	CHECK(mbrtoc8(&ch, u, 2, &s) == (size_t)-2 && !mbsinit(&s), 1);
	copy = s;
	CHECK(mbrtoc8(&ch, u + 2, 2, &s) == 2 && ch == 0xf0, 2);
	CHECK(mbrtoc8(&ch, 0, 0, &s) == (size_t)-3, 3);
	CHECK(mbrtoc8(&ch, "", 1, &s) == (size_t)-3 && ch == 0x98, 4);
	CHECK(mbrtoc8(&ch, "", 1, &s) == (size_t)-3 && ch == 0x80 && mbsinit(&s), 5);
	CHECK(mbrtoc8(&ch, u + 2, 2, &copy) == 2 && ch == 0xf0, 6);
	s = (mbstate_t){0};
	CHECK(c8rtomb(out, 0xf0, &s) == 0 && !mbsinit(&s), 9);
	CHECK(c8rtomb(out, 0x9f, &s) == 0, 10);
	CHECK(c8rtomb(out, 0x98, &s) == 0, 11);
	CHECK(c8rtomb(out, 0x80, &s) == 4 && !memcmp(out, u, 4) && mbsinit(&s), 12);
	errno = 0;
	CHECK(c8rtomb(out, 0xff, &s) == (size_t)-1 && errno == EILSEQ, 15);
	/* the internal states (a null mbstate_t pointer) */
	CHECK(mbrtoc8(&ch, "A", 1, 0) == 1 && ch == 'A', 20);
	CHECK(c8rtomb(out, 'A', 0) == 1 && out[0] == 'A', 21);
	CHECK(mbrtoc8(&ch, u, 2, 0) == (size_t)-2, 22);
	CHECK(mbrtoc8(&ch, u + 2, 2, 0) == 2 && ch == 0xf0, 23);
	puts("ok");
	return 0;
}
