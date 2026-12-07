package cparse

import (
	"context"
	"strings"
	"testing"
	"testing/fstest"
)

func TestParseFS(t *testing.T) {
	fsys := fstest.MapFS{
		"proj/main.c":  {Data: []byte("#include \"dep.h\"\nint f(void) { return N; }\n")},
		"proj/dep.h":   {Data: []byte("#define N 3\nstruct S { int a; };\n")},
		"other/dep.h":  {Data: []byte("#error wrong directory\n")},
		"proj/big.c":   {Data: []byte(strings.Repeat("int a;\n", 20))},
		"proj/inc/x.h": {Data: []byte("int x;\n")},
	}
	u, err := ParseFS(context.Background(), fsys, "proj/main.c", Config{})
	if err != nil {
		t.Fatal(err)
	}
	if !u.Complete || u.Name != "proj/main.c" {
		t.Fatalf("complete=%v name=%q diags=%v", u.Complete, u.Name, u.Diagnostics)
	}
	found := false
	for fn := range u.Functions() {
		found = found || fn.Name == "f"
	}
	if !found {
		t.Fatal("f not found")
	}
	// A file at the root of the file system keeps the whole FS as SourceDir.
	root := fstest.MapFS{"a.c": {Data: []byte("#include \"b.h\"\nint v = B;\n")}, "b.h": {Data: []byte("#define B 1\n")}}
	if u, err = ParseFS(context.Background(), root, "a.c", Config{}); err != nil || !u.Complete {
		t.Fatalf("root file: %v %v", err, u)
	}
	// Preprocess reads the same way.
	p, err := PreprocessFS(context.Background(), root, "a.c", Config{})
	if err != nil || len(p.Tokens()) == 0 {
		t.Fatalf("PreprocessFS: %v", err)
	}
	// Missing file and over-limit file are errors.
	if _, err := ParseFS(context.Background(), fsys, "proj/none.c", Config{}); err == nil {
		t.Fatal("missing file: no error")
	}
	if _, err := ParseFS(context.Background(), fsys, "proj/big.c", Config{Limits: Limits{MaxSourceBytes: 10}}); err == nil {
		t.Fatal("over-limit file: no error")
	}
	if _, err := ParseFS(context.Background(), nil, "x.c", Config{}); err == nil {
		t.Fatal("nil fs: no error")
	}
}
