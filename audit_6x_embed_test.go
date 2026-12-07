package nyancc

import (
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
	"testing"
	"testing/fstest"
)

func a6xRunFS(t *testing.T, source string, fs fstest.MapFS, want int32) {
	t.Helper()
	requireJITHost(t)
	for _, tc := range []struct {
		name string
		abi  abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			prog, err := CompileProgram([]TranslationUnit{{Source: source, Options: SourceOptions{IncludeFS: fs, Name: "main.c"}}}, compile.TargetSpec{}, tc.abi)
			if err != nil {
				t.Fatal(err)
			}
			defer prog.Close()
			assertProgramResult(t, prog, "f", want)
		})
	}
}

// 6.10.4 examples: non-array initialization, limit with macro expansion,
// prefix/suffix with a continued directive line and if_empty with limit(0).
func TestAudit6xEmbedStandardExamples(t *testing.T) {
	fs := fstest.MapFS{
		"i.dat":    {Data: []byte{200}},
		"s.dat":    {Data: []byte{1, 2, 3, 4, 5, 6, 7, 8, 9}},
		"jump.wav": {Data: []byte("RIFFxxxxWAVE")},
		"sh.glsl":  {Data: []byte("abc")},
		"empty":    {},
	}
	a6xRunFS(t, `
#define TWO_PLUS_TWO 2+2
#define SHADER_TARGET "sh.glsl"
int f(void) {
	int i = {
#embed "i.dat"
	};
	int i2 =
#embed "i.dat"
	;
	struct s { double a, b, c; struct { double e, f, g; }; double h, i, j; };
	struct s x = {
#embed "s.dat"
	};
	const char sig[] = {
#embed "jump.wav" limit(TWO_PLUS_TWO)
	};
	static_assert(sizeof sig == 4);
	const char whl[] = {
#embed SHADER_TARGET                                 \
	prefix(0xEF, 0xBB, 0xBF, ) /* UTF-8 BOM */ \
	suffix(,)
	0
	};
	const char ew[] = {
#embed "empty" prefix(1,) suffix(,2) if_empty(7)
	};
	int r =
#embed "jump.wav" limit(0) prefix(1) if_empty(0)
	;
	int ok = i == 200 && i2 == 200 && x.a == 1 && x.e == 4 && x.i == 8 && x.j == 9 && x.h == 7;
	ok = ok && sig[0] == 'R' && sig[3] == 'F' && sizeof whl == 7 && (unsigned char)whl[0] == 0xEF && whl[6] == 0;
	ok = ok && sizeof ew == 1 && ew[0] == 7 && r == 0;
	return ok;
}
`, fs, 1)
}
