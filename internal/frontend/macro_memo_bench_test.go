package frontend

import (
	"fmt"
	"os"
	"strings"
	"testing"
)

// Benchmarks for the object-like template cache: go test -run '^$' -bench Memo -benchmem.

// chunk ends the current expansion chunk every 500 lines: a chunk may grow by
// 65,536 tokens at most.
func chunk(b *strings.Builder, i int) {
	if i%500 == 0 {
		fmt.Fprintf(b, "#define CHUNK%d\n", i)
	}
}

func memoBenchSource(name string) (string, SourceOptions) {
	var b strings.Builder
	options := SourceOptions{Name: "bench.c", Hosted: true}
	switch name {
	case "chain30x20000":
		b.WriteString("#define A0 1\n")
		for i := 1; i <= 30; i++ {
			fmt.Fprintf(&b, "#define A%d (A%d+1)\n", i, i-1)
		}
		for i := 0; i < 20000; i++ {
			chunk(&b, i)
			b.WriteString("int v = A30;\n")
		}
	case "plain100000":
		b.WriteString("#define N 100\n")
		for i := 0; i < 100000; i++ {
			chunk(&b, i)
			b.WriteString("int a[N];\n")
		}
	case "enumtable":
		for i := 0; i < 200; i++ {
			fmt.Fprintf(&b, "#define K_%d (%d | FLAG_%d)\n#define FLAG_%d (1u << %d)\n", i, i, i%16, i%16, i%16)
		}
		for r := 0; r < 100; r++ {
			for i := 0; i < 200; i++ {
				chunk(&b, i)
				fmt.Fprintf(&b, "case K_%d: x += K_%d;\n", i, (i*7+r)%200)
			}
		}
	case "nomacros":
		for i := 0; i < 50000; i++ {
			fmt.Fprintf(&b, "int v%d = %d + w%d * 3;\n", i, i, i)
		}
	case "functionlike":
		b.WriteString("#define SQ(x) ((x)*(x))\n#define ADD(a, b) ((a)+(b))\n")
		for i := 0; i < 20000; i++ {
			chunk(&b, i)
			fmt.Fprintf(&b, "int v%d = ADD(SQ(%d), SQ(v));\n", i, i)
		}
	case "headers":
		dir, err := os.ReadDir("../../headers")
		if err != nil {
			return "", options
		}
		for _, e := range dir {
			if !strings.HasPrefix(e.Name(), "__") && e.Name() != "stdunwind.h" && e.Name() != "ucontext.h" {
				fmt.Fprintf(&b, "#include <%s>\n", e.Name())
			}
		}
		options.IncludeFS = os.DirFS("../../headers")
	}
	return b.String(), options
}

func BenchmarkMemo(b *testing.B) {
	for _, name := range []string{"chain30x20000", "plain100000", "enumtable", "headers", "nomacros", "functionlike"} {
		source, options := memoBenchSource(name)
		if source == "" {
			b.Fatalf("no source for %s", name)
		}
		for _, mode := range []string{"off", "on"} {
			b.Run(name+"/"+mode, func(b *testing.B) {
				b.ReportAllocs()
				for i := 0; i < b.N; i++ {
					var memo *macroMemo
					if mode == "on" {
						memo = newMacroMemo()
					}
					if _, _, err := preprocessSourceMemo(source, options, HostTarget(), memo); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}
