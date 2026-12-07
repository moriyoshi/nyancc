//go:build linux && (amd64 || arm64)

package nyancc

import (
	"path/filepath"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestC23ScanfCharacterFieldWidth(t *testing.T) {
	const source = `
#include <stdio.h>
#include <string.h>
#include <wchar.h>
extern "Go" int ScanCharacters(void) {
    char bytes[4] = "ABZ";
    wchar_t wide[4] = L"ABZ";
    unsigned binary = 0;
    int n = -1;
    if (sscanf("1 x", "%b %2c", &binary, bytes) != 1 ||
        binary != 1 || strcmp(bytes, "ABZ")) return 1;
    if (swscanf(L"1 x", L"%b %2lc", &binary, wide) != 1 ||
        binary != 1 || wcscmp(wide, L"ABZ")) return 2;
    if (sscanf("x", "%2c", bytes) != 0 || strcmp(bytes, "ABZ")) return 3;
    if (sscanf("", "%2c", bytes) != EOF || strcmp(bytes, "ABZ")) return 4;
    if (sscanf("x", "%2lc", wide) != 0 || wcscmp(wide, L"ABZ")) return 5;
    if (swscanf(L"x", L"%2c", bytes) != 0 || strcmp(bytes, "ABZ")) return 6;
    if (sscanf("xy!", "%2lc%n", wide, &n) != 1 ||
        n != 2 || wcscmp(wide, L"xyZ")) return 7;
    if (swscanf(L"xy!", L"%2c%n", bytes, &n) != 1 ||
        n != 2 || strcmp(bytes, "xyZ")) return 8;
    if (sscanf("xy", "%*2c%c", bytes) != 0 || strcmp(bytes, "xyZ")) return 9;
    char input[201], output[201] = { [200] = '!' };
    memset(input, 'x', 200);
    input[200] = 0;
    if (sscanf(input, "%200c%n", output, &n) != 1 ||
        n != 200 || memcmp(input, output, 200) || output[200] != '!') return 10;
    return 0;
}
`
	unit := TranslationUnit{Source: source, Options: SourceOptions{Hosted: true, IncludeFS: StandardHeaders()}}
	for _, tc := range []struct {
		name   string
		flavor abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			program, err := CompileProgram([]TranslationUnit{unit}, compile.TargetSpec{}, tc.flavor)
			if err != nil {
				t.Fatal(err)
			}
			defer program.Close()
			assertProgramResult(t, program, "ScanCharacters", 0)
		})
	}
	t.Run("syso", func(t *testing.T) {
		dir := t.TempDir()
		options := SysoOptions{Output: filepath.Join(dir, "native"), Sysroot: sysoTestSysroot(t)}
		if err := EmitSysoPackage(t.Context(), unit, compile.TargetSpec{}, options); err != nil {
			t.Fatal(err)
		}
		runSysoCaller(t, dir, `package main
import "fixture/native"
func main() { if code := native.ScanCharacters(); code != 0 { panic(code) } }
`)
	})
}

// These cases exercise the input position and argument traversal that a C23
// scanner must preserve, including when it runs on a libc predating C23.
func TestHostedC23ScanfBinaryDirectives(t *testing.T) {
	requireJITHost(t)
	const source = `
#include <stdarg.h>
#include <stdint.h>
#include <stdio.h>
#include <wchar.h>

static int scan(const char *input, const char *format, ...) {
    va_list ap;
    va_start(ap);
    int result = vsscanf(input, format, ap);
    va_end(ap);
    return result;
}
static int wscan(const wchar_t *input, const wchar_t *format, ...) {
    va_list ap;
    va_start(ap);
    int result = vswscanf(input, format, ap);
    va_end(ap);
    return result;
}
static int fscan(FILE *stream, const char *format, ...) {
    va_list ap;
    va_start(ap);
    int result = vfscanf(stream, format, ap);
    va_end(ap);
    return result;
}
int entry(void) {
    int i = 0, count = -1;
    unsigned b = 0;
    char next = 0;
    if (sscanf("  -0b101!", "%i%n%c", &i, &count, &next) != 2 ||
        i != -5 || count != 8 || next != '!') return 1;
    if (scan("0B1101z", "%*3b%b%n%c", &b, &count, &next) != 2 ||
        b != 5 || count != 6 || next != 'z') return 2;
    if (sscanf("0b101x", "%1i%n%c", &i, &count, &next) != 2 ||
        i != 0 || count != 1 || next != 'b') return 3;
    if (wscan(L"0B101X", L"%i%n%lc", &i, &count, &(wchar_t){0}) != 2 ||
        i != 5 || count != 5) return 4;
    int8_t small = 0;
    uint_fast16_t fast = 0;
    if (sscanf("-12 0b101", "%w8d %wf16b", &small, &fast) != 2 ||
        small != -12 || fast != 5) return 9;
    struct { uint_fast16_t value; uint16_t canary; } a = { 0, 0xBEEF };
    struct { int_fast32_t value; uint32_t canary; } d = { 0, 0x87654321U };
    if (sscanf("4294967297", "%wf16u", &a.value) != 1 ||
        a.value != 4294967297UL || a.canary != 0xBEEF) return 10;
    if (wscan(L"4294967297", L"%wf32d", &d.value) != 1 ||
        d.value != 4294967297L || d.canary != 0x87654321U) return 11;
    FILE *f = tmpfile();
    if (!f) return 5;
    if (fputs("0b1101!", f) < 0 || fseek(f, 0, SEEK_SET)) { fclose(f); return 6; }
    if (fscan(f, "%i%n", &i, &count) != 1 || i != 13 || count != 6 ||
        fgetc(f) != '!') { fclose(f); return 7; }
    if (fclose(f)) return 8;
    return 0;
}
`
	for _, tc := range []struct {
		name   string
		flavor abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			p, err := CompileProgram([]TranslationUnit{{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, tc.flavor)
			if err != nil {
				t.Fatal(err)
			}
			defer p.Close()
			assertProgramResult(t, p, "entry", 0)
		})
	}
}
