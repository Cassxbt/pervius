// sys checks package syscall on QNX directly, before os and net are built on
// it: libc calls and their errno values, file metadata, pipes, uname, and a
// loopback TCP connection through libsocket.
package main

import (
	"syscall"
	"unsafe"
)

var failures int

func check(name string, ok bool, detail ...any) {
	if ok {
		println("PASS", name)
		return
	}
	failures++
	print("FAIL ", name)
	for _, d := range detail {
		print(" ", d)
	}
	println()
}

func cstr(b []int8) string {
	n := 0
	for n < len(b) && b[n] != 0 {
		n++
	}
	return string(unsafe.Slice((*byte)(unsafe.Pointer(&b[0])), n))
}

func main() {
	check("getpid", syscall.Getpid() > 0)

	_, err := syscall.Open("/no/such/file", syscall.O_RDONLY, 0)
	check("open missing file = ENOENT", err == syscall.ENOENT, err)

	fd, err := syscall.Open("/dev/zero", syscall.O_RDONLY|syscall.O_CLOEXEC, 0)
	check("open /dev/zero", err == nil, err)
	buf := []byte{1, 2, 3, 4}
	n, err := syscall.Read(fd, buf)
	check("read /dev/zero", err == nil && n == 4 && buf[0] == 0 && buf[3] == 0, n, err)
	check("close", syscall.Close(fd) == nil)
	_, err = syscall.Read(fd, buf)
	check("read closed fd = EBADF", err == syscall.EBADF, err)

	var st syscall.Stat_t
	err = syscall.Stat("/proc/boot", &st)
	check("stat directory", err == nil && st.Mode&syscall.S_IFMT == syscall.S_IFDIR, err, st.Mode)
	check("stat has a modification time", st.Mtim.Sec > 0, st.Mtim.Sec, st.Mtim.Nsec)
	check("stat nanoseconds in range", st.Mtim.Nsec >= 0 && st.Mtim.Nsec < 1e9, st.Mtim.Nsec)

	var p [2]int
	err = syscall.Pipe2(p[:], syscall.O_CLOEXEC|syscall.O_NONBLOCK)
	check("pipe2", err == nil, err)
	_, err = syscall.Read(p[0], buf)
	check("empty non-blocking pipe = EAGAIN", err == syscall.EAGAIN, err)
	n, err = syscall.Write(p[1], []byte("qnx"))
	check("pipe write", err == nil && n == 3, n, err)
	n, err = syscall.Read(p[0], buf)
	check("pipe read", err == nil && n == 3 && string(buf[:3]) == "qnx", n, err)
	syscall.Close(p[0])
	syscall.Close(p[1])

	off, err := syscall.Seek(-1, 0, 0)
	check("seek on bad fd = EBADF", err == syscall.EBADF, off, err)

	var u syscall.Utsname
	err = syscall.Uname(&u)
	check("uname is QNX", err == nil && cstr(u.Sysname[:]) == "QNX", err, cstr(u.Sysname[:]))

	wd, err := syscall.Getwd()
	check("getwd", err == nil && len(wd) > 0 && wd[0] == '/', wd, err)

	loopback()

	if failures != 0 {
		println("SYSCALL FAILED:", failures)
		panic("syscall failed")
	}
	println("SYSCALL PASSED")
}

// loopback opens a TCP connection to itself through libsocket: socket,
// bind, listen, getsockname, connect, accept4, setsockopt, write and read.
func loopback() {
	l, err := syscall.Socket(syscall.AF_INET, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC, 0)
	check("socket", err == nil, err)
	err = syscall.SetsockoptInt(l, syscall.SOL_SOCKET, syscall.SO_REUSEADDR, 1)
	check("setsockopt SO_REUSEADDR", err == nil, err)
	err = syscall.Bind(l, &syscall.SockaddrInet4{Addr: [4]byte{127, 0, 0, 1}})
	check("bind 127.0.0.1:0", err == nil, err)
	check("listen", syscall.Listen(l, 4) == nil)
	sa, err := syscall.Getsockname(l)
	la, ok := sa.(*syscall.SockaddrInet4)
	check("getsockname gives a port", err == nil && ok && la.Port > 0, err)

	c, _ := syscall.Socket(syscall.AF_INET, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC, 0)
	err = syscall.Connect(c, &syscall.SockaddrInet4{Port: la.Port, Addr: [4]byte{127, 0, 0, 1}})
	check("connect", err == nil, err)
	s, peer, err := syscall.Accept4(l, syscall.SOCK_CLOEXEC|syscall.SOCK_NONBLOCK)
	pa, ok := peer.(*syscall.SockaddrInet4)
	check("accept4 with peer address", err == nil && ok && pa.Addr == [4]byte{127, 0, 0, 1}, err)
	flags, err := fcntl(s, syscall.F_GETFL, 0)
	check("accepted socket is non-blocking", err == nil && flags&syscall.O_NONBLOCK != 0, flags, err)

	err = syscall.SetsockoptInt(c, syscall.IPPROTO_TCP, syscall.TCP_NODELAY, 1)
	check("setsockopt TCP_NODELAY", err == nil, err)
	v, err := syscall.GetsockoptInt(c, syscall.IPPROTO_TCP, syscall.TCP_NODELAY)
	check("getsockopt TCP_NODELAY", err == nil && v != 0, v, err)

	n, err := syscall.Write(c, []byte("hello qnx"))
	check("write to socket", err == nil && n == 9, n, err)
	buf := make([]byte, 16)
	for i := 0; i < 1000; i++ {
		n, err = syscall.Read(s, buf)
		if err != syscall.EAGAIN {
			break
		}
		syscall.Nanosleep(&syscall.Timespec{Nsec: 1e6}, nil)
	}
	check("read from accepted socket", err == nil && string(buf[:n]) == "hello qnx", n, err)
	syscall.Close(c)
	syscall.Close(s)
	syscall.Close(l)
}

// fcntl is syscall's unexported wrapper; build with -ldflags=-checklinkname=0.
//
//go:linkname fcntl syscall.fcntl
func fcntl(fd int, cmd int, arg int) (val int, err error)
