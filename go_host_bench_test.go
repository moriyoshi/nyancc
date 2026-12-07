//go:build linux && (amd64 || arm64 || 386)

package nyancc

import "testing"

// Host operations on a shared channel against a plain Go channel: the typed
// view is the same runtime channel, so only the quit select of Send/Recv
// differs (and the C side's handle lookup).
func BenchmarkHostChanSendRecv(b *testing.B) {
	p := &Program{goRT: newGoProgramRuntime()}
	defer p.goRT.release()
	c, _ := MakeChan[rec16](p, 64)
	b.Run("Chan.Send+Recv", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			c.Send(rec16{1, 2})
			c.Recv()
		}
	})
	b.Run("Chan()", func(b *testing.B) {
		ch := c.Chan()
		for i := 0; i < b.N; i++ {
			ch <- rec16{1, 2}
			<-ch
		}
	})
	g := make(chan rec16, 64)
	b.Run("plain Go", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			g <- rec16{1, 2}
			<-g
		}
	})
	b.Run("C try_send+try_recv", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			cTrySend(c.Handle(), rec16{1, 2})
			cTryRecv[rec16](c.Handle())
		}
	})
	b.Run("ChanOf", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			ChanOf[rec16](p, c.Handle())
		}
	})
	b.Run("MakeChan+Free", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			x, _ := MakeChan[rec16](p, 1)
			x.Free()
		}
	})
}
