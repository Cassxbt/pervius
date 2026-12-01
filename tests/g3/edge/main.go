// edge checks the standard library on QNX where real applications stress it:
// directories opened without O_DIRECTORY, crypto/rand and a TLS handshake,
// close-on-exec sockets, interface details, many concurrent connections with
// backpressure, peer resets, port reuse, UDP, IPv6 and Unix sockets with
// descriptor passing. Build with -ldflags=-checklinkname=0 (one check reads
// fcntl flags through syscall's unexported wrapper).
package main

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
	_ "unsafe" // for go:linkname
)

//go:linkname fcntl syscall.fcntl
func fcntl(fd int, cmd int, arg int) (val int, err error)

var failures int

func check(name string, ok bool, detail ...any) {
	if ok {
		fmt.Println("PASS", name)
		return
	}
	failures++
	fmt.Println("FAIL", name, fmt.Sprint(detail...))
}

// cleanup removes a test directory and fails the run if anything is left.
func cleanup(dir string) {
	err := os.RemoveAll(dir)
	_, serr := os.Lstat(dir)
	check("RemoveAll removes "+strings.TrimRight(filepath.Base(dir), "0123456789"), err == nil && os.IsNotExist(serr), err, serr)
}

func main() {
	dirs()
	dirDescriptors()
	readDirCloseLeak()
	randomness()
	tlsHandshake()
	cloexec()
	interfaces()
	concurrency()
	resets()
	portReuse()
	udp()
	ipv6()
	unixRights()
	if failures != 0 {
		fmt.Println("EDGE FAILED:", failures)
		os.Exit(1)
	}
	fmt.Println("EDGE PASSED")
}

