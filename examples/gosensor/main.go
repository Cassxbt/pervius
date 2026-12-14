// Gosensor serves pervius-sensor like examples/sensor, but in Go, with the
// msg package: the same native clients (sensorctl, the bridge) work with
// either. Each request is answered on its own goroutine. One difference: a
// message longer than 64 bytes is refused (EMSGSIZE), where the C service
// reads its start.
//
//	gosensor
package main

import (
	"encoding/binary"
	"errors"
	"log"
	"math/rand/v2"
	"os"
	"os/signal"
	"sync"
	"syscall"

	"github.com/cassxbt/pervius/msg"
)

const (
	sensorRead = 0x200
	sensorSet  = 0x201
	// The setpoints the service accepts, in thousandths of a degree, as in
	// sensor.h.
	setpointMin = -100000
	setpointMax = 200000
)

func main() {
	srv, err := msg.Listen("pervius-sensor")
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("gosensor: pid %d serving pervius-sensor", os.Getpid())
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-stop
		srv.Close()
	}()

	var (
		mu       sync.Mutex
		seq      uint32
		value    int32 = 20000
		setpoint int32 = 20000
		handlers sync.WaitGroup
	)
	pid := int32(os.Getpid())
	for {
		buf := make([]byte, 64)
		req, err := srv.Receive(buf)
		if errors.Is(err, msg.ErrClosed) {
			// Wait for the handlers, whose replies now fail, so the count
			// is final.
			handlers.Wait()
			mu.Lock()
			log.Printf("gosensor: closed after %d reads", seq)
			mu.Unlock()
			return
		}
		if err != nil {
			log.Fatal(err)
		}
		handlers.Add(1)
		go func() {
			defer handlers.Done()
			if err := handle(req, &mu, &seq, &value, &setpoint, pid); err != nil {
				log.Printf("gosensor: %v", err)
			}
		}()
	}
}

func handle(req *msg.Request, mu *sync.Mutex, seq *uint32, value, setpoint *int32, pid int32) error {
	mu.Lock()
	defer mu.Unlock()
	switch binary.LittleEndian.Uint16(req.Msg) {
	case sensorRead:
		if len(req.Msg) < 4 {
			return req.Error(syscall.EINVAL)
		}
		*seq++
		// Wider arithmetic: the difference of two int32s can overflow.
		*value += int32((int64(*setpoint)-int64(*value))/8) + rand.Int32N(201) - 100
		out := make([]byte, 16)
		binary.LittleEndian.PutUint32(out, *seq)
		binary.LittleEndian.PutUint32(out[4:], uint32(pid))
		binary.LittleEndian.PutUint32(out[8:], uint32(*value))
		binary.LittleEndian.PutUint32(out[12:], uint32(*setpoint))
		return req.Reply(0, out)
	case sensorSet:
		if len(req.Msg) < 8 {
			return req.Error(syscall.EINVAL)
		}
		v := int32(binary.LittleEndian.Uint32(req.Msg[4:]))
		if v < setpointMin || v > setpointMax {
			return req.Error(syscall.ERANGE)
		}
		*setpoint = v
		return req.Reply(0, nil)
	default:
		return req.Error(syscall.ENOSYS)
	}
}
