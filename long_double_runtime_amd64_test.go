//go:build linux && amd64

package nyancc

import (
	"math/big"
	"testing"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/moriyoshi/nyanjit/backend/abi"
	"github.com/moriyoshi/nyanjit/backend/execution"
	"github.com/nyanjit/nyancc/internal/frontend"
)

func TestLongDoubleAMD64Arithmetic(t *testing.T) {
	var functions []*execution.Code
	defer func() {
		for _, fn := range functions {
			fn.Close()
		}
	}()
	for _, tt := range []struct {
		op   string
		want *big.Rat
	}{
		{"+", big.NewRat(9, 1)}, {"-", big.NewRat(5, 1)},
		{"*", big.NewRat(14, 1)}, {"/", big.NewRat(7, 2)},
	} {
		t.Run(tt.op, func(t *testing.T) {
			code, err := longDoubleAMD64Operation(longDoubleOperation{operator: tt.op})
			if err != nil {
				t.Fatal(err)
			}
			fn, err := execution.NewCode(code, execution.CodeOptions{ABI: abi.C, Signature: wordSignature(3), Foreign: true}, nil)
			if err != nil {
				t.Fatal(err)
			}
			functions = append(functions, fn)
			addr, err := fn.EntryAddress()
			if err != nil {
				t.Fatal(err)
			}
			var call func(unsafe.Pointer, unsafe.Pointer, unsafe.Pointer)
			purego.RegisterFunc(&call, addr)
			a, _ := frontend.EncodeLongDouble(big.NewRat(7, 1), false, frontend.TargetFor("amd64").LongDouble)
			b, _ := frontend.EncodeLongDouble(big.NewRat(2, 1), false, frontend.TargetFor("amd64").LongDouble)
			dst := [2]uint64{^uint64(0), ^uint64(0)}
			call(unsafe.Pointer(&dst), unsafe.Pointer(&a), unsafe.Pointer(&b))
			got, _, err := frontend.DecodeLongDouble(dst, frontend.TargetFor("amd64").LongDouble)
			if err != nil || got.Cmp(tt.want) != 0 || dst[1]>>16 != 0 {
				t.Fatalf("got %v (%x), %v; want %v", got, dst, err, tt.want)
			}
		})
	}
}

func TestLongDoubleAMD64Conversions(t *testing.T) {
	ld := frontend.LongDoubleType(frontend.TargetFor("amd64"))
	wide, _ := frontend.EncodeLongDouble(big.NewRat(7, 2), false, frontend.TargetFor("amd64").LongDouble)
	whole, _ := frontend.EncodeLongDouble(big.NewRat(7, 1), false, frontend.TargetFor("amd64").LongDouble)
	neg, _ := frontend.EncodeLongDouble(big.NewRat(-7, 1), false, frontend.TargetFor("amd64").LongDouble)
	f32 := frontend.CType{Name: "float", Kind: frontend.CFloating, Width: 32}
	f64 := frontend.CType{Name: "double", Kind: frontend.CFloating, Width: 64}
	i32 := frontend.CType{Name: "int", Width: 32}
	u32 := frontend.CType{Name: "unsigned int", Width: 32, Unsigned: true}
	i64 := frontend.CType{Name: "long", Width: 64}
	u64 := frontend.CType{Name: "unsigned long", Width: 64, Unsigned: true}
	max64, _ := frontend.EncodeLongDouble(new(big.Rat).SetInt(new(big.Int).SetUint64(^uint64(0))), false, frontend.TargetFor("amd64").LongDouble)
	mid64, _ := frontend.EncodeLongDouble(new(big.Rat).SetInt(new(big.Int).SetUint64(uint64(1)<<63)), false, frontend.TargetFor("amd64").LongDouble)
	below64, _ := frontend.EncodeLongDouble(new(big.Rat).SetInt(new(big.Int).SetUint64(uint64(1)<<63-1)), false, frontend.TargetFor("amd64").LongDouble)
	negFraction, _ := frontend.EncodeLongDouble(big.NewRat(-1, 2), false, frontend.TargetFor("amd64").LongDouble)
	tests := []struct {
		name     string
		from, to frontend.CType
		in, want [2]uint64
	}{
		{"float to extended", f32, ld, [2]uint64{0x40600000, 0}, wide},
		{"double to extended", f64, ld, [2]uint64{0x400c000000000000, 0}, wide},
		{"extended to float", ld, f32, wide, [2]uint64{0x40600000, 0}},
		{"extended to double", ld, f64, wide, [2]uint64{0x400c000000000000, 0}},
		{"signed int to extended", i32, ld, [2]uint64{0xfffffff9, 0}, neg},
		{"unsigned int to extended", u32, ld, [2]uint64{7, 0}, whole},
		{"signed long to extended", i64, ld, [2]uint64{0xfffffffffffffff9, 0}, neg},
		{"unsigned long to extended", u64, ld, [2]uint64{^uint64(0), 0}, max64},
		{"extended to signed int", ld, i32, neg, [2]uint64{0xfffffff9, 0}},
		{"extended to unsigned int", ld, u32, wide, [2]uint64{3, 0}},
		{"extended to signed long", ld, i64, neg, [2]uint64{0xfffffffffffffff9, 0}},
		{"extended to unsigned long small", ld, u64, wide, [2]uint64{3, 0}},
		{"extended to unsigned long max", ld, u64, max64, [2]uint64{^uint64(0), 0}},
		{"extended to unsigned long midpoint", ld, u64, mid64, [2]uint64{uint64(1) << 63, 0}},
		{"extended to unsigned long below midpoint", ld, u64, below64, [2]uint64{uint64(1)<<63 - 1, 0}},
		{"negative fraction to unsigned long", ld, u64, negFraction, [2]uint64{0, 0}},
	}
	var functions []*execution.Code
	defer func() {
		for _, fn := range functions {
			fn.Close()
		}
	}()
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, err := longDoubleAMD64Operation(longDoubleOperation{operator: "cast", from: tt.from, to: tt.to})
			if err != nil {
				t.Fatal(err)
			}
			fn, err := execution.NewCode(code, execution.CodeOptions{ABI: abi.C, Signature: wordSignature(3), Foreign: true}, nil)
			if err != nil {
				t.Fatal(err)
			}
			functions = append(functions, fn)
			addr, err := fn.EntryAddress()
			if err != nil {
				t.Fatal(err)
			}
			var call func(unsafe.Pointer, unsafe.Pointer, unsafe.Pointer)
			purego.RegisterFunc(&call, addr)
			dst := [2]uint64{}
			call(unsafe.Pointer(&dst), unsafe.Pointer(&tt.in), nil)
			if dst != tt.want {
				t.Fatalf("got %x, want %x", dst, tt.want)
			}
		})
	}
}
