//go:build linux

package main

import (
	"bytes"
	"debug/elf"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func checkFreestandingTLSImage(t *testing.T, image string) {
	t.Helper()
	file, err := elf.Open(image)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if file.Type != elf.ET_EXEC {
		t.Errorf("freestanding TLS image type is %s, want ET_EXEC", file.Type)
	}
	foundTLS := false
	for _, prog := range file.Progs {
		if prog.Type == elf.PT_INTERP {
			t.Error("freestanding executable has a PT_INTERP program header")
		}
		if prog.Type == elf.PT_TLS {
			foundTLS = true
			if prog.Filesz == 0 || prog.Memsz <= prog.Filesz {
				t.Errorf("PT_TLS does not contain initialized and zero-filled data: filesz=%d memsz=%d", prog.Filesz, prog.Memsz)
			}
		}
	}
	if !foundTLS {
		t.Error("freestanding executable has no PT_TLS program header")
	}
}

func TestFreestandingExecutableTLS(t *testing.T) {
	driver := freestandingTestCompiler(t)
	dir := t.TempDir()
	start := writeExecutableTestSource(t, dir, "start.c", `
extern _Thread_local int value, zero;
extern _Thread_local int aligned;
extern _Thread_local int *pointer;
extern int target;
int *peer_value(void);
int peer_check(void);
int _start(int argc, char **argv) {
    if (argc != 2 || argv[1][0] != 't' || argv[2]) return 6;
    if (value != 73 || zero != 0) return 1;
    if (((unsigned long)&aligned & 63) != 0 || aligned != 91) return 2;
    if (pointer != &target || *pointer != 37) return 3;
    if (peer_value() != &value || !peer_check()) return 4;
    value = 29; zero = 17; aligned = 33;
    if (peer_value() != &value || !peer_check()) return 5;
    return 0;
}
`)
	peer := writeExecutableTestSource(t, dir, "peer.c", `
_Thread_local int value = 73;
_Thread_local int zero;
_Alignas(64) _Thread_local int aligned = 91;
int target = 37;
_Thread_local int *pointer = &target;
int *peer_value(void) { return &value; }
int peer_check(void) {
    if (value == 73) return zero == 0 && aligned == 91 && pointer == &target;
    return value == 29 && zero == 17 && aligned == 33 && pointer == &target;
}
`)
	image := filepath.Join(dir, "image")
	var stdout, stderr bytes.Buffer
	if status := run([]string{"-ffreestanding", "-nostdlib", "-o", image, "-cc", driver, start, peer}, &stdout, &stderr); status != 0 {
		t.Fatalf("compile returned %d, stdout %q, stderr %q", status, &stdout, &stderr)
	}
	checkFreestandingTLSImage(t, image)
	if status := runFreestandingImage(t, image, "tls"); status != 0 {
		t.Errorf("image returned %d, want 0", status)
	}
	// Make the TLS template larger than its memory range. Startup should
	// stop before invoking _start if the metadata cannot be used.
	binary, err := os.ReadFile(image)
	if err != nil {
		t.Fatal(err)
	}
	file, err := elf.NewFile(bytes.NewReader(binary))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	programHeaders := int(file.ByteOrder.Uint64(binary[32:40]))
	programHeaderSize := int(file.ByteOrder.Uint16(binary[54:56]))
	for i, prog := range file.Progs {
		if prog.Type == elf.PT_TLS {
			memsz := programHeaders + i*programHeaderSize + 40
			file.ByteOrder.PutUint64(binary[memsz:memsz+8], 0)
			break
		}
	}
	invalidImage := filepath.Join(dir, "invalid-tls")
	if err := os.WriteFile(invalidImage, binary, 0700); err != nil {
		t.Fatal(err)
	}
	if status := runFreestandingImage(t, invalidImage); status != 127 {
		t.Errorf("image with invalid TLS metadata returned %d, want 127", status)
	}
}

func TestFreestandingExecutableTLSFromArchive(t *testing.T) {
	driver := freestandingTestCompiler(t)
	archiver, err := exec.LookPath("ar")
	if err != nil {
		t.Skip("system archiver unavailable")
	}
	dir := t.TempDir()
	peer := writeExecutableTestSource(t, dir, "peer.c", `
static _Thread_local int initialized = 81;
static _Thread_local int zero;
int peer(void) {
    if (initialized != 81 || zero != 0) return 1;
    initialized = 10; zero = 20;
    return initialized + zero == 30 ? 0 : 2;
}
`)
	object := filepath.Join(dir, "peer.o")
	if out, err := exec.Command(driver, "-ffreestanding", "-fno-stack-protector", "-c", peer, "-o", object).CombinedOutput(); err != nil {
		t.Fatalf("compile library: %v\n%s", err, out)
	}
	library := filepath.Join(dir, "libpeer.a")
	if out, err := exec.Command(archiver, "rcs", library, object).CombinedOutput(); err != nil {
		t.Fatalf("create archive: %v\n%s", err, out)
	}
	start := writeExecutableTestSource(t, dir, "start.c", "int peer(void); int _start(void) { return peer(); }\n")
	image := filepath.Join(dir, "image")
	var stdout, stderr bytes.Buffer
	if status := run([]string{"-ffreestanding", "-nostdlib", "-o", image, "-cc", driver, "-L", dir, "-lpeer", start}, &stdout, &stderr); status != 0 {
		t.Fatalf("link returned %d, stdout %q, stderr %q", status, &stdout, &stderr)
	}
	checkFreestandingTLSImage(t, image)
	if status := runFreestandingImage(t, image); status != 0 {
		t.Errorf("image returned %d, want 0", status)
	}
}
