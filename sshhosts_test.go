package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"kero/internal/remote"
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

// Hosts an earlier version imported are checked once: one unused becomes
// on demand; one with an option set, or a fold the user made, is left.
func TestSSHHostsChecked(t *testing.T) {
	a := sshTestApp(t)
	a.prefs.SSHHosts = true
	oracle := withHost(t, a, "oracle")
	pi := withHost(t, a, "pi")
	for i, n := range []string{"oracle", "pi"} {
		h, _ := settings.ParseHost(n + "=" + n)
		a.set.Hosts[i], a.hosts[i+1].cfg, a.hosts[i+1].addr = h, h, mustAddr(n)
	}
	a.applied = a.set.Clone()
	a.prefs.Collapsed = map[string]bool{"host:pi": true}
	a.addSSHHosts()
	if !a.sshCheck["oracle"] || a.sshCheck["pi"] || a.prefs.SSHHostsOnDemand {
		t.Fatalf("checking %v, done %v", a.sshCheck, a.prefs.SSHHostsOnDemand)
	}
	a.checkedSSHHost(oracle, false)
	if !a.applied.Host("oracle").OnDemand || oracle.conn != connIdle || !a.prefs.SSHHostsOnDemand {
		t.Errorf("oracle %+v, conn %v, done %v", a.applied.Host("oracle"), oracle.conn, a.prefs.SSHHostsOnDemand)
	}
	if a.applied.Host("pi").OnDemand || pi.cfg.OnDemand {
		t.Error("pi, folded by the user, is on demand")
	}
}

func mustAddr(s string) remote.Addr {
	a, _ := remote.ParseAddr(s)
	return a
}
