package nyancc

import (
	"bufio"
	"crypto/sha1"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"math/rand"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The mutation fuzzer is a parent/child pair. The parent (TestRobustMutate,
// enabled by NYANCC_ROBUST_N) generates deterministic cases and feeds them to a
// child process (TestRobustChild) that compiles each one under a memory
// watchdog. The parent enforces a per-case timeout and restarts the child after
// a hang, crash or blow-up, so one bad case never ends the run.
//
//	NYANCC_ROBUST_N=100000 NYANCC_ROBUST_SEED=1 NYANCC_ROBUST_OUT=/dir go test -run TestRobustMutate -timeout 0 .
//
// NYANCC_ROBUST_RUN=1 additionally lowers and binds accepted programs and runs
// their f; NYANCC_ROBUST_RUN=compile stops before running them. Crashes while
// running mutated programs are mostly undefined behaviour in the mutant.

type robustCase struct {
	Name  string
	Src   string
	Files map[string]string `json:"-"`
	Run   bool
}

const (
	robustCaseTimeout = 5 * time.Second
	robustMemLimit    = 3 << 30
)

func robustDictionary() []string {
	return []string{"{", "}", "(", ")", "[", "]", ";", ",", "#", "##", "...", ":", "::", "?", "<", ">", "\"", "'", "\\", "\n", "/*", "//",
		"sizeof", "_Alignof", "alignas(", "_BitInt(", "unsigned", "struct", "union", "enum", "typedef", "static", "extern", "const", "volatile",
		"__VA_ARGS__", "__VA_OPT__(", "#define X X\n", "#include \"a.h\"\n", "#embed \"data.bin\"\n", "defined", "_Generic(", "typeof(", "constexpr", "auto",
		"99999999999999999999", "0x7fffffffffffffff", "-1", "1<<63", "18446744073709551615u", "0", "1.0e999", "1wb", "'\\0'", "\"\\x\"", "\x00", "\xff\xfe", "\xc0\x80",
		"_Static_assert(", "goto", "switch", "case", "default:", "return", "[[", "]]", "__attribute__((", "_Atomic(", "_Complex", "va_arg(", "...)", "%:", "<:", "??/", "$", "@", "`"}
}

// robustTokens splits C text into identifier, number, string, punctuation and
// whitespace pieces; concatenating the pieces reproduces the input.
func robustTokens(s string) []string {
	var out []string
	for i := 0; i < len(s); {
		j := i + 1
		c := s[i]
		switch {
		case c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.':
			for j < len(s) && (s[j] == '_' || s[j] == '.' || s[j] >= 'a' && s[j] <= 'z' || s[j] >= 'A' && s[j] <= 'Z' || s[j] >= '0' && s[j] <= '9') {
				j++
			}
		case c == '"' || c == '\'':
			for j < len(s) && s[j] != c && s[j] != '\n' {
				if s[j] == '\\' && j+1 < len(s) {
					j++
				}
				j++
			}
			if j < len(s) && s[j] == c {
				j++
			}
		case c == ' ' || c == '\t' || c == '\n':
			for j < len(s) && (s[j] == ' ' || s[j] == '\t' || s[j] == '\n') {
				j++
			}
		}
		out = append(out, s[i:j])
		i = j
	}
	return out
}

func robustMutate(r *rand.Rand, src string, dict []string) string {
	toks := robustTokens(src)
	if len(toks) == 0 {
		return src
	}
	n := 1 + r.Intn(3)
	for k := 0; k < n; k++ {
		i := r.Intn(len(toks))
		switch r.Intn(12) {
		case 0: // delete a token
			toks = append(toks[:i], toks[i+1:]...)
		case 1: // duplicate
			toks = append(toks[:i+1], toks[i:]...)
		case 2: // swap with a neighbour
			if i+1 < len(toks) {
				toks[i], toks[i+1] = toks[i+1], toks[i]
			}
		case 3, 4: // insert a dictionary token
			d := dict[r.Intn(len(dict))]
			toks = append(toks[:i], append([]string{d}, toks[i:]...)...)
		case 5: // replace with a dictionary token
			toks[i] = dict[r.Intn(len(dict))]
		case 6: // flip a byte in a token
			b := []byte(toks[i])
			b[r.Intn(len(b))] ^= byte(1 << r.Intn(8))
			toks[i] = string(b)
		case 7: // truncate
			toks = toks[:i+1]
		case 8: // bracket imbalance
			for j := i; j < len(toks); j++ {
				if strings.ContainsAny(toks[j], "(){}[]") {
					toks = append(toks[:j], toks[j+1:]...)
					break
				}
			}
		case 9: // replace a number with a huge one
			for j := i; j < len(toks); j++ {
				if toks[j] != "" && toks[j][0] >= '0' && toks[j][0] <= '9' {
					toks[j] = []string{"4294967296", "9223372036854775807", "9223372036854775808", "18446744073709551616", "-1", "1000000000", "0x7fffffff", "65536", "1e308", "0.0"}[r.Intn(10)]
					break
				}
			}
		case 10: // duplicate a run of tokens
			l := 1 + r.Intn(8)
			if i+l <= len(toks) {
				run := append([]string(nil), toks[i:i+l]...)
				toks = append(toks[:i+l], append(run, toks[i+l:]...)...)
			}
		case 11: // swap two arbitrary tokens
			j := r.Intn(len(toks))
			toks[i], toks[j] = toks[j], toks[i]
		}
		if len(toks) == 0 {
			return ""
		}
	}
	return strings.Join(toks, "")
}

func rep(s string, n int) string { return strings.Repeat(s, n) }

// robustAdversarial returns the hand-built adversarial families.
func robustAdversarial() []robustCase {
	var cs []robustCase
	add := func(name, src string) { cs = append(cs, robustCase{Name: name, Src: src, Files: robustSeedFiles}) }
	for _, n := range []int{1000, 10000, 100000} {
		s := strconv.Itoa(n)
		add("nest-paren-expr-"+s, "int f(void){return "+rep("(", n)+"1"+rep(")", n)+";}\n")
		add("nest-paren-unbalanced-"+s, "int f(void){return "+rep("(", n)+"1;}\n")
		add("nest-paren-close-"+s, "int f(void){return 1"+rep(")", n)+";}\n")
		add("nest-paren-decl-"+s, "int "+rep("(", n)+"x"+rep(")", n)+";\n")
		add("nest-ptr-decl-"+s, "int "+rep("*", n)+"x;\n")
		add("nest-ptr-declparen-"+s, "int "+rep("(*", n)+"x"+rep(")", n)+";\n")
		add("nest-func-decl-"+s, "int x"+rep("(void)", n)+";\n")
		add("nest-fnptr-"+s, "int "+rep("(*", n)+"x"+rep(")(void)", n)+";\n")
		add("nest-array-decl-"+s, "int x"+rep("[1]", n)+";\n")
		add("nest-array-ptr-"+s, "int "+rep("(*", n)+"x"+rep(")[1]", n)+";\n")
		add("nest-block-"+s, "int f(void){"+rep("{", n)+rep("}", n)+"return 0;}\n")
		add("nest-block-open-"+s, "int f(void){"+rep("{", n))
		add("nest-unary-minus-"+s, "int f(void){return "+rep("- ", n)+"1;}\n")
		add("nest-unary-not-"+s, "int f(void){return "+rep("!", n)+"1;}\n")
		add("nest-deref-"+s, "int f(int*p){return "+rep("*", n)+"p;}\n")
		add("nest-addr-"+s, "int f(int x){return "+rep("&", n)+"x;}\n")
		add("nest-cast-"+s, "int f(void){return "+rep("(int)", n)+"1;}\n")
		add("nest-sizeof-"+s, "int f(void){return "+rep("sizeof ", n)+"1;}\n")
		add("nest-ternary-"+s, "int f(int x){return "+rep("x?1:", n)+"0;}\n")
		add("nest-ternary-left-"+s, "int f(int x){return "+rep("x?", n)+"1"+rep(":0", n)+";}\n")
		add("nest-comma-"+s, "int f(void){return "+rep("1,", n)+"1;}\n")
		add("nest-add-"+s, "int f(void){return 1"+rep("+1", n)+";}\n")
		add("nest-assign-"+s, "int f(int a){return "+rep("a=", n)+"1;}\n")
		add("nest-subscript-"+s, "int f(int*a){return a"+rep("[0]", n)+";}\n")
		add("nest-call-"+s, "int f(int x){return "+rep("f(", n)+"x"+rep(")", n)+";}\n")
		add("nest-call-args-"+s, "int f(void){return f("+rep("1,", n)+"1);}\n")
		add("nest-member-"+s, "struct S{struct S*s;int v;};int f(struct S*p){return p"+rep("->s", n)+"->v;}\n")
		add("nest-if-"+s, "int f(int x){"+rep("if(x)", n)+"return 1;return 0;}\n")
		add("nest-else-if-"+s, "int f(int x){"+rep("if(x)x=1;else ", n)+"x=2;return x;}\n")
		add("nest-for-"+s, "int f(int x){"+rep("for(;x;)", n)+"x=0;return x;}\n")
		add("nest-label-"+s, "int f(void){"+rep("a:", n)+";return 0;}\n")
		add("nest-switch-"+s, "int f(int x){"+rep("switch(x){case 0:", n)+rep("}", n)+"return 0;}\n")
		add("nest-initializer-"+s, "int a="+rep("{", n)+"1"+rep("}", n)+";\n")
		add("nest-initializer-arr-"+s, "int a[]="+rep("{", n)+rep("}", n)+";\n")
		add("nest-compound-"+s, "int f(void){return "+rep("(int){", n)+"1"+rep("}", n)+";}\n")
		add("nest-struct-"+s, rep("struct S{", n)+"int x;"+rep("};", n)+"\n")
		add("nest-struct-anon-"+s, "struct S{"+rep("struct{", n)+"int x;"+rep("};", n)+"};\n")
		add("nest-generic-"+s, "int f(void){return "+rep("_Generic(1,int:", n)+"1"+rep(",default:0)", n)+";}\n")
		add("nest-typeof-"+s, rep("typeof(", n)+"int"+rep(")", n)+" x;\n")
		add("nest-attr-"+s, "int x "+rep("[[", n)+rep("]]", n)+";\n")
		add("nest-macro-paren-"+s, "#define F(x) x\nint f(void){return "+rep("F(", n)+"1"+rep(")", n)+";}\n")
		add("nest-if-pp-"+s, rep("#if 1\n", n)+rep("#endif\n", n))
		add("nest-if-pp-open-"+s, rep("#if 1\n", n))
		add("nest-pp-expr-"+s, "#if "+rep("(", n)+"1"+rep(")", n)+"\nint x;\n#endif\n")
		add("nest-pp-unary-"+s, "#if "+rep("!", n)+"1\nint x;\n#endif\n")
		add("nest-pp-ternary-"+s, "#if "+rep("1?", n)+"1"+rep(":0", n)+"\nint x;\n#endif\n")
		add("nest-comment-"+s, rep("/*", n)+"int x;\n")
		add("nest-bitint-"+s, "int f(void){return "+rep("(_BitInt(8))", n)+"1;}\n")
		add("nest-vla-"+s, "int f(int n){int a"+rep("[n]", n)+";return 0;}\n")
		add("nest-fn-params-"+s, "int x(int"+rep("(int", n)+rep(")", n)+");\n")
		add("nest-atomic-"+s, rep("_Atomic(", n)+"int"+rep(")", n)+" x;\n")
		add("nest-asm-"+s, "int f(void){"+rep("({", n)+"1;"+rep("})", n)+"return 0;}\n")
		add("nest-embed-params-"+s, "const char d[]={\n#embed \"data.bin\" "+rep("limit(", n)+"1"+rep(")", n)+"\n};\n")
		add("nest-vaopt-"+s, "#define F(...) "+rep("__VA_OPT__(", n)+"1"+rep(")", n)+"\nint x=F(1);\n")
		add("nest-hash-hash-"+s, "#define C(a,b) a##b\n#define F(x) "+rep("C(", n)+"x"+rep(",x)", n)+"\nint F(1);\n")
		add("many-args-"+s, "#define F("+strings.TrimSuffix(rep("a,", n), ",")+") a\nint f(void){return 0;}\n")
		add("long-ident-"+s, "int "+rep("a", n*10)+";\n")
		add("long-string-"+s, "const char *s=\""+rep("a", n*10)+"\";\n")
		add("long-line-comment-"+s, "//"+rep("a", n*10)+"\nint x;\n")
		add("many-decls-"+s, rep("int x;\n", n))
		add("many-fns-"+s, func() string {
			var b strings.Builder
			for i := 0; i < n/10; i++ {
				fmt.Fprintf(&b, "int f%d(void){return %d;}\n", i, i)
			}
			return b.String()
		}())
		add("many-enum-"+s, "enum E{"+func() string {
			var b strings.Builder
			for i := 0; i < n; i++ {
				fmt.Fprintf(&b, "e%d,", i)
			}
			return b.String()
		}()+"};\n")
		add("many-init-"+s, "int a[]={"+rep("0,", n*2)+"};\n")
		add("many-init-designated-"+s, "int a[]={"+rep("[0]=1,", n)+"};\n")
		add("many-case-"+s, "int f(int x){switch(x){"+func() string {
			var b strings.Builder
			for i := 0; i < n/10; i++ {
				fmt.Fprintf(&b, "case %d:return %d;", i, i)
			}
			return b.String()
		}()+"}return 0;}\n")
		add("many-locals-"+s, "int f(void){"+func() string {
			var b strings.Builder
			for i := 0; i < n/10; i++ {
				fmt.Fprintf(&b, "int v%d=%d;", i, i)
			}
			b.WriteString("return v0;}\n")
			return b.String()
		}())
		add("many-goto-labels-"+s, "int f(void){"+func() string {
			var b strings.Builder
			for i := 0; i < n/10; i++ {
				fmt.Fprintf(&b, "l%d:goto l%d;", i, (i+1)%(n/10))
			}
			return b.String()
		}()+"}\n")
		add("many-members-"+s, "struct S{"+func() string {
			var b strings.Builder
			for i := 0; i < n; i++ {
				fmt.Fprintf(&b, "int m%d;", i)
			}
			return b.String()
		}()+"};int f(void){return sizeof(struct S);}\n")
		add("many-bitfields-"+s, "struct S{"+rep("int a:1;", n)+"};int f(void){return sizeof(struct S);}\n")
		add("many-anon-"+s, "struct S{"+rep("struct{int a;};", n)+"};\n")
		add("many-macros-"+s, func() string {
			var b strings.Builder
			for i := 0; i < n; i++ {
				fmt.Fprintf(&b, "#define M%d %d\n", i, i)
			}
			return b.String() + "int x=M0;\n"
		}())
		add("many-includes-"+s, rep("#include \"a.h\"\n", n))
		add("many-pragma-once-"+s, rep("#pragma once\n", n))
		add("many-args-call-"+s, "int g();int f(void){return g("+rep("1,", n)+"1);}\n")
		add("many-string-concat-"+s, "const char*s="+rep("\"a\" ", n)+";\n")
		add("many-line-splices-"+s, "int x"+rep("\\\n", n)+";\n")
		add("many-newlines-"+s, rep("\n", n*10)+"int x;\n")
		add("many-switch-fallthrough-"+s, "int f(int x){switch(x){"+rep("case 1:", n)+"return 1;}return 0;}\n")
		add("many-typedef-chain-"+s, func() string {
			var b strings.Builder
			b.WriteString("typedef int T0;\n")
			for i := 1; i < n/10; i++ {
				fmt.Fprintf(&b, "typedef T%d T%d;\n", i-1, i)
			}
			return b.String()
		}())
		add("many-ptr-typedef-chain-"+s, func() string {
			var b strings.Builder
			b.WriteString("typedef int T0;\n")
			for i := 1; i < n/10; i++ {
				fmt.Fprintf(&b, "typedef T%d* T%d;\n", i-1, i)
			}
			return b.String()
		}())
		add("many-array-typedef-chain-"+s, func() string {
			var b strings.Builder
			b.WriteString("typedef int T0[2];\n")
			for i := 1; i < n/10; i++ {
				fmt.Fprintf(&b, "typedef T%d T%d[2];\n", i-1, i)
			}
			return b.String() + "int f(void){return sizeof(T10);}"
		}())
		add("many-struct-chain-"+s, func() string {
			var b strings.Builder
			b.WriteString("struct T0{int a;};\n")
			for i := 1; i < n/10; i++ {
				fmt.Fprintf(&b, "struct T%d{struct T%d a,b;};\n", i, i-1)
			}
			return b.String()
		}())
	}
	// Huge literals.
	for _, n := range []int{10000, 1000000} {
		s := strconv.Itoa(n)
		add("huge-int-"+s, "int x="+rep("9", n)+";\n")
		add("huge-float-"+s, "double x=0."+rep("9", n)+";\n")
		add("huge-float-int-"+s, "double x="+rep("9", n)+".0;\n")
		add("huge-float-exp-"+s, "double x=1e"+rep("9", n)+";\n")
		add("huge-float-expneg-"+s, "double x=1e-"+rep("9", n)+";\n")
		add("huge-hexfloat-"+s, "double x=0x"+rep("f", n)+"p0;\n")
		add("huge-hexfloat-exp-"+s, "double x=0x1p"+rep("9", n)+";\n")
		add("huge-hexfloat-expneg-"+s, "double x=0x1p-"+rep("9", n)+";\n")
		add("huge-ld-"+s, "long double x=1."+rep("9", n)+"e4000L;\n")
		add("huge-ld-exp-"+s, "long double x=1e"+rep("9", n)+"L;\n")
		add("huge-bitint-"+s, "int x=1"+rep("0", n)+"wb;\n")
		add("huge-octal-"+s, "int x=0"+rep("7", n)+";\n")
		add("huge-binary-"+s, "int x=0b"+rep("1", n)+";\n")
		add("huge-char-"+s, "int x='"+rep("a", n)+"';\n")
		add("huge-char-escape-"+s, "int x='"+rep("\\x41", n)+"';\n")
		add("huge-hex-escape-"+s, "const char*x=\"\\x"+rep("0", n)+"41\";\n")
		add("huge-octal-escape-"+s, "const char*x=\"\\"+rep("0", n)+"\";\n")
		add("huge-ucn-"+s, "const char*x=\""+rep("\\U0001F600", n/5)+"\";\n")
		add("huge-wide-string-"+s, "const unsigned*x=U\""+rep("a", n)+"\";\n")
		add("huge-pp-number-"+s, "#if 1\n"+rep("1", n)+"\n#endif\n")
		add("huge-pp-expr-"+s, "#if "+rep("9", n)+" > 1\n#endif\n")
		add("huge-pp-expr-float-"+s, "#if 1."+rep("9", n)+"\n#endif\n")
		add("huge-embed-limit-"+s, "const char d[]={\n#embed \"data.bin\" limit("+rep("9", n)+")\n};\n")
		add("huge-line-"+s, "#line "+rep("9", n)+"\nint x;\n")
		add("huge-pack-"+s, "#pragma pack("+rep("9", n)+")\nint x;\n")
		add("huge-alignas-"+s, "alignas("+rep("9", n)+") int x;\n")
		add("huge-array-dim-"+s, "int x["+rep("9", n)+"];\n")
		add("huge-bitfield-"+s, "struct S{int a:"+rep("9", n)+";};\n")
		add("huge-bitint-width-"+s, "_BitInt("+rep("9", n)+") x;\n")
		add("huge-enum-"+s, "enum E{A="+rep("9", n)+"};\n")
		add("huge-ident-macro-"+s, "#define "+rep("a", n)+" 1\nint x="+rep("a", n)+";\n")
		add("huge-header-name-"+s, "#include \""+rep("a", n)+"\"\n")
		add("huge-attr-"+s, "int x [[deprecated(\""+rep("a", n)+"\")]];\n")
		add("huge-stringify-"+s, "#define S(x) #x\nconst char*x=S("+rep("a ", n)+");\n")
	}
	// Sizes, alignment, widths.
	for _, d := range []string{"1<<62", "1ull<<63", "18446744073709551615ull", "9223372036854775807", "4294967296", "2147483648", "4294967295", "-1", "0", "1000000000", "1ull<<40"} {
		add("size-array-"+d, "int x["+d+"];\nint f(void){return sizeof x;}\n")
		add("size-array-2d-"+d, "char x["+d+"]["+d+"];\nint f(void){return sizeof x;}\n")
		add("size-array-3d-"+d, "char x[1<<20]["+d+"][1<<20];\nint f(void){return sizeof x;}\n")
		add("size-sizeof-"+d, "int f(void){return sizeof(char["+d+"]);}\n")
		add("size-sizeof-static-"+d, "_Static_assert(sizeof(char["+d+"])>0,\"\");\n")
		add("size-sizeof-2d-"+d, "_Static_assert(sizeof(int["+d+"]["+d+"])>0,\"\");\n")
		add("size-local-"+d, "int f(void){char x["+d+"];x[0]=1;return x[0];}\n")
		add("size-local-2d-"+d, "int f(void){char x["+d+"]["+d+"];return sizeof x;}\n")
		add("size-vla-"+d, "int f(void){long n="+d+";char x[n];x[0]=1;return x[0];}\n")
		add("size-vla-sizeof-"+d, "int f(void){long n="+d+";int x[n][n];return sizeof x;}\n")
		add("size-vla-ptr-"+d, "int f(void){long n="+d+";int (*p)[n]=0;return sizeof *p;}\n")
		add("size-struct-array-"+d, "struct S{char a["+d+"];char b["+d+"];};int f(void){return sizeof(struct S);}\n")
		add("size-struct-flex-"+d, "struct S{int n;char a[];};int f(void){return sizeof(struct S)+"+d+";}\n")
		add("size-union-array-"+d, "union U{char a["+d+"];int b;};union U u;\n")
		add("size-global-init-"+d, "char x["+d+"]={1};\n")
		add("size-global-str-"+d, "char x["+d+"]=\"abc\";\n")
		add("size-global-"+d, "char x["+d+"];\nint f(void){return x[5];}\n")
		add("size-static-local-"+d, "int f(void){static char x["+d+"];return x[5];}\n")
		add("size-tls-"+d, "_Thread_local char x["+d+"];\nint f(void){return x[5];}\n")
		add("size-alignas-"+d, "alignas("+d+") int x;\n")
		add("size-alignas-local-"+d, "int f(void){alignas("+d+") int x=1;return x;}\n")
		add("size-alignas-struct-"+d, "struct alignas("+d+") S{int a;};\nint f(void){return sizeof(struct S);}\n")
		add("size-aligned-attr-"+d, "int x __attribute__((aligned("+d+")));\n")
		add("size-alignas-type-"+d, "alignas(int["+d+"]) int x;\n")
		add("size-bitfield-"+d, "struct S{int a:"+d+";};int f(void){return sizeof(struct S);}\n")
		add("size-bitfield-unnamed-"+d, "struct S{int a:1;int :"+d+";int b:1;};int f(void){return sizeof(struct S);}\n")
		add("size-bitfield-array-"+d, "struct S{unsigned long a:63;unsigned long b:"+d+";};\n")
		add("size-bitint-"+d, "_BitInt("+d+") x;\nint f(void){return sizeof x;}\n")
		add("size-bitint-lit-"+d, "int f(void){return (_BitInt("+d+"))1;}\n")
		add("size-unsigned-bitint-"+d, "unsigned _BitInt("+d+") x;\n")
		add("size-bitint-array-"+d, "_BitInt(63) x["+d+"];\n")
		add("size-complex-array-"+d, "_Complex double x["+d+"];\n")
		add("size-enum-"+d, "enum E{A="+d+"};int f(void){return sizeof(enum E)+A;}\n")
		add("size-enum-typed-"+d, "enum E:char{A="+d+"};\n")
		add("size-pack-"+d, "#pragma pack("+d+")\nstruct S{char a;int b;};\n")
		add("size-malloc-"+d, "void*malloc(unsigned long);int f(void){return malloc("+d+")!=0;}\n")
		add("size-alloca-"+d, "int f(void){char*p=__builtin_alloca("+d+");p[0]=1;return p[0];}\n")
		add("size-subscript-"+d, "int f(void){static int a[4];return a["+d+"]*0;}\n")
		add("size-ptr-diff-"+d, "int f(void){char a[2];return (int)(&a[0]-&a["+d+"]);}\n")
		add("size-shift-"+d, "int f(void){return 1<<("+d+");}\n")
		add("size-limit-"+d, "const char x[]={\n#embed \"data.bin\" limit("+d+")\n};\n")
		add("size-init-designator-"+d, "int a[]={["+d+"]=1};\n")
		add("size-init-designator-range-"+d, "int a[]={[0 ... "+d+"]=1};\n")
		add("size-init-desig-sizeof-"+d, "int a[]={["+d+"]=1};int f(void){return sizeof a;}\n")
		add("size-fixed-arr-init-"+d, "int a["+d+"]={[1]=1};\n")
		add("size-compound-"+d, "int f(void){return (char["+d+"]){1}[0];}\n")
		add("size-flex-"+d, "struct S{int n;int a[];};struct S s={1,{2,3,4}};int f(void){return sizeof(struct S);}\n")
		add("size-offsetof-"+d, "struct S{char a["+d+"];int b;};int f(void){return __builtin_offsetof(struct S,b);}\n")
		add("size-offsetof-sub-"+d, "struct S{char a[4];};int f(void){return __builtin_offsetof(struct S,a["+d+"]);}\n")
		add("size-va-"+d, "#include <stdarg.h>\nint f(int n,...){va_list a;va_start(a,n);char x["+d+"];return 0;}\n")
		add("size-param-array-"+d, "int g(int a["+d+"]){return a[0];}\nint f(void){return 0;}\n")
		add("size-param-struct-"+d, "struct S{char a["+d+"];};int g(struct S s){return s.a[0];}\nint f(void){return 0;}\n")
		add("size-ret-struct-"+d, "struct S{char a["+d+"];};struct S g(void){struct S s={0};return s;}\nint f(void){return g().a[0];}\n")
	}
	// Arithmetic overflow in constant folding.
	for _, e := range []string{"(-2147483647-1)/-1", "(-2147483647-1)%-1", "(-9223372036854775807ll-1)/-1", "(-9223372036854775807ll-1)%-1", "-(-9223372036854775807ll-1)",
		"1<<31", "1<<32", "1<<63", "1<<64", "1<<-1", "1>>64", "1>>-1", "1ll<<62<<1", "1/0", "1%0", "1.0/0", "0.0/0", "(int)1e30", "(unsigned)-1.0", "(char)1e30", "(long long)1e30",
		"(long)(0.0/0.0)", "9223372036854775807ll+1", "9223372036854775807ll*9223372036854775807ll", "-9223372036854775807ll*2", "18446744073709551615ull+1", "(unsigned long)-1*2",
		"__builtin_clz(0)", "__builtin_ctz(0)", "(1ull<<63)/(1ull<<63)", "((char)-128)/(char)-1", "(_BitInt(8))-128/(_BitInt(8))-1", "(_BitInt(63))1<<62", "(unsigned _BitInt(1))1<<1",
		"-1ull>>63", "sizeof(int)<<63", "sizeof(char[1<<30])*1000000000", "(int*)0-(int*)8", "&*(int*)0", "((int*)0)+9223372036854775807", "(char)0x100", "1?1/0:2", "0&&1/0",
		"(1,2)?3:4", "'\\377'", "(unsigned char)'\\377'+1", "L'\\xffffffff'", "u8'a'", "1e400", "-1e400", "0x1p99999", "(float)1e40", "(long double)1e5000L", "__LINE__*__LINE__"} {
		add("fold-"+e, "int f(void){return (int)("+e+");}\n_Static_assert(("+e+")||1,\"\");\nenum{E=(int)("+e+")};\nint a[((e_()&&0)||1)?1:1];\n")
		add("fold-static-"+e, "static long long x=(long long)("+e+");\nint f(void){return (int)x;}\n")
		add("fold-pp-"+e, "#if "+e+"\n#endif\n")
		add("fold-array-"+e, "int f(void){static int a[("+e+")%100+100];return 0;}\n")
		add("fold-constexpr-"+e, "constexpr long long k=(long long)("+e+");\nint f(void){return (int)k;}\n")
		add("fold-switch-"+e, "int f(int x){switch(x){case (int)("+e+"):return 1;}return 0;}\n")
	}
	// Recursion in types, macros, includes.
	add("rec-struct", "struct S{struct S s;};\n")
	add("rec-struct-2", "struct A{struct B b;};struct B{struct A a;};\n")
	add("rec-struct-ptr", "struct S{struct S*s;};struct S x;int f(void){return sizeof x;}\n")
	add("rec-struct-fam", "struct S{int n;struct S a[];};\n")
	add("rec-struct-arr", "struct S{struct S a[2];};\n")
	add("rec-struct-sizeof", "struct S{char a[sizeof(struct S)];};\n")
	add("rec-struct-sizeof-2", "struct S{int x;char a[sizeof(struct S)];};\n")
	add("rec-union", "union U{union U u;};\n")
	add("rec-typedef", "typedef T T;\n")
	add("rec-typedef-2", "typedef A B;typedef B A;\n")
	add("rec-typedef-fn", "typedef T T(void);\n")
	add("rec-typedef-arr", "typedef T T[2];\n")
	add("rec-typedef-ptr", "typedef struct S S;struct S{S s;};\n")
	add("rec-typeof", "typeof(x) x;\n")
	add("rec-typeof-2", "int f(void){typeof(f()) a;return 0;}\n")
	add("rec-typeof-3", "typeof(typeof(int(*)(typeof(x)))) x;\n")
	add("rec-auto", "auto x=x;\n")
	add("rec-auto-2", "int f(void){auto x=x+1;return x;}\n")
	add("rec-auto-3", "int f(void){auto x=f;return x();}\n")
	add("rec-enum", "enum E{A=A};\n")
	add("rec-enum-2", "enum E{A=sizeof(enum E)};\n")
	add("rec-enum-3", "enum E:typeof(A){A};\n")
	add("rec-array-size", "int x[sizeof x];\n")
	add("rec-array-size-2", "int x[sizeof(x)/sizeof(x[0])];\n")
	add("rec-array-size-3", "int x[sizeof(int[sizeof x])];\n")
	add("rec-constexpr", "constexpr int k=k;\n")
	add("rec-constexpr-2", "constexpr int k=sizeof(int[k]);\n")
	add("rec-init", "int x=x;\n")
	add("rec-init-2", "int *p=&p;\n")
	add("rec-init-3", "struct S{struct S*n;};struct S s={&s};struct S t={.n=&t};\n")
	add("rec-init-4", "int a=b;int b=a;\n")
	add("rec-init-5", "static int x=sizeof(x);\n")
	add("rec-static-assert", "_Static_assert(sizeof(struct S)==1,\"\");struct S{char a[sizeof(struct S)];};\n")
	add("rec-func", "int f(void){return f();}\n")
	add("rec-func-inline", "inline int f(int x){return x?f(x-1):0;}int g(void){return f(3);}\n")
	add("rec-func-mutual", "int a(void);int b(void){return a();}int a(void){return b();}\n")
	add("rec-func-ptr", "int(*f)(int)=(int(*)(int))&f;\n")
	add("rec-func-sig", "typedef void F(F);\n")
	add("rec-func-ptr-sig", "typedef void (*F)(F);\n")
	add("rec-func-ptr-sig-2", "struct S;typedef void (*F)(struct S);struct S{F f;};void g(struct S s){s.f(s);}\n")
	add("rec-generic", "int f(void){return _Generic(f,typeof(f):1);}\n")
	add("rec-generic-2", "#define G(x) _Generic((x),int:G(x))\nint f(void){return G(1);}\n")
	add("rec-macro-self", "#define A A\nint A;\n")
	add("rec-macro-self-2", "#define A B\n#define B A\nint A;\n")
	add("rec-macro-func", "#define F(x) F(x)\nint a=F(1);\n")
	add("rec-macro-func-2", "#define F(x) G(x)\n#define G(x) F(x)\nint a=F(1);\n")
	add("rec-macro-func-3", "#define F(x) x F\nint a=F(1)(2)(3);\n")
	add("rec-macro-func-4", "#define F F(\nint a=F 1);\n")
	add("rec-macro-func-5", "#define EMPTY\n#define F() F EMPTY ()\nint a=F()()()();\n")
	add("rec-macro-func-6", "#define A(x) B\n#define B(x) A\nint a=A(1)(2)(3)(4);\n")
	add("rec-macro-func-7", "#define f(a) a*g\n#define g(a) f(a)\nint z=f(2)(9);\n")
	add("rec-macro-str", "#define S(x) #x\n#define X S(X)\nconst char*s=X;\n")
	add("rec-macro-cat", "#define C(a,b) C(a##b,b)\nint C(x,y);\n")
	add("rec-macro-cat-2", "#define A A##A\nint A;\n")
	add("rec-macro-cat-3", "#define C(a) a##a\n#define D C(D)\nint D;\n")
	add("rec-macro-include", "#define H \"self.h\"\n#include H\n")
	add("rec-macro-defined", "#define D defined(D)\n#if D\n#endif\n")
	add("rec-macro-defined-2", "#define D(x) defined x\n#if D(D)\n#endif\n")
	add("rec-macro-has-include", "#define H __has_include(H)\n#if H\n#endif\n")
	add("rec-macro-has-include-2", "#if __has_include(__FILE__)\n#endif\n")
	add("rec-macro-pragma", "#define P _Pragma(\"P\") P\nP\nint x;\n")
	add("rec-macro-pragma-2", "#define P(x) _Pragma(#x) P(x)\nP(a)\nint x;\n")
	add("rec-macro-line", "#define L __LINE__ L\nint x=L;\n")
	add("rec-macro-va", "#define F(...) F(__VA_ARGS__,__VA_ARGS__)\nint x=F(1);\n")
	add("rec-macro-vaopt", "#define F(...) __VA_OPT__(F(__VA_ARGS__))\nint x=F(1);\n")
	add("rec-macro-vaopt-2", "#define F(a,...) __VA_OPT__(F(__VA_ARGS__) a)\nint x=F(1,2,3);\n")
	add("rec-include-self", "#include __FILE__\n")
	add("rec-include-self-2", "#include \"self.h\"\n")
	add("rec-include-self-3", "#include \"self.h\"\n#include \"self.h\"\n")
	add("rec-include-pair", "#include \"p1.h\"\n")
	add("rec-include-macro", "#include \"m.h\"\n")
	add("rec-include-guard", "#include \"g.h\"\n#include \"g.h\"\n")
	add("rec-include-expand", "#include \"x.h\"\n")
	add("rec-include-embed", "const char d[]={\n#embed __FILE__\n};\n")
	add("rec-include-embed-2", "const char d[]={\n#embed \"self.h\" limit(1000000000)\n};\n")
	add("rec-include-embed-3", "const char d[]={\n#embed \"big.bin\"\n};\n")
	add("rec-include-embed-4", "const char d[]={\n#embed \"big.bin\" prefix(1,)\n};\n#embed \"big.bin\"\n#embed \"big.bin\"\n")
	add("rec-include-embed-5", "const char d[]={\n#embed \"big.bin\" limit(0) if_empty(1,2,3)\n};\nint f(void){return sizeof d;}\n")
	add("rec-include-embed-6", "#define E1 \"big.bin\"\n#define E2 E1 E1\nconst char d[]={\n#embed E1\n#embed E1\n#embed E1\n#embed E1\n};\n")
	add("rec-embed-device", "const char d[]={\n#embed \"/dev/zero\" limit(5)\n};\n")
	add("rec-embed-device-2", "const char d[]={\n#embed \"/dev/zero\"\n};\n")
	add("rec-embed-device-3", "const char d[]={\n#embed \"/dev/urandom\"\n};\n")
	add("rec-embed-device-4", "const char d[]={\n#embed \"/dev/zero\" limit(100000000000)\n};\n")
	add("rec-embed-dotdot", "const char d[]={\n#embed \"../../../../etc/passwd\" limit(2)\n};\n")
	add("rec-include-device", "#include \"/dev/zero\"\n")
	add("rec-include-device-2", "#include \"/dev/stdin\"\n")
	add("rec-include-dir", "#include \".\"\n")
	add("rec-include-dir-2", "#include \"/\"\n")
	add("rec-include-dir-3", "#include \"..\"\n")
	add("rec-include-dir-4", "#include \"/proc/self/mem\"\n")
	add("rec-include-fifo", "#include \"/proc/self/fd/0\"\n")
	add("rec-embed-dir", "const char d[]={\n#embed \".\"\n};\n")
	add("rec-embed-dir-2", "const char d[]={\n#embed \"/proc/self/mem\"\n};\n")
	add("rec-embed-dir-3", "const char d[]={\n#embed \"/proc/kcore\" limit(4)\n};\n")
	add("rec-embed-dir-4", "const char d[]={\n#embed \"/proc/self/fd/0\"\n};\n")
	add("rec-embed-dir-5", "const char d[]={\n#embed \"/proc/self/maps\"\n};\nint f(void){return sizeof d>0;}\n")
	add("rec-line-huge", "#line 2147483648\nint x;\n#line 4294967296\nint y;\n#line 0\nint z;\n#line 99999999999999999999\n")
	add("rec-line-name", "#line 1 \"\\\\\\\"\\x00\"\nint x;\n__FILE__\n")
	add("rec-file-assign", "#line 5 \"x.c\"\nconst char*s=__FILE__;int l=__LINE__;\n")
	add("rec-counter", "int a=__COUNTER__+__COUNTER__;\n#define C __COUNTER__\nint b[C+C];\n")
	add("rec-pragma-pack-stack", rep("#pragma pack(push,1)\n", 100000)+"struct S{char a;int b;};\n")
	add("rec-pragma-pack-pop", rep("#pragma pack(pop)\n", 100000)+"struct S{char a;int b;};\n")
	add("rec-pragma-fenv", rep("#pragma STDC FENV_ACCESS ON\n", 100000))
	add("rec-pragma-push-macro", rep("#pragma push_macro(\"X\")\n", 100000)+"int x;\n")
	add("rec-pragma-pop-macro", rep("#pragma pop_macro(\"X\")\n", 100000)+"int x;\n")
	add("rec-pragma-weird", "#pragma\n#pragma STDC\n#pragma STDC FP_CONTRACT\n#pragma STDC FENV_ROUND\n#pragma STDC FENV_ROUND FE_UPWARD\n#pragma pack(\n#pragma pack(1,2,3)\n#pragma once extra\n#pragma GCC\n#pragma GCC diagnostic\n#pragma GCC diagnostic push\n#pragma GCC diagnostic pop\n#pragma GCC diagnostic pop\n#pragma STDC CX_LIMITED_RANGE\n#pragma STDC CX_LIMITED_RANGE X\nint x;\n")
	add("rec-pragma-op", "_Pragma(\n_Pragma()\n_Pragma(1)\n_Pragma(\"\")\n_Pragma(\"pack(\")\n_Pragma(\"\\\"\")\n_Pragma(L\"x\")\n_Pragma(u8\"x\")\nint x;\n")
	add("rec-exp-macro-4", "#define A0 x\n"+func() string {
		var b strings.Builder
		for i := 1; i <= 40; i++ {
			fmt.Fprintf(&b, "#define A%d A%d A%d\n", i, i-1, i-1)
		}
		return b.String() + "int a=A40;\n"
	}())
	add("rec-exp-macro-stringify", "#define S(x) #x\n#define A0 x\n"+func() string {
		var b strings.Builder
		for i := 1; i <= 40; i++ {
			fmt.Fprintf(&b, "#define A%d A%d A%d\n", i, i-1, i-1)
		}
		return b.String() + "const char*s=S(A40);\n"
	}())
	add("rec-exp-macro-fn", "#define A0(x) x\n"+func() string {
		var b strings.Builder
		for i := 1; i <= 40; i++ {
			fmt.Fprintf(&b, "#define A%d(x) A%d(x) A%d(x)\n", i, i-1, i-1)
		}
		return b.String() + "int a=A40(1);\n"
	}())
	add("rec-exp-macro-arg", "#define D(x) x x\n#define Q(x) D(D(D(D(D(D(D(D(D(D(D(D(D(D(D(D(D(D(D(D(D(D(D(D(D(D(D(D(D(D(D(D(x))))))))))))))))))))))))))))))))\nint a=Q(1);\n")
	add("rec-exp-macro-arg-2", "#define D(x) x x\n#define E(x) D(D(D(D(x))))\n#define F(x) E(E(E(E(E(E(x))))))\nint a=F(1);\n")
	add("rec-exp-macro-str", "#define D(x) #x #x\n#define E(x) D(D(D(D(x))))\nconst char*a=E(E(E(E(1))));\n")
	add("rec-exp-macro-cat", "#define C(a,b) a##b\n#define D(x) C(x,x)\n#define E(x) D(D(D(D(D(D(D(D(D(D(D(D(D(D(D(D(D(D(D(D(x))))))))))))))))))))\nint E(a);\n")
	add("rec-exp-macro-cat-2", "#define D(x) x##x\n#define E(x) D(D(x))\nint E(E(E(E(E(E(E(E(E(E(E(E(E(E(a)))))))))))))));\n")
	add("rec-exp-macro-va", "#define D(...) __VA_ARGS__,__VA_ARGS__\n#define E(...) D(D(D(D(D(D(D(D(D(D(D(D(D(D(D(D(D(D(D(D(D(D(__VA_ARGS__)))))))))))))))))))))\nint a[]={E(1)};\n")
	add("rec-exp-nested-fnmacro-args", "#define A(x) x\n"+rep("A(", 3000)+"1"+rep(")", 3000)+"\n")
	add("rec-exp-nested-fnmacro-args2", "#define A(x) (x)\n"+rep("A(A(", 1500)+"1"+rep("))", 1500)+"\n")
	add("rec-exp-nested-fnmacro-args3", "#define A(x,y) x y\n"+rep("A(A(1,", 2000)+"1"+rep("),2)", 2000)+"\n")
	add("rec-exp-macro-chain-arg", "#define A(x) B(x x)\n#define B(x) C(x x)\n#define C(x) D(x x)\n#define D(x) E(x x)\n#define E(x) F(x x)\n#define F(x) G(x x)\n#define G(x) H(x x)\n#define H(x) I(x x)\n#define I(x) J(x x)\n#define J(x) K(x x)\n#define K(x) L(x x)\n#define L(x) M(x x)\n#define M(x) N(x x)\n#define N(x) O(x x)\n#define O(x) P(x x)\n#define P(x) Q(x x)\n#define Q(x) R(x x)\n#define R(x) S(x x)\n#define S(x) T(x x)\n#define T(x) x x\nint a=A(1);\n")
	// Control characters and encodings.
	for _, c := range []string{"\x00", "\xff", "\xc0\x80", "\xed\xa0\x80", "\xf4\x90\x80\x80", "\xe2\x82", "\r", "\r\n", "\x1a", "\x0b", "\x0c", "\xef\xbb\xbf", "\u200b", "\u00e9", "\U0001F600", "\\u00e9", "\\U0010ffff", "\\U00110000", "\\ud800", "\\u0000", "\\u0024"} {
		add("enc-ident-"+fmt.Sprintf("%q", c), "int a"+c+"b;\nint f(void){return 0;}\n")
		add("enc-ident2-"+fmt.Sprintf("%q", c), "int "+c+";\n")
		add("enc-string-"+fmt.Sprintf("%q", c), "const char*s=\""+c+"\";\nconst unsigned short*w=u\""+c+"\";\n")
		add("enc-wide-"+fmt.Sprintf("%q", c), "const int*w=L\""+c+"\";const int*u=U\""+c+"\";const char*v=u8\""+c+"\";\n")
		add("enc-char-"+fmt.Sprintf("%q", c), "int x='"+c+"';int y=L'"+c+"';int z=u'"+c+"';int w=U'"+c+"';int q=u8'"+c+"';\n")
		add("enc-comment-"+fmt.Sprintf("%q", c), "/*"+c+"*/ //"+c+"\nint x;\n")
		add("enc-pp-"+fmt.Sprintf("%q", c), "#define X"+c+" 1\n#if X"+c+"\n#endif\n#include \""+c+"\"\n#embed \""+c+"\"\n#error "+c+"\n#warning "+c+"\n#pragma "+c+"\n#line 1 \""+c+"\"\n")
		add("enc-bare-"+fmt.Sprintf("%q", c), c)
		add("enc-lead-"+fmt.Sprintf("%q", c), c+"int x;\n")
		add("enc-end-"+fmt.Sprintf("%q", c), "int x;\n"+c)
		add("enc-splice-"+fmt.Sprintf("%q", c), "int x\\"+c+"\n;\n")
		add("enc-stringify-"+fmt.Sprintf("%q", c), "#define S(x) #x\nconst char*s=S("+c+");\nconst char*t=S(\""+c+"\");\n")
		add("enc-cat-"+fmt.Sprintf("%q", c), "#define C(a,b) a##b\nint C(x,"+c+");\n")
	}
	add("enc-nul-source", "int f(void){return 0;}\x00int g;\x00")
	add("enc-nul-only", "\x00")
	add("enc-empty", "")
	add("enc-bom-only", "\xef\xbb\xbf")
	add("enc-bom-bom", "\xef\xbb\xbf\xef\xbb\xbfint x;\n")
	add("enc-trigraph", "??= define X 1\n??( ??) ??< ??> ??/\n??' ??! ??-\nint x??(1??);\n")
	add("enc-trigraph-splice", "int x;??/\n int y;??/")
	add("enc-digraph", "%:define X <:\nint a<:1:>;<% %>\n%:%: %:\n")
	add("enc-splice-eof", "int x;\\")
	add("enc-splice-eof-2", "int x;\\\n")
	add("enc-splice-many", "int x;"+rep("\\\n", 100000))
	add("enc-splice-ws", "int x;\\  \n int y;\n")
	add("enc-splice-in-token", "in\\\nt x;\n#def\\\nine X 1\n\"a\\\nb\"\n/\\\n/ comment\\\n still\nint y;\n")
	add("enc-unterminated-comment", "/*")
	add("enc-unterminated-comment-2", "int x;/* hi\n")
	add("enc-unterminated-string", "const char*s=\"abc\n;")
	add("enc-unterminated-string-2", "const char*s=\"abc")
	add("enc-unterminated-char", "int c='a\n;")
	add("enc-unterminated-char-2", "int c='")
	add("enc-unterminated-pp", "#if 1\nint x;\n")
	add("enc-unterminated-macro-call", "#define F(x) x\nint a=F(1")
	add("enc-unterminated-macro-call-2", "#define F(x) x\nint a=F(\n")
	add("enc-unterminated-macro-call-3", "#define F(x) x\nint a=F(F(F(F(")
	add("enc-bad-directives", "#\n# 1\n#define\n#define 1\n#define F(\n#define F(x\n#define F(x,\n#define F(...,x)\n#define F(x,x) x\n#undef\n#undef 1\n#include\n#include <\n#include \"\n#include 1\n#if\n#if (\n#elif\n#else\n#endif\n#ifdef\n#ifndef\n#ifdef 1\n#line\n#line x\n#line 1 2\n#error\n#warning\n#pragma\n#embed\n#embed <\n#elifdef\n#elifndef\n#foo\n")
	add("enc-bad-directives-2", "#if 1\n#else\n#else\n#endif\n#if 0\n#elif\n#endif\n#if 1\n#elif 1/0\n#endif\n#endif\n#if 0\n#else\n#elif 1\n#endif\n")
	add("enc-bad-vaopt", "#define F(...) __VA_OPT__\n#define G(...) __VA_OPT__(\n#define H(...) __VA_OPT__(__VA_OPT__(1))\n#define I(x) __VA_OPT__(1)\n#define J(...) #__VA_OPT__(1)\n#define K(...) __VA_OPT__(##)\n#define L(...) __VA_OPT__() ## __VA_OPT__()\nint a=F(1)G(1)H(1)I(1)J(1)K(1)L(1);\n")
	add("enc-bad-hash", "#define F(x) #\n#define G(x) ##x\n#define H(x) x##\n#define I(x) # y\n#define J(x) #x#x\n#define K ##\n#define L #\n#define M(x) x ## ## x\nint a;\n")
	add("enc-bad-hash-use", "#define S(x) #x\n#define C(a,b) a##b\nint a=S(\")+S(\\)+S(')+S(\"\\\"\")+S(\"\\\\\")+C(+,+)+C(.,.)+C(/,/)+C(\",\")+C(1,.)+C(L,\"a\");\n")
	add("enc-bad-hash-use2", "#define C(a,b) a##b\nint a=C(,)C(,x)C(x,)C(C(,),C(,))C(/,*)C(/,/)\n;\n")
	add("enc-bad-defined", "#if defined\n#endif\n#if defined(\n#endif\n#if defined(1)\n#endif\n#if defined X Y\n#endif\n#if defined(X\n#endif\n#if defined defined\n#endif\n")
	add("enc-bad-has", "#if __has_include\n#endif\n#if __has_include(\n#endif\n#if __has_include()\n#endif\n#if __has_include(1)\n#endif\n#if __has_embed\n#endif\n#if __has_embed(\"x\" bad)\n#endif\n#if __has_c_attribute\n#endif\n#if __has_c_attribute(\n#endif\n#if __has_c_attribute(1)\n#endif\n#if __has_c_attribute(a::)\n#endif\n#if __has_c_attribute(::a)\n#endif\n")
	add("enc-pp-expr-weird", "#if 1 ? 2\n#endif\n#if 1 ? : 2\n#endif\n#if (1,2)\n#endif\n#if 1,2\n#endif\n#if 1 +\n#endif\n#if +\n#endif\n#if 0x\n#endif\n#if 1.0\n#endif\n#if \"a\"\n#endif\n#if 'a'\n#endif\n#if ''\n#endif\n#if 1 = 1\n#endif\n#if sizeof(int)\n#endif\n#if (int)1\n#endif\n#if 1++\n#endif\n#if x\n#endif\n#if x(1)\n#endif\n#if 1 ? 2 : 3 ? 4 : 5\n#endif\n#if -9223372036854775807-1 < 0\n#endif\n#if 18446744073709551615 == -1\n#endif\n#if 1 << 64\n#endif\n#if 1 << -1\n#endif\n#if -9223372036854775807-1 / -1\n#endif\n#if 1 / 0\n#endif\n#if 0 && 1 / 0\n#endif\n#if 0x7fffffffffffffff + 1\n#endif\n#if 9223372036854775808\n#endif\n#if 99999999999999999999\n#endif\n")
	add("enc-big-bool", "#if (-9223372036854775807-1) % -1\n#endif\n#if (-9223372036854775807-1) / -1\n#endif\n#if -(-9223372036854775807-1)\n#endif\n#if 0xffffffffffffffff * 0xffffffffffffffff\n#endif\n#if 1 >> 64\n#endif\n#if -1 >> 64\n#endif\n#if -1 >> 1000000000000\n#endif\n#if 1 << 1000000000000\n#endif\n")
	return cs
}

// robustExtractCorpus collects C-looking string constants from the package's
// own tests, a deterministic sample of at most max programs.
func robustExtractCorpus(max int, seed int64) []string {
	files, _ := filepath.Glob("*_test.go")
	sort.Strings(files)
	seen := map[string]bool{}
	var all []string
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasPrefix(name, "audit_r6_robust") || strings.HasPrefix(name, "zz_") {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			continue
		}
		ast.Inspect(file, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			s, err := strconv.Unquote(lit.Value)
			if err != nil || len(s) < 20 || len(s) > 3000 || seen[s] {
				return true
			}
			if !strings.Contains(s, "(") || !strings.ContainsAny(s, ";{") {
				return true
			}
			if !strings.Contains(s, "int ") && !strings.Contains(s, "void") && !strings.Contains(s, "#") {
				return true
			}
			seen[s] = true
			all = append(all, s)
			return true
		})
	}
	r := rand.New(rand.NewSource(seed))
	r.Shuffle(len(all), func(i, j int) { all[i], all[j] = all[j], all[i] })
	if len(all) > max {
		all = all[:max]
	}
	return all
}

