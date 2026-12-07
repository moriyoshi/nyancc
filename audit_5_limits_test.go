package nyancc

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
	"github.com/nyanjit/nyancc/internal/frontend"
)

// N3220 5.2.5.2: the implementation shall translate and execute a program that
// uses, without exceeding, each of the minimum translation limits. Each case
// runs through both entry ABIs.
func TestAudit5TranslationLimitsRun(t *testing.T) {
	rep := func(n int, f func(i int) string, sep string) string {
		parts := make([]string, n)
		for i := range parts {
			parts[i] = f(i)
		}
		return strings.Join(parts, sep)
	}
	t.Run("127 nested blocks", func(t *testing.T) {
		auditRun(t, "int f(void){int x=0;"+strings.Repeat("{", 126)+"x=7;"+strings.Repeat("}", 126)+"return x;}\n", 7)
	})
	t.Run("63 nested parenthesized expressions and declarators", func(t *testing.T) {
		auditRun(t, "int f(void){int "+strings.Repeat("(", 63)+"x"+strings.Repeat(")", 63)+"="+
			strings.Repeat("(", 63)+"7"+strings.Repeat(")", 63)+";return x;}\n", 7)
	})
	t.Run("127 mixed parameters and arguments", func(t *testing.T) {
		tys := []string{"int", "double", "long", "float", "char", "short", "long long", "unsigned", "_Bool", "long double", "struct P"}
		var ps, args, sum []string
		for i := 0; i < 127; i++ {
			ty := tys[i%len(tys)]
			ps = append(ps, fmt.Sprintf("%s p%d", ty, i))
			switch ty {
			case "struct P":
				args = append(args, fmt.Sprintf("(struct P){%d,%d.5}", i, i))
				sum = append(sum, fmt.Sprintf("(double)(p%d.a+p%d.b)", i, i))
			case "_Bool":
				args = append(args, fmt.Sprint(i%2))
				sum = append(sum, fmt.Sprintf("(double)p%d", i))
			default:
				args = append(args, fmt.Sprintf("(%s)%d", ty, i))
				sum = append(sum, fmt.Sprintf("(double)p%d", i))
			}
		}
		// Sum of 0..126 plus 0.5 for each of the 12 struct arguments, as an int.
		auditRun(t, "struct P{int a;double b;};\ndouble g("+strings.Join(ps, ",")+"){return "+strings.Join(sum, "+")+";}\n"+
			"int f(void){return (int)(g("+strings.Join(args, ",")+")*2);}\n", func() int32 {
			total := 0.0
			for i := 0; i < 127; i++ {
				switch tys[i%len(tys)] {
				case "_Bool":
					total += float64(i % 2)
				case "struct P":
					total += float64(2*i) + 0.5
				default:
					total += float64(i)
				}
			}
			return int32(total * 2)
		}())
	})
	t.Run("127 variadic arguments", func(t *testing.T) {
		audit7Run(t, true, "#include <stdarg.h>\nint s(int n,...){va_list ap;va_start(ap,n);int t=0;for(int i=0;i<n;i++)t+=va_arg(ap,int);va_end(ap);return t;}\n"+
			"int f(void){return s(126,"+rep(126, func(i int) string { return fmt.Sprint(i) }, ",")+");}\n", 126*125/2)
	})
	t.Run("1023 members", func(t *testing.T) {
		auditRun(t, "struct S{"+rep(1023, func(i int) string { return fmt.Sprintf("int m%d;", i) }, "")+"};\n"+
			"struct S s={.m1022=5,.m3=2};int f(void){return s.m1022+s.m3;}\n", 7)
		auditRun(t, "union U{"+rep(1023, func(i int) string { return fmt.Sprintf("int m%d;", i) }, "")+"};\n"+
			"int f(void){union U u={0};u.m1022=7;return u.m1022;}\n", 7)
	})
	t.Run("1023 enumeration constants", func(t *testing.T) {
		auditRun(t, "enum E{"+rep(1023, func(i int) string { return fmt.Sprintf("e%d=%d", i, 3*i) }, ",")+"};\nint f(void){return e1022-3059;}\n", 7)
	})
	t.Run("1023 case labels", func(t *testing.T) {
		auditRun(t, "int f(void){int x=1022;switch(x){"+rep(1023, func(i int) string {
			return fmt.Sprintf("case %d:return %d;", i, i%100)
		}, "")+"}return 0;}\n", 22)
	})
	t.Run("511 block-scope identifiers", func(t *testing.T) {
		auditRun(t, "int f(void){"+rep(511, func(i int) string {
			return fmt.Sprintf("%s v%d=%d;", []string{"int", "char", "double", "long", "float"}[i%5], i, i%100)
		}, "")+"return (int)(v500+v510)-3;}\n", 7)
	})
	t.Run("4095 external identifiers", func(t *testing.T) {
		auditRun(t, rep(4095, func(i int) string { return fmt.Sprintf("int v%d=%d;", i, i%10) }, "\n")+"\nint f(void){return v4094+v4093;}\n", 4+3)
	})
	t.Run("32767 byte object", func(t *testing.T) {
		auditRun(t, "struct B{char c[32767];};\nstruct B mk(char v){struct B b;for(int i=0;i<32767;i++)b.c[i]=v+i;return b;}\n"+
			"int sum(struct B b){int s=0;for(int i=0;i<32767;i++)s+=b.c[i];return s;}\n"+
			"int f(void){struct B a=mk(3);struct B b=a;return sum(b)==sum(mk(3))?7:0;}\n", 7)
	})
	t.Run("4095 character string literal after concatenation", func(t *testing.T) {
		auditRun(t, "int f(void){static const char s[]=\""+strings.Repeat("x", 2000)+"\" \""+strings.Repeat("y", 2095)+
			"\";return sizeof(s)==4096?7:0;}\n", 7)
	})
	t.Run("distinct long identifiers", func(t *testing.T) {
		a := strings.Repeat("x", 70)
		auditRun(t, "int "+a+"1=3;int "+a+"2=4;\nint f(void){return "+a+"1+"+a+"2;}\n", 7)
	})
}

