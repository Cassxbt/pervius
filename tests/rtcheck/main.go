// rtcheck exercises the Go runtime on QNX without the os or syscall packages:
// threads, scheduling, GC, async preemption, signals, stack growth and the libc bridge.
// Build with -ldflags=-checklinkname=0 (it reaches into runtime internals on purpose).
package main

import (
	"runtime"
	"sync"
	"sync/atomic"
	"unsafe"
)

//go:linkname pthreadSelf runtime.pthread_self
func pthreadSelf() int32

//go:linkname runtimeRead runtime.read
func runtimeRead(fd int32, p unsafe.Pointer, n int32) int32

//go:linkname runtimeOpen runtime.open
func runtimeOpen(name *byte, mode, perm int32) int32

//go:linkname runtimeCloseFD runtime.closefd
func runtimeCloseFD(fd int32) int32

//go:linkname nanotime runtime.nanotime
func nanotime() int64

//go:linkname runtimeArgs os.runtime_args
func runtimeArgs() []string

//go:linkname runtimeEnvs syscall.runtime_envs
func runtimeEnvs() []string

var failures int

func check(name string, ok bool, detail string) {
	if ok {
		println("PASS", name, "-", detail)
	} else {
		println("FAIL", name, "-", detail)
		failures++
	}
}

func goroutinesAndChannels() {
	const workers, items = 64, 1000
	jobs := make(chan int)
	sums := make(chan int, workers)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			s := 0
			for j := range jobs {
				s += j
			}
			sums <- s
		}()
	}
	for i := 1; i <= items; i++ {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	close(sums)
	total := 0
	for s := range sums {
		total += s
	}
	check("goroutines+channels", total == items*(items+1)/2, "64 workers summed 1..1000")
}

func lockedThreads() {
	const n = 8
	ids := make(chan int32, n)
	var ready, release sync.WaitGroup
	ready.Add(n)
	release.Add(1)
	for i := 0; i < n; i++ {
		go func() {
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			ids <- pthreadSelf()
			ready.Done()
			release.Wait()
		}()
	}
	ready.Wait()
	release.Done()
	seen := map[int32]bool{}
	for i := 0; i < n; i++ {
		seen[<-ids] = true
	}
	check("LockOSThread on 8 Ms", len(seen) == n, "8 distinct pthread ids held at once")
}

var sink []byte

func garbageCollection() {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for i := 0; i < 300; i++ {
		sink = make([]byte, 1<<20)
	}
	sink = nil
	var finalized atomic.Bool
	obj := new([64]byte)
	runtime.SetFinalizer(obj, func(*[64]byte) { finalized.Store(true) })
	obj = nil
	for i := 0; i < 5 && !finalized.Load(); i++ {
		runtime.GC()
		runtime.Gosched()
	}
	runtime.ReadMemStats(&after)
	check("GC cycles", after.NumGC > before.NumGC, "300 MiB allocated through a small live heap")
	check("heap stays small", after.HeapAlloc < 64<<20, "HeapAlloc after GC < 64 MiB")
	check("finalizer ran", finalized.Load(), "SetFinalizer callback executed")
}

// The spinner is entered before main can resume, and main checks it has not
// left the loop: main ran again only because the spinner was preempted.
func asyncPreemption() {
	prev := runtime.GOMAXPROCS(1)
	defer runtime.GOMAXPROCS(prev)
	const rounds = 20
	preempted := 0
	var worst int64
	for r := 0; r < rounds; r++ {
		var spin, entered, exited atomic.Bool
		spin.Store(true)
		go func() {
			entered.Store(true)
			x := 0
			for spin.Load() {
				x++ // no calls, no allocation: only an async preemption signal can stop this
			}
			_ = x
			exited.Store(true)
		}()
		start := nanotime()
		for !entered.Load() {
			runtime.Gosched() // the spinner holds the only P once it starts
		}
		if !exited.Load() {
			preempted++
		}
		if d := nanotime() - start; d > worst {
			worst = d
		}
		spin.Store(false)
		for !exited.Load() {
			runtime.Gosched()
		}
	}
	check("async preemption", preempted == rounds, itoa(preempted)+"/"+itoa(rounds)+" entered call-free loops preempted on GOMAXPROCS=1, slowest "+itoa(int(worst/1e6))+" ms")
}

func nilDereference() (ok bool) {
	defer func() {
		r := recover()
		err, isErr := r.(runtime.Error)
		ok = isErr && err.Error() == "runtime error: invalid memory address or nil pointer dereference"
	}()
	var p *int
	println(*p)
	return false
}

// Every frame fills its locals, the deepest frame runs a GC (which scans and
// may move the grown stack), and each frame verifies its locals on the way out.
func recurse(n int) bool {
	var pad [128]byte
	for i := range pad {
		pad[i] = byte(n + i)
	}
	ok := true
	if n == 0 {
		runtime.GC()
	} else {
		ok = recurse(n - 1)
	}
	for i := range pad {
		ok = ok && pad[i] == byte(n+i)
	}
	return ok
}

func libcBridge() {
	var b [8]byte
	r := runtimeRead(-1, unsafe.Pointer(&b[0]), 8)
	check("libc errno via trampoline", r == -9, "read(-1) = -EBADF (QNX EBADF=9), got "+itoa(int(r)))

	path := []byte("/dev/zero\x00")
	fd := runtimeOpen(&path[0], 0, 0)
	n := int32(-1)
	if fd >= 0 {
		b[0] = 0xff
		n = runtimeRead(fd, unsafe.Pointer(&b[0]), 8)
		runtimeCloseFD(fd)
	}
	check("libc open/read/close", fd >= 0 && n == 8 && b[0] == 0, "8 zero bytes from /dev/zero")
}

// Run as: RTCHECK_ENV=env-sentinel ./rtcheck argv-sentinel
func argvEnv() {
	a := runtimeArgs()
	check("argv from the QNX loader", len(a) == 2 && a[1] == "argv-sentinel", "os.Args[1] == argv-sentinel")
	found := false
	for _, e := range runtimeEnvs() {
		found = found || e == "RTCHECK_ENV=env-sentinel"
	}
	check("environment from the QNX loader", found, "RTCHECK_ENV=env-sentinel present")
}

func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	neg := v < 0
	if neg {
		v = -v
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	if neg {
		i--
		buf[i] = '-'
	}
	return string(buf[i:])
}

func main() {
	println("rtcheck: GOOS", runtime.GOOS, "GOARCH", runtime.GOARCH, "NumCPU", runtime.NumCPU(), "GOMAXPROCS", runtime.GOMAXPROCS(0))
	argvEnv()
	goroutinesAndChannels()
	lockedThreads()
	garbageCollection()
	asyncPreemption()
	check("SIGSEGV becomes a recoverable panic", nilDereference(), "nil dereference recovered as runtime.Error")
	check("stack growth", recurse(100000), "100k frames of 128-byte locals intact after growth and a GC at the deepest frame")
	libcBridge()
	if failures != 0 {
		println("RTCHECK FAILED:", failures, "failure(s)")
		panic("rtcheck failed")
	}
	println("RTCHECK PASSED")
}
