package nyancc

import (
	"fmt"
	"github.com/nyanjit/nyancc/internal/frontend"
)

// threadsLibrary owns a lazily opened libc handle for C11 threads functions.
type threadsLibrary struct {
	lookup  func(string) (uintptr, error)
	release func() error
}

func isThreadsDeclaration(decl *frontend.IntFunctionDecl, arch string) bool {
	if decl == nil || decl.Internal || decl.Variadic || !hostedLibcArch(arch) {
		return false
	}
	ft := frontend.TargetFor(arch)
	scalar := func(t, want frontend.CType) bool { return frontend.CompatibleCType(t.Unqualified(), want) }
	intType := func(t frontend.CType) bool { return scalar(t, frontend.TargetIntType) }
	ulongType := func(t frontend.CType) bool { return scalar(t, ft.ULong()) }
	uintType := func(t frontend.CType) bool { return scalar(t, frontend.TargetUInt) }
	voidType := func(t frontend.CType) bool { return scalar(t, frontend.TargetVoid) }
	pointer := func(t frontend.CType, constant bool, check func(frontend.CType) bool) bool {
		if !t.IsPointer() || t.Elem == nil {
			return false
		}
		q := frontend.CQualifier(0)
		if constant {
			q = frontend.CConst
		}
		return t.Elem.Qualifiers() == q && check(t.Elem.Unqualified())
	}
	voidPtr := func(t frontend.CType) bool { return pointer(t, false, voidType) }
	intPtr := func(t frontend.CType) bool { return pointer(t, false, intType) }
	ulongPtr := func(t frontend.CType) bool { return pointer(t, false, ulongType) }
	uintPtr := func(t frontend.CType) bool { return pointer(t, false, uintType) }
	wordAlign := 8
	if arch == "386" {
		wordAlign = 4 // glibc i386: long long and the structures of long are 4-byte aligned
	}
	record := func(t frontend.CType, tag string, union bool, size int, fields []string, types []frontend.CType) bool {
		r := t.Record
		if !t.IsRecord() || r == nil || !r.Complete || r.Tag != tag || r.Union != union || t.Size() != size || t.Align() != wordAlign && !(tag == "__nyancc_cnd_t" && arch == "386" && t.Align() == 8) && tag != "__nyancc_once_flag" || len(r.Fields) != len(fields) {
			return false
		}
		if tag == "__nyancc_once_flag" && t.Align() != 4 {
			return false
		}
		for i, f := range r.Fields {
			if f.Name != fields[i] || f.BitField || f.HasAlignment || !frontend.CompatibleCType(f.Typ, types[i]) {
				return false
			}
		}
		return true
	}
	// The header's storage arrays are unsigned char, so the check does not
	// depend on the unit's plain char signedness (-fsigned-char).
	uchar := frontend.TargetFor(arch).Integer(frontend.ScalarChar, true)
	char40, _ := frontend.ArrayOf(uchar, 40)
	char48, _ := frontend.ArrayOf(uchar, 48)
	char24, _ := frontend.ArrayOf(uchar, 24)
	mtxSize, mtxChars := 40, char40
	if arch == "arm64" {
		mtxSize, mtxChars = 48, char48
	}
	if arch == "386" {
		mtxSize, mtxChars = 24, char24
	}
	mtx := func(t frontend.CType) bool {
		return record(t, "__nyancc_mtx_t", true, mtxSize, []string{"__size", "__align"}, []frontend.CType{mtxChars, ft.Long()})
	}
	cnd := func(t frontend.CType) bool {
		return record(t, "__nyancc_cnd_t", true, 48, []string{"__size", "__align"}, []frontend.CType{char48, ft.LongLong()})
	}
	once := func(t frontend.CType) bool {
		return record(t, "__nyancc_once_flag", false, 4, []string{"__data"}, []frontend.CType{frontend.TargetIntType})
	}
	tm := func(t frontend.CType) bool {
		return record(t, "timespec", false, 2*frontend.TargetFor(arch).Long().Size(), []string{"tv_sec", "tv_nsec"}, []frontend.CType{ft.Long(), ft.Long()})
	}
	mtxPtr := func(t frontend.CType) bool { return pointer(t, false, mtx) }
	cndPtr := func(t frontend.CType) bool { return pointer(t, false, cnd) }
	oncePtr := func(t frontend.CType) bool { return pointer(t, false, once) }
	timePtr := func(t frontend.CType) bool { return pointer(t, true, tm) }
	mutableTimePtr := func(t frontend.CType) bool { return pointer(t, false, tm) }
	callback := func(t frontend.CType, result frontend.CType, params ...frontend.CType) bool {
		if !t.IsPointer() || t.Elem == nil || !t.Elem.IsFunction() || t.Elem.Function == nil {
			return false
		}
		fn := t.Elem.Function
		if fn.Variadic || !scalar(fn.Result, result) || len(fn.Params) != len(params) {
			return false
		}
		for i, p := range fn.Params {
			if !frontend.CompatibleCType(p.Typ.Unqualified(), params[i]) {
				return false
			}
		}
		return true
	}
	start := func(t frontend.CType) bool {
		return callback(t, frontend.TargetIntType, ft.PointerTo(frontend.TargetVoid))
	}
	destructor := func(t frontend.CType) bool {
		return callback(t, frontend.TargetVoid, ft.PointerTo(frontend.TargetVoid))
	}
	initFn := func(t frontend.CType) bool { return callback(t, frontend.TargetVoid) }
	var result func(frontend.CType) bool = intType
	var args []func(frontend.CType) bool
	switch decl.Name {
	case "thrd_create":
		args = []func(frontend.CType) bool{ulongPtr, start, voidPtr}
	case "thrd_current":
		result = ulongType
	case "thrd_detach":
		args = []func(frontend.CType) bool{ulongType}
	case "thrd_equal":
		args = []func(frontend.CType) bool{ulongType, ulongType}
	case "thrd_exit":
		result = voidType
		args = []func(frontend.CType) bool{intType}
	case "thrd_join":
		args = []func(frontend.CType) bool{ulongType, intPtr}
	case "thrd_sleep":
		args = []func(frontend.CType) bool{timePtr, mutableTimePtr}
	case "thrd_yield":
		result = voidType
	case "mtx_init":
		args = []func(frontend.CType) bool{mtxPtr, intType}
	case "mtx_destroy":
		result = voidType
		args = []func(frontend.CType) bool{mtxPtr}
	case "mtx_lock", "mtx_trylock", "mtx_unlock":
		args = []func(frontend.CType) bool{mtxPtr}
	case "mtx_timedlock":
		args = []func(frontend.CType) bool{mtxPtr, timePtr}
	case "cnd_init", "cnd_signal", "cnd_broadcast":
		args = []func(frontend.CType) bool{cndPtr}
	case "cnd_destroy":
		result = voidType
		args = []func(frontend.CType) bool{cndPtr}
	case "cnd_wait":
		args = []func(frontend.CType) bool{cndPtr, mtxPtr}
	case "cnd_timedwait":
		args = []func(frontend.CType) bool{cndPtr, mtxPtr, timePtr}
	case "tss_create":
		args = []func(frontend.CType) bool{uintPtr, destructor}
	case "tss_delete":
		result = voidType
		args = []func(frontend.CType) bool{uintType}
	case "tss_get":
		result = voidPtr
		args = []func(frontend.CType) bool{uintType}
	case "tss_set":
		args = []func(frontend.CType) bool{uintType, voidPtr}
	case "call_once":
		result = voidType
		args = []func(frontend.CType) bool{oncePtr, initFn}
	default:
		return false
	}
	if !result(decl.Result) || len(decl.Params) != len(args) {
		return false
	}
	for i, arg := range args {
		if !arg(decl.Params[i]) {
			return false
		}
	}
	return true
}

func (l *threadsLibrary) resolve(decl *frontend.IntFunctionDecl, arch string) (uintptr, error) {
	if !isThreadsDeclaration(decl, arch) {
		return 0, nil
	}
	if l.lookup == nil {
		lookup, release, err := openNativeLibc()
		if err != nil {
			return 0, fmt.Errorf("open C threads library: %w", err)
		}
		l.lookup, l.release = lookup, release
	}
	address, err := l.lookup(decl.Name)
	if err != nil {
		return 0, fmt.Errorf("resolve C threads function %s: %w", decl.Name, err)
	}
	return address, nil
}

func (l *threadsLibrary) close() error {
	if l.release == nil {
		return nil
	}
	release := l.release
	l.lookup, l.release = nil, nil
	return release()
}
