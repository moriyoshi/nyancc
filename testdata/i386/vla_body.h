
/* Variable length arrays and alloca on 386. Sizes run on both sides of the
   256-byte frame buffer of a VLA and the 512-byte arena of alloca, so both
   the frame and the mapping paths are taken. */

static int sum_vla(int n) {
    int a[n];
    for (int i = 0; i < n; i++) a[i] = i * 3 + 1;
    int s = 0;
    for (int i = 0; i < n; i++) s += a[i];
    return s + (int)sizeof a;
}

static unsigned long long wide(int n) {
    long long a[n];
    double d[n + 1];
    for (int i = 0; i < n; i++) { a[i] = (long long)i << 33 | (unsigned)i; d[i] = i * 0.5; }
    d[n] = 0.25;
    unsigned long long h = 0;
    for (int i = 0; i < n; i++) h = h * 31 + (unsigned long long)a[i] + dbits(d[i]);
    h += dbits(d[n]);
    put(((unsigned)(uintptr_t)a & 7) == 0);
    put(((unsigned)(uintptr_t)d & 7) == 0);
    put(sizeof a + sizeof d);
    return h;
}

static int two_dim(int r, int c) {
    int m[r][c];
    for (int i = 0; i < r; i++) for (int j = 0; j < c; j++) m[i][j] = i * 100 + j;
    int s = 0;
    for (int i = 0; i < r; i++) s += m[i][c - 1] - m[i][0];
    put(sizeof m);
    put(sizeof m[0]);
    put(sizeof(int[r][c]));
    return s + m[r - 1][c - 1];
}

static int row_sum(int r, int c, int a[r][c], int row) {
    int s = 0;
    for (int j = 0; j < c; j++) s += a[row][j];
    return s + (int)sizeof a[0] + (int)sizeof(*a);
}

static int pass_through(int r, int c) {
    int m[r][c];
    for (int i = 0; i < r; i++) for (int j = 0; j < c; j++) m[i][j] = i + j * 7;
    return row_sum(r, c, m, r - 1);
}

static int loop_vla(int rounds) {
    int total = 0;
    for (int k = 1; k <= rounds; k++) {
        int a[k * 17];
        if (k % 5 == 4) continue;
        for (int i = 0; i < k * 17; i++) a[i] = i ^ k;
        if (k == rounds - 2) break;
        total += a[k * 17 - 1] + (int)sizeof a;
    }
    return total;
}

static int goto_vla(int n) {
    int count = 0;
again:
    {
        char a[n + 1];
        a[n] = (char)count;
        count++;
        if (count < 5) { n += 100; goto again; }
        return a[n] + count + n;
    }
}

static int recursion(int n) {
    if (n == 0) return 0;
    int a[n + 8];
    for (int i = 0; i < n + 8; i++) a[i] = n;
    return a[n + 7] + recursion(n - 1);
}

static int typeof_vla(int n) {
    int a[n];
    typeof(a) b;
    for (int i = 0; i < n; i++) b[i] = i;
    return (int)sizeof b + b[n - 1];
}

static int zero_size_free(int n) {
    int a[n > 0 ? n : 1];
    a[0] = n;
    return a[0];
}

static int ptr_to_vla(int n) {
    int (*p)[n] = __builtin_alloca(sizeof(int[n]) * 3);
    for (int k = 0; k < 3; k++) for (int i = 0; i < n; i++) p[k][i] = k * n + i;
    return p[2][n - 1] + (int)sizeof *p;
}

struct big { char c[300]; };
static int struct_vla(int n) {
    struct big a[n];
    for (int i = 0; i < n; i++) { a[i].c[0] = (char)i; a[i].c[299] = (char)(i + 1); }
    return a[n - 1].c[0] + a[n - 1].c[299] + (int)sizeof a;
}

/* alloca */
static int alloca_basic(int n) {
    char *p = __builtin_alloca(n);
    for (int i = 0; i < n; i++) p[i] = (char)(i * 5);
    int s = 0;
    for (int i = 0; i < n; i++) s += p[i];
    put(((unsigned)(uintptr_t)p & 15) == 0);
    return s;
}

static int alloca_loop(int n) {
    int s = 0;
    char *keep[8];
    for (int i = 0; i < 8; i++) {
        keep[i] = __builtin_alloca(n + i * 100);
        for (int j = 0; j < n + i * 100; j++) keep[i][j] = (char)(i + j);
    }
    for (int i = 0; i < 8; i++) s += keep[i][n + i * 100 - 1];
    for (int i = 0; i < 8; i++) for (int j = 0; j < 8; j++) if (i != j && keep[i] == keep[j]) s += 1000;
    return s;
}

