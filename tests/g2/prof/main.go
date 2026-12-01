// prof checks CPU profiling: SIGPROF samples must arrive at the requested
// rate, be charged to the code that used the CPU, stop when profiling stops,
// and survive threads exiting while profiling. Build with
// -ldflags=-checklinkname=0.
package main

import (
	"runtime"
	"strings"
	"unsafe"
)

//go:linkname readProfile runtime/pprof.readProfile
func readProfile() ([]uint64, []unsafe.Pointer, bool)

//go:linkname nanotime runtime.nanotime
func nanotime() int64

const hz = 100

var failures int

func check(name string, ok bool) {
	if ok {
		println("PASS", name)
	} else {
		println("FAIL", name)
		failures++
	}
}

//go:noinline
func burn(until int64) uint64 {
	x := uint64(1)
	for nanotime() < until {
		for i := 0; i < 1000; i++ {
			x = x*6364136223846793005 + 1442695040888963407
		}
	}
	return x
}

// collect drains the profile after SetCPUProfileRate(0) and returns the total
// sample count and how many samples had burn on the stack.
func collect() (total, inBurn uint64) {
	header := true
	for {
		data, _, eof := readProfile()
		for len(data) > 0 {
			n := int(data[0])
			if n < 3 || n > len(data) {
				panic("malformed profile record")
			}
			if !header {
				count := data[2]
				total += count
				for _, pc := range data[3:n] {
					if f := runtime.FuncForPC(uintptr(pc)); f != nil && strings.HasSuffix(f.Name(), ".burn") {
						inBurn += count
						break
					}
				}
			}
			header = false
			data = data[n:]
		}
		if eof {
			return
		}
	}
}

func profile(d int64, workers int) (total, inBurn uint64) {
	runtime.SetCPUProfileRate(hz)
	until := nanotime() + d
	done := make(chan uint64)
	for i := 0; i < workers; i++ {
		go func() { done <- burn(until) }()
	}
	for i := 0; i < workers; i++ {
		<-done
	}
	runtime.SetCPUProfileRate(0)
	return collect()
}

func main() {
	procs := runtime.GOMAXPROCS(0)
	const d = 2e9
	expect := float64(procs) * d / 1e9 * hz

	total, inBurn := profile(d, procs)
	println("samples", total, "in burn", inBurn, "expected about", int(expect), "for", procs, "busy threads")
	check("sample count within 50-150% of CPU time x rate", float64(total) > 0.5*expect && float64(total) < 1.5*expect)
	check("at least 90% of samples charged to the busy function", inBurn*10 >= total*9 && total > 0)

	burn(nanotime() + 5e8)
	runtime.SetCPUProfileRate(hz)
	runtime.SetCPUProfileRate(0)
	late, _ := collect()
	check("no samples once profiling is off", late == 0)

	again, _ := profile(1e9, 1)
	println("second run samples", again)
	check("profiling can be enabled again", again > 0)

	// Threads that exit while profiling must release their timers cleanly.
	runtime.SetCPUProfileRate(hz)
	for i := 0; i < 32; i++ {
		done := make(chan bool)
		go func() {
			runtime.LockOSThread() // the thread exits with the goroutine
			burn(nanotime() + 2e7)
			done <- true
		}()
		<-done
	}
	runtime.SetCPUProfileRate(0)
	churn, _ := collect()
	println("thread-exit run samples", churn)
	check("32 profiled threads exited cleanly", churn > 0)

	if failures != 0 {
		panic("profiling failed")
	}
	println("PROF PASSED")
}
