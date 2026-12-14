// Msgcheck exercises the syscall package's QNX message passing on a QNX
// target: send, receive and reply within one process, names, pulses,
// errors, timeouts, and goroutines running while others block in the
// kernel. It prints one line per check and exits 1 if any fails.
package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"runtime"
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
		status, err := syscall.MsgSend(coid, msg, reply)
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
	if _, err := syscall.MsgSend(coid, []byte("x"), nil); err != syscall.EPERM {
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
	_, err = syscall.MsgSend(coid, []byte("hello"), reply)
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
	_, err = sendWithin(coid, []byte("x"), nil, 200*time.Millisecond)
	took := time.Since(start)
	if err != syscall.ETIMEDOUT {
		return fmt.Errorf("got %v after %v, want ETIMEDOUT", err, took)
	}
	if took < 150*time.Millisecond || took > 2*time.Second {
		return fmt.Errorf("timed out after %v, want about 200ms", took)
	}
	return nil
}

// sendWithin arms a kernel timeout for the next blocking call on this
// thread, then sends. The thread must not change in between.
func sendWithin(coid int, msg, reply []byte, d time.Duration) (int64, error) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	ev := syscall.Sigevent{Notify: syscall.SIGEV_UNBLOCK}
	ns := uint64(d)
	if err := syscall.TimerTimeout(syscall.CLOCK_MONOTONIC, syscall.NTO_TIMEOUT_SEND|syscall.NTO_TIMEOUT_REPLY, &ev, &ns, nil); err != nil {
		return 0, err
	}
	return syscall.MsgSend(coid, msg, reply)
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
	if _, err := syscall.MsgSend(coid, []byte("x"), nil); err == nil {
		return fmt.Errorf("send to a destroyed channel succeeded")
	} else {
		fmt.Printf("     (send to a destroyed channel: %v)\n", err)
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
		if _, err := syscall.MsgSend(coid, []byte("x"), nil); err != nil {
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

func main() {
	check("round trip, 0 to 60000 bytes", roundTrip())
	check("error reply", errorReply())
	check("name attach, open, detach", names())
	check("send timeout", sendTimeout())
	check("dead server", deadServer())
	check("pulse", pulses())
	check("100 goroutines blocked in MsgReceive", blocked())
	if failed {
		os.Exit(1)
	}
	fmt.Println("PASS")
}
