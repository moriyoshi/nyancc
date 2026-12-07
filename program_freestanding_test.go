package nyancc

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/backend/execution"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestRunFreestanding(t *testing.T) {
	requireJITHost(t)
	tests := []struct {
		name, source string
		args         []string
		want         int
	}{
		{"int void", "int _start(void) { return -7; }", nil, -7},
		{"void void", "void _start(void) {}", nil, 0},
		{"static and thread local", "static int x = 30; static _Thread_local int y = 12; int _start(void) { return x + y; }", nil, 42},
		{"arguments", "int _start(int argc, char **argv) { return argc == 2 && argv[2] == 0 && argv[0][0] == 'p' && argv[1][0] == 'x' ? 42 : 3; }", []string{"prog", "x"}, 42},
		{"empty arguments", "int _start(int argc, char **argv) { return argc == 0 && argv[0] == 0 ? 12 : 1; }", nil, 12},
		{"void arguments", "void _start(int argc, char **argv) { (void)argc; (void)argv; }", []string{"p"}, 0},
		{"large automatic frame", `int _start(int argc, char **argv) {
    unsigned char buffer[8192] = {};
    int variable[argc + 20] = {};
    buffer[8191] = 19;
    variable[argc + 19] = 23;
    if (argc != 2 || argv[2] || argv[1][0] != 'x' || buffer[0] || variable[0]) return 1;
    return buffer[8191] + variable[argc + 19];
}`, []string{"p", "x"}, 42},
	}
	for _, convention := range []abi.Flavor{abi.C, abi.Go} {
		for _, tc := range tests {
			t.Run(fmt.Sprintf("%s/%v", tc.name, convention), func(t *testing.T) {
				p, err := CompileProgram([]TranslationUnit{{Source: tc.source + "\n"}}, compile.TargetSpec{}, convention)
				if err != nil {
					t.Fatal(err)
				}
				defer p.Close()
				if !p.HasFreestandingEntry() {
					t.Fatal("missing _start")
				}
				got, err := p.RunFreestanding(tc.args)
				if err != nil || got != tc.want {
					t.Fatalf("RunFreestanding = %d, %v; want %d", got, err, tc.want)
				}
			})
		}
	}
}

func TestRunFreestandingValidation(t *testing.T) {
	requireJITHost(t)
	for _, tc := range []struct{ source, message string }{
		{"int main(void) { return 0; }", "external definition"},
		{"static int _start(void) { return 0; }", "external definition"},
		{"long _start(void) { return 0; }", "must take"},
		{"int _start(int x) { return x; }", "must take"},
		{"int _start(int x, ...) { return x; }", "must take"},
	} {
		p, err := CompileProgram([]TranslationUnit{{Source: tc.source + "\n"}}, compile.TargetSpec{}, abi.C)
		if err != nil {
			t.Fatal(err)
		}
		_, err = p.RunFreestanding(nil)
		if err == nil || !strings.Contains(err.Error(), tc.message) {
			t.Fatalf("%s: got %v", tc.source, err)
		}
		p.Close()
		if _, err := p.RunFreestanding(nil); !errors.Is(err, execution.ErrClosed) {
			t.Fatalf("closed: %v", err)
		}
	}
	p, err := CompileProgram([]TranslationUnit{{Source: "int _start(void) { return 0; } int main(void) { return 1; }\n"}}, compile.TargetSpec{}, abi.C)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if p.mainEntry != "" {
		t.Fatal("freestanding startup generated hosted main startup")
	}
	if _, err := p.RunFreestanding([]string{"bad\x00arg"}); err == nil {
		t.Fatal("accepted NUL argument")
	}
}