func dirs() {
	dir, _ := os.MkdirTemp("", "pervius-edge-")
	defer cleanup(dir)
	for i := 0; i < 20; i++ {
		os.WriteFile(filepath.Join(dir, fmt.Sprintf("f%02d.txt", i)), nil, 0o600)
	}
	f, err := os.Open(dir) // no O_DIRECTORY
	check("os.Open directory", err == nil, err)
	names, err := f.Readdirnames(-1)
	check("Readdirnames after os.Open", err == nil && len(names) == 20, len(names), err)
	f.Close()
	f, _ = os.Open(dir)
	infos, err := f.Readdir(-1)
	check("Readdir after os.Open", err == nil && len(infos) == 20, len(infos), err)
	f.Close()
	f, _ = os.Open(dir)
	ents, err := f.ReadDir(7)
	check("ReadDir(7) in batches", err == nil && len(ents) == 7, len(ents), err)
	rest, err := f.ReadDir(-1)
	check("ReadDir rest", err == nil && len(rest) == 13, len(rest), err)
	f.Close()
	m, err := filepath.Glob(filepath.Join(dir, "f1*.txt"))
	check("filepath.Glob", err == nil && len(m) == 10, len(m), err)
	n := 0
	err = filepath.Walk(dir, func(string, os.FileInfo, error) error { n++; return nil })
	check("filepath.Walk", err == nil && n == 21, n, err)

	f, _ = os.Open(dir)
	first, _ := f.Readdirnames(-1)
	f.Seek(0, io.SeekStart)
	again, err := f.Readdirnames(-1)
	check("Seek(0) then list again", err == nil && len(first) == 20 && len(again) == 20, len(first), len(again), err)
	f.Close()

	moved := filepath.Join(dir, "renamed")
	os.Mkdir(filepath.Join(dir, "orig"), 0o700)
	os.WriteFile(filepath.Join(dir, "orig", "x"), nil, 0o600)
	f, _ = os.Open(filepath.Join(dir, "orig"))
	os.Rename(filepath.Join(dir, "orig"), moved)
	names, err = f.Readdirnames(-1)
	check("renamed directory is an error, never another listing", err != nil || (len(names) == 1 && names[0] == "x"), names, err)
	f.Close()

	// The old name now leads to a different, empty directory: it must not be listed.
	os.Mkdir(filepath.Join(dir, "impostor-src"), 0o700)
	f, _ = os.Open(filepath.Join(dir, "impostor-src"))
	os.Rename(filepath.Join(dir, "impostor-src"), filepath.Join(dir, "impostor-moved"))
	os.Mkdir(filepath.Join(dir, "impostor-src"), 0o700)
	os.WriteFile(filepath.Join(dir, "impostor-src", "decoy"), nil, 0o600)
	names, err = f.Readdirnames(-1)
	check("old name leading to another directory is refused (ESTALE)", errors.Is(err, syscall.ESTALE) || (err == nil && len(names) == 0), names, err)
	f.Close()

	wd, _ := os.Getwd()
	os.Chdir(dir)
	f, _ = os.Open("renamed")
	os.Chdir("/")
	names, err = f.Readdirnames(-1)
	check("relative name after Chdir is an error or the right listing", err != nil || (len(names) == 1 && names[0] == "x"), names, err)
	f.Close()
	os.Chdir(wd)

	os.Symlink(moved, filepath.Join(dir, "via-link"))
	f, _ = os.Open(filepath.Join(dir, "via-link"))
	names, err = f.Readdirnames(-1)
	check("directory opened through a symlink", err == nil && len(names) == 1, names, err)
	f.Close()

	// Racing Close with ReadDir may end the listing early, but every name
	// returned must be a real entry of this directory.
	real := map[string]bool{}
	all, _ := os.ReadDir(dir)
	for _, e := range all {
		real[e.Name()] = true
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	bad := ""
	for i := 0; i < 20; i++ {
		f, _ := os.Open(dir)
		wg.Add(2)
		go func() {
			defer wg.Done()
			ents, _ := f.ReadDir(-1)
			for _, e := range ents {
				if !real[e.Name()] {
					mu.Lock()
					bad = e.Name()
					mu.Unlock()
				}
			}
		}()
		go func() { defer wg.Done(); f.Close() }()
	}
	wg.Wait()
	check("concurrent Close during ReadDir returns only real entries", bad == "", bad)

	for _, d := range []string{"/", "/dev", "/proc/boot"} {
		names, err := readNames(d)
		dup := dupes(names)
		check("no duplicate names listing "+d, err == nil && len(names) > 0 && dup == "", len(names), dup, err)
	}

	// Readable but not searchable: names may be listed even if entries can't be stat'ed.
	locked := filepath.Join(dir, "locked")
	os.Mkdir(locked, 0o700)
	os.WriteFile(filepath.Join(locked, "inside"), nil, 0o600)
	os.Chmod(locked, 0o400)
	names, err = readNames(locked)
	check("names in a read-only (no search) directory", err == nil && len(names) == 1, names, err)
	_, err = os.ReadDir(locked)
	fmt.Println("INFO ReadDir on a read-only (no search) directory:", err)
	os.Chmod(locked, 0o700)
}

func readNames(d string) ([]string, error) {
	f, err := os.Open(d)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return f.Readdirnames(-1)
}

func dupes(names []string) string {
	sort.Strings(names)
	for i := 1; i < len(names); i++ {
		if names[i] == names[i-1] {
			return names[i]
		}
	}
	return ""
}

func randomness() {
	b := make([]byte, 1<<20)
	start := time.Now()
	_, err := rand.Read(b)
	check("crypto/rand 1 MiB", err == nil, err, time.Since(start))
	zero := true
	for _, c := range b[:4096] {
		zero = zero && c == 0
	}
	check("crypto/rand output is not zero", !zero)
	k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	check("ECDSA key generation", err == nil && k != nil, err)
}

func tlsHandshake() {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "pervius-test"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		DNSNames:     []string{"localhost"},
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	check("create self-signed certificate", err == nil, err)
	cert, _ := x509.ParseCertificate(der)
	pool := x509.NewCertPool()
	pool.AddCert(cert)
	ln, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}})
	if err != nil {
		check("tls.Listen", false, err)
		return
	}
	defer ln.Close()
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		io.Copy(c, c)
		c.Close()
	}()
	c, err := tls.Dial("tcp", ln.Addr().String(), &tls.Config{RootCAs: pool, ServerName: "localhost"})
	if err != nil {
		check("TLS handshake with certificate verification", false, err)
		return
	}
	c.Write([]byte("over tls"))
	buf := make([]byte, 8)
	_, err = io.ReadFull(c, buf)
	check("TLS 1.3 echo", err == nil && string(buf) == "over tls" && c.ConnectionState().Version == tls.VersionTLS13, err)
	c.Close()
}

func fdFlags(c syscall.Conn) (int, error) {
	rc, err := c.SyscallConn()
	if err != nil {
		return 0, err
	}
	var flags int
	var ferr error
	rc.Control(func(fd uintptr) { flags, ferr = fcntl(int(fd), syscall.F_GETFD, 0) })
	return flags, ferr
}

