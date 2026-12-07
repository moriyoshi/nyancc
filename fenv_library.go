package nyancc

import "github.com/nyanjit/nyancc/internal/frontend"

// isFenvDeclaration recognizes the glibc signatures for the selected target.
// Record tags are reserved for the implementation's fenv.h types.
func isFenvDeclaration(decl *frontend.IntFunctionDecl, arch string) bool {
	if decl == nil || decl.Internal || decl.Variadic || !frontend.CompatibleCType(decl.Result.Unqualified(), frontend.TargetIntType) {
		return false
	}
	if arch != "amd64" && arch != "arm64" {
		return false
	}
	intArg := func(t frontend.CType) bool { return frontend.CompatibleCType(t.Unqualified(), frontend.TargetIntType) }
	ptr := func(t frontend.CType, kind string, constant bool) bool {
		t = t.Unqualified()
		if !t.IsPointer() || t.Elem == nil {
			return false
		}
		e := *t.Elem
		q := frontend.CQualifier(0)
		if constant {
			q = frontend.CConst
		}
		if e.Qualifiers() != q {
			return false
		}
		e = e.Unqualified()
		switch kind {
		case "except":
			if arch == "amd64" {
				return frontend.CompatibleCType(e, frontend.TargetUShort)
			}
			return frontend.CompatibleCType(e, frontend.TargetUInt)
		case "mode":
			if arch == "arm64" {
				return frontend.CompatibleCType(e, frontend.TargetUInt)
			}
			return isFenvRecord(e, arch, kind)
		case "env":
			return isFenvRecord(e, arch, kind)
		}
		return false
	}
	switch decl.Name {
	case "fegetround":
		return len(decl.Params) == 0
	case "feclearexcept", "feraiseexcept", "fesetexcept", "fetestexcept", "fesetround":
		return len(decl.Params) == 1 && intArg(decl.Params[0])
	case "fegetexceptflag":
		return len(decl.Params) == 2 && ptr(decl.Params[0], "except", false) && intArg(decl.Params[1])
	case "fesetexceptflag", "fetestexceptflag":
		return len(decl.Params) == 2 && ptr(decl.Params[0], "except", true) && intArg(decl.Params[1])
	case "fegetenv", "feholdexcept":
		return len(decl.Params) == 1 && ptr(decl.Params[0], "env", false)
	case "fesetenv", "feupdateenv":
		return len(decl.Params) == 1 && ptr(decl.Params[0], "env", true)
	case "fegetmode":
		return len(decl.Params) == 1 && ptr(decl.Params[0], "mode", false)
	case "fesetmode":
		return len(decl.Params) == 1 && ptr(decl.Params[0], "mode", true)
	}
	return false
}

// Check the complete reserved record definition as well as its tag. This
// prevents a different, same-sized struct from qualifying for libm lookup.
func isFenvRecord(t frontend.CType, arch, kind string) bool {
	if !t.IsRecord() || t.Record == nil || !t.Record.Complete || t.Record.Union {
		return false
	}
	type member struct {
		name string
		typ  frontend.CType
		bits int
	}
	var fields []member
	tag, size := "__nyancc_fenv_t", 8
	switch {
	case kind == "mode" && arch == "amd64":
		tag = "__nyancc_femode_t"
		fields = []member{{"__control_word", frontend.TargetUShort, 0}, {"__reserved", frontend.TargetUShort, 0}, {"__mxcsr", frontend.TargetUInt, 0}}
	case kind == "env" && arch == "arm64":
		fields = []member{{"__fpcr", frontend.TargetUInt, 0}, {"__fpsr", frontend.TargetUInt, 0}}
	case kind == "env" && arch == "amd64":
		size = 32
		fields = []member{{"__control_word", frontend.TargetUShort, 0}, {"__reserved1", frontend.TargetUShort, 0}, {"__status_word", frontend.TargetUShort, 0}, {"__reserved2", frontend.TargetUShort, 0}, {"__tags", frontend.TargetUShort, 0}, {"__reserved3", frontend.TargetUShort, 0}, {"__eip", frontend.TargetUInt, 0}, {"__cs_selector", frontend.TargetUShort, 0}, {"__opcode", frontend.TargetUInt, 11}, {"__reserved4", frontend.TargetUInt, 5}, {"__data_offset", frontend.TargetUInt, 0}, {"__data_selector", frontend.TargetUShort, 0}, {"__reserved5", frontend.TargetUShort, 0}, {"__mxcsr", frontend.TargetUInt, 0}}
	default:
		return false
	}
	if t.Record.Tag != tag || t.Size() != size || t.Align() != 4 || len(t.Record.Fields) != len(fields) {
		return false
	}
	for i, want := range fields {
		got := t.Record.Fields[i]
		if got.Name != want.name || !frontend.CompatibleCType(got.Typ, want.typ) || got.BitField != (want.bits != 0) || got.Bits != want.bits || got.HasAlignment {
			return false
		}
	}
	return true
}

func (l *complexMathLibrary) resolveFenv(decl *frontend.IntFunctionDecl, arch string) (uintptr, error) {
	if !isFenvDeclaration(decl, arch) {
		return 0, nil
	}
	return l.resolveSymbol(decl.Name)
}
