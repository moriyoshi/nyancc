package nyancc

import (
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"testing/fstest"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

// Shared helpers of the round-6 robustness work: a compiler must return an
// error or compile on any input; it must not panic, hang, or exhaust memory.

// layeredFS looks a name up in the caller's files first, then in the bundled
// standard headers.
type layeredFS struct {
	user fstest.MapFS
	std  fs.FS
}

func (l layeredFS) Open(name string) (fs.File, error) {
	if f, err := l.user.Open(name); err == nil {
		return f, nil
	}
	return l.std.Open(name)
}

func robustOptions(files map[string]string, hosted bool) SourceOptions {
	m := fstest.MapFS{}
	for name, data := range files {
		m[name] = &fstest.MapFile{Data: []byte(data)}
	}
	return SourceOptions{Name: "main.c", IncludeFS: layeredFS{user: m, std: StandardHeaders()}, Hosted: hosted,
		Warning: func(string) {}}
}

// robustFront runs the whole front end (preprocessing, parsing, semantic
// analysis, static-object layout) without lowering or executing.
func robustFront(source string, files map[string]string, hosted bool) error {
	_, err := translateIntUnitForTarget(TranslationUnit{Source: source, Options: robustOptions(files, hosted)}, "arm64")
	return err
}

// robustCompile also lowers the program through nyanjit and binds it to
// executable memory. The program is returned for the caller to run and close.
func robustCompile(source string, files map[string]string, hosted bool) (*Program, error) {
	return CompileProgram([]TranslationUnit{{Source: source, Options: robustOptions(files, hosted)}}, compile.TargetSpec{}, abi.C)
}

var errRobustTooBig = errors.New("robust: skipped")

// robustSeeds are small valid programs covering many language areas. They seed
// both the native fuzz targets and the mutation fuzzer.
var robustSeeds = []string{
	"int f(void){return 0;}\n",
	"int f(void){int x=0;for(int i=0;i<10;i++){x+=i;}return x;}\n",
	"struct P{int a;double b;char c[3];};\nstatic struct P p={1,2.5,{'a','b'}};\nint f(void){return p.a+(int)p.b+p.c[1];}\n",
	"#define SQ(x) ((x)*(x))\n#define CAT(a,b) a##b\n#define STR(x) #x\n#define V(...) __VA_OPT__(f(__VA_ARGS__))\nint CAT(f,)(void){return SQ(3)+sizeof(STR(abc));}\n",
	"#include \"a.h\"\nint f(void){return A_VALUE;}\n",
	"#if defined(__STDC__) && (1<<3)==8 && __has_include(\"a.h\")\nint f(void){return 1;}\n#else\n#error no\n#endif\n",
	"#include <stdio.h>\n#include <string.h>\nint f(void){char b[16];snprintf(b,sizeof b,\"%d-%s\",42,\"x\");return (int)strlen(b);}\n",
	"const unsigned char d[]={\n#embed \"data.bin\" limit(4)\n};\nint f(void){return sizeof d;}\n",
	"_Static_assert(sizeof(int)==4&&_Alignof(long)==8,\"m\");\nenum E{A=1,B=A<<4,C=B|3};\nint f(void){return C;}\n",
	"int f(void){_BitInt(24) x=0x7fffff;unsigned _BitInt(7) y=127uwb;return (int)(x+y)>>3;}\n",
	"int f(void){double x=0x1.8p1+1e-3L+.5f;float y=1.5f;long double z=3.25L;return (int)(x+y+z);}\n",
	"int f(void){const char *s=\"a\\n\\x41\\101\\u00e9\"; char c='\\'';wchar_t w=L'x';return s[0]+c+w;}\n",
	"typedef struct N{struct N*next;int v;}N;\nint f(void){N a={0,3},b={&a,4};return b.next->v+b.v;}\n",
	"struct B{unsigned a:3;int b:5;_Bool c:1;};\nint f(void){struct B x={7,-3,1};return x.a+x.b+x.c;}\n",
	"int f(void){int a[3][4]={{1,2},{3}};int n=sizeof a/sizeof a[0];int v[n];v[0]=a[1][0];return v[0]+n;}\n",
	"int f(void){int x=5;switch(x){case 1:return 1;case 5:x++;[[fallthrough]];default:return x;}}\n",
	"#include <stdarg.h>\nint s(int n,...){va_list ap;va_start(ap,n);int t=0;for(int i=0;i<n;i++)t+=va_arg(ap,int);va_end(ap);return t;}\nint f(void){return s(3,1,2,3);}\n",
	"int f(void){return _Generic(1.0f,float:1,double:2,default:3)+(int)_Alignof(max_align_t)*0;}\n",
	"constexpr int K=3*4;\nconstexpr unsigned long M=1ul<<40;\nint f(void){typeof(K) a=K;auto b=a+1;return (int)(M>>38)+b;}\n",
	"_Atomic int g;\n_Thread_local int t;\nint f(void){__atomic_store_n(&g,3,5);g+=2;t=g;return t;}\n",
	"#include <stdckdint.h>\nint f(void){int r;bool o=ckd_add(&r,2147483647,1);return o+r*0;}\n",
	"int g(int(*p)(int),int x){return p(x);}\nstatic int h(int x){return x*2;}\nint f(void){return g(h,21);}\n",
	"#define X 1\n#undef X\n#define X(a) a\n#pragma pack(push,1)\nstruct Q{char a;int b;};\n#pragma pack(pop)\n#line 100 \"z.c\"\nint f(void){return X(sizeof(struct Q));}\n",
	"int f(void){_Complex double c=1.0+2.0*I;return (int)(__real__ c+__imag__ c);}\n",
	"int f(void){union{int i;float f;}u={.f=1.0f};return u.i!=0;}\n",
	"int f(void){alignas(32) char buf[8];return (int)(((unsigned long)buf)&31);}\n",
	"int f(void){goto end;end:return 0;}\n",
	"int f(void){char s[]=\"hello\";return sizeof s+s[1];}\n",
	"#define A B\n#define B A\nint f(void){int A=3;return B;}\n",
	"int f(void){int i=0;do{i++;}while(i<5);while(i)i--;return i?1:2;}\n",
	"void *memcpy(void*,const void*,unsigned long);int f(void){int a=3,b=0;memcpy(&b,&a,4);return b;}\n",
}

var robustSeedFiles = map[string]string{
	"a.h":      "#pragma once\n#define A_VALUE 7\n",
	"data.bin": "\x01\x02\x03\x04\x05\x06",
}

// robustInclude renders a diagnostic-safe summary of an error.
func robustTrim(s string) string {
	if len(s) > 200 {
		s = s[:200] + "..."
	}
	return strings.ReplaceAll(s, "\n", " ")
}

func robustDescribe(v any) string { return robustTrim(fmt.Sprint(v)) }
