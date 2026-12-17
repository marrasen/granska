package proc

import (
	"os"
	"os/exec"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	kernel32          = windows.NewLazySystemDLL("kernel32.dll")
	getMemoryInfo     = kernel32.NewProc("K32GetProcessMemoryInfo")
	globalMemoryStats = kernel32.NewProc("GlobalMemoryStatusEx")
)

// prepare keeps a console from flashing up. It leaves granska's own window alone, which it would hide.
func prepare(c *exec.Cmd, k Kind) {
	if k == Self {
		return
	}
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
}

// group is a job object. Windows ends everything in it when the last handle closes, also if granska crashes.
type group struct {
	job     windows.Handle
	process *os.Process
}

func newGroup(p *os.Process) group {
	g := group{process: p}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return g
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE
	_, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation,
		uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info)))
	if err == nil {
		var h windows.Handle
		h, err = windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(p.Pid))
		if err == nil {
			err = windows.AssignProcessToJobObject(job, h)
			_ = windows.CloseHandle(h)
		}
	}
	if err != nil {
		_ = windows.CloseHandle(job)
		return g
	}
	g.job = job
	return g
}

func (g group) kill() {
	if g.job != 0 {
		_ = windows.TerminateJobObject(g.job, 1)
	}
	_ = g.process.Kill()
}

func (g group) close() {
	if g.job != 0 {
		_ = windows.CloseHandle(g.job)
	}
}

type memoryCounters struct {
	size, pageFaults                         uint32
	peakWorkingSet, workingSet               uintptr
	peakPaged, paged, peakNonPaged, nonPaged uintptr
	pagefile, peakPagefile                   uintptr
}

// treeMemory sums the working sets, the number Task Manager calls memory.
func treeMemory(root int) int64 {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return 0
	}
	defer func() { _ = windows.CloseHandle(snap) }()
	all := map[int]process{}
	e := windows.ProcessEntry32{}
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		all[int(e.ProcessID)] = process{parent: int(e.ParentProcessID)}
	}
	// Ask only those in the tree for their memory: most others refuse.
	for pid, p := range all {
		if pid != root && !below(all, pid, root) {
			continue
		}
		h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
		if err != nil {
			continue
		}
		c := memoryCounters{}
		c.size = uint32(unsafe.Sizeof(c))
		if ok, _, _ := getMemoryInfo.Call(uintptr(h), uintptr(unsafe.Pointer(&c)), uintptr(c.size)); ok != 0 {
			p.memory = int64(c.workingSet)
			all[pid] = p
		}
		_ = windows.CloseHandle(h)
	}
	return sumTree(all, root)
}

// OwnPrivate is the part of granska's memory that no other program shares, which Task Manager shows. It is 0 on a Windows
// too old to tell.
func OwnPrivate() int64 {
	c := struct {
		memoryCounters
		private, privateWorkingSet uintptr
		sharedCommit               uint64
	}{}
	c.size = uint32(unsafe.Sizeof(c))
	if ok, _, _ := getMemoryInfo.Call(uintptr(windows.CurrentProcess()), uintptr(unsafe.Pointer(&c)), uintptr(c.size)); ok == 0 {
		return 0
	}
	return int64(c.privateWorkingSet)
}

// below reports whether pid descends from root. Windows reuses numbers, so a chain of parents can be a ring.
func below(all map[int]process, pid, root int) bool {
	for range 32 {
		p, ok := all[pid]
		if !ok {
			return false
		}
		if p.parent == root {
			return true
		}
		pid = p.parent
	}
	return false
}

type memoryStatus struct {
	size, load                                                              uint32
	total, free, totalPage, freePage, totalVirtual, freeVirtual, freeExtend uint64
}

// SystemMemory is the computer's memory and how much of it is free, in bytes.
func SystemMemory() (total, free int64) {
	s := memoryStatus{}
	s.size = uint32(unsafe.Sizeof(s))
	if ok, _, _ := globalMemoryStats.Call(uintptr(unsafe.Pointer(&s))); ok == 0 {
		return 0, 0
	}
	return int64(s.total), int64(s.free)
}

// CPUTime is how long granska has kept processors busy since it started.
func CPUTime() time.Duration {
	var created, exited, kernel, user windows.Filetime
	if windows.GetProcessTimes(windows.CurrentProcess(), &created, &exited, &kernel, &user) != nil {
		return 0
	}
	ticks := func(f windows.Filetime) int64 { return int64(f.HighDateTime)<<32 | int64(f.LowDateTime) }
	return time.Duration((ticks(kernel) + ticks(user)) * 100)
}
