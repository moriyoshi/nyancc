//go:build linux && (amd64 || arm64 || 386)

package nyancc

import (
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

// Each successful RunMain terminates the process, so run it in a child test
// process. Inherit the environment, including QEMU_LD_PREFIX on emulated hosts.
func TestHostedMain(t *testing.T) {
	skipOnILP32Host(t)
	requireJITHost(t)
	cases := []struct {
		name, source string
		args         []string
		status       int
		output       string
	}{
		{"return", `int main(void) { return 23; }`, nil, 23, ""},
		{"fallthrough", `int main(void) { }`, nil, 0, ""},
		{"argv", `int main(int argc, char **argv) {
            if (argc != 2 || argv[argc] != 0) return 91;
            if (argv[0][0] != 'p' || argv[1][0] != 'a') return 92;
            argv[0][0] = 'P'; argv[1][0] = 'A';
            argv[0] = argv[1]; argc = 1;
            return (argc == 1 && argv[0][0] == 'A') ? 0 : 93;
        }`, []string{"prog", "arg"}, 0, ""},
		{"empty_argv", `int main(int argc, char *argv[]) {
            return argc == 0 && argv[0] == 0 ? 0 : 94;
        }`, nil, 0, ""},
		{"startup_state", `#include <errno.h>
#include <fenv.h>
#include <locale.h>
void change_state(void) {
    setlocale(LC_ALL, "C.UTF-8");
    fesetround(FE_UPWARD);
    feraiseexcept(FE_INVALID);
    errno = EDOM;
}
int main(void) {
    if (errno != 0) return 91;
    if (fegetround() != FE_TONEAREST || fetestexcept(FE_ALL_EXCEPT)) return 92;
    const char *name = setlocale(LC_ALL, 0);
    return name && name[0] == 'C' && name[1] == 0 ? 0 : 93;
}`, nil, 0, ""},
		{"normal_handlers", `#include <stdlib.h>
#include <stdio.h>
#include <errno.h>
#include <fenv.h>
static char *saved_argument;
static void late(void) { printf("L"); }
static void first(void) { printf("%s", saved_argument); }
static void second(void) {
    if (errno != EDOM || fegetround() != FE_UPWARD) printf("!");
    printf("B");
    if (atexit(late)) printf("!");
}
static void quick(void) { printf("Q"); }
int main(int argc, char **argv) {
    if (argc != 2) return 98;
    saved_argument = argv[1];
    saved_argument[0] = 'A';
    if (atexit(first) || atexit(second) || at_quick_exit(quick)) return 99;
    printf("M");
    fesetround(FE_UPWARD);
    errno = EDOM;
    return 17;
}`, []string{"prog", "a"}, 17, "MBLA"},
		{"concurrent_handlers", `#include <stdlib.h>
#include <stdio.h>
#include <threads.h>
static int calls;
static void tick(void) { ++calls; }
static void report(void) { printf("%d", calls); }
static int register_handlers(void *unused) {
    for (int i = 0; i < 16; ++i)
        if (atexit(tick)) return 1;
    return 0;
}
int main(void) {
    thrd_t workers[4];
    if (atexit(report)) return 99;
    for (int i = 0; i < 4; ++i)
        if (thrd_create(&workers[i], register_handlers, 0) != thrd_success) return 98;
    for (int i = 0; i < 4; ++i) {
        int status;
        if (thrd_join(workers[i], &status) != thrd_success || status) return 97;
    }
    return 0;
}`, nil, 0, "64"},
		{"exit", `#include <stdlib.h>
#include <stdio.h>
static void handler(void) { printf("H"); }
int main(void) { if (atexit(handler)) return 99; printf("E"); exit(19); }`, nil, 19, "EH"},
		{"_Exit", `#include <stdlib.h>
#include <stdio.h>
static void handler(void) { printf("H"); fflush(stdout); }
int main(void) { if (atexit(handler)) return 99; printf("X"); fflush(stdout); _Exit(21); }`, nil, 21, "X"},
		{"quick_exit", `#include <stdlib.h>
#include <stdio.h>
static void normal(void) { printf("N"); fflush(stdout); }
static void first(void) { printf("1"); fflush(stdout); }
static void second(void) { printf("2"); fflush(stdout); }
int main(void) {
    if (atexit(normal) || at_quick_exit(first) || at_quick_exit(second)) return 99;
    quick_exit(22);
}`, nil, 22, "21"},
	}
	if helper := os.Getenv("NYANCC_MAIN_TEST_CASE"); helper != "" {
		for _, tc := range cases {
			for _, flavor := range []struct {
				name  string
				value abi.Flavor
			}{{"C", abi.C}, {"Go", abi.Go}} {
				if helper != tc.name+"/"+flavor.name {
					continue
				}
				p, err := CompileProgram([]TranslationUnit{{Source: tc.source + "\n", Options: SourceOptions{Hosted: true, IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, flavor.value)
				if err != nil {
					t.Fatal(err)
				}
				defer p.Close()
				if tc.name == "startup_state" {
					runtime.LockOSThread()
					defer runtime.UnlockOSThread()
					if _, err := p.Call("change_state"); err != nil {
						t.Fatal(err)
					}
				}
				if err := p.RunMain(tc.args); err != nil {
					t.Fatal(err)
				}
				t.Fatal("RunMain returned after running main")
			}
		}
		t.Fatalf("unknown helper case %q", helper)
	}
	for _, tc := range cases {
		for _, flavor := range []string{"C", "Go"} {
			t.Run(tc.name+"/"+flavor, func(t *testing.T) {
				cmd := exec.Command(os.Args[0], "-test.run=^TestHostedMain$")
				cmd.Env = append(os.Environ(), "NYANCC_MAIN_TEST_CASE="+tc.name+"/"+flavor)
				output, err := cmd.CombinedOutput()
				status := 0
				if err != nil {
					if exit, ok := err.(*exec.ExitError); ok {
						status = exit.ExitCode()
					} else {
						t.Fatal(err)
					}
				}
				if status != tc.status || string(output) != tc.output {
					t.Fatalf("status = %d, output = %q; want status %d, output %q", status, output, tc.status, tc.output)
				}
			})
		}
	}
}

func TestHostedMainRejectsInvalidEntry(t *testing.T) {
	requireJITHost(t)
	cases := []struct {
		name, source string
		args         []string
	}{
		{"missing", `int other(void) { return 0; }`, nil},
		{"wrong_result", `void main(void) { }`, nil},
		{"wrong_parameters", `int main(int x) { return x; }`, nil},
		{"embedded_nul", `int main(void) { return 0; }`, []string{"bad\x00arg"}},
	}
	if helper := os.Getenv("NYANCC_MAIN_INVALID_CASE"); helper != "" {
		for _, tc := range cases {
			if helper != tc.name {
				continue
			}
			p, err := CompileProgram([]TranslationUnit{{Source: tc.source + "\n", Options: SourceOptions{Hosted: true}}}, compile.TargetSpec{}, abi.C)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			if err := p.RunMain(tc.args); err == nil {
				t.Fatal("RunMain unexpectedly returned nil")
			}
			fmt.Print("rejected")
			os.Exit(0)
		}
		t.Fatalf("unknown helper case %q", helper)
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.Command(os.Args[0], "-test.run=^TestHostedMainRejectsInvalidEntry$")
			cmd.Env = append(os.Environ(), "NYANCC_MAIN_INVALID_CASE="+tc.name)
			output, err := cmd.CombinedOutput()
			if err != nil || string(output) != "rejected" {
				t.Fatalf("invalid entry was not rejected: output = %q, error = %v", output, err)
			}
		})
	}
}

func TestHostedPredefinedMacro(t *testing.T) {
	requireJITHost(t)
	for _, hosted := range []bool{false, true} {
		t.Run(fmt.Sprint(hosted), func(t *testing.T) {
			source := "int value(void) { return __STDC_HOSTED__; }\n"
			p, err := CompileProgram([]TranslationUnit{{Source: source, Options: SourceOptions{Hosted: hosted}}}, compile.TargetSpec{}, abi.C)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			var want int32
			if hosted {
				want = 1
			}
			assertProgramResult(t, p, "value", want)
		})
	}
}
