package main

import (
	"os"
	"path/filepath"
	"testing"

	"kero/internal/proto"
	"kero/internal/settings"
	"kero/locales"

	"github.com/egoist/mygo/ui"
)

func TestV1Forwards(t *testing.T) {
	fs := v1Forwards(`[[tunnel]]
name = "Engine dash"
host = "oracle"
direction = "local"
local-port = 7420
remote-host = "10.0.0.5"
remote-port = 7420
enabled = true

[[tunnel]]
name = "A1 back"
host = "oracle"
direction = "remote"
local-host = "127.0.0.1"
local-port = 22
remote-port = 2222
enabled = false

[[tunnel]]
name = "Off # not a comment" # a comment
host = 'pi'
local-port = 8080 # the dev server
remote-port = 8080
enabled = false # for now
`)
	if len(fs) != 3 {
		t.Fatalf("%+v", fs)
	}
	if got := fs[0].Line(); got != "Engine dash=oracle local 7420 10.0.0.5:7420" {
		t.Errorf("local: %q", got)
	}
	if got := fs[1].Line(); got != "A1 back=oracle remote 2222 127.0.0.1:22 off" {
		t.Errorf("remote: %q", got)
	}
	if got := fs[2].Line(); got != "Off # not a comment=pi local 8080 localhost:8080 off" {
		t.Errorf("inline comments: %q", got)
	}
}

// Lys 1.x's forwards are brought in once: a configuration that could not
// be saved has them tried again, and only a save, or no file, ends that.
func TestAddV1Forwards(t *testing.T) {
	a := testApp(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	a.addV1Forwards()
	if !a.prefs.Forwards {
		t.Fatal("no tunnels.toml left the import to do")
	}
	a.prefs.Forwards = false
	dir := filepath.Join(home, ".config", "kero")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "tunnels.toml"), []byte("[[tunnel]]\nname = \"x\"\nhost = \"pi\"\nlocal-port = 1\nremote-port = 1\n"), 0o600)
	blocker := filepath.Join(home, "file")
	os.WriteFile(blocker, nil, 0o600)
	t.Setenv("LYS_CONFIG", filepath.Join(blocker, "config"))
	a.addV1Forwards()
	if a.prefs.Forwards || len(a.set.Forwards) != 0 {
		t.Fatalf("a failed save marked done: %v %+v", a.prefs.Forwards, a.set.Forwards)
	}
	t.Setenv("LYS_CONFIG", filepath.Join(home, "config"))
	a.addV1Forwards()
	if !a.prefs.Forwards || len(a.set.Forwards) != 1 {
		t.Fatalf("not imported: %v %+v", a.prefs.Forwards, a.set.Forwards)
	}
}

// Settings › Port Forwarding lists each forward with how its kerod says
// it stands.
func TestForwardsPage(t *testing.T) {
	a := testApp(t)
	for _, l := range []string{"Engine dash=oracle local 7420 10.0.0.5:7420", "Next=oracle local 3074 localhost:3074", "Back=pi remote 2222 127.0.0.1:22 off", "Bad=zz local 17998 localhost:22", "Clash=pi local 17999 localhost:22"} {
		f, err := settings.ParseForward(l)
		if err != nil {
			t.Fatal(err)
		}
		a.set.Forwards = append(a.set.Forwards, f)
	}
	a.local().forwards = []proto.ForwardState{
		{Line: "Engine dash=oracle local 7420 10.0.0.5:7420", State: "open"},
		{Line: "Next=oracle local 3074 localhost:3074", State: "busy"},
		{Line: "Bad=zz local 17998 localhost:22", State: "failed", Detail: "ssh: Could not resolve hostname zz"},
		{Line: "Clash=pi local 17999 localhost:22", State: "clash", Detail: "9999"},
	}
	a.ss.page = "forwards"
	tt := ui.NewTester(a.settingsView, 820, 760)
	tt.Frame()
	shot(t, tt, "settings-forwards")
	for _, want := range []string{"Engine dash", "Open", locales.ForwardBusy("3074"), "Failed: ssh: Could not resolve hostname zz", locales.ForwardClash("9999"), "Off"} {
		if !tt.HasText(want) {
			t.Errorf("no %q: %q", want, tt.Texts())
		}
	}
}
