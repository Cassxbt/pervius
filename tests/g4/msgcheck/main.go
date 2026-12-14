// Msgcheck exercises the syscall package's QNX message passing on a QNX
// target: send, receive and reply within one process, names, pulses,
// errors, timeouts, and goroutines running while others block in the
// kernel. It prints one line per check and exits 1 if any fails.
package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"os"
	"runtime"

	"github.com/cassxbt/pervius/msg"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

var failed bool

func check(name string, err error) {
	if err != nil {
		failed = true
		fmt.Printf("FAIL %s: %v\n", name, err)
		return
	}
	fmt.Printf("ok   %s\n", name)
}

// serve receives on chid until it is destroyed, answering each message
// with reply(msg).
func serve(chid int, reply func(msg []byte) (int64, []byte, syscall.Errno)) {
	buf := make([]byte, 1<<16)
	for {
		var info syscall.MsgInfo
		rcvid, err := syscall.MsgReceive(chid, buf, &info)
		if err == syscall.EINTR {
			continue
		}
		if err != nil {
			return
		}
		if rcvid == 0 {
			continue
		}
		status, out, errno := reply(buf[:info.Msglen])
		if errno != 0 {
			syscall.MsgError(rcvid, int(errno))
			continue
		}
		syscall.MsgReply(rcvid, status, out)
	}
}

// send is MsgSend with the runtime's own signals held off, which a bare
// MsgSend does not do: the scheduler's preemption signal can fail it with
// EINTR before the server receives the message.
func send(coid int, msg, reply []byte) (int64, error) {
	return syscall.MsgSendTimeout(coid, msg, reply, syscall.NTO_TIMEOUT_SEND|syscall.NTO_TIMEOUT_REPLY, math.MaxInt64)
}

func echo(msg []byte) (int64, []byte, syscall.Errno) {
	return int64(len(msg)), msg, 0
}

func roundTrip() error {
	chid, err := syscall.ChannelCreate(0)
	if err != nil {
		return err
	}
	defer syscall.ChannelDestroy(chid)
	go serve(chid, echo)
	coid, err := syscall.ConnectAttach(syscall.ND_LOCAL_NODE, os.Getpid(), chid, syscall.NTO_SIDE_CHANNEL, 0)
	if err != nil {
		return err
	}
	defer syscall.ConnectDetach(coid)
	for _, n := range []int{0, 1, 100, 4096, 60000} {
		msg := bytes.Repeat([]byte{byte(n)}, n)
		reply := make([]byte, n)
		status, err := send(coid, msg, reply)
		if err != nil {
			return fmt.Errorf("%d bytes: %v", n, err)
		}
		if status != int64(n) || !bytes.Equal(reply, msg) {
			return fmt.Errorf("%d bytes: status %d, reply differs", n, status)
		}
	}
	return nil
}

func errorReply() error {
	chid, err := syscall.ChannelCreate(0)
	if err != nil {
		return err
	}
	defer syscall.ChannelDestroy(chid)
	go serve(chid, func([]byte) (int64, []byte, syscall.Errno) { return 0, nil, syscall.EPERM })
	coid, err := syscall.ConnectAttach(syscall.ND_LOCAL_NODE, os.Getpid(), chid, syscall.NTO_SIDE_CHANNEL, 0)
	if err != nil {
		return err
	}
	defer syscall.ConnectDetach(coid)
	if _, err := send(coid, []byte("x"), nil); err != syscall.EPERM {
		return fmt.Errorf("got %v, want EPERM", err)
	}
	return nil
}

func names() error {
	name := fmt.Sprintf("pervius-msgcheck-%d", os.Getpid())
	attach, chid, err := syscall.NameAttach(name, 0)
	if err != nil {
		return fmt.Errorf("attach: %v", err)
	}
	go serve(chid, echo)
	coid, err := syscall.NameOpen(name, 0)
	if err != nil {
		syscall.NameDetach(attach)
		return fmt.Errorf("open: %v", err)
	}
	reply := make([]byte, 5)
	_, err = send(coid, []byte("hello"), reply)
	syscall.NameClose(coid)
	if err != nil || string(reply) != "hello" {
		syscall.NameDetach(attach)
		return fmt.Errorf("send: %v %q", err, reply)
	}
	if err := syscall.NameDetach(attach); err != nil {
		return fmt.Errorf("detach: %v", err)
	}
	if coid, err := syscall.NameOpen(name, 0); err == nil {
		syscall.NameClose(coid)
		return fmt.Errorf("open after detach succeeded")
	}
	return nil
}

