//go:build !windows

package proc

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

func prepare(c *exec.Cmd, _ Kind) {
	c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	c.Cancel = func() error { return syscall.Kill(-c.Process.Pid, syscall.SIGKILL) }
}

type group struct{ pid int }

func newGroup(p *os.Process) group { return group{p.Pid} }
func (g group) kill()              { _ = syscall.Kill(-g.pid, syscall.SIGKILL) }
func (g group) close()             {}

// treeMemory reads Linux's /proc, and finds nothing on a Mac.
func treeMemory(root int) int64 {
	all := map[int]process{}
	stats, _ := filepath.Glob("/proc/[0-9]*/stat")
	for _, s := range stats {
		b, err := os.ReadFile(s)
		if err != nil {
			continue
		}
		pid, _ := strconv.Atoi(filepath.Base(filepath.Dir(s)))
		// The name is in parentheses and may hold spaces.
		f := strings.Fields(string(b[strings.LastIndexByte(string(b), ')')+1:]))
		if len(f) < 22 {
			continue
		}
		parent, _ := strconv.Atoi(f[1])
		pages, _ := strconv.ParseInt(f[21], 10, 64)
		all[pid] = process{parent, pages * int64(os.Getpagesize())}
	}
	return sumTree(all, root)
}

// OwnPrivate is only known on Windows.
func OwnPrivate() int64 { return 0 }

// SystemMemory is the computer's memory and how much of it is free, in bytes.
func SystemMemory() (total, free int64) {
	b, _ := os.ReadFile("/proc/meminfo")
	for line := range strings.Lines(string(b)) {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		n, _ := strconv.ParseInt(f[1], 10, 64)
		switch f[0] {
		case "MemTotal:":
			total = n << 10
		case "MemAvailable:":
			free = n << 10
		}
	}
	return total, free
}

// CPUTime is how long granska has kept processors busy since it started.
func CPUTime() time.Duration {
	var u syscall.Rusage
	_ = syscall.Getrusage(syscall.RUSAGE_SELF, &u)
	return time.Duration(u.Utime.Nano() + u.Stime.Nano())
}