// A record with very many members was quadratic in the duplicate-member check.
func TestAudit5ManyMembersLinear(t *testing.T) {
	requireJITHost(t)
	var b strings.Builder
	b.WriteString("struct S{")
	for i := 0; i < 200000; i++ {
		fmt.Fprintf(&b, "int m%d;", i)
	}
	b.WriteString("};\nint f(void){struct S s;s.m7=7;return s.m7;}\n")
	start := time.Now()
	p, err := CompileProgram([]TranslationUnit{{Source: b.String()}}, compile.TargetSpec{}, abi.C)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if d := time.Since(start); d > 10*time.Second*slowFactor() {
		t.Fatalf("200000 members took %v; duplicate-member detection is quadratic", d)
	}
	assertProgramResult(t, p, "f", 7)
}

func TestAudit5DuplicateMemberStillRejected(t *testing.T) {
	for _, src := range []string{
		"struct S{int a;char b;int a;};",
		"union U{int a;int b,a;};",
		"struct S{int a;struct{int c;};int a;};",
	} {
		if _, err := frontend.PreprocessSource(src + "\n"); err != nil {
			t.Fatal(err)
		}
		if _, err := CompileProgram([]TranslationUnit{{Source: src + "\nint f(void){return 0;}\n"}}, compile.TargetSpec{}, abi.C); err == nil {
			t.Errorf("accepted %q", src)
		}
	}
}

// 6.4.4.5p11: the value of a multicharacter constant is implementation-defined;
// it is not a constraint violation, so five or more characters are accepted
// (the last four are kept, as gcc does) rather than rejected.
func TestAudit5LongMulticharacterConstant(t *testing.T) {
	auditRun(t, "int f(void){return ('abcde'==0x62636465)+('\\377abcd'=='abcd')+('xabcd'=='abcd')+('zz\\377abc'<0);}\n", 4)
}