func cloexec() {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	defer ln.Close()
	fl, err := fdFlags(ln.(*net.TCPListener))
	check("listener is close-on-exec", err == nil && fl&syscall.FD_CLOEXEC != 0, fl, err)
	go func() {
		c, err := ln.Accept()
		if err == nil {
			fl, err := fdFlags(c.(*net.TCPConn))
			check("accepted socket is close-on-exec", err == nil && fl&syscall.FD_CLOEXEC != 0, fl, err)
			c.Close()
		}
	}()
	c, _ := net.Dial("tcp", ln.Addr().String())
	fl, err = fdFlags(c.(*net.TCPConn))
	check("dialled socket is close-on-exec", err == nil && fl&syscall.FD_CLOEXEC != 0, fl, err)
	time.Sleep(100 * time.Millisecond)
	c.Close()
}

func interfaces() {
	ifs, err := net.Interfaces()
	check("net.Interfaces", err == nil, err)
	var sawLo, sawEther, saw6 bool
	for _, i := range ifs {
		addrs, _ := i.Addrs()
		for _, a := range addrs {
			ipn, _ := a.(*net.IPNet)
			if ipn == nil {
				continue
			}
			ones, bits := ipn.Mask.Size()
			if ipn.IP.Equal(net.IPv4(127, 0, 0, 1)) {
				sawLo = true
				check("loopback netmask is /8", ones == 8 && bits == 32, ipn)
				check("loopback MTU is set", i.MTU > 0, i.MTU)
			}
			if ipn.IP.Equal(net.IPv6loopback) {
				saw6 = true
			}
		}
		if len(i.HardwareAddr) == 6 {
			sawEther = true
			check("ethernet interface "+i.Name+" is up with MTU 1500", i.Flags&net.FlagUp != 0 && i.MTU == 1500, i.Flags, i.MTU)
		}
	}
	check("loopback 127.0.0.1 listed", sawLo)
	check("IPv6 ::1 listed", saw6)
	check("an ethernet interface with a 6-byte address", sawEther)
}

// concurrency runs 200 clients at once against an echo server; each sends
// 64 KiB before reading, so writes block on full socket buffers.
func concurrency() {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	defer ln.Close()
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { io.Copy(c, c); c.Close() }()
		}
	}()
	const clients, size = 200, 64 << 10
	var wg sync.WaitGroup
	errs := make(chan error, clients)
	start := time.Now()
	for i := 0; i < clients; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			c, err := net.DialTimeout("tcp", ln.Addr().String(), 10*time.Second)
			if err != nil {
				errs <- err
				return
			}
			defer c.Close()
			c.SetDeadline(time.Now().Add(60 * time.Second))
			msg := bytes.Repeat([]byte{byte(i)}, size)
			go func() { c.Write(msg); c.(*net.TCPConn).CloseWrite() }()
			got, err := io.ReadAll(c)
			if err != nil || !bytes.Equal(got, msg) {
				errs <- fmt.Errorf("client %d: %d bytes, %v", i, len(got), err)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	var first error
	n := 0
	for e := range errs {
		n++
		if first == nil {
			first = e
		}
	}
	check(fmt.Sprintf("%d concurrent clients echo %d KiB each", clients, size>>10), n == 0, n, " failed, first: ", first, " in ", time.Since(start).Round(time.Millisecond))
}

func resets() {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	defer ln.Close()
	// Reset only after Accept: a connection reset while still queued is
	// dropped from the listen queue on BSD-derived stacks, QNX's included,
	// and Accept would wait forever.
	got := make(chan error, 1)
	accepted := make(chan bool)
	go func() {
		c, err := ln.Accept()
		close(accepted)
		if err != nil {
			got <- err
			return
		}
		defer c.Close()
		time.Sleep(200 * time.Millisecond) // the peer resets meanwhile
		var werr error
		for i := 0; i < 100 && werr == nil; i++ {
			_, werr = c.Write(make([]byte, 64<<10))
		}
		got <- werr
	}()
	c, _ := net.Dial("tcp", ln.Addr().String())
	<-accepted
	c.(*net.TCPConn).SetLinger(0)
	c.Close() // sends RST
	err := <-got
	check("writing to a reset peer fails with ECONNRESET or EPIPE", errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.EPIPE), err)
}

