// Package build tells what build of Kero runs: its version, and whether
// it is the server build (cmd/lys-server), which runs kerod and the CLI
// alone, with no app, and updates itself.
package build

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/egoist/mygo"
)

// Server is set by the server build.
var Server bool

// Version is the version of Kero that runs: the app's, or the one the
// server build was made of.
func Version() string { return mygo.App.Version() }

// Daemon is what kerod's code is made of, which the app sets (kerodBuild)
// and kerod tells clients (proto.Welcome.Build): an update that leaves it
// as it was needs no restart of kerod. The server build leaves it empty.
var Daemon string

// Started records the executable this process runs, as it starts: kerod
// calls it before an install or a rebuild replaces the file.
func Started() { exeAtStart() }

// Replaced reports whether the executable this process started from was
// replaced on disk since, as by an install or a build from source of the
// same version: the process runs the code of before until it restarts.
func Replaced() bool {
	return changed(exeAtStart())
}

// changed reports whether the file at path is another than stamp tells.
func changed(path, stamp string) bool {
	if path == "" || stamp == "" {
		return false
	}
	now := exeStamp(path)
	// Gone is no new build to run.
	return now != "" && now != stamp
}

var exeAtStart = sync.OnceValues(func() (string, string) {
	exe, err := os.Executable()
	if err != nil {
		return "", ""
	}
	if p, err := filepath.EvalSymlinks(exe); err == nil {
		exe = p
	}
	return exe, exeStamp(exe)
})

// exeStamp tells one file at a path from another: its size and time.
func exeStamp(path string) string {
	st, err := os.Stat(path)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("%d-%d", st.Size(), st.ModTime().UnixNano())
}
