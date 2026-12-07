package frontend

import "runtime"

// LongDoubleFormat is the representation of long double on a target.
type LongDoubleFormat uint8

const (
	// LongDoubleNone: the target has no long double (the compiler rejects the
	// type there).
	LongDoubleNone LongDoubleFormat = iota
	// LongDoubleX87: 80-bit x87 extended precision (explicit integer bit);
	// the object is 16 bytes on amd64 and 12 bytes on 386 (see
	// Target.Scalars).
	LongDoubleX87
	// LongDoubleBinary128: IEEE binary128 (implicit integer bit), as on arm64.
	LongDoubleBinary128
)

// VaListLayout is the layout of va_list on a target.
type VaListLayout uint8

const (
	// VaListNone: the target has no native va_list layout in the front end.
	VaListNone VaListLayout = iota
	// VaListSysVAMD64 is the System V AMD64 va_list: a one-element array of
	// a four-field record.
	VaListSysVAMD64
	// VaListAAPCS64 is the AAPCS64 va_list: a five-field record.
	VaListAAPCS64
	// VaListPointer is a plain pointer to the argument area (char *), as on
	// i386.
	VaListPointer
)

// Endianness is the byte order of a target.
type Endianness uint8

const (
	LittleEndian Endianness = iota
	BigEndian
)

// ScalarKind names a scalar type whose size and alignment a Target states.
type ScalarKind uint8

const (
	ScalarBool ScalarKind = iota
	ScalarChar
	ScalarShort
	ScalarInt
	ScalarLong
	ScalarLongLong
	ScalarPointer
	ScalarFloat
	ScalarDouble
	ScalarLongDouble
	ScalarInt128
	numScalarKinds
)

// ScalarLayout is the size and alignment of a scalar type, in bytes. Align is
// the alignment of the type as a member and as an object (_Alignof): on 386
// long long and double have size 8 and alignment 4. A kind the target does
// not have (long double on riscv64 here) is the zero value.
type ScalarLayout struct{ Size, Align int }

// Target describes the machine a translation unit is compiled for, as far as
// the front end depends on it. It is a plain comparable value that belongs
// to a parse session (the preprocessor and the parser take one explicitly),
// so units for different targets can be processed concurrently in one
// process; the front end keeps no per-target package-level state.
//
// The sizes of the standard types live in Scalars; the types derived from
// them (size_t, ptrdiff_t, wchar_t, intmax_t, intptr_t, int64) are named by
// kind. The front end builds its types from this data (Integer, SizeType,
// PointerTo, ...); the LP64 values TargetLong and the like are what those
// return on the six LP64 targets, and what the code generator still assumes.
type Target struct {
	// Arch is the GOARCH spelling of the architecture ("amd64", "arm64",
	// "386", "riscv64", "loong64", "ppc64le"). An unknown name gives a
	// Target with every optional feature absent and the LP64 sizes.
	Arch string
	// Endian is the byte order.
	Endian Endianness
	// Scalars is the size and alignment of every scalar kind, indexed by
	// ScalarKind. Use Sizeof and Alignof.
	Scalars [numScalarKinds]ScalarLayout
	// SizeKind, PtrdiffKind, IntMaxKind, IntPtrKind and Int64Kind name the
	// integer kind behind size_t (unsigned), ptrdiff_t, intmax_t/uintmax_t,
	// intptr_t/uintptr_t and the 64-bit exact-width type.
	SizeKind, PtrdiffKind, IntMaxKind, IntPtrKind, Int64Kind ScalarKind
	// PlainCharUnsigned says that plain char is unsigned: the psABI default
	// of arm64, riscv64 and ppc64le, or the result of -funsigned-char (see
	// WithPlainChar). amd64, 386 and loong64 default to signed.
	PlainCharUnsigned bool
	// WCharUnsigned says that wchar_t is unsigned int instead of int (arm64).
	WCharUnsigned bool
	// WCharLong says that wchar_t is long (or unsigned long) instead of int:
	// glibc's i386 headers, as gcc -m32 spells __WCHAR_TYPE__ (a 32-bit
	// type either way).
	WCharLong bool
	// LongDouble is the format of long double.
	LongDouble LongDoubleFormat
	// MaxAlign is _Alignof(max_align_t).
	MaxAlign int
	// Int128 says that __int128 exists as a layout-only 16-byte type with
	// 16-byte alignment (the compiler has no 128-bit arithmetic).
	Int128 bool
	// AtomicLockFree is the largest size, in bytes, of an integer that the
	// compiler accesses atomically without the runtime library.
	AtomicLockFree int
	// BitFields says that bit-field layout is implemented (amd64, arm64, 386).
	BitFields bool
	// UnnamedBitFieldAligns says that an unnamed bit-field raises the
	// alignment of the record (AAPCS64; not SysV).
	UnnamedBitFieldAligns bool
	// VaList is the native va_list layout.
	VaList VaListLayout
	// GoEntryArguments and GoCallArguments are the scalar arity limits of a
	// go_abi function entry and of an outbound Go call. They are backend
	// facts: the front end has no backend, so the code that supplies the
	// Target (the root package, from nyanjit's abi) fills them in. Zero
	// selects the smallest limit of any supported target (6 and 7).
	GoEntryArguments, GoCallArguments int
}

