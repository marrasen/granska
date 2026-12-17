//go:build !windows

package main

import (
	"bufio"
	"strings"
)

// secret reads a line. Only Windows hides it so far; elsewhere, set GRANSKA_GITLAB_TOKEN instead.
func secret(in *bufio.Reader) (string, error) {
	s, err := in.ReadString('\n')
	return strings.TrimSpace(s), err
}

func hideConsole() {}