// sendTimeout sends to a server that never replies, bounded by
// TimerTimeout, as a client must when the server may hang.
func sendTimeout() error {
	chid, err := syscall.ChannelCreate(0)
	if err != nil {
		return err
	}
	defer syscall.ChannelDestroy(chid)
	go func() {
		buf := make([]byte, 16)
		syscall.MsgReceive(chid, buf, nil) // and never reply
	}()
	coid, err := syscall.ConnectAttach(syscall.ND_LOCAL_NODE, os.Getpid(), chid, syscall.NTO_SIDE_CHANNEL, 0)
	if err != nil {
		return err
	}
	defer syscall.ConnectDetach(coid)
	start := time.Now()
	_, err = syscall.MsgSendTimeout(coid, []byte("x"), nil, syscall.NTO_TIMEOUT_SEND|syscall.NTO_TIMEOUT_REPLY, uint64(200*time.Millisecond))
	took := time.Since(start)
	if err != syscall.ETIMEDOUT {
		return fmt.Errorf("got %v after %v, want ETIMEDOUT", err, took)
	}
	if took < 150*time.Millisecond || took > 2*time.Second {
		return fmt.Errorf("timed out after %v, want about 200ms", took)
	}
	return nil
}

func deadServer() error {
	chid, err := syscall.ChannelCreate(0)
	if err != nil {
		return err
	}
	coid, err := syscall.ConnectAttach(syscall.ND_LOCAL_NODE, os.Getpid(), chid, syscall.NTO_SIDE_CHANNEL, 0)
	if err != nil {
		return err
	}
	defer syscall.ConnectDetach(coid)
	syscall.ChannelDestroy(chid)
	if _, err := send(coid, []byte("x"), nil); err != syscall.EBADF {
		return fmt.Errorf("send to a destroyed channel: %v, want EBADF", err)
	}
	return nil
}

func pulses() error {
	chid, err := syscall.ChannelCreate(0)
	if err != nil {
		return err
	}
	defer syscall.ChannelDestroy(chid)
	coid, err := syscall.ConnectAttach(syscall.ND_LOCAL_NODE, os.Getpid(), chid, syscall.NTO_SIDE_CHANNEL, 0)
	if err != nil {
		return err
	}
	defer syscall.ConnectDetach(coid)
	if err := syscall.MsgSendPulse(coid, 10, 5, 12345); err != nil {
		return err
	}
	buf := make([]byte, syscall.SizeofPulse)
	rcvid, err := syscall.MsgReceive(chid, buf, nil)
	if err != nil {
		return err
	}
	code := int8(buf[4])
	value := int64(binary.LittleEndian.Uint64(buf[8:16]))
	if rcvid != 0 || code != 5 || value != 12345 {
		return fmt.Errorf("rcvid %d code %d value %d", rcvid, code, value)
	}
	return nil
}

// blocked parks many goroutines in MsgReceive and checks the rest of the
// program keeps running, then wakes them all.
func blocked() error {
	const n = 100
	chid, err := syscall.ChannelCreate(0)
	if err != nil {
		return err
	}
	var wg sync.WaitGroup
	var answered atomic.Int32
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			buf := make([]byte, 8)
			for {
				rcvid, err := syscall.MsgReceive(chid, buf, nil)
				if err == syscall.EINTR {
					continue
				}
				if err != nil {
					return
				}
				if rcvid != 0 {
					answered.Add(1)
					syscall.MsgReply(rcvid, 0, nil)
				}
			}
		}()
	}
	time.Sleep(200 * time.Millisecond)
	var ticks atomic.Int32
	done := make(chan bool)
	go func() {
		for i := 0; i < 50; i++ {
			time.Sleep(time.Millisecond)
			ticks.Add(1)
		}
		done <- true
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		return fmt.Errorf("a timer goroutine stalled with %d receivers blocked: %d ticks", n, ticks.Load())
	}
	coid, err := syscall.ConnectAttach(syscall.ND_LOCAL_NODE, os.Getpid(), chid, syscall.NTO_SIDE_CHANNEL, 0)
	if err != nil {
		return err
	}
	for i := 0; i < 1000; i++ {
		if _, err := send(coid, []byte("x"), nil); err != nil {
			return err
		}
	}
	syscall.ConnectDetach(coid)
	syscall.ChannelDestroy(chid)
	wg.Wait()
	if answered.Load() != 1000 {
		return fmt.Errorf("answered %d of 1000", answered.Load())
	}
	return nil
}