func robustFiles() map[string]string {
	files := map[string]string{}
	for k, v := range robustSeedFiles {
		files[k] = v
	}
	files["self.h"] = "#include \"self.h\"\nint self;\n"
	files["p1.h"] = "#include \"p2.h\"\n"
	files["p2.h"] = "#include \"p1.h\"\n"
	files["m.h"] = "#define M \"m.h\"\n#include M\n"
	files["g.h"] = "#ifndef G\n#define G\nint g;\n#endif\n"
	files["x.h"] = "#define X1 \"x.h\"\n#include X1\n"
	files["big.bin"] = strings.Repeat("\x01", 1<<20)
	return files
}

func robustInputs(seed int64, n int) []robustCase {
	files := robustFiles()
	r := rand.New(rand.NewSource(seed))
	corpus := append([]string(nil), robustSeeds...)
	corpus = append(corpus, robustExtractCorpus(300, seed)...)
	dict := robustDictionary()
	var cs []robustCase
	for _, c := range robustAdversarial() {
		c.Files = files
		cs = append(cs, c)
	}
	// Truncation at every byte offset of a few small seeds.
	for si, s := range robustSeeds[:12] {
		for i := 0; i < len(s); i++ {
			cs = append(cs, robustCase{Name: fmt.Sprintf("trunc-%d-%d", si, i), Src: s[:i], Files: files})
		}
	}
	// Replace each number in a program by a list of extreme values.
	extremes := []string{"0", "1", "2", "3", "7", "8", "-1", "-2", "31", "32", "33", "63", "64", "65", "127", "128", "129", "255", "256", "65535", "65536",
		"2147483647", "2147483648", "4294967295", "4294967296", "9223372036854775807", "9223372036854775808", "18446744073709551615", "18446744073709551616", "0x7fffffff", "1e9", "0.5", "1u", "1ull", "1wb", "'a'"}
	for si, base := range corpus[:min(len(corpus), 120)] {
		toks := robustTokens(base)
		var nums []int
		for i, tk := range toks {
			if tk != "" && tk[0] >= '0' && tk[0] <= '9' {
				nums = append(nums, i)
			}
		}
		r.Shuffle(len(nums), func(i, j int) { nums[i], nums[j] = nums[j], nums[i] })
		for _, at := range nums[:min(len(nums), 4)] {
			for _, v := range extremes {
				saved := toks[at]
				toks[at] = v
				cs = append(cs, robustCase{Name: fmt.Sprintf("sweep-%d-%d-%s", si, at, v), Src: strings.Join(toks, ""), Files: files, Run: false})
				toks[at] = saved
			}
		}
	}
	for len(cs) < n {
		base := corpus[r.Intn(len(corpus))]
		src := robustMutate(r, base, dict)
		cs = append(cs, robustCase{Name: fmt.Sprintf("mut-%d", len(cs)), Src: src, Files: files, Run: true})
	}
	if len(cs) > n && n > 0 {
		cs = cs[:n]
	}
	return cs
}

