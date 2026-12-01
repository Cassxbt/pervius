// soak runs every runtime subsystem at once for a fixed time and checks its
// invariants throughout: verified heap data under GC and scavenging, network
// poller readiness, timers, locked-thread churn, profiling switched on and
// off, and a storm of SIGUSR1 signals that interrupts blocking calls.
// Build with -ldflags=-checklinkname=0. Usage: ./soak SECONDS
package main

import (
	"runtime"
	"sync"
	"sync/atomic"
	"unsafe"
)

//go:linkname args os.runtime_args
func args() []string

//go:linkname sleep time.Sleep
func sleep(ns int64)

//go:linkname nanotime runtime.nanotime
func nanotime() int64

//go:linkname pipe2 runtime.pipe2
func pipe2(flags int32) (int32, int32, int32)

//go:linkname read runtime.read
func read(fd int32, p unsafe.Pointer, n int32) int32

//go:linkname write runtime.write1
func write(fd uintptr, p unsafe.Pointer, n int32) int32

//go:linkname closefd runtime.closefd
func closefd(fd int32) int32

//go:linkname pollInit internal/poll.runtime_pollServerInit
func pollInit()

//go:linkname pollOpen internal/poll.runtime_pollOpen
func pollOpen(fd uintptr) (uintptr, int)

//go:linkname pollWait internal/poll.runtime_pollWait
func pollWait(pd uintptr, mode int) int

//go:linkname pollReset internal/poll.runtime_pollReset
func pollReset(pd uintptr, mode int) int

//go:linkname pollUnblock internal/poll.runtime_pollUnblock
func pollUnblock(pd uintptr)

//go:linkname pollClose internal/poll.runtime_pollClose
func pollClose(pd uintptr)

//go:linkname raiseproc runtime.raiseproc
func raiseproc(sig uint32)

//go:linkname freeOSMemory runtime/debug.freeOSMemory
func freeOSMemory()

//go:linkname readProfile runtime/pprof.readProfile
func readProfile() ([]uint64, []unsafe.Pointer, bool)

const (
	sigusr1         = 16
	nonblockCloexec = 0x80 | 0x2000
)

var (
	stop    atomic.Bool
	failed  atomic.Bool
	counter [8]atomic.Int64
	names   = [8]string{"heap rounds", "pipe wakeups", "timer wakes", "locked threads", "profile cycles", "signals sent", "channel msgs", "releases"}
)

func fail(what string) {
	if failed.CompareAndSwap(false, true) {
		println("FAIL", what)
	}
	panic(what)
}

type node struct {
	next *node
	seq  int
	data [200]byte
}

// heap builds linked lists with known contents, lets GC and the scavenger
// run, and verifies every byte before dropping them.
func heap(id int) {
	for round := 0; !stop.Load(); round++ {
		var head *node
		n := 200 + round%300
		for i := 0; i < n; i++ {
			nd := &node{next: head, seq: i}
			for j := range nd.data {
				nd.data[j] = byte(id + i + j)
			}
			head = nd
		}
		big := make([]byte, 1<<20+round%4096) // spans of varied size, released later
		for i := range big {
			if big[i] != 0 {
				fail("fresh allocation not zero")
			}
			big[i] = byte(i)
		}
		for i := n - 1; i >= 0; i-- {
			if head.seq != i {
				fail("list order")
			}
			for j := range head.data {
				if head.data[j] != byte(id+i+j) {
					fail("heap data corrupted")
				}
			}
			head = head.next
		}
		for i := 0; i < len(big); i += 4093 {
			if big[i] != byte(i) {
				fail("large object corrupted")
			}
		}
		counter[0].Add(1)
	}
}