static int alloca_zero(void) {
    char *a = __builtin_alloca(0);
    char *b = __builtin_alloca(0);
    (void)a; (void)b;
    return 7;
}

static int alloca_aligned(int n) {
    char *p = __builtin_alloca_with_align(n, 512);
    char *q = __builtin_alloca_with_align(n, 128);
    put(((unsigned)(uintptr_t)p & 63) == 0);
    put(((unsigned)(uintptr_t)q & 15) == 0);
    p[0] = 1; p[n - 1] = 2; q[0] = 3; q[n - 1] = 4;
    return p[0] + p[n - 1] + q[0] + q[n - 1];
}

static int alloca_recursive(int n) {
    if (n == 0) return 0;
    int *a = __builtin_alloca((n + 3) * sizeof(int));
    for (int i = 0; i < n + 3; i++) a[i] = i + n;
    return a[n + 2] + alloca_recursive(n - 1);
}

static int alloca_large(void) {
    char *p = __builtin_alloca(200000);
    p[0] = 1; p[199999] = 2;
    char *q = __builtin_alloca(3000000);
    q[0] = 3; q[2999999] = 4;
    return p[0] + p[199999] + q[0] + q[2999999];
}

static int mixed(int n) {
    int a[n];
    char *p = __builtin_alloca(n * 4);
    int b[n + 3];
    for (int i = 0; i < n; i++) { a[i] = i; p[i] = (char)i; }
    for (int i = 0; i < n + 3; i++) b[i] = a[i % n] * 2;
    return a[n - 1] + p[n - 1] + b[n + 2];
}

static int early_return(int n) {
    int a[n];
    a[0] = 5;
    if (n > 10) { int b[n * 2]; b[0] = a[0]; return b[0]; }
    return a[0] + 1;
}

static int ternary_size(int n) {
    int total = 0;
    for (int i = 0; i < n; i++) {
        char buf[i % 2 ? 40 : 700 + i];
        buf[0] = (char)i;
        total += buf[0] + (int)sizeof buf;
    }
    return total;
}

static int no_leak(void) {
    /* many large heap-backed blocks: a leak would exhaust the mappings */
    unsigned s = 0;
    for (int i = 0; i < 20000; i++) {
        char a[100000 + (i & 3)];
        a[0] = (char)i; a[sizeof a - 1] = (char)(i * 3);
        s += (unsigned char)a[0] + (unsigned char)a[sizeof a - 1];
    }
    for (int i = 0; i < 20000; i++) {
        char *p = __builtin_alloca(100000);
        p[0] = (char)i; p[99999] = 1;
        s += (unsigned char)p[0];
        if (i > 3) break;
    }
    return (int)s;
}

int run(void) {
    put((unsigned)sum_vla(1)); put((unsigned)sum_vla(10)); put((unsigned)sum_vla(63)); put((unsigned)sum_vla(64));
    put((unsigned)sum_vla(65)); put((unsigned)sum_vla(5000));
    put(wide(3)); put(wide(40)); put(wide(41));
    put((unsigned)two_dim(3, 4)); put((unsigned)two_dim(20, 30)); put((unsigned)two_dim(1, 1));
    put((unsigned)pass_through(5, 6)); put((unsigned)pass_through(30, 40));
    put((unsigned)loop_vla(12));
    put((unsigned)goto_vla(3));
    put((unsigned)recursion(30));
    put((unsigned)typeof_vla(7)); put((unsigned)typeof_vla(300));
    put((unsigned)zero_size_free(0)); put((unsigned)zero_size_free(9));
    put((unsigned)ptr_to_vla(5));
    put((unsigned)struct_vla(1)); put((unsigned)struct_vla(4));
    put((unsigned)alloca_basic(1)); put((unsigned)alloca_basic(100)); put((unsigned)alloca_basic(511)); put((unsigned)alloca_basic(5000));
    put((unsigned)alloca_loop(10)); put((unsigned)alloca_loop(400));
    put((unsigned)alloca_zero());
    put((unsigned)alloca_aligned(10)); put((unsigned)alloca_aligned(1000));
    put((unsigned)alloca_recursive(40));
    put((unsigned)alloca_large());
    put((unsigned)mixed(5)); put((unsigned)mixed(200));
    put((unsigned)early_return(3)); put((unsigned)early_return(30));
    put((unsigned)ternary_size(9));
    put((unsigned)no_leak());
    return 0;
}