func TestRobustMutate(t *testing.T) {
	nStr := os.Getenv("NYANCC_ROBUST_N")
	if nStr == "" {
		t.Skip("set NYANCC_ROBUST_N to run the mutation fuzzer")
	}
	n, _ := strconv.Atoi(nStr)
	seed, _ := strconv.ParseInt(os.Getenv("NYANCC_ROBUST_SEED"), 10, 64)
	out := os.Getenv("NYANCC_ROBUST_OUT")
	if out == "" {
		out = t.TempDir()
	}
	os.MkdirAll(out, 0o755)
	cases := robustInputs(seed, n)
	t.Logf("%d cases, seed %d, out %s", len(cases), seed, out)
	runJIT := os.Getenv("NYANCC_ROBUST_RUN") != ""
	failures := map[string]int{}
	record := func(kind string, c robustCase, detail string) {
		sum := sha1.Sum([]byte(c.Src))
		key := fmt.Sprintf("%s-%x", kind, sum[:5])
		if failures[key]++; failures[key] > 1 {
			return
		}
		data, _ := json.Marshal(c)
		os.WriteFile(filepath.Join(out, key+".json"), data, 0o644)
		os.WriteFile(filepath.Join(out, key+".c"), []byte(c.Src), 0o644)
		t.Errorf("%s %s (%s): %s", kind, c.Name, key, detail)
	}
	start := 0
	for start < len(cases) {
		end := start + 2000
		if end > len(cases) {
			end = len(cases)
		}
		batch := cases[start:end]
		path := filepath.Join(out, "batch.json")
		data, _ := json.Marshal(batch)
		os.WriteFile(path, data, 0o644)
		pos := 0
		for pos < len(batch) {
			done := robustRunChild(t, path, pos, runJIT, out, batch, record)
			pos = done
		}
		start = end
		t.Logf("progress %d/%d", start, len(cases))
	}
}

