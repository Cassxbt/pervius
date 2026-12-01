// netpoll checks the poll(2)-based network poller against the scheduler.
// Build with -ldflags=-checklinkname=0.
//
//	./netpoll idlegc   a goroutine parked on an idle descriptor, then 100 GCs
//	                   (startTheWorld calls netpoll(0) while a poller blocks)
//	./netpoll busy     every P runs a call-free loop; a descriptor becomes ready
//	                   and its waiter must wake while the loops still run, which
//	                   only sysmon's non-blocking netpoll can do
//	./netpoll churn    readiness, deadlines, cancellation, concurrent open/close
//	./netpoll closed   a registered descriptor is closed behind the poller's
//	                   back; the process then idles 6 s and check-all.sh
//	                   measures that it uses no CPU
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

//go:linkname pollSetDeadline internal/poll.runtime_pollSetDeadline
func pollSetDeadline(pd uintptr, d int64, mode int)

const (
	pollNoError     = 0
	pollErrClosing  = 1
	pollErrTimeout  = 2
	nonblockCloexec = 0x80 | 0x2000
)

func must(name string, ok bool) {
	if !ok {
		println("FAIL", name)
		panic(name)
	}
}

type pipe struct {
	r, w int32
	pd   uintptr
}

func newPipe() pipe {
	r, w, e := pipe2(nonblockCloexec)
	must("pipe2", e == 0)
	pd, errno := pollOpen(uintptr(r))
	must("pollOpen", errno == 0)
	return pipe{r, w, pd}
}

func (p pipe) send(b byte) { must("write", write(uintptr(p.w), unsafe.Pointer(&b), 1) == 1) }

func (p pipe) recv() byte {
	var b byte
	must("read", read(p.r, unsafe.Pointer(&b), 1) == 1)
	return b
}

func (p pipe) close() {
	pollUnblock(p.pd)
	pollClose(p.pd)
	closefd(p.r)
	closefd(p.w)
}

func main() {
	pollInit()
	mode := "churn"
	if a := args(); len(a) > 1 {
		mode = a[1]
	}
	switch mode {
	case "idlegc":
		idleGC()
	case "busy":
		busy()
	case "closed":
		closedBehind()
	default:
		churn()
	}
	println("NETPOLL PASSED", mode)
}

func idleGC() {
	runtime.GOMAXPROCS(2)
	p := newPipe()
	done := make(chan int)
	go func() { done <- pollWait(p.pd, 'r') }()
	sleep(20e6) // let the waiter park and an idle M block in poll
	for i := 0; i < 100; i++ {
		runtime.GC()
	}
	println("PASS 100 GCs with a goroutine parked on an idle descriptor")
	pollUnblock(p.pd)
	must("waiter sees closing", <-done == pollErrClosing)
	pollClose(p.pd)
	closefd(p.r)
	closefd(p.w)
}

func busy() {
	const rounds = 5
	procs := runtime.GOMAXPROCS(0)
	pipes := make([]pipe, rounds)
	woke := make([]chan int64, rounds)
	for i := range pipes {
		pipes[i] = newPipe()
		woke[i] = make(chan int64, 1)
		go func(i int) {
			must("wait", pollWait(pipes[i].pd, 'r') == pollNoError)
			woke[i] <- nanotime()
		}(i)
	}
	sleep(20e6)

	var stop atomic.Bool
	var running atomic.Int32
	var wg sync.WaitGroup
	for i := 0; i < procs; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			running.Add(1)
			x := 0
			for !stop.Load() {
				x++
			}
			_ = x
		}()
	}
	for running.Load() != int32(procs) {
		runtime.Gosched()
	}

	// Every P now runs a spinner. An M already blocked in poll may deliver the
	// first readiness; after that no M polls, and only sysmon's netpoll(0)
	// can wake the remaining waiters while the spinners run.
	starved := -1
	for i := 0; i < rounds && starved < 0; i++ {
		sent := nanotime()
		pipes[i].send(byte(i))
		woken := int64(0)
		for woken == 0 && nanotime()-sent < 2e9 {
			select {
			case woken = <-woke[i]:
			default:
				runtime.Gosched()
			}
		}
		if woken == 0 {
			starved = i
			break
		}
		println("round", i, "waiter woke after", (woken-sent)/1e6, "ms with", procs, "busy Ps")
	}
	stop.Store(true)
	wg.Wait()
	if starved >= 0 {
		println("FAIL round", starved, "waiter not woken within 2 s while every P was busy")
		panic("netpoll starved under load")
	}
	for i := range pipes {
		must("payload", pipes[i].recv() == byte(i))
		pipes[i].close()
	}
	println("PASS", rounds, "readiness rounds delivered while every P was busy")
}

// QNX's poll reports POLLNVAL for a closed descriptor (and POLLHUP for a
// hung-up socket, probes/g2/pollhup.c) even when no events are requested.
// The descriptor here is closed behind the poller's back and nobody waits on
// it; the process then idles, and check-all.sh measures that it uses no CPU.
func closedBehind() {
	p := newPipe()
	go func() { sleep(1e6); p.send(1) }()
	must("first wait", pollWait(p.pd, 'r') == pollNoError)
	must("first byte", p.recv() == 1)
	closefd(p.r)
	println("CLOSED")
	sleep(6e9)
	pollUnblock(p.pd)
	pollClose(p.pd)
	closefd(p.w)
	println("PASS closed descriptor left in the poller")
}

func churn() {
	for i := 0; i < 100; i++ {
		p := newPipe()
		must("reset", pollReset(p.pd, 'r') == pollNoError)
		go func(b byte) { sleep(1e6); p.send(b) }(byte(i))
		must("wait", pollWait(p.pd, 'r') == pollNoError)
		must("payload", p.recv() == byte(i))
		p.close()
	}
	println("PASS 100 delayed readiness wakeups")

	p := newPipe()
	pollSetDeadline(p.pd, 5e6, 'r') // relative; the runtime adds nanotime
	must("deadline", pollWait(p.pd, 'r') == pollErrTimeout)
	p.close()
	println("PASS read deadline")

	p = newPipe()
	done := make(chan int)
	go func() { done <- pollWait(p.pd, 'r') }()
	sleep(5e6)
	pollUnblock(p.pd)
	must("cancel", <-done == pollErrClosing)
	pollClose(p.pd)
	closefd(p.r)
	closefd(p.w)
	println("PASS cancellation")

	var wg sync.WaitGroup
	for j := 0; j < 8; j++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 100; i++ {
				p := newPipe()
				p.send(byte(i))
				must("wait", pollWait(p.pd, 'r') == pollNoError)
				must("payload", p.recv() == byte(i))
				p.close()
				if i%10 == 0 {
					runtime.GC()
				}
			}
		}()
	}
	wg.Wait()
	println("PASS 800 concurrent open/ready/close cycles with GCs")
}
