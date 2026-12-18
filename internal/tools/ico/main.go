// Command ico writes granska's icon as a Windows .ico file to the path it is given. make icon uses it.
package main

import (
	"fmt"
	"os"

	"github.com/marrasen/granska/internal/logo"
)

func main() {
	b, err := logo.ICO()
	if err == nil && len(os.Args) == 2 {
		err = os.WriteFile(os.Args[1], b, 0o644)
	}
	if err != nil || len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: ico <file.ico>", err)
		os.Exit(1)
	}
}
