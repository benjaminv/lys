package daemon

import (
	"os"
	"os/exec"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

func ownGroup(*exec.Cmd) {}

// forwardJob holds every forward's ssh, killed as the job closes: as kerod
// ends, however it ends, the system closes its handle, so no ssh of a
// kerod that crashed is left holding its port.
var forwardJob = sync.OnceValue(func() windows.Handle {
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return 0
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{
		BasicLimitInformation: windows.JOBOBJECT_BASIC_LIMIT_INFORMATION{LimitFlags: windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE},
	}
	if _, err := windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		windows.CloseHandle(job)
		return 0
	}
	return job
})

// holdForward puts a forward's ssh in forwardJob.
func holdForward(p *os.Process) {
	job := forwardJob()
	if job == 0 {
		return
	}
	h, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(p.Pid))
	if err != nil {
		return
	}
	defer windows.CloseHandle(h)
	windows.AssignProcessToJobObject(job, h)
}

// isOrphanForward: a forward's ssh ends with its kerod, by forwardJob, so
// a noted pid is never one to end; it may be another program's by now.
func isOrphanForward(int) bool { return false }

func killForward(pid int) {
	if p, err := os.FindProcess(pid); err == nil {
		p.Kill()
	}
}
