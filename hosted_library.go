package nyancc

import (
	"fmt"
	"github.com/nyanjit/nyancc/internal/frontend"
	"runtime"
	"strings"
)

// hostedLibrary resolves referenced symbols against the GNU libc declarations
// in StandardHeaders. Its handle lives as long as the compiled program.
type hostedLibrary struct {
	arch      string
	functions map[string]frontend.CType
	objects   map[string]frontend.CType
	lookup    func(string) (uintptr, error)
	release   func() error
}

func (l *hostedLibrary) loadDeclarations() error {
	if l.functions != nil {
		return nil
	}
	const source = `#define _GNU_SOURCE 1
#include <assert.h>
#include <ctype.h>
#include <errno.h>
#include <inttypes.h>
#include <locale.h>
#include <setjmp.h>
#include <signal.h>
#include <stdio.h>
#include <stdlib.h>
#include <string.h>
#include <time.h>
#include <uchar.h>
#include <wchar.h>
#include <wctype.h>
/* Used internally by the C23 scanf compatibility implementation. */
FILE *fmemopen(void *, size_t, const char *);
void flockfile(FILE *);
void funlockfile(FILE *);
int clock_getres(int, struct timespec *);
int clock_gettime(int, struct timespec *);
[[noreturn]] void __nyancc_host_exit(int);
/* Used by the unwind chain's thread-exit guard (library/unwind_thread.c). */
int pthread_key_create(unsigned int *, void (*)(void *));
int pthread_setspecific(unsigned int, const void *);
/* POSIX functions a program may call from a signal handler (the POSIX
   async-signal-safe list, docs/DESIGN-unwind.md 2.4) without nyancc shipping the
   headers that declare them: a program declares them itself and they resolve
   here when the declaration agrees with the C library's. */
long write(int, const void *, unsigned long);
long read(int, void *, unsigned long);
int close(int);
void _exit(int);
int getpid(void);
int getppid(void);
int pause(void);
unsigned int sleep(unsigned int);
unsigned int alarm(unsigned int);
int dup(int);
int dup2(int, int);
int pipe(int *);
long lseek(int, long, int);
int open(const char *, int, ...);
unsigned long pthread_self(void);
int pthread_kill(unsigned long, int);
int pthread_sigmask(int, const sigset_t *, sigset_t *);
int usleep(unsigned int);
int nanosleep(const struct timespec *, struct timespec *);
`
	unit, err := translateIntUnitForTarget(TranslationUnit{
		Source: source, Options: SourceOptions{IncludeFS: StandardHeaders(), Name: "<nyancc/libc>"},
	}, l.arch)
	if err != nil {
		return fmt.Errorf("compile hosted library declarations: %w", err)
	}
	l.functions, l.objects = make(map[string]frontend.CType), make(map[string]frontend.CType)
	for _, decl := range unit.Declarations {
		l.functions[decl.Name] = frontend.DeclarationFunctionType(decl)
	}
	for _, decl := range unit.Objects {
		l.objects[decl.Name] = decl.Typ
	}
	return nil
}

// functionSymbol checks a declaration and returns its GNU libc symbol without
// opening a library, so it can also be used for cross-target emission.
func (l *hostedLibrary) functionSymbol(decl *frontend.IntFunctionDecl) (string, error) {
	if err := l.loadDeclarations(); err != nil {
		return "", err
	}
	name := decl.Name
	if legacy, ok := strings.CutPrefix(name, "__nyancc_legacy_"); ok && (isC23IntegerConversion(legacy) || isC23NarrowScanner(legacy) || isC23WideScanner(legacy) || isC23Printer(legacy)) {
		name = legacy
	}
	typ, ok := l.functions[name]
	if !ok || !frontend.CompatibleExternalCType(typ, frontend.DeclarationFunctionType(decl)) {
		return "", nil
	}
	if name != decl.Name {
		if isC23NarrowScanner(name) || isC23WideScanner(name) {
			return "__isoc99_" + name, nil
		}
		return name, nil
	}
	switch name {
	case "__nyancc_host_exit":
		name = "exit"
	case "scanf", "fscanf", "sscanf", "vscanf", "vfscanf", "vsscanf",
		"wscanf", "fwscanf", "swscanf", "vwscanf", "vfwscanf", "vswscanf",
		"strtol", "strtoll", "strtoul", "strtoull", "strtoimax", "strtoumax",
		"wcstol", "wcstoll", "wcstoul", "wcstoull",
		"wcstoimax", "wcstoumax":
		name = "__isoc23_" + name
	}
	return name, nil
}

func (l *hostedLibrary) resolveFunction(decl *frontend.IntFunctionDecl) (uintptr, error) {
	if runtime.GOOS != "linux" || !hostedLibcArch(l.arch) {
		return 0, nil
	}
	name, err := l.functionSymbol(decl)
	if err != nil || name == "" {
		return 0, err
	}
	return l.resolve(name)
}

// objectSymbol checks a declaration without loading the host library.
func (l *hostedLibrary) objectSymbol(decl *frontend.IntObjectDecl) (string, error) {
	if err := l.loadDeclarations(); err != nil {
		return "", err
	}
	typ, ok := l.objects[decl.Name]
	if !ok || !frontend.CompatibleExternalCType(typ, decl.Typ) {
		return "", nil
	}
	return decl.Name, nil
}

func (l *hostedLibrary) resolveObject(decl *frontend.IntObjectDecl) (uintptr, error) {
	if runtime.GOOS != "linux" || !hostedLibcArch(l.arch) {
		return 0, nil
	}
	name, err := l.objectSymbol(decl)
	if err != nil || name == "" {
		return 0, err
	}
	return l.resolve(name)
}

func (l *hostedLibrary) resolve(name string) (uintptr, error) {
	if l.lookup == nil {
		lookup, release, err := openNativeLibc()
		if err != nil {
			return 0, fmt.Errorf("open hosted C library: %w", err)
		}
		l.lookup, l.release = lookup, release
	}
	address, err := l.lookup(name)
	if err != nil {
		return 0, fmt.Errorf("look up GNU libc symbol %s: %w", name, err)
	}
	return address, nil
}

func (l *hostedLibrary) close() error {
	if l.release == nil {
		return nil
	}
	release := l.release
	l.lookup, l.release = nil, nil
	return release()
}

// hostedLibcArch says whether the GNU libc of this process can serve a
// program for the architecture: the JIT's hosts with a libc (the binary is
// dynamically linked through purego's fakecgo).
func hostedLibcArch(arch string) bool {
	return arch == "arm64" || arch == "amd64" || arch == "386"
}
