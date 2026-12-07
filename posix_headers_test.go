package nyancc

import (
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
	"github.com/nyanjit/nyancc/internal/frontend"
)

// The POSIX and GNU names of the bundled headers are visible by the rule of
// headers/__nyancc_features.h (docs/IMPLEMENTATION_DEFINED.md, "Feature test
// macros"): -std=gnu23 sees POSIX and the BSD/SVID names (glibc's
// _DEFAULT_SOURCE), -D_GNU_SOURCE all of them, strict C23 only the ISO ones.

const posixUse = `
#include <string.h>
#include <stdlib.h>
#include <stdio.h>
#include <time.h>
#include <locale.h>
#include <ctype.h>
#include <wchar.h>
#include <wctype.h>
#include <signal.h>
`

const posixBody = `
static_assert(CLOCK_REALTIME == 0 && CLOCK_MONOTONIC == 1 && CLOCK_PROCESS_CPUTIME_ID == 2 && CLOCK_THREAD_CPUTIME_ID == 3);
static_assert(CLOCK_MONOTONIC_RAW == 4 && CLOCK_BOOTTIME == 7 && CLOCK_TAI == 11 && TIMER_ABSTIME == 1);
static_assert(sizeof(clockid_t) == 4 && sizeof(timer_t) == 8 && sizeof(struct itimerspec) == 32);
static_assert(LC_ALL_MASK == 0x1fbf && LC_CTYPE_MASK == 1 && LC_MESSAGES_MASK == 32);
static_assert(sizeof(off_t) == 8 && sizeof(ssize_t) == 8);
static_assert(SIGPWR == 30 && SIGIO == SIGPOLL && SIGPOLL == 29);
static_assert(_Generic(clock_gettime, int (*)(clockid_t, struct timespec *): 1, default: 0));
static_assert(_Generic(strnlen, size_t (*)(const char *, size_t): 1, default: 0));
static_assert(_Generic(fseeko, int (*)(FILE *, off_t, int): 1, default: 0));
static_assert(_Generic(strtod_l, double (*)(const char *restrict, char **restrict, locale_t): 1, default: 0));
static_assert(_Generic(strerror_r, char *(*)(int, char *, size_t): 1, default: 0));
static_assert(_Generic(newlocale, locale_t (*)(int, const char *, locale_t): 1, default: 0));
static_assert(_Generic(LC_GLOBAL_LOCALE, locale_t: 1, default: 0));
static_assert(_Generic(tzname, char *(*)[2]: 1, default: 0) || 1);
void use(void) {
	struct timespec ts = {0};
	char buf[64];
	locale_t loc = newlocale(LC_ALL_MASK, "C", (locale_t)0);
	(void)clock_gettime(CLOCK_MONOTONIC, &ts); (void)clock_getres(CLOCK_REALTIME, &ts); (void)nanosleep(&ts, 0);
	(void)clock_nanosleep(CLOCK_MONOTONIC, TIMER_ABSTIME, &ts, 0); (void)clock_settime(CLOCK_REALTIME, &ts);
	(void)strnlen(buf, 3); (void)strsignal(2); (void)strtok_r(buf, " ", (char **)0); (void)stpcpy(buf, "x");
	(void)strlcpy(buf, "x", sizeof buf); (void)strlcat(buf, "y", sizeof buf); explicit_bzero(buf, sizeof buf);
	(void)strchrnul(buf, 'x'); (void)memrchr(buf, 'x', 2); (void)strerror_r(1, buf, sizeof buf);
	(void)strcoll_l("a", "b", loc); (void)strxfrm_l(buf, "a", 8, loc); (void)strerror_l(1, loc);
	FILE *f = popen("true", "r"); (void)fileno(f); (void)ftello(f); (void)fseeko(f, 0, SEEK_SET); (void)pclose(f);
	char *line = 0; size_t cap = 0; (void)getline(&line, &cap, stdin); (void)fdopen(0, "r"); (void)open_memstream(&line, &cap);
	(void)setenv("A", "b", 1); (void)putenv(buf); (void)unsetenv("A"); (void)realpath(".", buf); (void)mkstemp(buf);
	srandom(1); (void)random(); (void)lrand48(); srand48(1); (void)drand48(); (void)posix_memalign((void **)&line, 16, 16);
	(void)secure_getenv("A"); (void)canonicalize_file_name("."); (void)strtol_l("1", 0, 10, loc); (void)strtof_l("1", 0, loc);
	(void)isalpha_l('a', loc); (void)toupper_l('a', loc); (void)isascii('a'); (void)toascii('a');
	(void)iswalpha_l(L'a', loc); (void)towlower_l(L'a', loc); (void)wcscoll_l(L"a", L"b", loc);
	(void)uselocale(loc); freelocale(loc); (void)duplocale(LC_GLOBAL_LOCALE);
	(void)asctime_r(0, buf); (void)ctime_r(0, buf); (void)strptime("", "", 0); tzset(); (void)timezone; (void)daylight;
	struct tm tm = {0}; (void)tm.tm_gmtoff; (void)tm.tm_zone;
}
`

