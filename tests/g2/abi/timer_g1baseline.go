//go:build g1baseline

package main

// The G1 runtime has no timer trampolines; -tags g1baseline builds this test
// against it as a negative control.
func checkTimer() {}
