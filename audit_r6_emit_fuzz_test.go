//go:build linux && (amd64 || arm64)

package nyancc

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/compile"
)

// Setting NYANCC_FUZZ_EMIT makes the differential fuzzers (fuzz_*_test.go) also
// run every generated batch as a relocatable object linked by the system
// compiler, with the freestanding translation environment as well as the
// hosted one, so the ELF output modes see the same corpus as the JIT.
func init() {
	if os.Getenv("NYANCC_FUZZ_EMIT") != "" {
		fzxExtraFlavors = append(fzxExtraFlavors, fzxObjectFlavor)
	}
}

func fzxObjectFlavor(b fuzzBatch) (map[string][]int32, error) {
	out := map[string][]int32{}
	for _, mode := range []struct {
		name   string
		hosted bool
	}{{"ObjectHosted", true}, {"ObjectFreestanding", false}} {
		got, err := fzxLinkAndRun(b, mode.hosted)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", mode.name, err)
		}
		out[mode.name] = got
	}
	return out, nil
}

func fzxLinkAndRun(b fuzzBatch, hosted bool) ([]int32, error) {
	object, err := EmitObject(TranslationUnit{Source: b.source, Options: SourceOptions{Hosted: hosted, IncludeFS: StandardHeaders()}}, compile.TargetSpec{}, abi.C)
	if err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp("", "nyancc-fuzz-emit-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	var m strings.Builder
	m.WriteString("#include <stdio.h>\n")
	for _, n := range b.names {
		fmt.Fprintf(&m, "int %s(void);\n", n)
	}
	m.WriteString("int main(void) {\n")
	for _, n := range b.names {
		fmt.Fprintf(&m, "printf(\"%%d\\n\", %s());\n", n)
	}
	m.WriteString("return 0; }\n")
	objectPath, mainPath, image := filepath.Join(dir, "a.o"), filepath.Join(dir, "m.c"), filepath.Join(dir, "x")
	if err := os.WriteFile(objectPath, object, 0o600); err != nil {
		return nil, err
	}
	if err := os.WriteFile(mainPath, []byte(m.String()), 0o600); err != nil {
		return nil, err
	}
	if o, err := exec.Command(gccPath, "-w", "-o", image, objectPath, mainPath, "-lm", "-latomic").CombinedOutput(); err != nil {
		return nil, fmt.Errorf("link: %v\n%.400s", err, o)
	}
	o, err := exec.Command(image).Output()
	if err != nil {
		return nil, fmt.Errorf("run: %v", err)
	}
	var res []int32
	for _, l := range strings.Fields(string(o)) {
		v, _ := strconv.Atoi(l)
		res = append(res, int32(v))
	}
	return res, nil
}

var _ = testing.Short