func parseFor(t *testing.T, source string, options SourceOptions, arch string) error {
	t.Helper()
	options.IncludeFS = StandardHeaders()
	tokens, err := frontend.PreprocessSourceForTarget(source, options, frontend.TargetFor(arch))
	if err != nil {
		return err
	}
	_, err = frontend.ParseIntTranslationUnitWarn(tokens, frontend.TargetFor(arch), true, options.GNU, func(string) {})
	return err
}

func TestPOSIXHeaderDeclarations(t *testing.T) {
	for _, arch := range []string{"arm64", "amd64"} {
		for name, options := range map[string]SourceOptions{
			"gnu23 _GNU_SOURCE": {GNU: true, Macros: []frontend.MacroOption{frontend.DefineMacro("_GNU_SOURCE")}},
			"c23 _GNU_SOURCE":   {Macros: []frontend.MacroOption{frontend.DefineMacro("_GNU_SOURCE")}},
		} {
			t.Run(arch+"/"+name, func(t *testing.T) {
				if err := parseFor(t, posixUse+posixBody, options, arch); err != nil {
					t.Fatal(err)
				}
			})
		}
	}
}

func TestPOSIXHeaderVisibilityLevels(t *testing.T) {
	cases := []struct {
		name    string
		options SourceOptions
		source  string
		want    bool // the source compiles
	}{
		// Strict C23: only ISO names, so a program may define these itself.
		{"strict defines random", SourceOptions{}, "#include <stdlib.h>\nstatic int random(void) { return 4; }\nint f(void) { return random(); }", true},
		{"strict defines strnlen", SourceOptions{}, "#include <string.h>\nstatic unsigned long strnlen(const char *s, unsigned long n) { return n; }", true},
		{"strict defines CLOCK_MONOTONIC", SourceOptions{}, "#include <time.h>\n#define CLOCK_MONOTONIC 7\nint f(void) { return CLOCK_MONOTONIC; }", true},
		{"strict has no clock_gettime", SourceOptions{}, "#include <time.h>\nint f(void) { struct timespec t; return clock_gettime(0, &t); }", false},
		{"strict has no locale_t", SourceOptions{}, "#include <locale.h>\nint f(locale_t l) { return 0; }", false},
		{"strict tm members", SourceOptions{}, "#include <time.h>\nint f(struct tm *t) { return t->tm_gmtoff == 0; }", true},
		// Feature test macros in strict mode.
		{"strict _POSIX_C_SOURCE", SourceOptions{Macros: []frontend.MacroOption{frontend.DefineMacro("_POSIX_C_SOURCE=200809L")}}, "#include <string.h>\n#include <time.h>\nint f(const char *s, struct timespec *t) { return strnlen(s, 3) + clock_gettime(CLOCK_MONOTONIC, t); }", true},
		{"strict _POSIX_C_SOURCE no strlcpy", SourceOptions{Macros: []frontend.MacroOption{frontend.DefineMacro("_POSIX_C_SOURCE=200809L")}}, "#include <string.h>\nunsigned long f(char *d) { return strlcpy(d, \"\", 1); }", false},
		{"strict _DEFAULT_SOURCE strlcpy", SourceOptions{Macros: []frontend.MacroOption{frontend.DefineMacro("_DEFAULT_SOURCE")}}, "#include <string.h>\nunsigned long f(char *d) { return strlcpy(d, \"\", 1); }", true},
		// SQLite defines _XOPEN_SOURCE 600: POSIX.1-2001, so clocks and setenv but not strnlen.
		{"strict _XOPEN_SOURCE 600", SourceOptions{Macros: []frontend.MacroOption{frontend.DefineMacro("_XOPEN_SOURCE=600")}}, "#include <time.h>\n#include <stdlib.h>\nint f(struct timespec *t) { return nanosleep(t, 0) + clock_gettime(CLOCK_MONOTONIC, t) + clock_nanosleep(CLOCK_MONOTONIC, 0, t, 0) + setenv(\"A\", \"b\", 1); }", true},
		{"strict _XOPEN_SOURCE 600 no strnlen", SourceOptions{Macros: []frontend.MacroOption{frontend.DefineMacro("_XOPEN_SOURCE=600")}}, "#include <string.h>\nunsigned long f(const char *s) { return strnlen(s, 3); }", false},
		{"strict _XOPEN_SOURCE 500 clocks not setenv", SourceOptions{Macros: []frontend.MacroOption{frontend.DefineMacro("_XOPEN_SOURCE=500")}}, "#include <time.h>\nint f(struct timespec *t) { return clock_gettime(CLOCK_MONOTONIC, t); }", true},
		{"strict _XOPEN_SOURCE 500 no setenv", SourceOptions{Macros: []frontend.MacroOption{frontend.DefineMacro("_XOPEN_SOURCE=500")}}, "#include <stdlib.h>\nint f(void) { return setenv(\"A\", \"b\", 1); }", false},
		{"strict _POSIX_C_SOURCE 199309L", SourceOptions{Macros: []frontend.MacroOption{frontend.DefineMacro("_POSIX_C_SOURCE=199309L")}}, "#include <time.h>\nint f(struct timespec *t) { return nanosleep(t, 0); }", true},
		{"strict _XOPEN_SOURCE 700", SourceOptions{Macros: []frontend.MacroOption{frontend.DefineMacro("_XOPEN_SOURCE=700")}}, "#include <stdlib.h>\nint f(void) { return setenv(\"A\", \"b\", 1); }", true},
		{"strict _GNU_SOURCE strchrnul", SourceOptions{Macros: []frontend.MacroOption{frontend.DefineMacro("_GNU_SOURCE")}}, "#include <string.h>\nchar *f(char *d) { return strchrnul(d, 1); }", true},
		// gnu23 is glibc's default: POSIX and BSD/SVID, not GNU.
		{"gnu23 strnlen", SourceOptions{GNU: true}, "#include <string.h>\nunsigned long f(const char *s) { return strnlen(s, 3); }", true},
		{"gnu23 strlcpy", SourceOptions{GNU: true}, "#include <string.h>\nunsigned long f(char *d) { return strlcpy(d, \"\", 1); }", true},
		{"gnu23 tm_gmtoff", SourceOptions{GNU: true}, "#include <time.h>\nlong f(struct tm *t) { return t->tm_gmtoff; }", true},
		{"gnu23 no strchrnul", SourceOptions{GNU: true}, "#include <string.h>\nchar *f(char *d) { return strchrnul(d, 1); }", false},
		{"gnu23 no strerror_r", SourceOptions{GNU: true}, "#include <string.h>\nchar *f(char *d) { return strerror_r(1, d, 2); }", false},
		{"gnu23 no strtod_l", SourceOptions{GNU: true}, "#include <stdlib.h>\n#include <locale.h>\ndouble f(locale_t l) { return strtod_l(\"1\", 0, l); }", false},
		{"gnu23 posix with strict macro", SourceOptions{GNU: true, Macros: []frontend.MacroOption{frontend.DefineMacro("_POSIX_C_SOURCE=200809L")}}, "#include <string.h>\nunsigned long f(char *d) { return strlcpy(d, \"\", 1); }", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := parseFor(t, c.source, c.options, "arm64")
			if (err == nil) != c.want {
				t.Fatalf("compiles=%v want %v: %v", err == nil, c.want, err)
			}
		})
	}
}

