package nyancc

import (
	"github.com/nyanjit/nyancc/internal/frontend"
	"strings"
	"testing"
)

// Native fuzz targets. `go test -fuzz=FuzzRobustX` explores; a plain
// `go test` replays the seeds below and testdata/fuzz.

func robustAddSeeds(f *testing.F, n int) {
	for i, s := range robustSeeds {
		if n > 0 && i >= n {
			break
		}
		f.Add(s)
		// A source without its final newline is accepted; seed that form too.
		if stripped := strings.TrimSuffix(s, "\n"); stripped != s {
			f.Add(stripped)
		}
	}
}

func FuzzRobustPreprocessor(f *testing.F) {
	robustAddSeeds(f, 0)
	f.Add("#define F(x,...) x##__VA_ARGS__ #x\nF(1,2)F(F)F(\n#include \"a.h\"\n")
	f.Add("#include \"self.h\"\n")
	f.Add("#if 1/0\n#elif (1?2:(3,4))\n#endif\n#if __has_embed(\"data.bin\") && __has_include(<stdio.h>)\n#endif\n")
	f.Fuzz(func(t *testing.T, src string) {
		files := map[string]string{"a.h": robustSeedFiles["a.h"], "data.bin": robustSeedFiles["data.bin"], "self.h": "#include \"self.h\"\n"}
		_, _, _ = frontend.PreprocessSourceMap(src, robustOptions(files, true), frontend.TargetFor("arm64"))
	})
}

func FuzzRobustFrontEnd(f *testing.F) {
	robustAddSeeds(f, 0)
	f.Fuzz(func(t *testing.T, src string) {
		_ = robustFront(src, robustSeedFiles, true)
	})
}

func FuzzRobustConstExpr(f *testing.F) {
	for _, e := range []string{"1", "1<<3", "-1>>1", "sizeof(int)*2", "(char)300", "1?2:3", "0x7fffffffffffffffLL+1", "1/0", "1%0",
		"(1,2)", "~0u>>1", "'a'+'b'", "1.5>2", "(_BitInt(8))1+2wb", "_Alignof(long)", "__builtin_offsetof(struct{int a;char b;},b)", "(long)&((int*)0)[3]",
		"1.0/3==0.33", "2147483647+1", "9223372036854775807ll*2", "-9223372036854775807ll-1 / -1", "1<<63", "1<<-1", "1<<64", "(unsigned char)-1<<40"} {
		f.Add(e)
	}
	f.Fuzz(func(t *testing.T, e string) {
		if len(e) > 512 {
			return
		}
		for _, form := range []string{
			"_Static_assert((%s),\"\");\n",
			"enum{E=(%s)};\n",
			"int a[(%s)];\n",
			"constexpr long long k=(%s);\n",
			"struct S{int b:(%s);};\n",
			"#if (%s)\n#endif\n",
			"int f(void){switch(0){case (%s):;}return 0;}\n",
			"int f(void){return (%s);}\n",
		} {
			_ = robustFront(strings.Replace(form, "%s", e, 1), nil, true)
		}
	})
}

func FuzzRobustNumbers(f *testing.F) {
	for _, s := range []string{"0", "123", "0x1f", "0b101", "017", "1u", "1ull", "1wb", "1uwb", "0x1p3", "1e10", "1.5f", "1.5L", ".5", "1e", "0x", "0b2", "08",
		"18446744073709551616", "0xffffffffffffffffffff", "1e99999", "0x1p-99999", "1.0e-999999999999", "123wbx", "1'000", "0x1.8p+1f", "1dd", "1.5df", "1_f", "99999999999999999999wb"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		tokens, err := frontend.LexSourceFile(s, 0)
		if err != nil {
			return
		}
		for _, tok := range tokens {
			if tok.Kind != frontend.PpNumber {
				continue
			}
			_, _, _ = frontend.ParseIntLiteral(tok)
			_, _, _ = frontend.ParseFloatLiteral(tok)
		}
		// The same text as an initializer exercises the full pipeline.
		if len(s) < 256 {
			_ = robustFront("long double x = "+s+";\n_BitInt(64) y = "+s+";\nint a[] = {"+s+"};\n", nil, true)
		}
	})
}

func FuzzRobustIncludeEmbed(f *testing.F) {
	for _, s := range []string{"a.h", "data.bin", "../a.h", "/etc/passwd", "", ".", "..", "a.h/", "//", "./a.h", "sub/../a.h", "self.h", "\x00", "a\\b", "nonexistent",
		"stdio.h", "stdint.h", "-"} {
		f.Add(s, "limit(3)")
	}
	f.Add("data.bin", "limit(99999999999999999999)")
	f.Add("data.bin", "prefix(0,) suffix(,0) if_empty(1) limit(1+1)")
	f.Add("data.bin", "unknown::param(1) __limit__(2)")
	f.Fuzz(func(t *testing.T, name, params string) {
		if strings.ContainsAny(name, "\n\r\"") || len(name) > 300 || len(params) > 300 {
			return
		}
		files := map[string]string{"a.h": robustSeedFiles["a.h"], "data.bin": robustSeedFiles["data.bin"], "self.h": "#include \"self.h\"\n"}
		for _, form := range []string{
			"#include \"" + name + "\"\n",
			"#include <" + name + ">\n",
			"const unsigned char d[]={\n#embed \"" + name + "\" " + params + "\n};\n",
			"const unsigned char d[]={\n#embed <" + name + "> " + params + "\n};\n",
			"#if __has_embed(\"" + name + "\" " + params + ")\n#endif\n#if __has_include(\"" + name + "\")\n#endif\n",
		} {
			_, _, _ = frontend.PreprocessSourceMap(form, robustOptions(files, true), frontend.TargetFor("arm64"))
		}
	})
}

// FuzzRobustCompile takes a program through preprocessing, parsing, lowering
// and binding to executable memory, without running it.
func FuzzRobustCompile(f *testing.F) {
	robustAddSeeds(f, 0)
	f.Fuzz(func(t *testing.T, src string) {
		if len(src) > 1<<14 {
			return
		}
		requireJITHost(t)
		prog, err := robustCompile(src, robustSeedFiles, true)
		if err == nil {
			prog.Close()
		}
	})
}