func portReuse() {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		check("listen", false, err)
		return
	}
	addr := ln.Addr().String()
	go func() {
		c, err := ln.Accept()
		if err == nil {
			c.Write([]byte("x"))
			c.Close() // server closes first: its side enters TIME_WAIT
		}
	}()
	c, _ := net.Dial("tcp", addr)
	io.ReadAll(c)
	c.Close()
	ln.Close()
	ln2, err := net.Listen("tcp", addr)
	check("listen again on the same port at once (restart)", err == nil, err)
	if ln2 != nil {
		ln2.Close()
	}
}

func udp() {
	a, err := net.ListenPacket("udp", "127.0.0.1:0")
	check("udp listen", err == nil, err)
	if err != nil {
		return
	}
	defer a.Close()
	b, _ := net.ListenPacket("udp", "127.0.0.1:0")
	defer b.Close()
	b.WriteTo([]byte("datagram"), a.LocalAddr())
	a.SetReadDeadline(time.Now().Add(5 * time.Second))
	buf := make([]byte, 64)
	n, from, err := a.ReadFrom(buf)
	check("UDP datagram with source address", err == nil && string(buf[:n]) == "datagram" && from.String() == b.LocalAddr().String(), err, from)
}

func ipv6() {
	ln, err := net.Listen("tcp6", "[::1]:0")
	if err != nil {
		check("IPv6 listen on ::1", false, err)
		return
	}
	defer ln.Close()
	go func() {
		c, err := ln.Accept()
		if err == nil {
			io.Copy(c, c)
			c.Close()
		}
	}()
	c, err := net.Dial("tcp6", ln.Addr().String())
	if err != nil {
		check("IPv6 dial", false, err)
		return
	}
	c.Write([]byte("six"))
	c.(*net.TCPConn).CloseWrite()
	b, err := io.ReadAll(c)
	check("IPv6 TCP echo over ::1", err == nil && string(b) == "six", err)
	c.Close()
}

func unixRights() {
	dir, _ := os.MkdirTemp("", "pervius-unix-")
	defer cleanup(dir)
	path := filepath.Join(dir, "s")
	ln, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		check("Unix socket listen", false, err)
		return
	}
	defer ln.Close()
	f, _ := os.CreateTemp(dir, "passed")
	f.WriteString("passed over a unix socket")
	f.Seek(0, 0)
	go func() {
		c, err := ln.AcceptUnix()
		if err != nil {
			return
		}
		defer c.Close()
		c.WriteMsgUnix([]byte("fd"), syscall.UnixRights(int(f.Fd())), nil)
	}()
	c, err := net.DialUnix("unix", nil, &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		check("Unix socket dial", false, err)
		return
	}
	defer c.Close()
	oob := make([]byte, syscall.CmsgSpace(4))
	buf := make([]byte, 8)
	n, oobn, _, _, err := c.ReadMsgUnix(buf, oob)
	check("Unix socket message with control data", err == nil && string(buf[:n]) == "fd" && oobn > 0, err, oobn)
	msgs, err := syscall.ParseSocketControlMessage(oob[:oobn])
	if err != nil || len(msgs) != 1 {
		check("parse SCM_RIGHTS", false, err, len(msgs))
		return
	}
	fds, err := syscall.ParseUnixRights(&msgs[0])
	check("SCM_RIGHTS carries one descriptor", err == nil && len(fds) == 1, err)
	if len(fds) == 1 {
		g := os.NewFile(uintptr(fds[0]), "received")
		b, _ := io.ReadAll(g)
		check("received descriptor reads the file", strings.Contains(string(b), "unix socket"), string(b))
		fl, _ := fcntl(fds[0], syscall.F_GETFD, 0)
		check("received descriptor is close-on-exec", fl&syscall.FD_CLOEXEC != 0, fl)
		g.Close()
	}
}