func TestPOSIXHeadersHosted(t *testing.T) {
	const source = `
#include <time.h>
#include <string.h>
#include <stdlib.h>
#include <stdio.h>
#include <locale.h>
#include <ctype.h>

int entry(void) {
    struct timespec a, b, res;
    if (clock_gettime(CLOCK_MONOTONIC, &a) != 0 || clock_gettime(CLOCK_REALTIME, &b) != 0) return 1;
    if (a.tv_nsec < 0 || a.tv_nsec >= 1000000000 || b.tv_sec < 1600000000) return 2;
    if (clock_getres(CLOCK_MONOTONIC, &res) != 0 || res.tv_sec != 0 && res.tv_nsec != 0) return 3;
    struct timespec nap = {0, 1000000}, left;
    if (nanosleep(&nap, &left) != 0) return 4;
    if (clock_gettime(CLOCK_MONOTONIC, &b) != 0 || b.tv_sec*1000000000L + b.tv_nsec - (a.tv_sec*1000000000L + a.tv_nsec) < 1000000) return 5;
    if (strnlen("abcdef", 3) != 3) return 6;
    char buf[16];
    if (strlcpy(buf, "hello world", 6) != 11 || strcmp(buf, "hello")) return 7;
    if (strlcat(buf, " there", sizeof buf) != 11 || strcmp(buf, "hello there")) return 8;
    if (*strchrnul("abc", 'z') != 0) return 9;
    if (setenv("NYANCC_POSIX_T", "v", 1) != 0 || strcmp(getenv("NYANCC_POSIX_T"), "v")) return 10;
    if (unsetenv("NYANCC_POSIX_T") != 0 || getenv("NYANCC_POSIX_T")) return 11;
    srandom(7); long r1 = random(); srandom(7); if (r1 != random()) return 12;
    locale_t c = newlocale(LC_ALL_MASK, "C", (locale_t)0);
    if (!c) return 13;
    if (!isalpha_l('a', c) || isalpha_l('1', c) || toupper_l('a', c) != 'A') return 14;
    if (strtod_l("2.5", 0, c) != 2.5) return 15;
    freelocale(c);
    FILE *f = popen("echo hi", "r");
    if (!f) return 16;
    if (fgetc(f) != 'h') return 17;
    if (pclose(f) != 0) return 18;
    char *rp = realpath(".", 0);
    if (!rp) return 19;
    free(rp);
    return 42;
}
`
	requireJITHost(t)
	unit := TranslationUnit{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders(), GNU: true, Macros: []frontend.MacroOption{frontend.DefineMacro("_GNU_SOURCE")}}}
	for _, flavor := range []abi.Flavor{abi.C, abi.Go} {
		p, err := CompileProgram([]TranslationUnit{unit}, compile.TargetSpec{}, flavor)
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		assertProgramResult(t, p, "entry", 42)
	}
}
