package main

import (
	"bufio"
	"fmt"
	"os"
	"strings"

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
