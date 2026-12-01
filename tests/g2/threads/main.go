// threads holds N goroutines locked to N OS threads at once, then releases
// them. It checks that thread creation scales (or fails with Go's clean
// "failed to create new OS thread" error) and lets the caller measure the
// memory each thread costs: it creates threads.holding while all N are alive
// and waits for threads.release before letting them exit.
// Build with -ldflags=-checklinkname=0. Usage: ./threads N
package main

import (
	"runtime"
	"sync"
	_ "unsafe" // for go:linkname
)

//go:linkname args os.runtime_args
func args() []string

//go:linkname open runtime.open
func open(name *byte, mode, perm int32) int32

//go:linkname closefd runtime.closefd
func closefd(fd int32) int32

//go:linkname pthreadSelf runtime.pthread_self
func pthreadSelf() int32

//go:linkname sleep time.Sleep
func sleep(ns int64)

const (
	oWronly = 0x1
	oCreat  = 0x100
)

func main() {
	n := 100
	if a := args(); len(a) > 1 {
		n = 0
		for _, c := range a[1] {
			n = n*10 + int(c-'0')
		}
	}
	ids := make(chan int32, n)
	release := make(chan bool)
	var wg sync.WaitGroup
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			runtime.LockOSThread()
			ids <- pthreadSelf()
			<-release
		}()
	}
	seen := make(map[int32]bool, n)
	for i := 0; i < n; i++ {
		seen[<-ids] = true
	}
	if len(seen) != n {
		println("FAIL", len(seen), "distinct threads for", n, "locked goroutines")
		panic("threads not distinct")
	}
	println("HOLDING", n, "distinct OS threads")
	holding := []byte("threads.holding\x00")
	closefd(open(&holding[0], oWronly|oCreat, 0644))
	rel := []byte("threads.release\x00")
	for i := 0; i < 1200; i++ {
		if fd := open(&rel[0], 0, 0); fd >= 0 {
			closefd(fd)
			break
		}
		sleep(50e6)
	}
	close(release)
	wg.Wait()
	println("THREADS PASSED", n)
}
