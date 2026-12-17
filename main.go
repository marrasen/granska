// Command granska reviews GitLab merge requests in a native window. So far it only measures whether it can: see PLAN.md.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"time"

	"github.com/marrasen/granska/internal/probe"
	"github.com/marrasen/granska/internal/probe/window"
)

const usage = `granska probe [options] <a merge request's address>

Measures whether granska will work on this computer and with your GitLab, and writes the result to
granska-probe.txt. It asks for a token, or reads it from GRANSKA_GITLAB_TOKEN. The report holds no token
and no code. It does hold the project's merge request numbers, commit names and your user name.

`

func main() {
	began := time.Now()
	if err := run(began); err != nil {
		fmt.Fprintln(os.Stderr, "granska:", err)
		os.Exit(1)
	}
}

func run(began time.Time) error {
	if len(os.Args) == 3 && os.Args[1] == "probe-window" {
		return window.Run(os.Args[2], os.Getenv("GRANSKA_SHOT"), began)
	}
	f := flag.NewFlagSet("probe", flag.ExitOnError)
	o := probe.Options{}
	yes := f.Bool("yes", false, "download the language servers without asking")
	f.BoolVar(&o.Write, "write", false, "also try the review mark: comment and react on the merge request, then take both away. The comment sends a mail")
	f.BoolVar(&o.Window, "window", true, "also open a window with a large diff and measure it")
	f.StringVar(&o.Reference, "checkout", "", "a folder with a clone of the same project, to save downloading it")
	f.StringVar(&o.Address, "clone", "", "clone from this address instead of the project's ssh address")
	f.Usage = func() { _, _ = fmt.Fprint(f.Output(), usage); f.PrintDefaults() }
	if len(os.Args) < 2 || os.Args[1] != "probe" {
		f.Usage()
		return errors.New("only probe exists so far")
	}
	_ = f.Parse(os.Args[2:])
	if f.NArg() != 1 {
		f.Usage()
		return errors.New("give one merge request's address, after the options")
	}
	o.MR = f.Arg(0)
	cache, err := os.UserCacheDir()
	if err != nil {
		return err
	}
	o.Cache = filepath.Join(cache, "granska")

	in := bufio.NewReader(os.Stdin)
	var given bool
	if o.Token, given = os.LookupEnv("GRANSKA_GITLAB_TOKEN"); !given {
		fmt.Print("GitLab token (not shown): ")
		if o.Token, err = secret(in); err != nil {
			return err
		}
	}
	if !*yes {
		fmt.Printf("It clones the project, and downloads the language servers it needs (gopls, TypeScript, PHPantom, and a newer Go to build\n"+
			"gopls if yours is too old; up to about 300 MB) to %s. The clone is deleted at the end. Go on? [Y/n] ", o.Cache)
		a, err := in.ReadString('\n')
		if err != nil {
			return err
		}
		if a = strings.ToLower(strings.TrimSpace(a)); a != "" && a[0] != 'y' {
			return nil
		}
	}
	if i, err := os.Stdout.Stat(); err == nil && i.Mode()&os.ModeCharDevice != 0 {
		o.Live = os.Stdout
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	out, err := os.Create("granska-probe.txt")
	if err != nil {
		return err
	}
	if err := errors.Join(probe.Run(ctx, o, io.MultiWriter(os.Stdout, out)), out.Close()); err != nil {
		return err
	}
	at, _ := filepath.Abs("granska-probe.txt")
	fmt.Println("\nWritten to", at)
	return nil
}
