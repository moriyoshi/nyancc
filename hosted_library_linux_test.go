//go:build linux && (amd64 || arm64 || 386)

package nyancc

import (
	"strings"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestHostedC23BinaryInputAndErrno(t *testing.T) {
	const source = `
#include <errno.h>
#include <inttypes.h>
#include <stdio.h>
#include <stdlib.h>

static FILE **stream = &stdout;
static long (*parse)(const char *, char **, int) = strtol;

int entry(void) {
    int integer;
    unsigned binary;
    char *end;
    if (sscanf("0b101010 0B101010", "%i %b", &integer, &binary) != 2) return 1;
    if (integer != 42 || binary != 42) return 2;
    if (parse("0b101010x", &end, 0) != 42 || *end != 'x') return 3;
    if (strtoumax("0b101010", 0, 2) != 42) return 4;
    if (wcstoimax(L"0B101010", 0, 0) != 42) return 5;
    if (!*stream || *stream != stdout) return 6;
    errno = 0;
    parse("99999999999999999999999999999", 0, 10);
    if (errno != ERANGE) return 7;
    return 42;
}
`
	for _, convention := range []abi.Flavor{abi.C, abi.Go} {
		unit := TranslationUnit{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}
		p, err := CompileProgram([]TranslationUnit{unit}, compile.TargetSpec{}, convention)
		if err != nil {
			t.Fatal(err)
		}
		defer p.Close()
		assertProgramResult(t, p, "entry", 42)
	}
}

func TestHostedBindingsRespectDeclarations(t *testing.T) {
	for _, tc := range []struct {
		source string
		err    string
	}{
		{"int strlen(int); int entry(void) { return strlen(5); }\n", `undefined function "strlen"`},
		{"extern int stdout; int entry(void) { return stdout; }\n", `undefined object "stdout"`},
	} {
		_, err := CompileProgram([]TranslationUnit{{Source: tc.source}}, compile.TargetSpec{}, abi.C)
		if err == nil || !strings.Contains(err.Error(), tc.err) {
			t.Fatalf("got %v, want %q", err, tc.err)
		}
	}

	const implementation = `
static int return_42(const char *s) { return 42; }
unsigned long address(void) { return (unsigned long)return_42; }
`
	p, err := CompileProgram([]TranslationUnit{{Source: implementation}}, compile.TargetSpec{}, abi.C)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	address, err := p.Call("address")
	if err != nil {
		t.Fatal(err)
	}

	const source = `
#include <stdlib.h>
int entry(void) { return atoi("19"); }
`
	unit := TranslationUnit{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}
	override := NativeSymbols{Functions: map[string]uintptr{"atoi": address}}
	q, err := CompileProgramWithSymbols([]TranslationUnit{unit}, compile.TargetSpec{}, abi.Go, override)
	if err != nil {
		t.Fatal(err)
	}
	defer q.Close()
	assertProgramResult(t, q, "entry", 42)
}
