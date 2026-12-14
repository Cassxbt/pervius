// Gosensor serves pervius-sensor like examples/sensor, but in Go, with the
// msg package: the same native clients (sensorctl, the bridge) work with
// either. Each request is answered on its own goroutine.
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
	)
	pid := int32(os.Getpid())
	for {
		buf := make([]byte, 64)
		req, err := srv.Receive(buf)
		if errors.Is(err, msg.ErrClosed) {
			log.Printf("gosensor: closed after %d reads", seq)
			return
		}
		if err != nil {
			log.Fatal(err)
		}
		go func() {
			mu.Lock()
			defer mu.Unlock()
			switch binary.LittleEndian.Uint16(req.Msg) {
			case sensorRead:
				seq++
				value += (setpoint-value)/8 + rand.Int32N(201) - 100
				out := make([]byte, 16)
				binary.LittleEndian.PutUint32(out, seq)
				binary.LittleEndian.PutUint32(out[4:], uint32(pid))
				binary.LittleEndian.PutUint32(out[8:], uint32(value))
				binary.LittleEndian.PutUint32(out[12:], uint32(setpoint))
				req.Reply(0, out)
			case sensorSet:
				if len(req.Msg) < 8 {
					req.Error(syscall.EINVAL)
					return
				}
				setpoint = int32(binary.LittleEndian.Uint32(req.Msg[4:]))
				req.Reply(0, nil)
			default:
				req.Error(syscall.ENOSYS)
			}
		}()
	}
}