func lp64Scalars() [numScalarKinds]ScalarLayout {
	return [numScalarKinds]ScalarLayout{
		ScalarBool: {1, 1}, ScalarChar: {1, 1}, ScalarShort: {2, 2}, ScalarInt: {4, 4},
		ScalarLong: {8, 8}, ScalarLongLong: {8, 8}, ScalarPointer: {8, 8},
		ScalarFloat: {4, 4}, ScalarDouble: {8, 8},
	}
}

// TargetFor returns the Target for a GOARCH name. It never fails: a name the
// front end does not know describes an LP64 target without long double,
// bit-fields and va_list, which is what the checks that used to compare the
// name did.
//
// riscv64, loong64 and ppc64le have no long double, bit-fields or va_list in
// the front end yet. Plain char follows the psABI of each architecture:
// unsigned on arm64, riscv64 and ppc64le, signed on amd64, 386 and loong64.
func TargetFor(arch string) Target {
	t := Target{Arch: arch, Scalars: lp64Scalars(), SizeKind: ScalarLong, PtrdiffKind: ScalarLong,
		IntMaxKind: ScalarLong, IntPtrKind: ScalarLong, Int64Kind: ScalarLong, MaxAlign: 16, AtomicLockFree: 8}
	switch arch {
	case "amd64":
		t.Scalars[ScalarLongDouble] = ScalarLayout{16, 16}
		t.Scalars[ScalarInt128] = ScalarLayout{16, 16}
		t.Int128 = true
		t.LongDouble = LongDoubleX87
		t.BitFields = true
		t.VaList = VaListSysVAMD64
	case "arm64":
		t.PlainCharUnsigned = true
		t.WCharUnsigned = true
		t.Scalars[ScalarLongDouble] = ScalarLayout{16, 16}
		t.Scalars[ScalarInt128] = ScalarLayout{16, 16}
		t.Int128 = true
		t.LongDouble = LongDoubleBinary128
		t.BitFields = true
		t.UnnamedBitFieldAligns = true
		t.VaList = VaListAAPCS64
	case "riscv64", "ppc64le":
		t.PlainCharUnsigned = true
	case "386":
		// ILP32 (System V i386): long and pointers are 32 bits, long long and
		// double are 4-byte aligned in records, long double is the 12-byte
		// x87 extended type. Layout and parsing only: no code is generated.
		t.Scalars = [numScalarKinds]ScalarLayout{
			ScalarBool: {1, 1}, ScalarChar: {1, 1}, ScalarShort: {2, 2}, ScalarInt: {4, 4},
			ScalarLong: {4, 4}, ScalarLongLong: {8, 4}, ScalarPointer: {4, 4},
			ScalarFloat: {4, 4}, ScalarDouble: {8, 4}, ScalarLongDouble: {12, 4},
		}
		t.WCharLong = true
		t.SizeKind, t.PtrdiffKind, t.IntPtrKind = ScalarInt, ScalarInt, ScalarInt
		t.IntMaxKind, t.Int64Kind = ScalarLongLong, ScalarLongLong
		t.MaxAlign = 16
		t.LongDouble = LongDoubleX87
		t.BitFields = true
		t.VaList = VaListPointer
	}
	return t
}

// CharSigning selects the signedness of plain char for a translation unit:
// the architecture's default or one of the -fsigned-char and -funsigned-char
// overrides.
type CharSigning uint8

const (
	// CharDefault keeps the psABI default of the target.
	CharDefault CharSigning = iota
	// CharSigned makes plain char signed (-fsigned-char).
	CharSigned
	// CharUnsigned makes plain char unsigned (-funsigned-char).
	CharUnsigned
)

// WithPlainChar returns the target with plain char's signedness overridden.
// CharDefault returns the target unchanged. The override lives in the value
// (no global state), so sessions with different flags are independent.
func (t Target) WithPlainChar(c CharSigning) Target {
	switch c {
	case CharSigned:
		t.PlainCharUnsigned = false
	case CharUnsigned:
		t.PlainCharUnsigned = true
	}
	return t
}

// HostTarget returns the Target of the architecture this process runs on.
func HostTarget() Target { return TargetFor(runtime.GOARCH) }

// HasLongDouble reports whether long double exists on the target.
func (t Target) HasLongDouble() bool { return t.LongDouble != LongDoubleNone }

// ILP32 reports whether pointers are 32 bits wide (386).
func (t Target) ILP32() bool { return t.Scalars[ScalarPointer].Size == 4 }

// Sizeof is the size in bytes of a scalar kind (0: the target has none).
func (t Target) Sizeof(k ScalarKind) int { return t.Scalars[k].Size }

// Alignof is the alignment in bytes of a scalar kind.
func (t Target) Alignof(k ScalarKind) int { return t.Scalars[k].Align }

// GoABIEntryArguments is the scalar entry arity of a go_abi function.
func (t Target) GoABIEntryArguments() int {
	if t.GoEntryArguments > 0 {
		return t.GoEntryArguments
	}
	return 6
}

// GoABICallArguments is the outbound Go call arity.
func (t Target) GoABICallArguments() int {
	if t.GoCallArguments > 0 {
		return t.GoCallArguments
	}
	return 7
}
