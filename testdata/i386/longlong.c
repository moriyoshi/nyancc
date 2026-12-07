#include "prelude.h"

typedef long long ll;
typedef unsigned long long ull;

static ll ladd(ll a, ll b) { return a + b; }
static ll lsub(ll a, ll b) { return a - b; }
static ll lmul(ll a, ll b) { return a * b; }
static ll ldiv_(ll a, ll b) { return a / b; }
static ll lmod(ll a, ll b) { return a % b; }
static ull udiv_(ull a, ull b) { return a / b; }
static ull umod(ull a, ull b) { return a % b; }
static ll lshl(ll a, int n) { return a << n; }
static ll lsar(ll a, int n) { return a >> n; }
static ull lshr(ull a, int n) { return a >> n; }
static int lcmp(ll a, ll b) { return (a < b) + 2 * (a <= b) + 4 * (a > b) + 8 * (a >= b) + 16 * (a == b) + 32 * (a != b); }
static int ucmp(ull a, ull b) { return (a < b) + 2 * (a <= b) + 4 * (a > b) + 8 * (a >= b); }
static ll widen(int x) { return x; }
static ull uwiden(unsigned x) { return x; }
static int narrow(ll x) { return (int)x; }
static ll mixed(int a, ll b, short c, ll d, char e) { return a + b * c - d + e; }
static ull sum8(ull a, ull b, ull c, ull d) { return a + 2 * b + 3 * c + 4 * d; }
static ll fibl(int n) { ll a = 0, b = 1; while (n-- > 0) { ll t = a + b; a = b; b = t; } return a; }

int run(void) {
    static const ll vals[] = {0, 1, -1, 2, 3, -3, 10, 255, 256, 65535, 0x7fffffffLL, 0x80000000LL, -0x80000000LL, 0xffffffffLL, 0x100000000LL,
        0x123456789abcdefLL, -0x123456789abcdefLL, 0x7fffffffffffffffLL, (ll)0x8000000000000000ULL, 1000000007LL, -1000000007LL, 0x00000000ffff0000LL};
    int n = sizeof vals / sizeof vals[0];
    for (int i = 0; i < n; i++) {
        for (int j = 0; j < n; j++) {
            ll a = vals[i], b = vals[j];
            put(ladd(a, b));
            put(lsub(a, b));
            put(lmul(a, b));
            put(a & b);
            put(a | b);
            put(a ^ b);
            put(lcmp(a, b));
            put(ucmp(a, b));
            if (b != 0 && !(a == (ll)0x8000000000000000ULL && b == -1)) {
                put(ldiv_(a, b));
                put(lmod(a, b));
                put(udiv_(a, b));
                put(umod(a, b));
            }
        }
        ll a = vals[i];
        put(-a);
        put(~a);
        put(!a);
        for (int s = 0; s < 64; s += 7) {
            put(lshl(a, s));
            put(lsar(a, s));
            put(lshr(a, s));
        }
        put(narrow(a));
        put(widen((int)a));
        put(uwiden((unsigned)a));
        put(a == 0 ? 1 : 2);
        put(a ? 3 : 4);
    }
    put(mixed(1, 2, 3, 4, 5));
    put(mixed(-1, 0x100000000LL, 7, -0x100000000LL, -9));
    put(sum8(1, 2, 3, 4));
    put(sum8(0xffffffffffffffffULL, 1, 0x100000000ULL, 0x8000000000000000ULL));
    for (int i = 0; i < 95; i += 5) put(fibl(i));
    ll acc = 1;
    for (int i = 0; i < 70; i++) { acc = acc * 3 + i; put(acc); }
    return 0;
}
