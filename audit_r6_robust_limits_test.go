package nyancc

import (
	"runtime"
	"strings"
	"testing"
	"time"
)

// Resource limits found by the round-6 robustness fuzzing. Each input used to
// overflow the Go stack (a fatal, unrecoverable error), exhaust memory, or run
// for minutes. They must now be rejected with an error, quickly.

func robustRejects(t *testing.T, name, source string, want string) {
	t.Helper()
	t.Run(name, func(t *testing.T) {
		start := time.Now()
		var err error
		done := make(chan struct{})
		go func() {
			defer close(done)
			err = robustFront(source, robustFiles(), true)
		}()
		select {
		case <-done:
		case <-time.After(20 * time.Second * slowFactor()):
			t.Fatal("front end did not finish in time")
		}
		if err == nil {
			t.Fatalf("accepted; want an error containing %q", want)
		}
		if !strings.Contains(err.Error(), want) {
			t.Fatalf("error %q does not contain %q", err, want)
		}
		if d := time.Since(start); d > 10*time.Second*slowFactor() {
			t.Fatalf("took %v", d)
		}
	})
}

func TestRobustDeepNesting(t *testing.T) {
	const n = 20000
	rep := strings.Repeat
	for _, tc := range []struct{ name, src string }{
		{"parenthesized expression", "int f(void){return " + rep("(", n) + "1" + rep(")", n) + ";}\n"},
		{"unclosed parentheses", "int f(void){return " + rep("(", n) + "1;}\n"},
		{"casts", "int f(void){return " + rep("(int)", n) + "1;}\n"},
		{"compound literals", "int f(void){return " + rep("(int){", n) + "1" + rep("}", n) + ";}\n"},
		{"_Generic", "int f(void){return " + rep("_Generic(1,int:", n) + "1" + rep(",default:0)", n) + ";}\n"},
		{"typeof", rep("typeof(", n) + "int" + rep(")", n) + " x;\n"},
		{"pointer declarators", "int " + rep("(*", n) + "x" + rep(")", n) + ";\n"},
		{"function pointer declarators", "int " + rep("(*", n) + "x" + rep(")(void)", n) + ";\n"},
		{"else-if chain", "int f(int x){" + rep("if(x)x=1;else ", n) + "x=2;return x;}\n"},
		{"switch statements", "int f(int x){" + rep("switch(x){case 0:", n) + rep("}", n) + "return 0;}\n"},
		{"anonymous structs", "struct S{" + rep("struct{", n) + "int x;" + rep("};", n) + "};\n"},
		{"initializer braces", "int a=" + rep("{", n) + "1" + rep("}", n) + ";\n"},
		{"blocks", "int f(void){" + rep("{", n) + rep("}", n) + "return 0;}\n"},
	} {
		robustRejects(t, tc.name, tc.src, "")
	}
	// The same constructs just inside the translation limits still compile.
	for _, src := range []string{
		"int f(void){return " + rep("(", 500) + "1" + rep(")", 500) + ";}\n",
		"int f(int x){" + rep("if(x)x=1;else ", 2000) + "x=2;return x;}\n",
		"int " + rep("(*", 500) + "x" + rep(")", 500) + ";\n",
	} {
		if err := robustFront(src, nil, true); err != nil {
			t.Errorf("%.40s...: %v", src, err)
		}
	}
}

// A declarator with n derivations built a type name of length O(n) per step,
// so 100000 pointer stars used O(n^2) memory.
func TestRobustManyDeclaratorParts(t *testing.T) {
	robustRejects(t, "stars", "int "+strings.Repeat("*", 20000)+"x;\n", "too many derived types")
	robustRejects(t, "array dimensions", "int x"+strings.Repeat("[1]", 20000)+";\n", "too many derived types")
	robustRejects(t, "vla dimensions", "int f(int n){int x"+strings.Repeat("[n]", 20000)+";return 0;}\n", "too many derived types")
	// Typedef chains build deep types without deep declarators.
	var b strings.Builder
	b.WriteString("typedef int T0;\n")
	for i := 1; i < 3000; i++ {
		b.WriteString("typedef T" + itoa(i-1) + " *T" + itoa(i) + ";\n")
	}
	if err := robustFront(b.String(), nil, true); err != nil {
		t.Fatal(err)
	}
}

