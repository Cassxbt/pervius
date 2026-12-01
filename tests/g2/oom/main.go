// oom checks the failure path of returning memory to QNX: after 64 MiB is
// released, memhog takes nearly all free memory, and taking the 64 MiB back
// must end in Go's "out of memory" fatal error, not a fault on a PROT_NONE
// page or a hang. oom creates oom.released once the 64 MiB is returned; start
// memhog only then (see check-all.sh), and it creates memhog.ready when full.
// Build with -ldflags=-checklinkname=0.
package main

import (
	"runtime"
	"unsafe"
)

//go:linkname open runtime.open
func open(name *byte, mode, perm int32) int32

//go:linkname closefd runtime.closefd
func closefd(fd int32) int32

//go:linkname freeOSMemory runtime/debug.freeOSMemory
func freeOSMemory()

//go:linkname sleep time.Sleep
func sleep(ns int64)

const (
	oWronly = 0x1
	oCreat  = 0x100
)

var sink []byte

func main() {
	sink = make([]byte, 64<<20)
	for i := range sink {
		sink[i] = 1
	}
	sink = nil
	runtime.GC()
	freeOSMemory()
	println("RELEASED; waiting for memhog")
	released := []byte("oom.released\x00")
	closefd(open(&released[0], oWronly|oCreat, 0644))

	ready := []byte("memhog.ready\x00")
	for i := 0; ; i++ {
		if fd := open(&ready[0], 0, 0); fd >= 0 {
			closefd(fd)
			break
		}
		if i == 600 {
			println("FAIL memhog never became ready")
			panic("no memhog")
		}
		sleep(100e6)
	}
	println("REALLOCATING 64 MiB with almost no free memory")
	sink = make([]byte, 64<<20)
	for i := range sink {
		sink[i] = 2
	}
	_ = unsafe.Pointer(&sink[0])
	println("FAIL allocation succeeded; memhog did not take enough memory")
}
