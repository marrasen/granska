package main

import (
	"bufio"
	"fmt"
	"os"
	"strings"
	"unsafe"

	"golang.org/x/sys/windows"
)

// secret reads a line without showing it.
func secret(in *bufio.Reader) (string, error) {
	h := windows.Handle(os.Stdin.Fd())
	var mode uint32
	if windows.GetConsoleMode(h, &mode) == nil && windows.SetConsoleMode(h, mode&^windows.ENABLE_ECHO_INPUT) == nil {
		defer func() { _ = windows.SetConsoleMode(h, mode); fmt.Println() }()
	}
	s, err := in.ReadString('\n')
	return strings.TrimSpace(s), err
}

// hideConsole closes the console Windows opened for granska alone, as when it is started with a double click. One it was
// started from stays.
func hideConsole() {
	kernel32 := windows.NewLazySystemDLL("kernel32.dll")
	var ids [2]uint32
	n, _, _ := kernel32.NewProc("GetConsoleProcessList").Call(uintptr(unsafe.Pointer(&ids[0])), uintptr(len(ids)))
	if n == 1 {
		_, _, _ = kernel32.NewProc("FreeConsole").Call()
	}
}
