// mem checks that memory the runtime reports as released is really given back
// to QNX. It is run under memharness, which measures free system memory at
// every PHASE line and then acknowledges on stdin. Build with
// -ldflags=-checklinkname=0.
package main

import (
	"runtime"
	"unsafe"
)

//go:linkname read runtime.read
func read(fd int32, p unsafe.Pointer, n int32) int32

//go:linkname freeOSMemory runtime/debug.freeOSMemory
func freeOSMemory()

//go:linkname setMemoryLimit runtime/debug.setMemoryLimit
func setMemoryLimit(limit int64) int64

//go:linkname sleep time.Sleep
func sleep(ns int64)

const size = 64 << 20

var sink []byte

func phase(name string) {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	println("PHASE", name, "heapsys_mib", ms.HeapSys>>20, "released_mib", ms.HeapReleased>>20, "retained_mib", (ms.HeapSys-ms.HeapReleased)>>20)
	// This blocking read is interrupted by Go's own preemption signals (QNX
	// has no SA_RESTART); the runtime's read retries EINTR, so it must not
	// fail here.
	var b byte
	if n := read(0, unsafe.Pointer(&b), 1); n != 1 {
		println("FAIL harness read returned", n)
		panic("harness gone")
	}
}

func fill(v byte) {
	sink = make([]byte, size)
	for i := range sink {
		if sink[i] != 0 {
			println("FAIL fresh allocation not zero at", i)
			panic("nonzero")
		}
		sink[i] = v
	}
}

func main() {
	phase("baseline")
	fill(0xa5)
	phase("allocated")
	sink = nil
	runtime.GC()
	freeOSMemory()
	phase("freed")
	fill(0x5a)
	phase("reallocated")
	sink = nil
	runtime.GC()
	setMemoryLimit(16 << 20)
	sleep(3e9) // the background scavenger alone must bring the heap under the limit
	phase("limit")
	println("MEM DONE")
}
