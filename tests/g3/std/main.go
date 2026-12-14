// std checks the standard library on QNX the way ordinary programs use it:
// files and directories, processes, signals, time, and networking through
// net and net/http. No linkname, no raw system calls.
package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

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
	files()
	directories()
	processes()
	signals()
	timing()
	identity()
	tcp()
	httpRoundTrip()
	interfaces()
	if failures != 0 {
		fmt.Println("STD FAILED:", failures)
		os.Exit(1)
	}
	fmt.Println("STD PASSED")
}

func files() {
	dir, err := os.MkdirTemp("", "pervius-std-")
	check("MkdirTemp", err == nil, err)
	defer cleanup(dir)

	p := filepath.Join(dir, "a.txt")
	err = os.WriteFile(p, []byte("hello from Go on QNX\n"), 0o640)
	check("WriteFile", err == nil, err)
	b, err := os.ReadFile(p)
	check("ReadFile round trip", err == nil && string(b) == "hello from Go on QNX\n", err)

	fi, err := os.Stat(p)
	check("Stat size and mode", err == nil && fi.Size() == 21 && fi.Mode().Perm() == 0o640, err, fi)
	check("Stat modification time is recent", err == nil && time.Since(fi.ModTime()) < time.Minute, fi.ModTime())

	f, err := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
	check("OpenFile append", err == nil, err)
	n, err := f.WriteString("more\n")
	check("append write", err == nil && n == 5, n, err)
	check("Sync", f.Sync() == nil)
	check("Close", f.Close() == nil)

	q := filepath.Join(dir, "b.txt")
	check("Rename", os.Rename(p, q) == nil)
	_, err = os.Stat(p)
	check("old name gone (IsNotExist)", errors.Is(err, os.ErrNotExist), err)
	check("Chmod", os.Chmod(q, 0o600) == nil)
	fi, _ = os.Stat(q)
	check("Chmod applied", fi != nil && fi.Mode().Perm() == 0o600, fi)

	big := bytes.Repeat([]byte("0123456789abcdef"), 1<<16) // 1 MiB
	check("1 MiB write", os.WriteFile(filepath.Join(dir, "big"), big, 0o600) == nil)
	got, err := os.ReadFile(filepath.Join(dir, "big"))
	check("1 MiB read back intact", err == nil && bytes.Equal(got, big), err)

	err = os.Symlink(q, filepath.Join(dir, "link"))
	check("Symlink", err == nil, err)
	target, err := os.Readlink(filepath.Join(dir, "link"))
	check("Readlink", err == nil && target == q, target, err)
	li, err := os.Lstat(filepath.Join(dir, "link"))
	check("Lstat sees a symlink", err == nil && li.Mode()&os.ModeSymlink != 0, err)
}

func directories() {
	dir, _ := os.MkdirTemp("", "pervius-dir-")
	defer cleanup(dir)
	want := map[string]bool{}
	for i := 0; i < 150; i++ { // more than one readdir batch
		name := fmt.Sprintf("entry-%03d-%s", i, strings.Repeat("x", i%40))
		want[name] = true
		os.WriteFile(filepath.Join(dir, name), nil, 0o600)
	}
	os.Mkdir(filepath.Join(dir, "sub"), 0o700)
	ents, err := os.ReadDir(dir)
	check("ReadDir", err == nil, err)
	seen, dirs := 0, 0
	for _, e := range ents {
		if want[e.Name()] {
			seen++
		}
		if e.IsDir() && e.Name() == "sub" {
			dirs++
		}
	}
	check("ReadDir lists all 150 files", seen == 150, seen)
	check("ReadDir types the subdirectory", dirs == 1, dirs)
	n := 0
	filepath.WalkDir(dir, func(string, os.DirEntry, error) error { n++; return nil })
	check("WalkDir visits everything", n == 152, n)
	long := strings.Repeat("y", 255)
	check("255-byte file name", os.WriteFile(filepath.Join(dir, long), nil, 0o600) == nil)
	ents, _ = os.ReadDir(dir)
	found := false
	for _, e := range ents {
		found = found || e.Name() == long
	}
	check("ReadDir returns the 255-byte name intact", found)
}

