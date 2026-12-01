// abi checks the failure paths of the libc trampolines: every C call that can
// fail must hand back the right errno, and the crash-on-failure trampolines
// must actually crash. Build with -ldflags=-checklinkname=0.
//
//	./abi              errno checks (exit 0 on pass)
//	./abi munmap       munmap with length 0 (EINVAL): must die by SIGSEGV at addr 0
//	                   (exit 2); exit 3 means the failure went undetected
//	./abi sigaction    sigaction(99) (EINVAL): must die by SIGSEGV at addr 0
//	./abi sigaltstack  sigaltstack with a 1-byte stack: must die by SIGSEGV at addr 0
//	./abi sigprocmask  sigprocmask(how 99): must die by SIGSEGV at addr 0
package main

import (
	"runtime"
	"sync"
	"unsafe"
)

//go:linkname args os.runtime_args
func args() []string

//go:linkname fcntl runtime.fcntl
func fcntl(fd, cmd, arg int32) (int32, int32)

//go:linkname poll runtime.poll
func poll(fds unsafe.Pointer, nfds uint32, timeout int32) int32

//go:linkname pipe2 runtime.pipe2
func pipe2(flags int32) (int32, int32, int32)

//go:linkname read runtime.read
func read(fd int32, p unsafe.Pointer, n int32) int32

//go:linkname write runtime.write1
func write(fd uintptr, p unsafe.Pointer, n int32) int32

//go:linkname closefd runtime.closefd
func closefd(fd int32) int32

//go:linkname mmap runtime.mmap
func mmap(addr unsafe.Pointer, n uintptr, prot, flags, fd int32, off uint32) (unsafe.Pointer, int)

//go:linkname munmap runtime.munmap
func munmap(addr unsafe.Pointer, n uintptr)

//go:linkname pthreadSelf runtime.pthread_self
func pthreadSelf() int32

//go:linkname pthreadKill runtime.pthread_kill
func pthreadKill(t int32, sig uint32)

//go:linkname exit runtime.exit
func exit(code int32)

//go:linkname sleep time.Sleep
func sleep(ns int64)

type sigactiont struct {
	handler uintptr
	flags   int32
	_       int32
	mask    uint64
}

//go:linkname sigaction runtime.sigaction
func sigaction(sig uint32, new, old *sigactiont)

type stackt struct {
	sp    uintptr
	size  uintptr
	flags int32
	_     int32
}

//go:linkname sigaltstack runtime.sigaltstack
func sigaltstack(new, old *stackt)

//go:linkname sigprocmask runtime.sigprocmask
func sigprocmask(how uint32, new, old *uint64)

// QNX values from port/gen/defs-raw.txt.
const (
	EBADF    = 9
	EAGAIN   = 11
	EINTR    = 4
	EINVAL   = 22
	F_GETFL  = 3
	F_GETFD  = 1
	SIGUSR1  = 16
	nonblock = 0x80
	cloexec  = 0x2000
	protRW   = 0x100 | 0x200 // PROT_READ | PROT_WRITE
	anonPriv = 0x80000 | 0x2 // MAP_ANON | MAP_PRIVATE
)

var failures int

func check(name string, ok bool, got ...int) {
	if ok {
		println("PASS", name)
		return
	}
	failures++
	print("FAIL ", name, " got")
	for _, v := range got {
		print(" ", v)
	}
	println()
}

func main() {
	if a := args(); len(a) > 1 {
		crash(a[1])
		return
	}

	r, e := fcntl(-1, F_GETFL, 0)
	check("fcntl(-1) = (-1, EBADF)", r == -1 && e == EBADF, int(r), int(e))

	rd, wr, e := pipe2(nonblock | cloexec)
	check("pipe2 succeeds", e == 0 && rd >= 0 && wr >= 0, int(e))
	fl, e := fcntl(rd, F_GETFL, 0)
	check("fcntl F_GETFL sees O_NONBLOCK", e == 0 && fl&nonblock != 0, int(fl), int(e))
	fd, e := fcntl(rd, F_GETFD, 0)
	check("fcntl F_GETFD sees FD_CLOEXEC", e == 0 && fd&1 != 0, int(fd), int(e))
	var b [1]byte
	n := read(rd, unsafe.Pointer(&b[0]), 1)
	check("read of empty non-blocking pipe = -EAGAIN", n == -EAGAIN, int(n))
	closefd(rd)
	closefd(wr)

	n = read(-1, unsafe.Pointer(&b[0]), 1)
	check("read(-1) = -EBADF", n == -EBADF, int(n))
	n = write(^uintptr(0), unsafe.Pointer(&b[0]), 1)
	check("write(-1) = -EBADF", n == -EBADF, int(n))

	p, me := mmap(nil, 0, protRW, anonPriv, -1, 0)
	check("mmap(len 0) = (nil, EINVAL)", p == nil && me == EINVAL, me)

	checkTimer()

	interruptedPoll()
	errnoUnderLoad()

	if failures != 0 {
		println("ABI FAILED:", failures)
		panic("abi failed")
	}
	println("ABI PASSED")
}

// A signal that interrupts a blocking poll must surface as -EINTR, the only
// error netpoll_qnx.go tolerates.
func interruptedPoll() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	self := pthreadSelf()
	go func() {
		sleep(50e6)
		pthreadKill(self, SIGUSR1)
	}()
	n := poll(nil, 0, 5000)
	check("poll interrupted by SIGUSR1 = -EINTR", n == -EINTR, int(n))
}

// errno is per thread. Half of 16 pinned goroutines get EBADF, the other
// half EAGAIN from their own empty non-blocking pipe, interleaved with
// scheduler yields: a shared or misread errno shows up as the other value.
func errnoUnderLoad() {
	var wg sync.WaitGroup
	bad := make(chan int, 16)
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			fd, want := int32(-1), int32(-EBADF)
			if i%2 == 1 {
				r, w, e := pipe2(nonblock | cloexec)
				if e != 0 {
					bad <- int(e)
					return
				}
				defer closefd(r)
				defer closefd(w)
				fd, want = r, -EAGAIN
			}
			var b byte
			for j := 0; j < 2000; j++ {
				if n := read(fd, unsafe.Pointer(&b), 1); n != want {
					bad <- int(n)
					return
				}
				runtime.Gosched()
			}
		}(i)
	}
	wg.Wait()
	close(bad)
	v, failed := <-bad
	check("32000 errno results, EBADF and EAGAIN mixed across 16 threads", !failed, v)
}

func crash(mode string) {
	switch mode {
	case "munmap":
		p, err := mmap(nil, 8192, protRW, anonPriv, -1, 0)
		if err != 0 {
			println("setup mmap failed, errno", err)
			exit(4)
		}
		munmap(p, 0) // QNX accepts unaligned addresses but rejects length 0

	case "sigaction":
		var sa sigactiont
		sigaction(99, &sa, nil)
	case "sigprocmask":
		var set uint64
		sigprocmask(99, &set, nil) // pthread_sigmask returns EINVAL, not -1
	case "sigaltstack":
		var buf [16]byte
		st := stackt{sp: uintptr(unsafe.Pointer(&buf[0])), size: 1}
		sigaltstack(&st, nil)
	default:
		println("unknown mode", mode)
		exit(4)
	}
	println("NO CRASH: failure was not detected by", mode)
	exit(3)
}
