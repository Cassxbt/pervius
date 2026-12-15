//go:build qnx

// Package msg gives Go programs on QNX the native message passing that QNX
// services are built on. A server registers a name and receives requests;
// a client opens the name and sends, blocking until the server replies.
//
// Every message starts with a little-endian uint16 type. QNX reserves the
// types below MinType for its own messages, which the server answers
// itself.
package msg

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

// MinType is the lowest message type an application may use.
const MinType = 0x200

const (
	ioConnect     = 0x100 // _IO_CONNECT
	ioConnectOpen = 2     // _IO_CONNECT_OPEN, the subtype open() sends
	pulseClose    = 1     // the pulse Close sends to wake a receiving goroutine
	enoError      = -1    // ENOERROR: MsgError passes on the kernel's unblock reason
)

// ErrClosed is returned by operations on a closed Server or Conn.
var ErrClosed = errors.New("msg: closed")

// A Server receives requests sent to its name.
type Server struct {
	name   string
	attach uintptr
	chid   int
	closed atomic.Bool

	// One goroutine receives at a time, so a request is recorded in pending
	// before another can receive the notice that its client gave up, and
	// Close can wait until no goroutine is receiving.
	recv    sync.Mutex
	mu      sync.Mutex
	pending map[int64]bool // requests received and not yet answered
}

// Listen registers name under /dev/name/local.
func Listen(name string) (*Server, error) {
	attach, chid, err := syscall.NameAttach(name, 0)
	if err != nil {
		return nil, fmt.Errorf("msg: listen %s: %w", name, err)
	}
	return &Server{name: name, attach: attach, chid: chid, pending: map[int64]bool{}}, nil
}

// Close removes the name. Receive calls in progress return ErrClosed.
// Requests received and not yet answered can no longer be answered: their
// clients' sends fail, and Reply or Error on them return an error.
func (s *Server) Close() error {
	if s.closed.Swap(true) {
		return ErrClosed
	}
	// Wake a goroutine blocked in MsgReceive and wait for it to leave, so
	// that none is about to enter MsgReceive when the channel id is freed
	// for another server to reuse. The pulse needs a connection, which a
	// full connection table or a security policy can refuse. Close then
	// waits about a second and removes the channel anyway; a goroutine
	// blocked in MsgReceive is woken by that with an error. One that was
	// about to enter MsgReceive at that moment is not covered.
	for i := 0; i < 100; i++ {
		if s.recv.TryLock() {
			defer s.recv.Unlock()
			break
		}
		if i%10 == 0 {
			s.wake()
		}
		time.Sleep(10 * time.Millisecond)
	}
	// Their receive ids may be given to another channel's requests. Receive
	// checks closed under s.mu, so nothing is added once this is cleared.
	s.mu.Lock()
	clear(s.pending)
	s.mu.Unlock()
	err := syscall.NameDetach(s.attach)
	if err != nil {
		return fmt.Errorf("msg: close %s: %w", s.name, err)
	}
	return nil
}

// wake sends the server's channel a pulse, so a goroutine in MsgReceive
// returns and sees that the server is closed.
func (s *Server) wake() {
	coid, err := syscall.ConnectAttach(syscall.ND_LOCAL_NODE, 0, s.chid, syscall.NTO_SIDE_CHANNEL, 0)
	if err != nil {
		return
	}
	syscall.MsgSendPulse(coid, -1, pulseClose, 0)
	syscall.ConnectDetach(coid)
}

// A Request is a message waiting for its reply. The sender stays blocked
// until Reply or Error is called. A request is answered once.
type Request struct {
	Msg   []byte // the message, in the buffer passed to Receive
	Pid   int    // the sender's process
	rcvid int64
	srv   *Server
}

