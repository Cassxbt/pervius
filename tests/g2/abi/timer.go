//go:build !g1baseline

package main

import "unsafe"

//go:linkname timerDelete runtime.timer_delete
func timerDelete(id int32) int32

//go:linkname timerCreate runtime.timer_create
func timerCreate(clock int32, sevp unsafe.Pointer, id *int32) int32

//go:linkname timerSettime runtime.timer_settime
func timerSettime(id, flags int32, new, old unsafe.Pointer) int32

func checkTimer() {
	n := timerDelete(-1)
	check("timer_delete(-1) = EINVAL", n == EINVAL, int(n))
	var sev [32]byte // struct sigevent, zero: SIGEV_NONE
	var id int32
	n = timerCreate(99, unsafe.Pointer(&sev), &id)
	check("timer_create(clock 99) = EINVAL", n == EINVAL, int(n))
	var spec [32]byte // struct itimerspec, zero
	n = timerSettime(-1, 0, unsafe.Pointer(&spec), nil)
	check("timer_settime(-1) = EINVAL", n == EINVAL, int(n))
}
