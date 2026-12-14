//go:build qnx

// Package msg gives Go programs on QNX the native message passing that QNX
// services are built on. A server registers a name and receives requests;
// a client opens the name and sends, blocking until the server replies.
//
// Every message starts with a little-endian uint16 type. QNX reserves the
// types below MinType for its own messages, such as the one a client's
// Dial sends, which the server answers itself.
package msg

import (
	"encoding/binary"
	"errors"
	"fmt"
	"runtime"
	"sync/atomic"
	"syscall"
	"time"
)

// MinType is the lowest message type an application may use.
const MinType = 0x200

const ioConnect = 0x100 // _IO_CONNECT: sent by name_open

// ErrClosed is returned by Receive after Close.
var ErrClosed = errors.New("msg: server closed")

// A Server receives requests sent to its name.
type Server struct {
	name   string
	attach uintptr
	chid   int
	closed atomic.Bool
}

// Listen registers name under /dev/name/local.
func Listen(name string) (*Server, error) {
	attach, chid, err := syscall.NameAttach(name, 0)
	if err != nil {
		return nil, fmt.Errorf("msg: listen %s: %w", name, err)
	}
	return &Server{name: name, attach: attach, chid: chid}, nil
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
}

// Receive waits for the next request and reads it into buf. A message
// longer than buf is refused with EMSGSIZE, and one shorter than its type
// with EINVAL. A client that gives up on a request while waiting for the
// reply gets ETIMEDOUT; a later Reply to it fails.
func (s *Server) Receive(buf []byte) (*Request, error) {
	for {
		var info syscall.MsgInfo
		rcvid, err := syscall.MsgReceive(s.chid, buf, &info)
		if s.closed.Load() {
			return nil, ErrClosed
		}
		if err == syscall.EINTR {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("msg: receive %s: %w", s.name, err)
		}
		if rcvid == 0 {
			s.pulse(buf)
			continue
		}
		switch n := int(info.Srcmsglen); {
		case n > len(buf):
			syscall.MsgError(rcvid, int(syscall.EMSGSIZE))
		case n < 2:
			syscall.MsgError(rcvid, int(syscall.EINVAL))
		case binary.LittleEndian.Uint16(buf) == ioConnect:
			syscall.MsgReply(rcvid, 0, nil)
		case binary.LittleEndian.Uint16(buf) < MinType:
			syscall.MsgError(rcvid, int(syscall.ENOSYS))
		default:
			return &Request{Msg: buf[:n], Pid: int(info.Pid), rcvid: rcvid}, nil
		}
	}
}

// pulse handles the kernel's notices on the channel name_attach made.
func (s *Server) pulse(buf []byte) {
	if len(buf) < syscall.SizeofPulse {
		return
	}
	switch code := int8(buf[4]); code {
	case syscall.PULSE_CODE_DISCONNECT:
		// A client is gone: release its server connection.
		syscall.ConnectDetach(int(int32(binary.LittleEndian.Uint32(buf[16:20]))))
	case syscall.PULSE_CODE_UNBLOCK:
		// A client's timeout fired while it waited for the reply.
		syscall.MsgError(int64(binary.LittleEndian.Uint64(buf[8:16])), int(syscall.ETIMEDOUT))
	}
}

// Reply unblocks the sender, which receives status and data.
func (r *Request) Reply(status int64, data []byte) error {
	if err := syscall.MsgReply(r.rcvid, status, data); err != nil {
		return fmt.Errorf("msg: reply: %w", err)
	}
	return nil
}

// Error unblocks the sender, whose Send returns errno.
func (r *Request) Error(errno syscall.Errno) error {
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
// returns the status the server replied with.
func (c *Conn) Send(msg, reply []byte) (int64, error) {
	status, err := syscall.MsgSend(c.coid, msg, reply)
	if err != nil {
		return 0, fmt.Errorf("msg: send to %s: %w", c.name, err)
	}
	return status, nil
}

// SendTimeout is Send, failing with ETIMEDOUT if the server has not
// replied within d.
func (c *Conn) SendTimeout(msg, reply []byte, d time.Duration) (int64, error) {
	// The kernel timeout applies to the next blocking call on this thread.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	ev := syscall.Sigevent{Notify: syscall.SIGEV_UNBLOCK}
	ns := uint64(d)
	if err := syscall.TimerTimeout(syscall.CLOCK_MONOTONIC, syscall.NTO_TIMEOUT_SEND|syscall.NTO_TIMEOUT_REPLY, &ev, &ns, nil); err != nil {
		return 0, fmt.Errorf("msg: send to %s: %w", c.name, err)
	}
	return c.Send(msg, reply)
}
