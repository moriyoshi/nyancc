/* Intentionally no include guard: NDEBUG is tested on each inclusion. */
#define __STDC_VERSION_ASSERT_H__ 202311L
#undef assert
#ifdef NDEBUG
#define assert(...) ((void)0)
#else
[[noreturn]] void __assert_fail(const char *, const char *, unsigned int, const char *);
#define assert(...) (__nyancc_assert_condition(__VA_ARGS__) ? (void)0 : __assert_fail(#__VA_ARGS__, __FILE__, __LINE__, __func__))
#endif