// dirDescriptors checks the calls QNX allows only on a descriptor opened
// with O_DIRECTORY, through directories that Open and Root opened.
func dirDescriptors() {
	dir, _ := os.MkdirTemp("", "pervius-dirfd-")
	defer cleanup(dir)
	outside, _ := os.MkdirTemp("", "pervius-outside-")
	defer cleanup(outside)
	os.WriteFile(filepath.Join(outside, "keep"), []byte("keep"), 0o600)

	tree := filepath.Join(dir, "tree")
	os.MkdirAll(filepath.Join(tree, "a", "b", "c"), 0o700)
	os.WriteFile(filepath.Join(tree, "a", "b", "c", "f"), []byte("deep"), 0o600)
	os.Symlink(outside, filepath.Join(tree, "a", "link"))
	os.Symlink(filepath.Join(outside, "keep"), filepath.Join(tree, "a", "b", "filelink"))
	err := os.RemoveAll(tree)
	_, serr := os.Lstat(tree)
	b, kerr := os.ReadFile(filepath.Join(outside, "keep"))
	check("RemoveAll deletes a nested tree, not symlink targets outside it", err == nil && os.IsNotExist(serr) && kerr == nil && string(b) == "keep", err, serr, kerr)

	os.MkdirAll(filepath.Join(dir, "r", "sub"), 0o700)
	os.WriteFile(filepath.Join(dir, "r", "sub", "f"), []byte("rooted"), 0o600)
	os.Symlink(outside, filepath.Join(dir, "r", "escape"))
	root, err := os.OpenRoot(filepath.Join(dir, "r"))
	if err != nil {
		check("OpenRoot", false, err)
		return
	}
	defer root.Close()
	b, err = root.ReadFile("sub/f")
	check("Root.ReadFile through a subdirectory", err == nil && string(b) == "rooted", err)
	sub, err := root.OpenRoot("sub")
	if err == nil {
		b, err = sub.ReadFile("f")
		sub.Close()
	}
	check("Root.OpenRoot then ReadFile", err == nil && string(b) == "rooted", err)
	os.Symlink("sub", filepath.Join(dir, "r", "inlink"))
	sub, err = root.OpenRoot("inlink")
	if err == nil {
		b, err = sub.ReadFile("f")
		sub.Close()
	}
	check("Root.OpenRoot through a symlink inside the root", err == nil && string(b) == "rooted", err)
	_, err = root.ReadFile("escape/keep")
	check("Root refuses a symlink that leaves it", err != nil, err)
	_, err = root.ReadFile("../r/sub/f")
	check("Root refuses ..", err != nil, err)
	rf, err := root.Open("sub")
	if err == nil {
		var ents []os.DirEntry
		ents, err = rf.ReadDir(-1)
		rf.Close()
		check("Root.Open of a directory lists it", err == nil && len(ents) == 1 && ents[0].Name() == "f", ents, err)
	} else {
		check("Root.Open of a directory", false, err)
	}

	wd, _ := os.Getwd()
	f, _ := os.Open(filepath.Join(dir, "r", "sub"))
	err = f.Chdir()
	b, rerr := os.ReadFile("f")
	f.Close()
	os.Chdir(wd)
	check("File.Chdir on a directory from Open", err == nil && rerr == nil && string(b) == "rooted", err, rerr)
}

func openFDs() int {
	n := 0
	var st syscall.Stat_t
	for fd := 0; fd < 2048; fd++ {
		if syscall.Fstat(fd, &st) == nil {
			n++
		}
	}
	return n
}

// readDirCloseLeak races a first directory read with Close and counts
// descriptors afterwards: a DIR installed after Close would leak two.
func readDirCloseLeak() {
	dir, _ := os.MkdirTemp("", "pervius-leak-")
	defer cleanup(dir)
	for i := 0; i < 30; i++ {
		os.WriteFile(filepath.Join(dir, fmt.Sprint(i)), nil, 0o600)
	}
	race := func(open func() *os.File, n int) int {
		runtime.GC()
		before := openFDs()
		keep := make([]*os.File, 0, n)
		for i := 0; i < n; i++ {
			f := open()
			keep = append(keep, f)
			var wg sync.WaitGroup
			wg.Add(2)
			go func() { defer wg.Done(); f.Readdirnames(1) }()
			go func() { defer wg.Done(); f.Close() }()
			wg.Wait()
		}
		runtime.GC()
		runtime.GC()
		after := openFDs()
		runtime.KeepAlive(keep)
		return after - before
	}
	leaked := race(func() *os.File { f, _ := os.Open(dir); return f }, 3000)
	check("3000 first-read/Close races on Open leak no descriptor", leaked == 0, leaked)
	leaked = race(func() *os.File {
		fd, _ := syscall.Open(dir, syscall.O_RDONLY|syscall.O_CLOEXEC, 0)
		return os.NewFile(uintptr(fd), dir)
	}, 1000)
	check("1000 first-read/Close races on NewFile (reopen path) leak no descriptor", leaked == 0, leaked)
}
