//go:build linux && (amd64 || arm64)

package nyancc

import "testing"

func TestGeneratedGoCallbackReentry(t *testing.T) {
	const source = `
 typedef long (*callback)(long, long, long, long, long, long, long, long, long);
 extern "Go" long Apply(callback fn, long x) {
   return fn(x, 2, 3, 4, 5, 6, 7, 8, 9) + 1;
 }
 extern "Go" long Double(long x) { return x * 2; }
`
	const caller = `package main
import (
 "runtime"
 "github.com/ebitengine/purego"
 "fixture/native"
)
func main() {
 cb := purego.NewCallback(func(a,b,c,d,e,f,g,h,i int64) int64 {
   runtime.GC()
   return native.Double(a) + b + c + d + e + f + g + h + i
 })
	if got := native.Apply(cb, 10); got != 65 { panic(got) }
	}
`
	checkGeneratedGoBindings(t, source, caller)
}
