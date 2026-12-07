package nyancc

import (
	"encoding/binary"
	"strings"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
	"github.com/nyanjit/nyancc/internal/frontend"
)

func TestCompileProgramStaticStorage(t *testing.T) {
	requireJITHost(t)
	sources := []TranslationUnit{
		{Source: "extern long shared;\nstatic int calls;\nint read(void);\n" +
			"int add(int n) { calls = calls + 1; shared = shared + n + calls; return read(); }\n" +
			"static unsigned char marker = 257;\n" +
			"int byte_step(void) { return marker = marker + 257; }\n"},
		{Source: "long shared = 1 ? 31 : 1 / 0;\nstatic int calls = 1;\n" +
			"int read(void) { return shared + calls; }\n"},
	}
	for _, tc := range []struct {
		name string
		abi  abi.Flavor
	}{{"C", abi.C}, {"Go", abi.Go}} {
		t.Run(tc.name, func(t *testing.T) {
			program, err := CompileProgram(sources, compile.TargetSpec{}, tc.abi)
			if err != nil {
				t.Fatal(err)
			}
			defer program.Close()
			assertProgramResult(t, program, "read", 32)
			assertProgramResult(t, program, "add", 42, 9)
			assertProgramResult(t, program, "add", 44, 0)
			assertProgramResult(t, program, "read", 44)
			assertProgramResult(t, program, "byte_step", 2)
			assertProgramResult(t, program, "byte_step", 3)
		})
	}
}

func TestStaticIntegerInitializerRules(t *testing.T) {
	skipOnILP32Host(t)
	tests := []struct {
		source  string
		want    uint64
		message string
	}{
		{"long x = -2;\n", ^uint64(1), ""},
		{"unsigned long x = 0 - 1UL;\n", ^uint64(0), ""},
		{"int x = 1 ? 42 : 1 / 0;\n", 42, ""},
		{"int x = 0 && 1 / 0;\n", 0, ""},
		{"int x = 2147483647 + 1;\n", 0, "outside the range of int"},
		{"long x = (-9223372036854775807L - 1) % -1;\n", 0, "outside the range of long"},
		{"int x = 1 << 32;\n", 0, "invalid constant shift count"},
		{"int other = 1; int x = other;\n", 0, "arithmetic constant expression"},
	}
	for _, tt := range tests {
		unit, err := translateIntUnit(TranslationUnit{Source: tt.source})
		if err != nil {
			if tt.message != "" && strings.Contains(err.Error(), tt.message) {
				continue
			}
			t.Fatal(err)
		}
		linked, err := frontend.LinkIntTranslationUnits([]*frontend.IntTranslationUnit{unit})
		if err != nil {
			t.Fatal(err)
		}
		data, err := frontend.InitializeCObjects(linked.Objects, linked.ObjectTargets, linked.Targets)
		if tt.message != "" {
			if err == nil || !strings.Contains(err.Error(), tt.message) {
				t.Errorf("%q: got error %v, want %q", tt.source, err, tt.message)
			}
			continue
		}
		image, ok := data["x"]
		var bits [8]byte
		copy(bits[:], image.Contents)
		got := binary.LittleEndian.Uint64(bits[:])
		if err != nil || !ok || got != tt.want {
			t.Errorf("%q: got %#x (present %v), error %v, want %#x", tt.source, got, ok, err, tt.want)
		}
	}
}
