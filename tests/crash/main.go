// crash checks that an unrecovered panic prints a symbolized traceback and exits with status 2.
package main

func explode(depth int) {
	if depth == 0 {
		panic("boom from QNX")
	}
	explode(depth - 1)
}

func main() {
	done := make(chan struct{})
	go func() {
		defer close(done)
		explode(3)
	}()
	<-done
}
