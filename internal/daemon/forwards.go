package daemon

import (
	"bytes"
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"kero/internal/proto"
	"kero/internal/remote"
	"kero/internal/settings"
)

// forwardLoop keeps the configuration's port forwards open, an ssh each,
// as the configuration changes: one that ends starts again, later each
// time it fails, as after sleep or a dropped network.
func (d *Daemon) forwardLoop() {
	killOrphanForwards()
	runs := map[string]*forwardRun{}
	// ending are the runs stopped whose ssh may still hold their port.
	var ending []*forwardRun
	var mu sync.Mutex
	status := map[string]proto.ForwardState{}
	publish := func() {
		mu.Lock()
		var out []proto.ForwardState
		for _, f := range settings.Load().Forwards {
			if s, ok := status[f.Line()]; ok && !f.Off {
				out = append(out, s)
			}
		}
		mu.Unlock()
		d.mu.Lock()
		same := slices.Equal(out, d.forwards)
		d.forwards = out
		d.mu.Unlock()
		if !same {
			d.changed()
		}
	}
	set := func(line, state, detail string) {
		mu.Lock()
		status[line] = proto.ForwardState{Line: line, State: state, Detail: detail}
		mu.Unlock()
		publish()
	}
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	for {
		want := map[string]settings.Forward{}
		for _, f := range settings.Load().Forwards {
			if !f.Off {
				want[f.Line()] = f
			}
		}
		for line, r := range runs {
			if _, ok := want[line]; !ok {
				r.cancel()
				delete(runs, line)
				ending = append(ending, r)
				mu.Lock()
				delete(status, line)
				mu.Unlock()
				publish()
			}
		}
		ending = slices.DeleteFunc(ending, func(r *forwardRun) bool { return r.ended() })
		for line, f := range want {
			if _, ok := runs[line]; ok {
				continue
			}
			// A forward changed in place, as to a new target, has its old
			// ssh still on the port for a moment: the new one waits for
			// it, or it would find the port busy.
			var before []*forwardRun
			for _, r := range ending {
				if r.f.Local == f.Local && r.f.Port == f.Port {
					before = append(before, r)
				}
			}
			ctx, cancel := context.WithCancel(context.Background())
			r := &forwardRun{f: f, cancel: cancel, done: make(chan struct{})}
			runs[line] = r
			say := func(state, detail string) { set(line, state, detail) }
			go func() {
				defer close(r.done)
				say("connecting", "")
				for _, b := range before {
					select {
					case <-b.done:
					case <-ctx.Done():
						return
					}
				}
				d.keepForward(ctx, f, say)
			}()
		}
		select {
		case <-d.quit:
			for _, r := range runs {
				r.cancel()
			}
			return
		case <-t.C:
		}
	}
}

// forwardRun is a forward's keepForward, which done closes on as it ends.
type forwardRun struct {
	f      settings.Forward
	cancel context.CancelFunc
	done   chan struct{}
}

func (r *forwardRun) ended() bool {
	select {
	case <-r.done:
		return true
	default:
		return false
	}
}

// keepForward runs a forward's ssh until ctx ends, again as it ends.
func (d *Daemon) keepForward(ctx context.Context, f settings.Forward, say func(state, detail string)) {
	wait := 2 * time.Second
	logged := ""
	for ctx.Err() == nil {
		// A port of this machine another program holds: ssh would fail
		// on it at once, so it waits for the port, as while Lys 1.x
		// still keeps the same forward.
		if f.Local && portTaken(f.Port) {
			say("busy", "")
			if !sleepCtx(ctx, 10*time.Second) {
				return
			}
			continue
		}
		say("connecting", "")
		started := time.Now()
		res := runForward(ctx, f, func() { say("open", "") })
		if ctx.Err() != nil {
			return
		}
		if time.Since(started) > time.Minute {
			wait = 2 * time.Second
		}
		if res.clash != "" {
			say("clash", res.clash)
		} else {
			say("failed", res.reason)
		}
		// A host that stays down fails the same way each try: the log
		// says so once, not every minute.
		if res.reason != logged {
			d.log.Printf("forward %s: %s", f.Name, res.reason)
			logged = res.reason
		}
		if !sleepCtx(ctx, wait) {
			return
		}
		wait = min(wait*2, time.Minute)
	}
}

