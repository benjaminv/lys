//go:build !windows

package tmuxsetup

import (
	"context"
	"os"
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
