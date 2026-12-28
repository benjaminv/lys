package daemon

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"kero/internal/settings"
)

func TestMain(m *testing.M) {
	if mode := os.Getenv("LYS_TEST_FAKE_SSH"); mode != "" {
		fakeForwardSSH(mode)
	}
	os.Exit(m.Run())
}

// fakeForwardSSH stands in for a forward's ssh ($LYS_SSH): it notes its
// arguments, then does as mode says.
func fakeForwardSSH(mode string) {
	args := os.Args[1:]
	runs := 0
	if p := os.Getenv("LYS_TEST_SSH_LOG"); p != "" {
		b, _ := os.ReadFile(p)
		runs = strings.Count(string(b), "\n")
		j, _ := json.Marshal(args)
		f, _ := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		f.Write(append(j, '\n'))
		f.Close()
	}
	if mode == "failonce" {
		mode = "listen"
		if runs == 0 {
			mode = "fail"
		}
	}
	switch mode {
	case "fail":
		fmt.Fprintln(os.Stderr, "ssh: Could not resolve hostname zz: nodename nor servname provided, or not known")
		os.Exit(255)
	case "clash":
		fmt.Fprintln(os.Stderr, "bind [127.0.0.1]:9999: Address already in use")
		fmt.Fprintln(os.Stderr, "channel_setup_fwd_listener_tcpip: cannot listen to port: 9999")
		fmt.Fprintln(os.Stderr, "Could not request local forwarding.")
		os.Exit(255)
	case "listen":
		i := slices.IndexFunc(args, func(a string) bool { return a == "-L" || a == "-R" })
		spec := strings.SplitN(args[i+1], ":", 3) // 127.0.0.1:port:target
		if args[i] == "-L" {
			ln, err := net.Listen("tcp", spec[0]+":"+spec[1])
			if err != nil {
				fmt.Fprintf(os.Stderr, "bind [%s]:%s: Address already in use\n", spec[0], spec[1])
				os.Exit(255)
			}
			go func() {
				for {
					c, err := ln.Accept()
					if err != nil {
						return
					}
					c.Close()
				}
			}()
		} else {
			fmt.Fprintln(os.Stderr, "debug1: Authenticating to host:22 as 'ben'")
			fmt.Fprintf(os.Stderr, "debug1: remote forward success for: listen %s:%s, connect %s\n", spec[0], spec[1], spec[2])
		}
	case "spawn":
		// A forward's ssh whose parent is gone at once, as one a kerod
		// that died left: its pid on stdout.
		cmd := exec.Command(os.Args[0], append(strings.Fields(forwardArgs), "--", "orphan")...)
		cmd.Env = append(os.Environ(), "LYS_TEST_FAKE_SSH=hang", "LYS_TEST_SSH_LOG=")
		ownGroup(cmd)
		if err := cmd.Start(); err != nil {
			os.Exit(1)
		}
		fmt.Println(cmd.Process.Pid)
		os.Exit(0)
	}
	time.Sleep(time.Hour)
	os.Exit(0)
}

// useFakeSSH has forwards run the fake ssh in mode, its runs noted in the
// returned file.
func useFakeSSH(t *testing.T, mode string) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	logf := filepath.Join(t.TempDir(), "ssh.log")
	t.Setenv("LYS_SSH", exe)
	t.Setenv("LYS_TEST_FAKE_SSH", mode)
	t.Setenv("LYS_TEST_SSH_LOG", logf)
	t.Setenv("LYS_HOME", t.TempDir())
	return logf
}

func sshRuns(t *testing.T, logf string) [][]string {
	t.Helper()
	b, _ := os.ReadFile(logf)
	var out [][]string
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if l == "" {
			continue
		}
		var a []string
		if err := json.Unmarshal([]byte(l), &a); err != nil {
			t.Fatal(err)
		}
		out = append(out, a)
	}
	return out
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

