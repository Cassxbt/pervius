//go:build qnx

package msg

import (
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

var serial atomic.Int32

func uniqueName() string {
	return fmt.Sprintf("pervius-msgtest-%d-%d", os.Getpid(), serial.Add(1))
}

// server listens on a fresh name and answers each request with handle,
// until the test ends. It counts the requests it was given.
type server struct {
	*Server
	name     string
	received atomic.Int32
}

func serve(t *testing.T, handle func(*Request)) *server {
	t.Helper()
	name := uniqueName()
	srv, err := Listen(name)
	if err != nil {
		t.Fatal(err)
	}
	s := &server{Server: srv, name: name}
	done := make(chan bool)
	go func() {
		defer close(done)
		buf := make([]byte, 256)
		for {
			req, err := srv.Receive(buf)
			if err != nil {
				return
			}
			s.received.Add(1)
			handle(req)
		}
	}()
	t.Cleanup(func() {
		srv.Close()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("Receive did not return after Close")
		}
	})
	return s
}

func echo(req *Request) { req.Reply(int64(len(req.Msg)), req.Msg) }

func message(n int) []byte {
	m := make([]byte, n)
	binary.LittleEndian.PutUint16(m, MinType)
	return m
}

// A closed Conn must not touch the connection id a later Dial may be given.
func TestConnLifetime(t *testing.T) {
	a := serve(t, echo)
	b := serve(t, echo)
	var secondCloseSucceeded, staleSendSucceeded, newClientDamaged int
	for i := 0; i < 100; i++ {
		ca, err := Dial(a.name)
		if err != nil {
			t.Fatal(err)
		}
		copied := *ca
		if err := ca.Close(); err != nil {
			t.Fatalf("round %d: first close: %v", i, err)
		}
		cb, err := Dial(b.name)
		if err != nil {
			t.Fatal(err)
		}
		if ca.Close() == nil || copied.Close() == nil {
			secondCloseSucceeded++
		}
		before := a.received.Load() + b.received.Load()
		if _, err := ca.SendTimeout(message(4), nil, time.Second); err == nil {
			staleSendSucceeded++
		}
		if _, err := copied.Send(message(4), nil); err == nil {
			staleSendSucceeded++
		}
		if a.received.Load()+b.received.Load() != before {
			t.Fatalf("round %d: a closed Conn's send reached a server", i)
		}
		if _, err := cb.SendTimeout(message(4), make([]byte, 4), time.Second); err != nil {
			newClientDamaged++
		}
		cb.Close()
	}
	if secondCloseSucceeded+staleSendSucceeded+newClientDamaged != 0 {
		t.Fatalf("second close succeeded %d times, stale send %d, new client damaged %d", secondCloseSucceeded, staleSendSucceeded, newClientDamaged)
	}
	var zero Conn
	if _, err := zero.Send(message(4), nil); !errors.Is(err, ErrClosed) {
		t.Fatalf("send on a zero Conn: %v", err)
	}
}

// Close with a send in progress returns at once; the send completes when
// the server replies, and only then is the connection released.
func TestCloseDuringSend(t *testing.T) {
	release := make(chan bool)
	s := serve(t, func(req *Request) {
		<-release
		req.Reply(7, nil)
	})
	c, err := Dial(s.name)
	if err != nil {
		t.Fatal(err)
	}
	result := make(chan error)
	go func() {
		status, err := c.Send(message(4), nil)
		if err == nil && status != 7 {
			err = fmt.Errorf("status %d", status)
		}
		result <- err
	}()
	time.Sleep(100 * time.Millisecond)
	start := time.Now()
	if err := c.Close(); err != nil {
		t.Fatalf("close with a send in progress: %v", err)
	}
	if d := time.Since(start); d > 50*time.Millisecond {
		t.Fatalf("close waited %v", d)
	}
	if _, err := c.Send(message(4), nil); !errors.Is(err, ErrClosed) {
		t.Fatalf("send after close: %v", err)
	}
	close(release)
	select {
	case err := <-result:
		if err != nil {
			t.Fatalf("the send in progress: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the send in progress never returned")
	}
	other, err := Dial(s.name)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if _, err := other.SendTimeout(message(4), make([]byte, 4), time.Second); err != nil {
		t.Fatalf("a new client after the deferred close: %v", err)
	}
}

// Sends racing with Close never reach a server dialled after the close.
func TestConcurrentClose(t *testing.T) {
	a := serve(t, echo)
	b := serve(t, echo)
	for i := 0; i < 50; i++ {
		c, err := Dial(a.name)
		if err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		for j := 0; j < 8; j++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for k := 0; k < 20; k++ {
					c.SendTimeout(message(4), nil, time.Second)
				}
			}()
		}
		time.Sleep(time.Millisecond)
		c.Close()
		before := b.received.Load()
		cb, err := Dial(b.name)
		if err != nil {
			t.Fatal(err)
		}
		wg.Wait()
		if n := b.received.Load() - before; n != 0 {
			t.Fatalf("round %d: %d sends from a closed Conn reached another server", i, n)
		}
		cb.Close()
	}
}

