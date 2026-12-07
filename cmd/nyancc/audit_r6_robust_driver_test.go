package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Malformed command lines and unusable input files are reported with a
// message and a nonzero status; they never panic, hang, or exhaust memory.
func TestRobustDriverBadInputs(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, data []byte, mode os.FileMode) string {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, data, mode); err != nil {
			t.Fatal(err)
		}
		return p
	}
	ok := write("ok.c", []byte("int main(void){return 0;}\n"), 0o644)
	garbage := make([]byte, 4096)
	for i := range garbage {
		garbage[i] = byte(i*31 + 7)
	}
	binary := write("garbage.c", garbage, 0o644)
	nul := write("nul.c", []byte("int main(void){return 0;}\n\x00\x00"), 0o644)
	noNewline := write("nonl.c", []byte("int main(void){return 0;}"), 0o644)
	empty := write("empty.c", nil, 0o644)
	deep := write("deep.c", []byte("int main(void){return "+strings.Repeat("(", 200000)+"1"+strings.Repeat(")", 200000)+";}\n"), 0o644)
	unreadable := write("unreadable.c", []byte("int main(void){return 0;}\n"), 0)
	cases := []struct {
		name   string
		args   []string
		status int
		stderr string
	}{
		{"no arguments", nil, 2, "no input files"},
		{"missing file", []string{filepath.Join(dir, "missing.c")}, 1, "no such file"},
		{"directory", []string{dir}, 1, "directory"},
		{"binary garbage", []string{binary}, 1, "nyancc:"},
		{"binary garbage emitted", []string{"-emit-object", binary}, 1, "nyancc:"},
		{"embedded NUL", []string{nul}, 1, "nyancc:"},
		{"no final newline emitted", []string{"-emit-object", noNewline}, 0, ""},
		{"empty file", []string{empty}, 1, "main"},
		{"nesting depth", []string{deep}, 1, "nesting is too deep"},
		{"unknown option", []string{"-bogus", ok}, 1, "unrecognized command-line option '-bogus'"},
		{"lone dash is stdin", []string{"-"}, 1, "main"},
		{"-o without value", []string{"-o"}, 2, "missing filename after '-o'"},
		{"-abi without value", []string{"-abi"}, 2, "-abi requires"},
		{"-abi invalid", []string{"-abi", "x", ok}, 2, "invalid ABI"},
		{"-target without emission", []string{"-target", "arm64", ok}, 2, "-target requires"},
		{"-target unknown", []string{"-emit-object", "-target", "nosuch", ok}, 1, "nyancc:"},
		{"-emit-go-asm without package", []string{"-emit-go-asm"}, 2, "package name"},
		{"-emit-go-asm bad package", []string{"-emit-go-asm", "1 2", ok}, 1, "package name"},
		{"missing include directory", []string{"-emit-object", "-I", filepath.Join(dir, "none"), ok}, 0, ""},
		{"program arguments with emission", []string{"-emit-object", ok, "--", "x"}, 2, "does not accept"},
		{"conflicting emissions", []string{"-emit-raw", "-emit-object", ok}, 2, "cannot be combined"},
	}
	if os.Getuid() != 0 {
		cases = append(cases, struct {
			name   string
			args   []string
			status int
			stderr string
		}{"unreadable file", []string{unreadable}, 1, "permission denied"})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			status := run(tc.args, &stdout, &stderr)
			if status != tc.status || !strings.Contains(stderr.String(), tc.stderr) {
				t.Fatalf("status %d, stderr %q; want status %d containing %q", status, stderr.String(), tc.status, tc.stderr)
			}
			if tc.status == 1 && stdout.Len() != 0 {
				t.Fatalf("wrote %d bytes to stdout on failure", stdout.Len())
			}
		})
	}
}

// A source that never ends, such as /dev/zero, must be refused rather than
// read until memory runs out.
func TestRobustDriverEndlessSource(t *testing.T) {
	if _, err := os.Stat("/dev/zero"); err != nil {
		t.Skip("no /dev/zero")
	}
	var stdout, stderr bytes.Buffer
	if status := run([]string{"/dev/zero"}, &stdout, &stderr); status != 1 || !strings.Contains(stderr.String(), "larger than") {
		t.Fatalf("status %d, stderr %q", status, stderr.String())
	}
}

// A diagnostic names the file once.
func TestRobustDriverDiagnosticNamesFileOnce(t *testing.T) {
	p := filepath.Join(t.TempDir(), "bad.c")
	if err := os.WriteFile(p, []byte("int main(void){return 0;}\n#error boom\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	if status := run([]string{p}, &stdout, &stderr); status != 1 {
		t.Fatalf("status %d", status)
	}
	if n := strings.Count(stderr.String(), "bad.c"); n != 1 {
		t.Fatalf("file named %d times: %q", n, stderr.String())
	}
}

// A FIFO in the source directory blocks open forever, and a symbolic link to a
// device never ends; #include and #embed refuse both.
func TestRobustDriverNonRegularInclude(t *testing.T) {
	dir := t.TempDir()
	if err := syscall.Mkfifo(filepath.Join(dir, "fifo"), 0o644); err != nil {
		t.Skip(err)
	}
	if err := os.Symlink("/dev/zero", filepath.Join(dir, "zero")); err != nil {
		t.Skip(err)
	}
	for name, src := range map[string]string{
		"include fifo": "#include \"fifo\"\nint main(void){return 0;}\n",
		"embed fifo":   "const char d[]={\n#embed \"fifo\"\n};\nint main(void){return 0;}\n",
		"include zero": "#include \"zero\"\nint main(void){return 0;}\n",
		"embed zero":   "const char d[]={\n#embed \"zero\"\n};\nint main(void){return 0;}\n",
	} {
		t.Run(name, func(t *testing.T) {
			p := filepath.Join(dir, strings.ReplaceAll(name, " ", "_")+".c")
			if err := os.WriteFile(p, []byte(src), 0o644); err != nil {
				t.Fatal(err)
			}
			done := make(chan int, 1)
			var stderr bytes.Buffer
			go func() { done <- run([]string{p}, new(bytes.Buffer), &stderr) }()
			select {
			case status := <-done:
				if status != 1 || !strings.Contains(stderr.String(), "not a regular file") {
					t.Fatalf("status %d, stderr %q", status, stderr.String())
				}
			case <-time.After(20 * time.Second):
				t.Fatal("blocked")
			}
		})
	}
}
