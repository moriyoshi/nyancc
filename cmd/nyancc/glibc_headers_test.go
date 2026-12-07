package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// glibc's own headers with nyancc (docs/IMPLEMENTATION_DEFINED.md, "glibc
// headers"): -std=gnu23, because Linux's uapi headers use GNU extensions, and
// the multiarch include directory next to /usr/include. The tests skip when
// the host has no glibc development headers.

func glibcIncludeDirs(t *testing.T, arch string) []string {
	t.Helper()
	if _, err := os.Stat("/usr/include/stdio.h"); err != nil {
		t.Skip("no glibc development headers in /usr/include")
	}
	triple := map[string]string{"arm64": "aarch64-linux-gnu", "amd64": "x86_64-linux-gnu"}[arch]
	multiarch := filepath.Join("/usr/include", triple)
	if _, err := os.Stat(filepath.Join(multiarch, "bits")); err != nil {
		t.Skipf("no glibc headers for %s (%s): the headers of another architecture cannot be used for it", arch, multiarch)
	}
	return []string{"/usr/include", multiarch}
}

const glibcProgram = `
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <unistd.h>
#include <sys/types.h>
#include <sys/stat.h>
#include <fcntl.h>
#include <time.h>
#include <signal.h>
#include <wchar.h>
#include <locale.h>
#include <ctype.h>
#include <stdarg.h>
#include <sys/time.h>
#include <sys/wait.h>
#include <pthread.h>
#include <errno.h>
#include <setjmp.h>
#include <sys/prctl.h>

static int fmt(char *buf, const char *format, ...) {
	va_list ap;
	va_start(ap, format);
	int n = vsnprintf(buf, 32, format, ap);
	va_end(ap);
	return n;
}

int main(void) {
	struct stat st;
	struct timespec ts;
	struct timeval tv;
	sigset_t set;
	char buf[32];
	sigemptyset(&set);
	if (stat("/", &st) != 0 || !S_ISDIR(st.st_mode)) return 1;
	if (clock_gettime(CLOCK_MONOTONIC, &ts) != 0 || gettimeofday(&tv, 0) != 0) return 2;
	if (fmt(buf, "%d-%s", 7, "x") != 3 || strcmp(buf, "7-x")) return 3;
	if (getpid() <= 0 || strnlen("abc", 2) != 2) return 4;
	/* Units that bind the C library through nyancc's library sources: the
	   types of glibc's headers must be compatible with them. */
	struct sigaction sa;
	memset(&sa, 0, sizeof sa);
	sa.sa_handler = SIG_IGN;
	if (sigaction(SIGUSR1, &sa, 0) != 0) return 5;
	jmp_buf jb;
	if (setjmp(jb) == 0) longjmp(jb, 1);
	FILE *f = fopen("/dev/null", "w");
	if (!f || fprintf(f, "%d", 1) != 1 || fclose(f) != 0) return 6;
	struct tm tm;
	time_t t = 0;
	if (!gmtime_r(&t, &tm) || tm.tm_year != 70) return 7;
	return 0;
}
`

func TestGlibcHeadersCompile(t *testing.T) {
	skipOnILP32Host(t)
	for _, arch := range []string{"arm64", "amd64"} {
		if arch != runtime.GOARCH {
			// Another architecture's glibc headers are only on the host in a
			// multiarch installation; glibcIncludeDirs skips otherwise.
		}
		dirs := glibcIncludeDirs(t, arch)
		dir := t.TempDir()
		src := filepath.Join(dir, "g.c")
		if err := os.WriteFile(src, []byte(glibcProgram), 0o644); err != nil {
			t.Fatal(err)
		}
		for _, form := range []struct {
			name string
			args []string
		}{
			{"isystem", []string{"-isystem", dirs[0], "-isystem", dirs[1]}},
			{"idirafter", []string{"-idirafter", dirs[1], "-idirafter", dirs[0]}},
		} {
			t.Run(arch+"/"+form.name, func(t *testing.T) {
				args := append([]string{"-c", "-std=gnu23", "-target", arch, "-o", filepath.Join(dir, "g.o")}, form.args...)
				if _, stderr, status := runCLI(t, append(args, src)...); status != 0 {
					t.Fatalf("status %d: %s", status, stderr)
				}
			})
		}
	}
}

// The multi-diagnostic claim of the documentation: strict C23 with glibc's
// headers fails, naming the GNU extension of the Linux headers.
func TestGlibcHeadersNeedGNU(t *testing.T) {
	dirs := glibcIncludeDirs(t, runtime.GOARCH)
	dir := t.TempDir()
	src := filepath.Join(dir, "g.c")
	if err := os.WriteFile(src, []byte(glibcProgram), 0o644); err != nil {
		t.Fatal(err)
	}
	_, stderr, status := runCLI(t, "-c", "-std=c23", "-o", filepath.Join(dir, "g.o"), "-isystem", dirs[0], "-isystem", dirs[1], src)
	if status == 0 || !strings.Contains(stderr, "macro parameter list") {
		t.Fatalf("status %d: %s", status, stderr)
	}
}

// A program that includes only ISO headers with glibc's directories in
// strict mode still works: __STRICT_ANSI__ hides the POSIX names in glibc.
func TestGlibcHeadersStrictISO(t *testing.T) {
	dirs := glibcIncludeDirs(t, runtime.GOARCH)
	dir := t.TempDir()
	src := filepath.Join(dir, "g.c")
	program := "#include <stdio.h>\n#include <stdlib.h>\n#include <string.h>\n#include <time.h>\nstatic int random(void) { return 4; }\nint main(void) { return random() - 4; }\n"
	if err := os.WriteFile(src, []byte(program), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, stderr, status := runCLI(t, "-c", "-std=c23", "-o", filepath.Join(dir, "g.o"), "-isystem", dirs[0], "-isystem", dirs[1], src); status != 0 {
		t.Fatalf("status %d: %s", status, stderr)
	}
}
