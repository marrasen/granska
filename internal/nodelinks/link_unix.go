//go:build !windows

package nodelinks

import "os"

func link(at, to string) error { return os.Symlink(to, at) }