// Receive waits for the next request and reads it into buf. A message
// longer than buf is refused with EMSGSIZE, and one shorter than its type
// with EINVAL.
//
// The channel asks the kernel to tell the server when a waiting client
// gives up: its send timed out, or, for a client written in C, a signal it
// handles arrived. Receive then releases that client with the kernel's
// reason (ETIMEDOUT or EINTR), and a later Reply to its request fails. Requests are only
// released this way while some goroutine is in Receive.
func (s *Server) Receive(buf []byte) (*Request, error) {
	// A pulse is larger than a short message; receive into room for one.
	in := buf
	if len(in) < syscall.SizeofPulse {
		in = make([]byte, syscall.SizeofPulse)
	}
	s.recv.Lock()
	defer s.recv.Unlock()
	for {
		if s.closed.Load() {
			return nil, ErrClosed
		}
		var info syscall.MsgInfo
		rcvid, err := syscall.MsgReceive(s.chid, in, &info)
		if err == syscall.EINTR {
			continue
		}
		if err != nil {
			if s.closed.Load() {
				return nil, ErrClosed
			}
			return nil, fmt.Errorf("msg: receive %s: %w", s.name, err)
		}
		if rcvid == 0 {
			s.pulse(in)
			continue
		}
		n := int(info.Srcmsglen)
		if n < int(info.Msglen) {
			n = int(info.Msglen)
		}
		if n < 2 {
			syscall.MsgError(rcvid, int(syscall.EINVAL))
			continue
		}
		switch typ := binary.LittleEndian.Uint16(in); {
		case typ == ioConnect && info.Msglen >= 4 && binary.LittleEndian.Uint16(in[2:]) == ioConnectOpen:
			syscall.MsgReply(rcvid, 0, nil)
		case typ < MinType:
			syscall.MsgError(rcvid, int(syscall.ENOSYS))
		case n > len(buf):
			syscall.MsgError(rcvid, int(syscall.EMSGSIZE))
		default:
			if &in[0] != &buf[0] {
				copy(buf, in[:n])
			}
			s.mu.Lock()
			if s.closed.Load() {
				s.mu.Unlock()
				syscall.MsgError(rcvid, int(syscall.EBADF))
				return nil, ErrClosed
			}
			s.pending[rcvid] = true
			s.mu.Unlock()
			return &Request{Msg: buf[:n], Pid: int(info.Pid), rcvid: rcvid, srv: s}, nil
		}
	}
}

// pulse handles the kernel's notices on the channel name_attach made.
// Clients can send pulses with these codes too.
func (s *Server) pulse(p []byte) {
	switch int8(p[4]) {
	case syscall.PULSE_CODE_DISCONNECT:
		// A client is gone: release its server connection. A forged notice
		// is harmless: the kernel refuses to detach a connection still in
		// use (EBUSY).
		syscall.ConnectDetach(int(int32(binary.LittleEndian.Uint32(p[16:20]))))
	case syscall.PULSE_CODE_UNBLOCK:
		// Acted on only if the kernel confirms the client asked.
		rcvid := int64(binary.LittleEndian.Uint64(p[8:16]))
		var info syscall.MsgInfo
		if syscall.GetMsgInfo(rcvid, &info) != nil || info.Flags&syscall.NTO_MI_UNBLOCK_REQ == 0 {
			return
		}
		if s.claim(rcvid) {
			syscall.MsgError(rcvid, enoError)
		}
	}
}

// claim takes a pending request so that it is answered exactly once.
func (s *Server) claim(rcvid int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.pending[rcvid] {
		return false
	}
	delete(s.pending, rcvid)
	return true
}

// errAnswered is returned for a request already answered, or released
// because its client gave up.
var errAnswered = errors.New("msg: reply: request already answered")

// Reply unblocks the sender, which receives status and data. The status
// must not be negative: C clients read a negative status as an error.
func (r *Request) Reply(status int64, data []byte) error {
	if r == nil || r.srv == nil {
		return errAnswered
	}
	if status < 0 {
		return fmt.Errorf("msg: reply: negative status %d", status)
	}
	if !r.srv.claim(r.rcvid) {
		return errAnswered
	}
	if err := syscall.MsgReply(r.rcvid, status, data); err != nil {
		return fmt.Errorf("msg: reply: %w", err)
	}
	return nil
}