func pipes() {
	for !stop.Load() {
		r, w, e := pipe2(nonblockCloexec)
		if e != 0 {
			fail("pipe2")
		}
		pd, errno := pollOpen(uintptr(r))
		if errno != 0 {
			fail("pollOpen")
		}
		if pollReset(pd, 'r') != 0 {
			fail("pollReset")
		}
		go func() {
			sleep(200e3)
			b := byte(42)
			write(uintptr(w), unsafe.Pointer(&b), 1)
		}()
		if pollWait(pd, 'r') != 0 {
			fail("pollWait")
		}
		var b byte
		if read(r, unsafe.Pointer(&b), 1) != 1 || b != 42 {
			fail("pipe payload")
		}
		pollUnblock(pd)
		pollClose(pd)
		closefd(r)
		closefd(w)
		counter[1].Add(1)
	}
}

func timers() {
	for !stop.Load() {
		start := nanotime()
		sleep(1e6)
		if nanotime()-start < 1e6 {
			fail("sleep returned early")
		}
		counter[2].Add(1)
	}
}

func lockedThreads() {
	for !stop.Load() {
		done := make(chan bool)
		go func() {
			runtime.LockOSThread() // the thread exits with the goroutine
			sleep(100e3)
			done <- true
		}()
		<-done
		counter[3].Add(1)
	}
}

func profiling() {
	for !stop.Load() {
		runtime.SetCPUProfileRate(100)
		sleep(300e6)
		runtime.SetCPUProfileRate(0)
		for {
			_, _, eof := readProfile()
			if eof {
				break
			}
		}
		counter[4].Add(1)
	}
}

// signals sends SIGUSR1 to the process every 2 ms; it lands on arbitrary
// threads, interrupting poll, semaphore waits and libc calls with EINTR.
func signals() {
	for !stop.Load() {
		raiseproc(sigusr1)
		counter[5].Add(1)
		sleep(2e6)
	}
}

func channels() {
	a, b := make(chan int), make(chan int)
	go func() {
		for v := range a {
			b <- v + 1
		}
		close(b)
	}()
	for v := 0; !stop.Load(); v += 2 {
		a <- v
		if <-b != v+1 {
			fail("channel value")
		}
		counter[6].Add(1)
	}
	close(a)
	for range b {
	}
}

func releases() {
	for !stop.Load() {
		sleep(500e6)
		freeOSMemory()
		counter[7].Add(1)
	}
}

func main() {
	seconds := 60
	if a := args(); len(a) > 1 {
		seconds = 0
		for _, c := range a[1] {
			seconds = seconds*10 + int(c-'0')
		}
	}
	pollInit()
	println("soak:", seconds, "s, GOMAXPROCS", runtime.GOMAXPROCS(0))
	baseGoroutines := runtime.NumGoroutine()

	var wg sync.WaitGroup
	run := func(f func()) {
		wg.Add(1)
		go func() { defer wg.Done(); f() }()
	}
	for i := 0; i < 4; i++ {
		id := i
		run(func() { heap(id) })
	}
	for i := 0; i < 3; i++ {
		run(pipes)
	}
	for i := 0; i < 8; i++ {
		run(timers)
	}
	run(lockedThreads)
	run(profiling)
	run(signals)
	run(channels)
	run(releases)

	end := nanotime() + int64(seconds)*1e9
	for nanotime() < end {
		sleep(10e9)
		var ms runtime.MemStats
		runtime.ReadMemStats(&ms)
		print("t+", (int64(seconds)*1e9-(end-nanotime()))/1e9, "s goroutines ", runtime.NumGoroutine(), " heap_mib ", ms.HeapAlloc>>20, " retained_mib ", (ms.HeapSys-ms.HeapReleased)>>20, " gc ", ms.NumGC)
		for i := range counter {
			print(" | ", names[i], " ", counter[i].Load())
		}
		println()
	}
	stop.Store(true)
	wg.Wait()
	sleep(100e6)
	for i := range counter {
		if counter[i].Load() == 0 {
			fail("no progress: " + names[i])
		}
	}
	if n := runtime.NumGoroutine(); n > baseGoroutines+2 {
		println("goroutines left", n, "base", baseGoroutines)
		fail("goroutine leak")
	}
	println("SOAK PASSED")
}