// timeoutsUnderLoad sends with a timeout from many goroutines at once, to
// a channel nobody receives on, while the collector runs. Every send must
// time out: one that does not was left unbounded.
func timeoutsUnderLoad() error {
	const n = 200
	chid, err := syscall.ChannelCreate(0)
	if err != nil {
		return err
	}
	defer syscall.ChannelDestroy(chid)
	coid, err := syscall.ConnectAttach(syscall.ND_LOCAL_NODE, os.Getpid(), chid, syscall.NTO_SIDE_CHANNEL, 0)
	if err != nil {
		return err
	}
	defer syscall.ConnectDetach(coid)
	stop := make(chan bool)
	go func() {
		for {
			select {
			case <-stop:
				return
			default:
				runtime.GC()
				_ = make([]byte, 1<<20)
			}
		}
	}()
	defer close(stop)
	results := make(chan error, n)
	for i := 0; i < n; i++ {
		go func() {
			for j := 0; j < 5; j++ {
				runtime.Gosched()
				_, err := syscall.MsgSendTimeout(coid, []byte("x"), nil, syscall.NTO_TIMEOUT_SEND|syscall.NTO_TIMEOUT_REPLY, uint64(10*time.Millisecond))
				if err != syscall.ETIMEDOUT {
					results <- fmt.Errorf("send %d: %v", j, err)
					return
				}
			}
			results <- nil
		}()
	}
	deadline := time.After(10 * time.Second)
	for i := 0; i < n; i++ {
		select {
		case err := <-results:
			if err != nil {
				return err
			}
		case <-deadline:
			return fmt.Errorf("%d of %d goroutines still blocked after 10 s", n-i, n)
		}
	}
	return nil
}

// smallBuffers serves with an 8-byte buffer, which a pulse would overflow,
// while clients connect, send and disconnect.
func smallBuffers() error {
	name := fmt.Sprintf("pervius-msgcheck-small-%d", os.Getpid())
	srv, err := msg.Listen(name)
	if err != nil {
		return err
	}
	defer srv.Close()
	failed := make(chan error, 1)
	go func() {
		buf := make([]byte, 8)
		for {
			req, err := srv.Receive(buf)
			if err != nil {
				if err != msg.ErrClosed {
					failed <- err
				}
				return
			}
			req.Reply(int64(len(req.Msg)), req.Msg)
		}
	}()
	for i := 0; i < 200; i++ {
		conn, err := msg.Dial(name)
		if err != nil {
			return err
		}
		reply := make([]byte, 4)
		status, err := conn.SendTimeout([]byte{0, 2, 1, 2}, reply, time.Second)
		conn.Close()
		if err != nil || status != 4 {
			return fmt.Errorf("round %d: status %d, %v", i, status, err)
		}
	}
	select {
	case err := <-failed:
		return fmt.Errorf("server stopped: %v", err)
	default:
	}
	return nil
}

// closedServer checks that Receive on a closed server does not take
// messages meant for a new server that was given the same channel id.
func closedServer() error {
	name := fmt.Sprintf("pervius-msgcheck-closed-%d", os.Getpid())
	old, err := msg.Listen(name)
	if err != nil {
		return err
	}
	old.Close()
	srv, err := msg.Listen(name)
	if err != nil {
		return err
	}
	defer srv.Close()
	stale := make(chan error, 1)
	go func() {
		_, err := old.Receive(make([]byte, 64))
		stale <- err
	}()
	go func() {
		buf := make([]byte, 64)
		for {
			req, err := srv.Receive(buf)
			if err != nil {
				return
			}
			req.Reply(7, nil)
		}
	}()
	if err := <-stale; err != msg.ErrClosed {
		return fmt.Errorf("Receive on a closed server: %v", err)
	}
	conn, err := msg.Dial(name)
	if err != nil {
		return err
	}
	defer conn.Close()
	for i := 0; i < 20; i++ {
		if status, err := conn.SendTimeout([]byte{0, 2}, nil, time.Second); err != nil || status != 7 {
			return fmt.Errorf("send %d: status %d, %v", i, status, err)
		}
	}
	return nil
}

func main() {
	check("round trip, 0 to 60000 bytes", roundTrip())
	check("error reply", errorReply())
	check("name attach, open, detach", names())
	check("send timeout", sendTimeout())
	check("dead server", deadServer())
	check("pulse", pulses())
	check("100 goroutines blocked in MsgReceive", blocked())
	check("1000 sends with a timeout under load all time out", timeoutsUnderLoad())
	check("msg: an 8-byte receive buffer survives disconnects", smallBuffers())
	check("msg: a closed server takes no one else's messages", closedServer())
	if failed {
		os.Exit(1)
	}
	fmt.Println("PASS")
}