func processes() {
	out, err := exec.Command("ls", "/proc/boot").Output()
	check("exec ls output", err == nil && bytes.Contains(out, []byte("libc.so")), err)
	err = exec.Command("ls", "/no/such/dir").Run()
	var ee *exec.ExitError
	check("exit status of a failing command", errors.As(err, &ee) && ee.ExitCode() != 0, err)
	cmd := exec.Command("sh", "-c", "echo $PERVIUS_TEST")
	cmd.Env = append(os.Environ(), "PERVIUS_TEST=env-passed")
	out, err = cmd.Output()
	check("environment reaches the child", err == nil && strings.TrimSpace(string(out)) == "env-passed", string(out), err)
	// Signal a child directly: a shell that kills itself may exit with
	// 128+signal instead of dying, which would not test the wait status.
	cmd = exec.Command("sleep", "30")
	err = cmd.Start()
	check("start sleep", err == nil, err)
	time.Sleep(200 * time.Millisecond)
	cmd.Process.Signal(syscall.SIGTERM)
	err = cmd.Wait()
	ws, ok := cmd.ProcessState.Sys().(syscall.WaitStatus)
	check("child killed by SIGTERM is reported", err != nil && ok && ws.Signaled() && ws.Signal() == syscall.SIGTERM, err, " raw status ", uint32(ws))
	_, err = exec.LookPath("no-such-command-pervius")
	check("LookPath of a missing command fails", err != nil)
}

func signals() {
	c := make(chan os.Signal, 1)
	signal.Notify(c, syscall.SIGUSR1)
	syscall.Kill(os.Getpid(), syscall.SIGUSR1)
	select {
	case s := <-c:
		check("signal.Notify delivers SIGUSR1", s == syscall.SIGUSR1, s)
	case <-time.After(5 * time.Second):
		check("signal.Notify delivers SIGUSR1", false, "timeout")
	}
	signal.Stop(c)
}

func timing() {
	now := time.Now()
	check("time.Now is after 2026", now.Year() >= 2026, now)
	start := time.Now()
	time.Sleep(50 * time.Millisecond)
	check("Sleep lasts at least its duration", time.Since(start) >= 50*time.Millisecond, time.Since(start))
	t := time.NewTimer(10 * time.Millisecond)
	<-t.C
	check("Timer fires", true)
}

func identity() {
	h, err := os.Hostname()
	check("Hostname", err == nil && h != "", h, err)
	exe, err := os.Executable()
	check("Executable", err == nil && filepath.IsAbs(exe) && filepath.Base(exe) == filepath.Base(os.Args[0]), exe, err)
	wd, err := os.Getwd()
	check("Getwd", err == nil && filepath.IsAbs(wd), wd, err)
	check("Getpid", os.Getpid() > 0)
}

func tcp() {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	check("net.Listen", err == nil, err)
	if err != nil {
		return
	}
	defer ln.Close()
	done := make(chan string, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			done <- err.Error()
			return
		}
		defer c.Close()
		b, _ := io.ReadAll(c) // until the client half-closes
		c.Write(bytes.ToUpper(b))
		done <- string(b)
	}()
	c, err := net.DialTimeout("tcp", ln.Addr().String(), 5*time.Second)
	check("net.Dial", err == nil, err)
	c.SetDeadline(time.Now().Add(10 * time.Second))
	c.Write([]byte("ping over qnx"))
	c.(*net.TCPConn).CloseWrite()
	reply, err := io.ReadAll(c)
	check("TCP echo with half-close", err == nil && string(reply) == "PING OVER QNX", string(reply), err)
	check("server saw the payload", <-done == "ping over qnx")
	c.Close()

	c2, _ := net.Dial("tcp", ln.Addr().String())
	c2.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
	_, err = c2.Read(make([]byte, 1))
	var ne net.Error
	check("read deadline times out", errors.As(err, &ne) && ne.Timeout(), err)
	c2.Close()
}

func httpRoundTrip() {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	check("http listen", err == nil, err)
	if err != nil {
		return
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, "served on QNX: %s", r.URL.Path)
	})}
	go srv.Serve(ln)
	defer srv.Close()
	resp, err := http.Get("http://" + ln.Addr().String() + "/hello")
	if err == nil {
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		check("net/http server and client", resp.StatusCode == 200 && string(b) == "served on QNX: /hello", resp.StatusCode, string(b))
	} else {
		check("net/http server and client", false, err)
	}
}

func interfaces() {
	ifs, err := net.Interfaces()
	check("net.Interfaces", err == nil && len(ifs) > 0, err)
	var lo bool
	for _, i := range ifs {
		if i.Flags&net.FlagLoopback != 0 {
			lo = true
			addrs, err := i.Addrs()
			has := false
			for _, a := range addrs {
				has = has || strings.HasPrefix(a.String(), "127.0.0.1/")
			}
			check("loopback has 127.0.0.1/8", err == nil && has, addrs, err)
		}
	}
	check("a loopback interface exists", lo)
}
