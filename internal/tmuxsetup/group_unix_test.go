//go:build !windows

package tmuxsetup

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A script whose child hangs, holding the output, ends with its child
// when the context does.
func TestRunScriptEndsWithItsChildren(t *testing.T) {
	if _, err := os.Stat("/bin/bash"); err != nil {
		t.Skip("no bash")
	}
	dir := t.TempDir()
	script := filepath.Join(dir, "s")
	pidFile := filepath.Join(dir, "pid")
	os.WriteFile(script, []byte("sleep 60 &\necho $! > "+pidFile+"\nwait\n"), 0o700)
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	runScript(ctx, script, nil, os.Environ())
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("took %v", d)
	}
	b, _ := os.ReadFile(pidFile)
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if syscall.Kill(pid, 0) == nil {
		syscall.Kill(pid, syscall.SIGKILL)
		t.Error("the child outlived the script")
	}
}

// The setup writes through a symbolic link, as a ~/.tmux.conf linked from
// a dotfiles repo, and keeps the link.
func TestSetupWritesThroughLinks(t *testing.T) {
	if _, err := os.Stat("/bin/bash"); err != nil {
		t.Skip("no bash")
	}
	dir := t.TempDir()
	if err := extract(dir); err != nil {
		t.Fatal(err)
	}
	script, err := os.ReadFile(filepath.Join(dir, "tmux", "kero-tmux-setup"))
	if err != nil {
		t.Fatal(err)
	}
	// The script's functions, without its run.
	body := string(script)
	body = body[:strings.LastIndex(body, "case \"$mode\" in")]
	home := filepath.Join(dir, "home")
	dots := filepath.Join(dir, "dots")
	os.MkdirAll(filepath.Join(home, ".claude"), 0o700)
	os.MkdirAll(filepath.Join(dots, "sub"), 0o700)
	os.WriteFile(filepath.Join(dots, "sub", "tmux.conf"), []byte("set -g mouse on\n"), 0o600)
	os.WriteFile(filepath.Join(dots, "settings.json"), []byte("{}\n"), 0o600)
	// Relative, and through a second link.
	os.Symlink(filepath.Join("..", "dots", "conf"), filepath.Join(home, ".tmux.conf"))
	os.Symlink(filepath.Join("sub", "tmux.conf"), filepath.Join(dots, "conf"))
	os.Symlink(filepath.Join(dots, "settings.json"), filepath.Join(home, ".claude", "settings.json"))
	test := "migrate_tmux_conf\n"
	jq := false
	if _, err := exec.LookPath("jq"); err == nil {
		jq = true
		test += "add_hook\n"
	}
	sh := filepath.Join(dir, "tmux", "test-setup")
	os.WriteFile(sh, []byte(body+test), 0o700)
	cmd := exec.Command("/bin/bash", sh, "status")
	cmd.Env = append(os.Environ(), "HOME="+home)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if fi, err := os.Lstat(filepath.Join(home, ".tmux.conf")); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Errorf("~/.tmux.conf is no link now: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(dots, "sub", "tmux.conf")); !strings.Contains(string(b), "source-file ~/.config/kero/tmux.conf") {
		t.Errorf("the linked file: %q (%s)", b, out)
	}
	if jq {
		if fi, err := os.Lstat(filepath.Join(home, ".claude", "settings.json")); err != nil || fi.Mode()&os.ModeSymlink == 0 {
			t.Errorf("settings.json is no link now: %v", err)
		}
		if b, _ := os.ReadFile(filepath.Join(dots, "settings.json")); !strings.Contains(string(b), "hooks") {
			t.Errorf("the linked settings: %q (%s)", b, out)
		}
	}
}

// The pane records go under the user's session, not a view's name.
func TestUserSession(t *testing.T) {
	for _, script := range []string{"claude-pane-record", "claude-pane-rekey", "claude-pane-resume"} {
		b, err := files.ReadFile("files/bin/" + script)
		if err != nil {
			t.Fatal(err)
		}
		s := string(b)
		i := strings.Index(s, "user_session() {")
		j := strings.Index(s[i:], "\n}\n")
		fn := s[i : i+j+3]
		for in, want := range map[string]string{
			"cto": "cto", "cto-lys": "cto", "cto-lys-2": "cto", "cto-lys-12": "cto", "cto-lys-02": "cto-lys-02",
			"cto-lys-ab12": "cto", "cto-kero-0f3a": "cto", "my-lys-app": "my-lys-app", "-lys": "-lys",
		} {
			out, err := exec.Command("/bin/sh", "-c", fn+`user_session "$1"`, "sh", in).Output()
			if err != nil || string(out) != want {
				t.Errorf("%s: user_session %s = %q, %v; want %s", script, in, out, err, want)
			}
		}
	}
}

// A script an older Lys installed, which carries its install time, is
// replaced; one of the user's own, newer, stays; the new copy carries
// Snapshot's time.
func TestSetupReplacesOlderLysScripts(t *testing.T) {
	if _, err := os.Stat("/bin/bash"); err != nil {
		t.Skip("no bash")
	}
	dir := t.TempDir()
	if err := extract(dir); err != nil {
		t.Fatal(err)
	}
	script, err := os.ReadFile(filepath.Join(dir, "tmux", "kero-tmux-setup"))
	if err != nil {
		t.Fatal(err)
	}
	body := string(script)
	body = body[:strings.LastIndex(body, "case \"$mode\" in")]
	home := filepath.Join(dir, "home")
	bin := filepath.Join(home, ".local", "bin")
	os.MkdirAll(bin, 0o700)
	// claude-pane-record as Lys 2.0.4 shipped it, installed after Snapshot.
	old, err := exec.Command("git", "show", "fe7ef2f:internal/tmuxsetup/files/bin/claude-pane-record").Output()
	if err != nil {
		t.Skip("no git history here")
	}
	later := Snapshot.Add(24 * time.Hour)
	os.WriteFile(filepath.Join(bin, "claude-pane-record"), old, 0o755)
	os.WriteFile(filepath.Join(bin, "claude-pane-rekey"), []byte("#!/bin/sh\n# mine\n"), 0o755)
	for _, f := range []string{"claude-pane-record", "claude-pane-rekey"} {
		os.Chtimes(filepath.Join(bin, f), later, later)
	}
	sh := filepath.Join(dir, "tmux", "test-setup")
	os.WriteFile(sh, []byte(body+"install_scripts\n"), 0o700)
	cmd := exec.Command("/bin/bash", sh, "status")
	cmd.Env = append(os.Environ(), "HOME="+home)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	want, _ := files.ReadFile("files/bin/claude-pane-record")
	if got, _ := os.ReadFile(filepath.Join(bin, "claude-pane-record")); string(got) != string(want) {
		t.Errorf("the old copy stays: %s", out)
	}
	if st, err := os.Stat(filepath.Join(bin, "claude-pane-record")); err != nil || !st.ModTime().Equal(Snapshot) {
		t.Errorf("installed at %v, want %v", st.ModTime(), Snapshot)
	}
	if got, _ := os.ReadFile(filepath.Join(bin, "claude-pane-rekey")); !strings.Contains(string(got), "# mine") {
		t.Errorf("the user's own newer copy was replaced: %s", out)
	}
}