// forwardArgs begin every forward's ssh, which is how killOrphanForwards
// knows one of them from the user's own ssh, also one an older Lys left.
const forwardArgs = "-N -T -o ExitOnForwardFailure=yes -o BatchMode=yes -o ConnectTimeout=10 -o ServerAliveInterval=15 -o ServerAliveCountMax=3"

// forwardSSHArgs are the arguments of a forward's ssh. It shares no
// connection of the user's ControlMaster, whose end would end the forward
// and which would not take ExitOnForwardFailure's word.
func forwardSSHArgs(f settings.Forward) []string {
	args := append(strings.Fields(forwardArgs), "-o", "ControlMaster=no", "-o", "ControlPath=none")
	if !f.Local {
		// ssh says a remote forward is open only in its debug output.
		args = append(args, "-v")
	}
	flag, spec := f.SSHSpec()
	args = append(args, flag, spec)
	host := f.Host
	if a, err := remote.ParseAddr(f.Host); err == nil && a.Scheme == "ssh" {
		host = a.Host
		if a.Port != "" {
			args = append(args, "-p", a.Port)
		}
		if a.User != "" {
			args = append(args, "-l", a.User)
		}
	}
	return append(args, "--", host)
}

// forwardResult is how a forward's ssh ended: the reason ssh gave, and
// clash, a port of a forward of the user's ssh config for the host that
// failed, which ssh opens beside this one and ends on.
type forwardResult struct {
	reason, clash string
}

// runForward runs ssh for a forward until it ends, calling open once the
// forward is: a local one's port takes a connection, ssh says a remote
// one's is listening.
func runForward(ctx context.Context, f settings.Forward, open func()) forwardResult {
	cmd := exec.CommandContext(ctx, remote.SSHCommand(), forwardSSHArgs(f)...)
	cmd.Env = remote.SSHEnv()
	// A ProxyCommand left holding ssh's stderr must not keep Wait.
	cmd.WaitDelay = 2 * time.Second
	ownGroup(cmd)
	out := newSSHOutput(f)
	cmd.Stderr = out
	if err := cmd.Start(); err != nil {
		return forwardResult{reason: err.Error()}
	}
	holdForward(cmd.Process)
	noteForwardPID(cmd.Process.Pid, true)
	defer noteForwardPID(cmd.Process.Pid, false)
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
wait:
	for {
		select {
		case err := <-done:
			return out.result(err)
		case <-out.listening:
			break wait
		case <-tick.C:
			if f.Local && dials(f.Port) {
				break wait
			}
		}
	}
	open()
	return out.result(<-done)
}

// dials reports whether a port of this machine takes a connection.
func dials(port int) bool {
	c, err := net.DialTimeout("tcp", "127.0.0.1:"+strconv.Itoa(port), 300*time.Millisecond)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

// portTaken reports whether a program here listens on a port: one that
// takes a connection, on any address, as SO_REUSEADDR lets a bind of
// 127.0.0.1 succeed beside a listener on all addresses.
func portTaken(port int) bool {
	if dials(port) {
		return true
	}
	ln, err := net.Listen("tcp", "127.0.0.1:"+strconv.Itoa(port))
	if err != nil {
		return true
	}
	ln.Close()
	return false
}

// The ssh of each forward is noted in a file, for the next kerod to end
// one this kerod left when it died without stopping it, which would hold
// its port.
var forwardPIDs = struct {
	sync.Mutex
	m       map[int]bool
	stopped bool
}{m: map[int]bool{}}

// stopForwards ends every forward's ssh as kerod exits, before the
// process can end without its goroutines, and clears the file.
func stopForwards() {
	forwardPIDs.Lock()
	defer forwardPIDs.Unlock()
	forwardPIDs.stopped = true
	for pid := range forwardPIDs.m {
		killForward(pid)
	}
	os.Remove(forwardPIDFile())
}

func forwardPIDFile() string { return filepath.Join(proto.Dir(), "forwards.pid") }

func noteForwardPID(pid int, on bool) {
	forwardPIDs.Lock()
	defer forwardPIDs.Unlock()
	if forwardPIDs.stopped {
		if on {
			killForward(pid)
		}
		return
	}
	if on {
		forwardPIDs.m[pid] = true
	} else {
		delete(forwardPIDs.m, pid)
	}
	if len(forwardPIDs.m) == 0 {
		os.Remove(forwardPIDFile())
		return
	}
	var b strings.Builder
	for p := range forwardPIDs.m {
		b.WriteString(strconv.Itoa(p) + "\n")
	}
	os.WriteFile(forwardPIDFile(), []byte(b.String()), 0o600)
}

// killOrphanForwards ends the ssh of forwards a kerod before left: those
// noted that are orphans running a forward's ssh, as a noted pid may since
// be another program's, after a reboot.
func killOrphanForwards() {
	b, err := os.ReadFile(forwardPIDFile())
	if err != nil {
		return
	}
	for _, l := range strings.Fields(string(b)) {
		if pid, err := strconv.Atoi(l); err == nil && pid > 1 && isOrphanForward(pid) {
			killForward(pid)
		}
	}
	os.Remove(forwardPIDFile())
}

func sleepCtx(ctx context.Context, d time.Duration) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(d):
		return true
	}
}

