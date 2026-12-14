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

const ioConnect = 0x100 // _IO_CONNECT

// ErrClosed is returned by Receive after Close.
var ErrClosed = errors.New("msg: server closed")

// A Server receives requests sent to its name.
type Server struct {
	name   string
	attach uintptr
	chid   int
	closed atomic.Bool

	// One goroutine receives at a time, so a request is recorded in pending
	// before another can receive the notice that its client gave up.
	recv    sync.Mutex
	mu      sync.Mutex
	pending map[int64]int32 // requests not yet answered: rcvid to the client's server connection
}

// Listen registers name under /dev/name/local.
func Listen(name string) (*Server, error) {
	attach, chid, err := syscall.NameAttach(name, 0)
	if err != nil {
		return nil, fmt.Errorf("msg: listen %s: %w", name, err)
	}
	return &Server{name: name, attach: attach, chid: chid, pending: map[int64]int32{}}, nil
}

// Close removes the name. A Receive in progress returns ErrClosed.
func (s *Server) Close() error {
	if s.closed.Swap(true) {
		return ErrClosed
	}
	if err := syscall.NameDetach(s.attach); err != nil {
		return fmt.Errorf("msg: close %s: %w", s.name, err)
	}
	return nil
}

// A Request is a message waiting for its reply. The sender stays blocked
// until Reply or Error is called.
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
// gives up, as with Conn.SendTimeout; Receive then answers that client's
// request with ETIMEDOUT, and a later Reply to it fails. Requests are only
// answered this way while some goroutine is in Receive.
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
		if s.closed.Load() {
			// The channel id may already belong to another server.
			syscall.MsgError(rcvid, int(syscall.ECONNRESET))
			return nil, ErrClosed
		}
		switch n := int(info.Srcmsglen); {
		case n > len(buf):
			syscall.MsgError(rcvid, int(syscall.EMSGSIZE))
		case n < 2:
			syscall.MsgError(rcvid, int(syscall.EINVAL))
		case binary.LittleEndian.Uint16(in) == ioConnect:
			syscall.MsgReply(rcvid, 0, nil)
		case binary.LittleEndian.Uint16(in) < MinType:
			syscall.MsgError(rcvid, int(syscall.ENOSYS))
		default:
			copy(buf, in[:n])
			s.mu.Lock()
			s.pending[rcvid] = info.Scoid
			s.mu.Unlock()
			return &Request{Msg: buf[:n], Pid: int(info.Pid), rcvid: rcvid, srv: s}, nil
		}
	}
}

// pulse handles the kernel's notices on the channel name_attach made.
func (s *Server) pulse(p []byte) {
	scoid := int32(binary.LittleEndian.Uint32(p[16:20]))
	switch int8(p[4]) {
	case syscall.PULSE_CODE_DISCONNECT:
		// A client is gone: release its server connection.
		syscall.ConnectDetach(int(scoid))
	case syscall.PULSE_CODE_UNBLOCK:
		// A client's timeout fired while it waited for the reply. Only the
		// kernel's notice carries the scoid of the client that sent the
		// request; any client can send a pulse with this code.
		rcvid := int64(binary.LittleEndian.Uint64(p[8:16]))
		s.mu.Lock()
		owner, ok := s.pending[rcvid]
		if ok && owner == scoid {
			delete(s.pending, rcvid)
		}
		s.mu.Unlock()
		if ok && owner == scoid {
			syscall.MsgError(rcvid, int(syscall.ETIMEDOUT))
		}
	}
}

func (r *Request) done() {
	r.srv.mu.Lock()
	delete(r.srv.pending, r.rcvid)
	r.srv.mu.Unlock()
}

// Reply unblocks the sender, which receives status and data. A status of
// -1 would read as a failure to the sender, so it is refused.
func (r *Request) Reply(status int64, data []byte) error {
	if status == -1 {
		return fmt.Errorf("msg: reply: status -1 is reserved for errors")
	}
	r.done()
	if err := syscall.MsgReply(r.rcvid, status, data); err != nil {
		return fmt.Errorf("msg: reply: %w", err)
	}
	return nil
}

// Error unblocks the sender, whose Send returns errno.
func (r *Request) Error(errno syscall.Errno) error {
	r.done()
	if err := syscall.MsgError(r.rcvid, int(errno)); err != nil {
		return fmt.Errorf("msg: reply: %w", err)
	}
	return nil
}

// A Conn is a client's connection to a named server.
type Conn struct {
	name string
	coid int
}

// Dial connects to the server registered as name.
func Dial(name string) (*Conn, error) {
	coid, err := syscall.NameOpen(name, 0)
	if err != nil {
		return nil, fmt.Errorf("msg: dial %s: %w", name, err)
	}
	return &Conn{name: name, coid: coid}, nil
}

// Close closes the connection.
func (c *Conn) Close() error {
	return syscall.NameClose(c.coid)
}

// Send sends msg and waits for the reply, which is read into reply. It
// returns the status the server replied with. A reply longer than reply is
// cut to fit. A signal the program handles (with os/signal) can end a send
// early: with EINTR before the server has received it, or, from a msg
// Server, with ETIMEDOUT after.
func (c *Conn) Send(msg, reply []byte) (int64, error) {
	// Sent like SendTimeout, with no practical limit, so that the
	// scheduler's preemption signal is held off and cannot fail it.
	return c.send(msg, reply, math.MaxInt64)
}

// SendTimeout is Send, failing with ETIMEDOUT if the request has not been
// answered within d. The bound always holds while the server has not yet
// received the request. Once it has, QNX lets the server decide: a Go
// Server answers ETIMEDOUT for it while it is receiving, but a server that
// has stopped, or one that ignores the kernel's notice, keeps the client
// waiting until it replies. A request that timed out may still have been
// carried out.
func (c *Conn) SendTimeout(msg, reply []byte, d time.Duration) (int64, error) {
	if d <= 0 {
		return 0, fmt.Errorf("msg: send to %s: %w", c.name, syscall.ETIMEDOUT)
	}
	return c.send(msg, reply, d)
}

func (c *Conn) send(msg, reply []byte, d time.Duration) (int64, error) {
	status, err := syscall.MsgSendTimeout(c.coid, msg, reply, syscall.NTO_TIMEOUT_SEND|syscall.NTO_TIMEOUT_REPLY, uint64(d))
	if err != nil {
		return 0, fmt.Errorf("msg: send to %s: %w", c.name, err)
	}
	return status, nil
}