func itoa(i int) string {
	var buf [20]byte
	n := len(buf)
	for {
		n--
		buf[n] = byte('0' + i%10)
		i /= 10
		if i == 0 {
			return string(buf[n:])
		}
	}
}

func TestRobustMacroExplosion(t *testing.T) {
	var chain strings.Builder
	chain.WriteString("#define A0 x\n")
	for i := 1; i <= 22; i++ {
		chain.WriteString("#define A" + itoa(i) + " A" + itoa(i-1) + " A" + itoa(i-1) + "\n")
	}
	robustRejects(t, "object-like doubling", chain.String()+"int a=A22;\n", "macro expansion is too large")
	chain.Reset()
	chain.WriteString("#define A0(x) x\n")
	for i := 1; i <= 22; i++ {
		chain.WriteString("#define A" + itoa(i) + "(x) A" + itoa(i-1) + "(x) A" + itoa(i-1) + "(x)\n")
	}
	robustRejects(t, "function-like doubling", chain.String()+"int a=A22(1);\n", "macro expansion is too large")
	robustRejects(t, "nested arguments", "#define D(x) x x\n#define E(x) D(D(D(D(D(D(D(D(x))))))))\nint a=E(E(E(E(1))));\n", "macro expansion is too large")
	// A replacement that copies its expanded argument makes n nested
	// invocations copy O(n^2) tokens.
	robustRejects(t, "nested copying invocations", "#define A(x) (x)\nint a="+strings.Repeat("A(", 4200)+"1"+strings.Repeat(")", 4200)+";\n", "macro expansion is too large")
	if err := robustFront("#define ID(x) x\n#define A(x) (x)\nint a="+strings.Repeat("ID(", 16000)+"1"+strings.Repeat(")", 16000)+";\nint b="+strings.Repeat("A(", 300)+"1"+strings.Repeat(")", 300)+";\n", nil, true); err != nil {
		t.Fatal(err)
	}
	// A long run of plain tokens is not an expansion.
	if err := robustFront("int a[]={"+strings.Repeat("0,", 300000)+"};\n", nil, true); err != nil {
		t.Fatal(err)
	}
}

// Entering a macro argument must not reserve memory in proportion to the
// remaining input at every nesting level: 16,000 nested invocations reserved
// 79 GB (virtual, partly resident) before the capacity was bounded.
func TestRobustMacroNestingMemory(t *testing.T) {
	src := "#define ID(x) x\nint a=" + strings.Repeat("ID(", 16000) + "1" + strings.Repeat(")", 16000) + ";\n"
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	if err := robustFront(src, nil, true); err != nil {
		t.Fatal(err)
	}
	runtime.ReadMemStats(&after)
	if got := (after.TotalAlloc - before.TotalAlloc) >> 20; got > 2048 {
		t.Fatalf("expanding 16000 nested invocations allocated %d MiB; want under 2048", got)
	}
}

func TestRobustHugeStatics(t *testing.T) {
	skipOnILP32Host(t)
	requireJITHost(t)
	for _, src := range []string{
		"char x[9223372036854775807];\nint f(void){return x[5];}\n",
		"char x[1<<30];\nint f(void){return x[5];}\n",
		"static char x[1<<29];\nint f(void){return x[5];}\n",
		"_Thread_local char x[1<<30];\nint f(void){return x[5];}\n",
		"char x[1<<28][4];\nint f(void){return x[5][1];}\n",
		"char x[1<<27]={1};char y[1<<27]={1};char z[1<<27]={1};\nint f(void){return x[0]+y[0]+z[0];}\n",
		"int a[]={[1<<30]=1};\nint f(void){return a[0];}\n",
		"char x[1<<30]=\"abc\";\nint f(void){return x[0];}\n",
	} {
		prog, err := robustCompile(src, nil, true)
		if err == nil {
			prog.Close()
			t.Errorf("%.60q accepted", src)
		} else if !strings.Contains(err.Error(), "too large") {
			t.Errorf("%.60q: %v", src, err)
		}
	}
	prog, err := robustCompile("static char x[1<<26];\nint f(void){x[7]=3;return x[7]+x[8];}\n", nil, true)
	if err != nil {
		t.Fatal(err)
	}
	defer prog.Close()
	if got, err := prog.Call("f"); err != nil || int32(got) != 3 {
		t.Fatalf("got %d, %v", got, err)
	}
}
