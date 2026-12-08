//go:build windows

package agent

import (
	"os"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

// A Windows job object with "kill on close": Syncthing is put into it after its start, and
// processes it starts itself land in it too. MeshDisk holds the only handle – however MeshDisk
// ends (quit, crash, killed in the task manager), Windows closes the handle and ends Syncthing.
var (
	jobOnce sync.Once
	job     windows.Handle
)

func killOnExitJob() windows.Handle {
	jobOnce.Do(func() {
		h, err := windows.CreateJobObject(nil, nil)
		if err != nil {
			Log("Job object: " + err.Error())
			return
		}
		info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{
			BasicLimitInformation: windows.JOBOBJECT_BASIC_LIMIT_INFORMATION{
				LimitFlags: windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE,
			},
		}
		if _, err := windows.SetInformationJobObject(h, windows.JobObjectExtendedLimitInformation,
			uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
			Log("Job object: " + err.Error())
			_ = windows.CloseHandle(h)
			return
		}
		job = h // never closed: it closes when MeshDisk ends
	})
	return job
}

// bindToMeshDisk: end p (and its children) whenever MeshDisk ends.
func bindToMeshDisk(p *os.Process) {
	j := killOnExitJob()
	if j == 0 {
		return
	}
	h, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(p.Pid))
	if err != nil {
		Log("Job object: " + err.Error())
		return
	}
	defer windows.CloseHandle(h)
	if err := windows.AssignProcessToJobObject(j, h); err != nil {
		Log("Job object: " + err.Error())
	}
}
