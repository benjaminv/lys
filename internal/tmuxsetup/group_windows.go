package tmuxsetup

import "os/exec"

// ownGroup does nothing on Windows, where the script does not run.
func ownGroup(*exec.Cmd) {}