// sshOutput reads a forward's ssh's stderr as it comes: the last line
// that says why ssh ended, a failed forward of the user's ssh config, and
// for a remote forward, ssh's word that it listens.
type sshOutput struct {
	mu        sync.Mutex
	partial   []byte
	last      string
	clash     string
	f         settings.Forward
	opened    string // what ssh -v says once the remote forward listens
	listening chan struct{}
}

func newSSHOutput(f settings.Forward) *sshOutput {
	o := &sshOutput{f: f, listening: make(chan struct{})}
	if !f.Local {
		o.opened = "remote forward success for: listen 127.0.0.1:" + strconv.Itoa(f.Port) + ","
	}
	return o
}

func (o *sshOutput) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.partial = append(o.partial, p...)
	for {
		i := bytes.IndexByte(o.partial, '\n')
		if i < 0 {
			break
		}
		o.line(strings.TrimSpace(string(o.partial[:i])))
		o.partial = o.partial[i+1:]
	}
	if len(o.partial) > 4096 {
		o.partial = o.partial[len(o.partial)-4096:]
	}
	return len(p), nil
}

// line reads one line of ssh's; o.mu is held.
func (o *sshOutput) line(l string) {
	if l == "" {
		return
	}
	if o.opened != "" && strings.Contains(l, o.opened) {
		select {
		case <-o.listening:
		default:
			close(o.listening)
		}
	}
	// What -v adds says nothing of why ssh ended, nor does a connection
	// the target refused, as the check that a local forward is open.
	if strings.HasPrefix(l, "channel ") && strings.Contains(l, "open failed") {
		return
	}
	for _, p := range []string{"debug", "OpenSSH_", "Authenticated to ", "Transferred: ", "Bytes per second: "} {
		if strings.HasPrefix(l, p) {
			return
		}
	}
	if port := failedForwardPort(l); port != "" {
		own := strconv.Itoa(o.f.Port)
		bind := strings.HasPrefix(l, "bind ") || strings.Contains(l, "cannot listen to port")
		// The port was free just before ssh started, so a local bind of
		// the forward's own port that fails is the ssh config's forward
		// of the same port. Only the host refusing a remote forward's own
		// port is no clash.
		if port != own || bind != o.f.Local || bind {
			o.clash = port
		}
	}
	o.last = l
}

// failedForwardPort is the port of a forward a line of ssh's says failed:
// a local one whose port is in use, or a remote one the host refused.
func failedForwardPort(l string) string {
	var rest string
	switch {
	case strings.HasPrefix(l, "bind ") && strings.Contains(l, "Address already in use"):
		// bind [127.0.0.1]:8080: Address already in use
		i := strings.LastIndex(l, "]:")
		if i < 0 {
			return ""
		}
		rest, _, _ = strings.Cut(l[i+2:], ":")
	case strings.Contains(l, "cannot listen to port: "):
		_, rest, _ = strings.Cut(l, "cannot listen to port: ")
	case strings.Contains(l, "remote port forwarding failed for listen port "):
		_, rest, _ = strings.Cut(l, "remote port forwarding failed for listen port ")
	default:
		return ""
	}
	rest = strings.TrimSpace(rest)
	if _, err := strconv.Atoi(rest); err != nil {
		return ""
	}
	return rest
}

// result is how ssh ended, err as it exited.
func (o *sshOutput) result(err error) forwardResult {
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(o.partial) > 0 {
		o.line(strings.TrimSpace(string(o.partial)))
		o.partial = nil
	}
	r := forwardResult{reason: o.last, clash: o.clash}
	if r.reason == "" {
		r.reason = "ssh ended"
		if err != nil {
			r.reason = err.Error()
		}
	}
	return r
}
