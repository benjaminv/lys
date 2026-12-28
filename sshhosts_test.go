package main

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"kero/internal/settings"
)

func TestSSHHosts(t *testing.T) {
	cfg := `Host oracle
  HostName 10.0.0.1
  User ubuntu
Host github.com
  HostName github.com
Host gh-work
  HostName github.com
  User git
Host pi mini
  User me
Host *.internal !x
Host=air
Match host foo
  User git
`
	if got, want := sshHosts(cfg), []string{"oracle", "pi", "mini", "air"}; !slices.Equal(got, want) {
		t.Errorf("sshHosts = %q, want %q", got, want)
	}
}

// Include lines bring in other files, in their places.
func TestSSHConfigInclude(t *testing.T) {
	home := t.TempDir()
	os.MkdirAll(filepath.Join(home, ".ssh", "conf.d"), 0o700)
	os.WriteFile(filepath.Join(home, ".ssh", "config"), []byte("Include conf.d/*\nHost air\n"), 0o600)
	os.WriteFile(filepath.Join(home, ".ssh", "conf.d", "work"), []byte("Host oracle\n  User ubuntu\nInclude ~/.ssh/config\n"), 0o600)
	got := sshHosts(sshConfig(home, filepath.Join(home, ".ssh", "config"), 0))
	if want := []string{"oracle", "air"}; !slices.Equal(got, want) {
		t.Errorf("hosts %q, want %q", got, want)
	}
}

// sshTestApp is an app whose home has an ssh config of oracle and pi.
func sshTestApp(t *testing.T) *App {
	a := testApp(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	os.MkdirAll(filepath.Join(home, ".ssh"), 0o700)
	os.WriteFile(filepath.Join(home, ".ssh", "config"), []byte("Host oracle\nHost pi\n"), 0o600)
	return a
}

// The hosts of ~/.ssh/config are added once, on demand, which connects
// none of them.
func TestAddSSHHostsOnce(t *testing.T) {
	a := sshTestApp(t)
	a.addSSHHosts()
	if len(a.set.Hosts) != 2 || !a.set.Hosts[0].OnDemand || !a.prefs.SSHHosts {
		t.Fatalf("hosts %+v, done %v", a.set.Hosts, a.prefs.SSHHosts)
	}
	a.syncHosts()
	for _, h := range a.hosts[1:] {
		if h.conn != connIdle || h.dialing {
			t.Errorf("%s connects: %v", h.name, h.conn)
		}
	}
	// Removed, one does not come back.
	a.set.Hosts = a.set.Hosts[1:]
	a.addSSHHosts()
	if len(a.set.Hosts) != 1 {
		t.Errorf("hosts %+v after a second run", a.set.Hosts)
	}
}

// A save that failed leaves the import for the next launch.
func TestAddSSHHostsSaveFails(t *testing.T) {
	a := sshTestApp(t)
	t.Setenv("LYS_CONFIG", filepath.Join(os.DevNull, "config"))
	a.addSSHHosts()
	if a.prefs.SSHHosts {
		t.Error("marked done though the save failed")
	}
}

// A host of an older config, of no option, as an earlier version
// imported, connects at launch as before; a second import adds and
// demotes nothing.
func TestOlderHostsConnect(t *testing.T) {
	a := sshTestApp(t)
	a.prefs.SSHHosts = true
	old, _ := settings.ParseHost("oracle=http://127.0.0.1:1")
	a.set.Hosts = []settings.Host{old}
	a.applied = a.set.Clone()
	a.addSSHHosts()
	a.addSSHHosts()
	if len(a.set.Hosts) != 1 || a.set.Hosts[0].OnDemand {
		t.Fatalf("hosts %+v", a.set.Hosts)
	}
	a.syncHosts()
	h := a.hostNamed("oracle")
	if h == nil || h.conn != connConnecting || !h.dialing {
		t.Fatalf("oracle: %+v", h)
	}
	// Failed, it is tried again, as before.
	h.dialing = false
	a.connected(h, h.gen, nil, nil, errors.New("refused"))
	if h.conn != connFailed || a.hostNeedsRow(h) != true || h.cfg.OnDemand {
		t.Errorf("after a failure: conn %v, on demand %v", h.conn, h.cfg.OnDemand)
	}
}