func mustForward(t *testing.T, line string) settings.Forward {
	t.Helper()
	f, err := settings.ParseForward(line)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// A forward's ssh listens on the loopback address only, shares no
// connection of the user's, and takes the host after --, its port and
// user as options.
func TestForwardSSHArgs(t *testing.T) {
	base := strings.Fields(forwardArgs + " -o ControlMaster=no -o ControlPath=none")
	cases := []struct {
		line string
		want []string
	}{
		{"a=ssh://ben@oracle:2200 local 7420 localhost:3000", []string{"-L", "127.0.0.1:7420:localhost:3000", "-p", "2200", "-l", "ben", "--", "oracle"}},
		{"b=pi remote 2222 127.0.0.1:22", []string{"-v", "-R", "127.0.0.1:2222:127.0.0.1:22", "--", "pi"}},
	}
	for _, c := range cases {
		got := forwardSSHArgs(mustForward(t, c.line))
		if want := append(slices.Clone(base), c.want...); !slices.Equal(got, want) {
			t.Errorf("%s:\n got %q\nwant %q", c.line, got, want)
		}
	}
}

// runForwardAsync runs a forward's ssh until the test ends, its opening
// and its end on channels.
func runForwardAsync(t *testing.T, f settings.Forward) (opened <-chan struct{}, ended <-chan forwardResult) {
	ctx, cancel := context.WithCancel(context.Background())
	o, e, fin := make(chan struct{}), make(chan forwardResult, 1), make(chan struct{})
	go func() {
		e <- runForward(ctx, f, func() { close(o) })
		close(fin)
	}()
	t.Cleanup(func() {
		cancel()
		select {
		case <-fin:
		case <-time.After(5 * time.Second):
			t.Error("ssh did not end")
		}
	})
	return o, e
}

// A local forward is open once its port takes a connection, and a remote
// one once ssh says it listens.
func TestRunForwardOpens(t *testing.T) {
	logf := useFakeSSH(t, "listen")
	port := freePort(t)
	for _, line := range []string{"l=pi local " + strconv.Itoa(port) + " localhost:1", "r=pi remote 2222 127.0.0.1:22"} {
		f := mustForward(t, line)
		opened, ended := runForwardAsync(t, f)
		select {
		case <-opened:
		case r := <-ended:
			t.Fatalf("%s ended: %+v", line, r)
		case <-time.After(10 * time.Second):
			t.Fatalf("%s did not open", line)
		}
		if f.Local && !dials(port) {
			t.Errorf("%s: port %d takes no connection", line, port)
		}
	}
	runs := sshRuns(t, logf)
	if len(runs) != 2 || !slices.Equal(runs[0], forwardSSHArgs(mustForward(t, "l=pi local "+strconv.Itoa(port)+" localhost:1"))) {
		t.Errorf("ssh ran with %q", runs)
	}
}

// An ssh still connecting, as to a host that does not answer, is not
// open, however long it takes.
func TestRunForwardConnecting(t *testing.T) {
	useFakeSSH(t, "hang")
	opened, _ := runForwardAsync(t, mustForward(t, "l=pi local "+strconv.Itoa(freePort(t))+" localhost:1"))
	select {
	case <-opened:
		t.Fatal("open while ssh connects")
	case <-time.After(5 * time.Second):
	}
}

// A forward that fails says why, as ssh said it; one that fails on a
// forward of the user's ssh config says that forward's port.
func TestRunForwardFails(t *testing.T) {
	for mode, want := range map[string]forwardResult{
		"fail":  {reason: "ssh: Could not resolve hostname zz: nodename nor servname provided, or not known"},
		"clash": {reason: "Could not request local forwarding.", clash: "9999"},
	} {
		useFakeSSH(t, mode)
		opened, ended := runForwardAsync(t, mustForward(t, "l=zz local "+strconv.Itoa(freePort(t))+" localhost:1"))
		select {
		case r := <-ended:
			if r != want {
				t.Errorf("%s: %+v, want %+v", mode, r, want)
			}
		case <-opened:
			t.Fatalf("%s: opened", mode)
		case <-time.After(10 * time.Second):
			t.Fatalf("%s: did not end", mode)
		}
	}
}

// What ssh -v adds is not taken for why ssh ended, a remote forward's
// own port refused is no clash with the ssh config, and a local one's is.
func TestSSHOutput(t *testing.T) {
	o := newSSHOutput(mustForward(t, "r=pi remote 2222 127.0.0.1:22"))
	o.Write([]byte("OpenSSH_9.8p1, LibreSSL 3.3.6\ndebug1: Reading configuration data\nError: remote port forwarding failed for listen port 2222\nTransferred: sent 1, received 2 bytes, in 0.1 seconds\nBytes per"))
	o.Write([]byte(" second: sent 1.0, received 2.0\ndebug1: Exit status 255\n"))
	if r := o.result(nil); r != (forwardResult{reason: "Error: remote port forwarding failed for listen port 2222"}) {
		t.Errorf("%+v", r)
	}
	l := newSSHOutput(mustForward(t, "l=pi local 8080 localhost:80"))
	l.Write([]byte("bind [127.0.0.1]:8080: Address already in use\n"))
	l.Write([]byte("channel 2: open failed: connect failed: Connection refused\n"))
	if r := l.result(nil); r.clash != "8080" || r.reason != "bind [127.0.0.1]:8080: Address already in use" {
		t.Errorf("own port bound by the ssh config: %+v", r)
	}
	other := newSSHOutput(mustForward(t, "r=pi remote 2222 127.0.0.1:22"))
	other.Write([]byte("Error: remote port forwarding failed for listen port 222\n"))
	if r := other.result(nil); r.clash != "222" {
		t.Errorf("another remote port refused: %+v", r)
	}
}

// stateLog collects the states a forward goes through.
type stateLog struct {
	mu     sync.Mutex
	states []string
}

func (s *stateLog) say(state, detail string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.states = append(s.states, state)
}

func (s *stateLog) has(state string, n int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := 0
	for _, st := range s.states {
		if st == state {
			c++
		}
	}
	return c >= n
}

func waitFor(t *testing.T, what string, d time.Duration, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(d); !ok(); {
		if time.Now().After(end) {
			t.Fatalf("no %s", what)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// A forward whose ssh ends starts it again, and opens once it can.
func TestKeepForwardRetries(t *testing.T) {
	logf := useFakeSSH(t, "failonce")
	d := testDaemon(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var s stateLog
	go d.keepForward(ctx, mustForward(t, "l=pi local "+strconv.Itoa(freePort(t))+" localhost:1"), s.say)
	waitFor(t, "open after a failure", 15*time.Second, func() bool { return s.has("failed", 1) && s.has("open", 1) })
	if n := len(sshRuns(t, logf)); n != 2 {
		t.Errorf("ssh ran %d times", n)
	}
}

// A forward that fails the same way each try is logged once.
func TestKeepForwardLogsOnce(t *testing.T) {
	logf := useFakeSSH(t, "fail")
	d := testDaemon(t)
	var buf bytes.Buffer
	var mu sync.Mutex
	d.log = log.New(writerFunc(func(p []byte) (int, error) { mu.Lock(); defer mu.Unlock(); return buf.Write(p) }), "", 0)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var s stateLog
	go d.keepForward(ctx, mustForward(t, "l=zz local "+strconv.Itoa(freePort(t))+" localhost:1"), s.say)
	waitFor(t, "a second failure", 15*time.Second, func() bool { return s.has("failed", 2) })
	cancel()
	if n := len(sshRuns(t, logf)); n < 2 {
		t.Errorf("ssh ran %d times", n)
	}
	mu.Lock()
	defer mu.Unlock()
	if n := strings.Count(buf.String(), "\n"); n != 1 {
		t.Errorf("logged %d times: %s", n, buf.String())
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

// A forward changed to a new target opens again without finding its port
// busy with the ssh of the forward as it was.
func TestForwardLoopChangedTarget(t *testing.T) {
	useFakeSSH(t, "listen")
	d := testDaemon(t)
	d.quit = make(chan struct{})
	port := strconv.Itoa(freePort(t))
	save := func(line string) {
		s := settings.Load()
		s.Forwards = []settings.Forward{mustForward(t, line)}
		if err := settings.Save(s); err != nil {
			t.Fatal(err)
		}
	}
	state := func(line string) string {
		d.mu.Lock()
		defer d.mu.Unlock()
		for _, st := range d.forwards {
			if st.Line == line {
				return st.State
			}
		}
		return ""
	}
	old, changed := "a=pi local "+port+" localhost:1", "a=pi local "+port+" localhost:2"
	save(old)
	done := make(chan struct{})
	go func() { d.forwardLoop(); close(done) }()
	defer func() {
		close(d.quit)
		<-done
	}()
	waitFor(t, "open", 15*time.Second, func() bool { return state(old) == "open" })
	save(changed)
	var seen []string
	waitFor(t, "open again", 15*time.Second, func() bool {
		st := state(changed)
		if st != "" && (len(seen) == 0 || seen[len(seen)-1] != st) {
			seen = append(seen, st)
		}
		return st == "open"
	})
	if slices.Contains(seen, "busy") {
		t.Errorf("went %q", seen)
	}
}

// A port is taken when a program here listens on it, on any address.
func TestPortTaken(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:0", ":0"} {
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		port := ln.Addr().(*net.TCPAddr).Port
		if !portTaken(port) {
			t.Errorf("%s: port %d not taken", addr, port)
		}
		ln.Close()
	}
	if p := freePort(t); portTaken(p) {
		t.Errorf("free port %d taken", p)
	}
}
