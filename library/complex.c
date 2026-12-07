/* Addressable elementary complex operations. */
#define DEFINE_COMPLEX(T, suffix) \
 T creal##suffix(T _Complex x) { return (T)x; } \
 T cimag##suffix(T _Complex x) { return __nyancc_cimag(x); } \
 T _Complex conj##suffix(T _Complex x) { return __nyancc_conj(x); } \
 T _Complex cproj##suffix(T _Complex x) { return __nyancc_cproj(x); }

DEFINE_COMPLEX(float, f)
DEFINE_COMPLEX(double, )
DEFINE_COMPLEX(long double, l)