// robustRunChild runs one child from case index pos; it returns the index to
// resume from.
func robustRunChild(t *testing.T, path string, pos int, runJIT bool, out string, batch []robustCase, record func(string, robustCase, string)) int {
	cmd := exec.Command(os.Args[0], "-test.run=^TestRobustChild$", "-test.v")
	cmd.Env = append(os.Environ(), "NYANCC_ROBUST_CHILD="+path, "NYANCC_ROBUST_START="+strconv.Itoa(pos), "GOMEMLIMIT=1500MiB", "NYANCC_ROBUST_OUTDIR="+out)
	if runJIT {
		cmd.Env = append(cmd.Env, "NYANCC_ROBUST_JIT="+os.Getenv("NYANCC_ROBUST_RUN"))
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdout, _ := cmd.StdoutPipe()
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	lines := make(chan string, 64)
	go func() {
		sc := bufio.NewScanner(stdout)
		sc.Buffer(nil, 1<<20)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	cur, phase := pos, "idle"
	timer := time.NewTimer(30 * time.Second)
	var slow time.Time
	kill := func() {
		syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	for {
		select {
		case line, ok := <-lines:
			if !ok {
				err := cmd.Wait()
				if cur >= len(batch) {
					return len(batch)
				}
				if phase == "idle" {
					// Exited between cases, e.g. after a reported blow-up.
					return cur
				}
				record("crash-"+phase, batch[cur], fmt.Sprintf("child exited: %v\n%s", err, tail(stderr.String(), 1500)))
				return cur + 1
			}
			var i, mib int
			var rest string
			if _, err := fmt.Sscanf(line, "%s %d %d", &rest, &i, &mib); err != nil && rest == "" {
				continue
			}
			switch rest {
			case "START":
				cur, phase, slow = i, "compile", time.Now()
			case "COMPILED":
				phase, slow = "run", time.Now()
			case "DONE":
				if d := time.Since(slow); (d > time.Second && phase == "compile") || mib > 512 {
					t.Logf("heavy %s: %v, %d MiB allocated", batch[i].Name, d, mib)
				}
				phase = "idle"
				cur = i + 1
			case "PANIC":
				record("panic", batch[i], line)
				phase = "idle"
				cur = i + 1
			}
			timer.Reset(robustCaseTimeout)
		case <-timer.C:
			// Ask for a stack dump, then kill.
			if cur < len(batch) && phase != "idle" {
				syscall.Kill(cmd.Process.Pid, syscall.SIGQUIT)
				time.Sleep(500 * time.Millisecond)
				kill()
				cmd.Wait()
				record("timeout-"+phase, batch[cur], tail(stderr.String(), 3000))
				return cur + 1
			}
			timer.Reset(robustCaseTimeout)
		}
	}
}

func tail(s string, n int) string {
	if len(s) > n {
		return "..." + s[len(s)-n:]
	}
	return s
}

// TestRobustChild is the worker half of TestRobustMutate.
func TestRobustChild(t *testing.T) {
	path := os.Getenv("NYANCC_ROBUST_CHILD")
	if path == "" {
		t.Skip("worker for TestRobustMutate")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var cases []robustCase
	if err := json.Unmarshal(data, &cases); err != nil {
		t.Fatal(err)
	}
	start, _ := strconv.Atoi(os.Getenv("NYANCC_ROBUST_START"))
	out := os.Getenv("NYANCC_ROBUST_OUTDIR")
	debug.SetGCPercent(100)
	// Memory watchdog: abort the whole process when it grows without bound.
	cur := -1
	go func() {
		sample := []metrics.Sample{{Name: "/memory/classes/total:bytes"}}
		for {
			time.Sleep(10 * time.Millisecond)
			metrics.Read(sample)
			if sample[0].Value.Uint64() > robustMemLimit {
				var buf [1 << 16]byte
				n := runtime.Stack(buf[:], true)
				os.WriteFile(filepath.Join(out, fmt.Sprintf("memory-%d.txt", cur)), buf[:n], 0o644)
				fmt.Printf("PANIC %d memory %d MiB\n", cur, sample[0].Value.Uint64()>>20)
				os.Exit(98)
			}
		}
	}()
	jit := os.Getenv("NYANCC_ROBUST_JIT") != ""
	allocSample := []metrics.Sample{{Name: "/gc/heap/allocs:bytes"}}
	for i := start; i < len(cases); i++ {
		c := cases[i]
		cur = i
		metrics.Read(allocSample)
		allocBefore := allocSample[0].Value.Uint64()
		fmt.Printf("START %d\n", i)
		func() {
			defer func() {
				if r := recover(); r != nil {
					stack := string(debug.Stack())
					sum := sha1.Sum([]byte(robustTop(stack)))
					os.WriteFile(filepath.Join(out, fmt.Sprintf("panic-%x.txt", sum[:5])), []byte(fmt.Sprint(r)+"\n"+stack+"\n"+c.Src), 0o644)
					fmt.Printf("PANIC %d %s\n", i, robustDescribe(r))
				}
			}()
			if !jit {
				_ = robustFront(c.Src, c.Files, true)
				return
			}
			if err := robustFront(c.Src, c.Files, true); err != nil {
				return
			}
			prog, err := robustCompile(c.Src, c.Files, true)
			if err != nil {
				return
			}
			defer prog.Close()
			fmt.Printf("COMPILED %d\n", i)
			if c.Run && os.Getenv("NYANCC_ROBUST_JIT") != "compile" {
				_, _ = prog.Call("f")
			}
		}()
		metrics.Read(allocSample)
		fmt.Printf("DONE %d %d\n", i, (allocSample[0].Value.Uint64()-allocBefore)>>20)
	}
}

// robustTop returns the first few nyancc frames of a stack, to deduplicate.
func robustTop(stack string) string {
	var keep []string
	for _, l := range strings.Split(stack, "\n") {
		if strings.HasPrefix(l, "nyancc.") && !strings.Contains(l, "robust") {
			keep = append(keep, l)
			if len(keep) == 3 {
				break
			}
		}
	}
	return strings.Join(keep, "\n")
}