// A Server closed while a goroutine is in Receive must not take messages
// or pulses meant for a server that gets its channel id next.
func TestServerCloseRace(t *testing.T) {
	for i := 0; i < 100; i++ {
		old, err := Listen(uniqueName())
		if err != nil {
			t.Fatal(err)
		}
		stale := make(chan error, 1)
		go func() {
			_, err := old.Receive(make([]byte, 64))
			stale <- err
		}()
		time.Sleep(time.Millisecond)
		old.Close()
		s := serve(t, func(req *Request) { req.Reply(9, nil) })
		c, err := Dial(s.name)
		if err != nil {
			t.Fatal(err)
		}
		for j := 0; j < 5; j++ {
			if status, err := c.SendTimeout(message(4), nil, time.Second); err != nil || status != 9 {
				t.Fatalf("round %d: the new server's client got status %d, %v", i, status, err)
			}
		}
		c.Close()
		select {
		case err := <-stale:
			if err != ErrClosed {
				t.Fatalf("round %d: Receive on the closed server: %v", i, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("round %d: Receive on the closed server did not return", i)
		}
	}
}

// A client whose timeout fires while the server holds its request is
// released with ETIMEDOUT, the reason the kernel gives; a later Reply fails
// and reaches no one.
func TestUnblock(t *testing.T) {
	held := make(chan *Request, 4)
	s := serve(t, func(req *Request) { held <- req })
	c, err := Dial(s.name)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()

	start := time.Now()
	_, err = c.SendTimeout(message(4), nil, 100*time.Millisecond)
	if !errors.Is(err, syscall.ETIMEDOUT) {
		t.Fatalf("held request with a timeout: %v", err)
	}
	if d := time.Since(start); d > time.Second {
		t.Fatalf("timed out after %v", d)
	}
	if err := (<-held).Reply(0, nil); err == nil {
		t.Fatal("Reply to a client that timed out succeeded")
	}
}

// A client cannot cancel another client's request with a forged unblock
// pulse, even from the same process (which shares the server connection).
func TestForgedUnblock(t *testing.T) {
	held := make(chan *Request, 1)
	s := serve(t, func(req *Request) { held <- req })
	victim, err := Dial(s.name)
	if err != nil {
		t.Fatal(err)
	}
	defer victim.Close()
	forger, err := Dial(s.name)
	if err != nil {
		t.Fatal(err)
	}
	defer forger.Close()
	result := make(chan error, 1)
	go func() {
		_, err := victim.Send(message(4), nil)
		result <- err
	}()
	req := <-held
	coid := forger.state.coid
	if err := syscall.MsgSendPulse(coid, 10, syscall.PULSE_CODE_UNBLOCK, req.rcvid); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-result:
		t.Fatalf("a forged unblock released the victim: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	if err := req.Reply(0, nil); err != nil {
		t.Fatalf("Reply after a forged unblock: %v", err)
	}
	if err := <-result; err != nil {
		t.Fatalf("the victim: %v", err)
	}
}

// QNX's own messages are answered by type, whatever the buffer size.
func TestSystemMessagesAndSizes(t *testing.T) {
	name := uniqueName()
	srv, err := Listen(name)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	go func() {
		buf := make([]byte, 4)
		for {
			req, err := srv.Receive(buf)
			if err != nil {
				return
			}
			req.Reply(1, nil)
		}
	}()
	c, err := Dial(name)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	connect := make([]byte, 64)
	binary.LittleEndian.PutUint16(connect, ioConnect)
	binary.LittleEndian.PutUint16(connect[2:], ioConnectOpen)
	if status, err := c.SendTimeout(connect, nil, time.Second); err != nil || status != 0 {
		t.Fatalf("a 64-byte open to a 4-byte buffer: status %d, %v", status, err)
	}
	binary.LittleEndian.PutUint16(connect[2:], 0)
	if _, err := c.SendTimeout(connect, nil, time.Second); !errors.Is(err, syscall.ENOSYS) {
		t.Fatalf("another connect subtype: %v", err)
	}
	system := make([]byte, 64)
	binary.LittleEndian.PutUint16(system, 0x150)
	if _, err := c.SendTimeout(system, nil, time.Second); !errors.Is(err, syscall.ENOSYS) {
		t.Fatalf("a 64-byte system message: %v", err)
	}
	if _, err := c.SendTimeout(message(5), nil, time.Second); !errors.Is(err, syscall.EMSGSIZE) {
		t.Fatalf("a 5-byte message to a 4-byte buffer: %v", err)
	}
	if _, err := c.SendTimeout([]byte{1}, nil, time.Second); !errors.Is(err, syscall.EINVAL) {
		t.Fatalf("a 1-byte message: %v", err)
	}
	if status, err := c.SendTimeout(message(4), nil, time.Second); err != nil || status != 1 {
		t.Fatalf("a fitting message: status %d, %v", status, err)
	}
}

// A request is answered once; negative statuses and Error(0) are refused
// because the client would read them as something else.
func TestAnswerOnce(t *testing.T) {
	done := make(chan [4]error, 1)
	s := serve(t, func(req *Request) {
		var results [4]error
		results[0] = req.Reply(-2, nil)
		results[1] = req.Error(0)
		results[2] = req.Reply(5, nil)
		results[3] = req.Reply(6, nil)
		done <- results
	})
	c, err := Dial(s.name)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	status, err := c.SendTimeout(message(4), nil, time.Second)
	if err != nil || status != 5 {
		t.Fatalf("status %d, %v", status, err)
	}
	results := <-done
	if results[0] == nil || results[1] == nil || results[2] != nil || results[3] == nil {
		t.Fatalf("Reply(-2) %v, Error(0) %v, Reply(5) %v, second Reply %v", results[0], results[1], results[2], results[3])
	}
}

// Zero and negative durations time out without sending.
func TestNonPositiveTimeout(t *testing.T) {
	s := serve(t, echo)
	c, err := Dial(s.name)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	for _, d := range []time.Duration{0, -time.Nanosecond, -time.Hour} {
		if _, err := c.SendTimeout(message(4), nil, d); !errors.Is(err, syscall.ETIMEDOUT) {
			t.Fatalf("SendTimeout(%v): %v", d, err)
		}
	}
	if n := s.received.Load(); n != 0 {
		t.Fatalf("%d requests sent", n)
	}
}

// A message longer than the server's buffer is refused, not cut short,
// whether or not the kernel reports the sender's length.
func TestOversizeRefused(t *testing.T) {
	name := uniqueName()
	srv, err := Listen(name)
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	got := make(chan int, 1)
	go func() {
		buf := make([]byte, 64)
		for {
			req, err := srv.Receive(buf)
			if err != nil {
				return
			}
			got <- len(req.Msg)
			req.Reply(0, nil)
		}
	}()
	c, err := Dial(name)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	for _, n := range []int{65, 100, 4096} {
		if _, err := c.SendTimeout(message(n), nil, time.Second); !errors.Is(err, syscall.EMSGSIZE) {
			select {
			case m := <-got:
				t.Fatalf("a %d-byte message to a 64-byte buffer was delivered as %d bytes: %v", n, m, err)
			default:
				t.Fatalf("a %d-byte message to a 64-byte buffer: %v", n, err)
			}
		}
	}
	if status, err := c.SendTimeout(message(64), nil, time.Second); err != nil || status != 0 || <-got != 64 {
		t.Fatalf("a 64-byte message: %d, %v", status, err)
	}
}

// Signals the runtime handles for the program (here SIGWINCH and SIGCHLD,
// with no os/signal registration) do not fail a send, before or after the
// server has received it.
func TestSignalsDoNotInterrupt(t *testing.T) {
	s := serve(t, func(req *Request) {
		if len(req.Msg) > 4 {
			time.Sleep(300 * time.Millisecond)
		}
		req.Reply(1, nil)
	})
	stop := make(chan bool)
	defer close(stop)
	go func() {
		for {
			select {
			case <-stop:
				return
			default:
				syscall.Kill(os.Getpid(), syscall.SIGWINCH)
				syscall.Kill(os.Getpid(), syscall.SIGCHLD)
				time.Sleep(50 * time.Microsecond)
			}
		}
	}()
	var failed atomic.Int32
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			c, err := Dial(s.name)
			if err != nil {
				failed.Add(1)
				return
			}
			defer c.Close()
			for i := 0; i < 300; i++ {
				n := 4
				if g == 0 && i%30 == 0 {
					n = 8 // held by the server while the signals arrive
				}
				if _, err := c.Send(message(n), nil); err != nil {
					t.Logf("send: %v", err)
					failed.Add(1)
				}
			}
		}(g)
	}
	wg.Wait()
	if n := failed.Load(); n != 0 {
		t.Fatalf("%d sends failed during the signals", n)
	}
}

// Error accepts only positive errnos that fit the client's int.
func TestErrorRange(t *testing.T) {
	done := make(chan [3]error, 1)
	s := serve(t, func(req *Request) {
		var results [3]error
		results[0] = req.Error(syscall.Errno(^uintptr(0)))
		results[1] = req.Error(syscall.Errno(1<<32 + 5))
		results[2] = req.Error(syscall.EIO)
		done <- results
	})
	c, err := Dial(s.name)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if _, err := c.SendTimeout(message(4), nil, time.Second); !errors.Is(err, syscall.EIO) {
		t.Fatalf("client: %v", err)
	}
	results := <-done
	if results[0] == nil || results[1] == nil || results[2] != nil {
		t.Fatalf("Error(^0) %v, Error(1<<32+5) %v, Error(EIO) %v", results[0], results[1], results[2])
	}
}
