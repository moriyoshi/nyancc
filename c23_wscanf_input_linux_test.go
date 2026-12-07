//go:build linux && (amd64 || arm64)

package nyancc

import (
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

func TestC23WideScanfInput(t *testing.T) {
	requireJITHost(t)
	source := c23WscanfInputImplementation + `
int entry(void) {
    struct __nyancc_wscan_input in;
    wint_t c;
    __nyancc_wscan_input_string(&in, L"A\u3042");
    if (__nyancc_wscan_input_get(&in) != L'A' || in.consumed != 1) return 1;
    c = __nyancc_wscan_input_get(&in);
    if (c != L'\u3042' || in.consumed != 2) return 2;
    if (!__nyancc_wscan_input_unget(&in, c) || in.consumed != 1) return 3;
    if (__nyancc_wscan_input_unget(&in, c) || __nyancc_wscan_input_get(&in) != c) return 4;
    if (__nyancc_wscan_input_get(&in) != WEOF || in.consumed != 2) return 5;
    if (__nyancc_wscan_input_unget(&in, WEOF)) return 6;
    FILE *f = tmpfile();
    if (!f) return 7;
    if (fputwc(L'X', f) == WEOF || fputwc(L'Y', f) == WEOF || fseek(f, 0, SEEK_SET)) return 8;
    __nyancc_wscan_input_stream(&in, f);
    c = __nyancc_wscan_input_get(&in);
    if (c != L'X' || !__nyancc_wscan_input_unget(&in, c) || in.consumed != 0) return 9;
    if (__nyancc_wscan_input_get(&in) != L'X' || __nyancc_wscan_input_get(&in) != L'Y') return 10;
    if (__nyancc_wscan_input_get(&in) != WEOF || in.consumed != 2) return 11;
    if (fclose(f)) return 12;
    unsigned long long value = 99;
    __nyancc_wscan_input_string(&in, L"  -0b101!");
    if (__nyancc_wscan_integer(&in, 100, 0, &value) != 1 || value != 0ULL - 5 || in.consumed != 8 || __nyancc_wscan_input_get(&in) != L'!') return 13;
    __nyancc_wscan_input_string(&in, L"0b101");
    if (__nyancc_wscan_integer(&in, 1, 0, &value) != 1 || value != 0 || __nyancc_wscan_input_get(&in) != L'b') return 14;
    __nyancc_wscan_input_string(&in, L"0bx"); value = 99;
    if (__nyancc_wscan_integer(&in, 100, 0, &value) != 0 || value != 99 || __nyancc_wscan_input_get(&in) != L'x') return 15;
    __nyancc_wscan_input_string(&in, L"");
    if (__nyancc_wscan_integer(&in, 100, 2, &value) != -1) return 16;
    f = tmpfile(); if (!f) return 17;
    if (fputws(L"0b101!", f) < 0 || fseek(f, 0, SEEK_SET)) return 18;
    __nyancc_wscan_input_stream(&in, f);
    if (__nyancc_wscan_integer(&in, 100, 0, &value) != 1 || value != 5 || in.consumed != 5 || fgetwc(f) != L'!') return 19;
    if (fclose(f)) return 20;
    return 0;
}
`
	p, err := CompileProgram([]TranslationUnit{{Source: source, Options: SourceOptions{IncludeFS: StandardHeaders()}}}, compile.TargetSpec{}, abi.C)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	assertProgramResult(t, p, "entry", 0)
}
