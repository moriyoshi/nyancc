#include "prelude.h"

struct node { int v; struct node *next; const char *name; };
static struct node n3 = {3, 0, "three"};
static struct node n2 = {2, &n3, "two"};
static struct node n1 = {1, &n2, "one"};
static struct node *head = &n1;

static int twice(int x) { return 2 * x; }
static int square(int x) { return x * x; }
static int neg(int x) { return -x; }
static int (*const ops[])(int) = {twice, square, neg, 0};
static int (*chosen)(int) = square;
static const char *const names[] = {"alpha", "beta", "gamma", "delta"};
static const char text[] = "the quick brown fox";
static int table[3][4] = {{1, 2, 3, 4}, {5, 6, 7, 8}, {9, 10, 11, 12}};
static int *rowptr[3] = {table[0], table[1], table[2]};
static long long big[3] = {0x1122334455667788LL, -1, 99};
static double dd[2] = {1.5, -2.25};
static char zeros[64];
static int counter;
enum color { RED, GREEN = 5, BLUE };
struct bits { unsigned a : 3; signed b : 5; unsigned c : 12; int d : 7; };
static struct bits bf = {5, -9, 4000, -3};

static int slen(const char *s) { int n = 0; while (s[n]) n++; return n; }
static int scmp(const char *a, const char *b) { while (*a && *a == *b) { a++; b++; } return (unsigned char)*a - (unsigned char)*b; }
static void copy(char *d, const char *s) { while ((*d++ = *s++)); }
static int apply(int (*f)(int), int x) { return f(x); }
static int walk(struct node *n) { int s = 0; while (n) { s = s * 10 + n->v; n = n->next; } return s; }
static int next(void) { return ++counter; }
static int stat(void) { static int calls; return ++calls; }
static void swap(int *a, int *b) { int t = *a; *a = *b; *b = t; }
static int gcd(int a, int b) { return b ? gcd(b, a % b) : a; }
static int sumarr(const int *p, int n) { int s = 0; for (const int *e = p + n; p != e; p++) s += *p; return s; }
static int colorval(enum color c) { switch (c) { case RED: return 1; case GREEN: return 2; case BLUE: return 3; } return 0; }

int run(void) {
    put((unsigned)walk(head));
    for (struct node *n = head; n; n = n->next) put((unsigned)slen(n->name));
    for (int i = 0; ops[i]; i++) put((unsigned)apply(ops[i], 7 + i));
    put((unsigned)apply(chosen, 12));
    chosen = twice;
    put((unsigned)chosen(21));
    for (int i = 0; i < 4; i++) { put((unsigned)slen(names[i])); put((unsigned)scmp(names[i], "beta")); }
    put((unsigned)slen(text));
    char buf[40];
    copy(buf, text);
    put((unsigned)scmp(buf, text));
    buf[4] = 'X';
    put((unsigned)scmp(buf, text));
    int s = 0;
    for (int i = 0; i < 3; i++) for (int j = 0; j < 4; j++) s += table[i][j] * (i + 1) + rowptr[i][j];
    put((unsigned)s);
    put((unsigned)sumarr(&table[1][0], 8));
    put((unsigned long long)big[0]); put((unsigned long long)big[1]); put((unsigned long long)big[2]);
    put(dbits(dd[0] * dd[1]));
    for (int i = 0; i < 64; i++) if (zeros[i]) put(0xdead);
    put((unsigned)(next() + next() * 10 + next() * 100));
    put((unsigned)(stat() + stat() + stat()));
    int a = 11, b = 22;
    swap(&a, &b);
    put((unsigned)(a * 100 + b));
    put((unsigned)gcd(1071, 462));
    put((unsigned)colorval(RED) + 10 * colorval(GREEN) + 100 * colorval(BLUE));
    put((unsigned)(BLUE + GREEN));
    put(bf.a); put((unsigned)bf.b); put(bf.c); put((unsigned)bf.d);
    bf.b += 3; bf.c = 77; bf.a = 7; bf.d = 60;
    put(bf.a); put((unsigned)bf.b); put(bf.c); put((unsigned)bf.d);
    put(sizeof(struct bits)); put(sizeof(table)); put(sizeof(void *)); put(sizeof(long)); put(sizeof(double));
    int k = 0;
    int *p = &k;
    int **pp = &p;
    **pp = 99;
    put((unsigned)k);
    char c = 'a';
    c += 25;
    put((unsigned char)c);
    unsigned char uc = 250;
    uc += 10;
    put(uc);
    const char *q = text + 4;
    put((unsigned)(q - text));
    put((unsigned long)(&table[2][3] - &table[0][0]));
    goto end;
    put(0xbad);
end:
    put(0xe0);
    return (int)head->v;
}