// Error unblocks the sender, whose Send returns errno. It must be a
// positive errno; use Reply for success.
func (r *Request) Error(errno syscall.Errno) error {
	if r == nil || r.srv == nil {
		return errAnswered
	}
	if errno == 0 || errno > math.MaxInt32 {
		return fmt.Errorf("msg: reply: invalid errno %d", uintptr(errno))
	}
	if !r.srv.claim(r.rcvid) {
		return errAnswered
	}
	if err := syscall.MsgError(r.rcvid, int(errno)); err != nil {
		return fmt.Errorf("msg: reply: %w", err)
	}
	return nil
}

// A Conn is a client's connection to a named server. Copies of a Conn
// share its connection. It is safe for concurrent use.
type Conn struct {
	state *conn
}

type conn struct {
	name     string
	mu       sync.Mutex
	coid     int
	inflight int
	closed   bool
}

// Dial connects to the server registered as name.
func Dial(name string) (*Conn, error) {
	coid, err := syscall.NameOpen(name, 0)
	if err != nil {
		return nil, fmt.Errorf("msg: dial %s: %w", name, err)
	}
	return &Conn{state: &conn{name: name, coid: coid}}, nil
}

// Close closes the connection. Later calls return ErrClosed. Close does not
// wait for, or interrupt, a send in progress: the connection is released
// when the last one returns, which a server holding a request can put off
// indefinitely, and an error releasing it then is not reported. A second
// Close returns ErrClosed even if the first failed, since the connection id
// may already belong to another connection.
func (c *Conn) Close() error {
	s := c.state
	if s == nil {
		return ErrClosed
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return ErrClosed
	}
	s.closed = true
	coid := s.coid
	release := s.inflight == 0
	s.mu.Unlock()
	if release {
		if err := syscall.NameClose(coid); err != nil {
			return fmt.Errorf("msg: close %s: %w", s.name, err)
		}
	}
	return nil
}

// acquire marks a send in progress, so that Close cannot free the
// connection id while it is being used.
func (c *Conn) acquire() (*conn, error) {
	s := c.state
	if s == nil {
		return nil, ErrClosed
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, ErrClosed
	}
	s.inflight++
	return s, nil
}

func (s *conn) release() {
	s.mu.Lock()
	s.inflight--
	free := s.closed && s.inflight == 0
	s.mu.Unlock()
	if free {
		syscall.NameClose(s.coid)
	}
}

// Send sends msg and waits for the reply, which is read into reply. It
// returns the status the server replied with. A reply longer than reply is
// cut to fit. Signals do not interrupt it: they are held off on the sending
// thread until it returns (so a server-side EINTR is the server's answer).
// One call sends the message once; it never retries.
func (c *Conn) Send(msg, reply []byte) (int64, error) {
	// Sent like SendTimeout, with no practical limit, so that signals are
	// held off and cannot fail it.
	return c.send(msg, reply, math.MaxInt64)
}

// SendTimeout is Send, failing with ETIMEDOUT if the request has not been
// answered within d. A send waits in two states. Until the server receives
// the request (SEND-blocked), the bound always holds. Once it has received
// it (REPLY-blocked), the server decides: a msg Server releases a client
// that gave up while some goroutine is in Receive, but a server that is
// not receiving, or ignores the kernel's notice, holds the client until it
// replies, however late. A request that timed out may still have been
// carried out, so ETIMEDOUT does not mean nothing changed.
func (c *Conn) SendTimeout(msg, reply []byte, d time.Duration) (int64, error) {
	if d <= 0 {
		if _, err := c.acquire(); err != nil {
			return 0, err
		}
		c.state.release()
		return 0, fmt.Errorf("msg: send to %s: %w", c.state.name, syscall.ETIMEDOUT)
	}
	return c.send(msg, reply, d)
}

func (c *Conn) send(msg, reply []byte, d time.Duration) (int64, error) {
	s, err := c.acquire()
	if err != nil {
		return 0, err
	}
	defer s.release()
	status, err := syscall.MsgSendTimeout(s.coid, msg, reply, syscall.NTO_TIMEOUT_SEND|syscall.NTO_TIMEOUT_REPLY, uint64(d))
	if err != nil {
		return 0, fmt.Errorf("msg: send to %s: %w", s.name, err)
	}
	return status, nil
}
