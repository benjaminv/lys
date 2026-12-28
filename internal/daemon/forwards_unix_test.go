//go:build !windows

package daemon

import (
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A forward's ssh a kerod before left is ended by the next, from the pids
// noted; a noted pid of a process that is no orphan forward is left be.
func TestKillOrphanForwards(t *testing.T) {
	useFakeSSH(t, "spawn")
	exe, _ := os.Executable()
	out, err := exec.Command(exe).Output()
	if err != nil {
		t.Fatal(err)
	}
	orphan, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		t.Fatalf("%q", out)
	}
	t.Cleanup(func() { syscall.Kill(-orphan, syscall.SIGKILL) })
	// A child of this process, run as a forward's: not an orphan.
	t.Setenv("LYS_TEST_FAKE_SSH", "hang")
	kept := exec.Command(exe, strings.Fields(forwardArgs)...)
	ownGroup(kept)
	if err := kept.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { kept.Process.Kill(); kept.Wait() })
	waitFor(t, "the orphan's parent gone", 5*time.Second, func() bool {
		b, _ := exec.Command("ps", "-p", strconv.Itoa(orphan), "-o", "ppid=").Output()
		return strings.TrimSpace(string(b)) != "" && strings.TrimSpace(string(b)) != strconv.Itoa(os.Getpid())
	})
	if !isOrphanForward(orphan) {
		// A subreaper, as systemd --user, takes orphans instead of init.
		t.Skip("the orphan is not init's child here")
	}
	pids := strconv.Itoa(orphan) + "\n" + strconv.Itoa(kept.Process.Pid) + "\n"
	if err := os.WriteFile(forwardPIDFile(), []byte(pids), 0o600); err != nil {
		t.Fatal(err)
	}
	killOrphanForwards()
	waitFor(t, "the orphan ended", 5*time.Second, func() bool { return syscall.Kill(orphan, 0) != nil })
	if err := syscall.Kill(kept.Process.Pid, 0); err != nil {
		t.Errorf("a forward with its kerod was ended: %v", err)
	}
	if _, err := os.Stat(forwardPIDFile()); !os.IsNotExist(err) {
		t.Errorf("pid file stays: %v", err)
	}
}
