// Command granska reviews GitLab merge requests in a native window. See PLAN.md.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"image"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"

	"github.com/marrasen/granska/internal/app"
	"github.com/marrasen/granska/internal/app/change"
	"github.com/marrasen/granska/internal/logo"
	"github.com/marrasen/granska/internal/probe"
	"github.com/marrasen/gunim/install"
)

// version is set as a release is built, with -ldflags "-X main.version=v1.2.0". A build from a working tree runs as it
// is, with no installer and no updates.
var version = "dev"

const usage = `granska                                         lists the merge requests to review
granska <a merge request's address>             opens it
granska diff <folder> <commit> <commit>         compares two commits of a repository on this computer
granska measure <any of the above>              opens it for about 20 seconds, measures the window, and writes the
                                                result to granska-measure.txt in the folder you are in
granska measure go <a merge request's address>  measures looking things up in its Go code instead
granska probe [options] <a merge request's address>

The last measures whether granska will work on this computer and with your GitLab, and writes the result to
granska-probe.txt. It asks for a token, or reads it from GRANSKA_GITLAB_TOKEN. The report holds no token
and no code. It does hold the project's merge request numbers, commit names and your user name.

`

func main() {
	if len(os.Args) < 2 || strings.Contains(os.Args[1], "://") || strings.HasSuffix(os.Args[1], "install") { // the window, or -install and -uninstall
		hideConsole()
		install.Run(setup())
	}
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "granska:", err)
		os.Exit(1)
	}
}

// setup is how granska installs itself and keeps up to date. Its helpers, as granska goserver, and the commands for a
// console go past it.
func setup() install.App {
	a := install.App{Name: "granska", Version: version, Description: "Review GitLab merge requests, and mark them as reviewed",
		URL: "https://github.com/marrasen/granska", Categories: "Development;",
		Updates: install.GitHub{Repo: "marrasen/granska"}, UpdateKey: "5JrWdSpGsjSFXrIKDEqi++ilco7AoUfnzJ7NRP6Tq5U=",
		IconFunc: func() image.Image { return logo.Draw(256) }}
	if dir, err := os.UserConfigDir(); err == nil {
		a.Data = append(a.Data, filepath.Join(dir, "granska"))
	}
	if dir, err := os.UserCacheDir(); err == nil {
		a.Data = append(a.Data, filepath.Join(dir, "granska"))
	}
	return a
}

// open shows the window.
func open(args []string) error {
	o := app.Options{Shot: os.Getenv("GRANSKA_SHOT")}
	measure := len(args) > 0 && args[0] == "measure"
	if measure {
		args = args[1:]
	}
	goCode := measure && len(args) == 2 && args[0] == "go"
	if goCode {
		args = args[1:]
	}
	switch {
	case len(args) == 4 && args[0] == "diff":
		o.Local = args[1:]
	case len(args) == 1 && strings.Contains(args[0], "://"):
		o.Address = args[0]
	case len(args) > 0:
		fmt.Fprint(os.Stderr, usage)
		return fmt.Errorf("can't make sense of %q", args)
	}
	if measure {
		at, err := filepath.Abs("granska-measure.txt")
		if err != nil {
			return err
		}
		f, err := os.Create(at)
		if err != nil {
			return err
		}
		if !goCode {
			fmt.Println("The window closes by itself when it is done.")
		}
		fmt.Println("Measuring. The result goes to", at)
		defer func() { _ = f.Close(); fmt.Println("\nWritten to", at) }()
		o.Measure = io.MultiWriter(os.Stdout, f)
	}
	if goCode {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
		defer stop()
		return app.MeasureGo(ctx, o.Address, o.Measure, console())
	}
	hideConsole()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	return app.Run(ctx, o)
}

// console is where to show how far something has come, or nil when nobody is watching.
func console() io.Writer {
	if i, err := os.Stdout.Stat(); err == nil && i.Mode()&os.ModeCharDevice != 0 {
		return os.Stdout
	}
	return nil
}

func run() error {
	if len(os.Args) == 2 && os.Args[1] == "goserver" { // granska starts itself like this to look things up in Go code
		return change.GoServer(context.Background())
	}
	if len(os.Args) > 1 && os.Args[1] == "goauth" { // go asks how to log in to GitLab; see servers.GoAuth
		return change.GoAuth(os.Stdout)
	}
	if len(os.Args) < 2 || os.Args[1] != "probe" {
		return open(os.Args[1:])
	}
	f := flag.NewFlagSet("probe", flag.ExitOnError)
	o := probe.Options{}
	yes := f.Bool("yes", false, "download the language servers without asking")
	f.BoolVar(&o.Write, "write", false, "also try the review mark: comment and react on the merge request, then take both away. The comment sends a mail")
	f.StringVar(&o.Reference, "checkout", "", "a folder with your clone of the same project. It is only read: it saves the download, and stands in for GitLab if git can't get in")
	f.StringVar(&o.Address, "clone", "", "clone from this address and with your own git settings, instead of with the token")
	f.Usage = func() { _, _ = fmt.Fprint(f.Output(), usage); f.PrintDefaults() }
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
		fmt.Printf("\ngranska makes its own copy of the project, and deletes only that copy at the end. It keeps everything in\n%s\n", o.Cache)
		if o.Reference != "" {
			fmt.Printf("Your clone in %s is only read. Nothing in it is changed or deleted.\n", o.Reference)
		}
		fmt.Print("It also downloads the language servers it needs there: gopls, TypeScript and PHPantom, up to about 300 MB\n" +
			"with the newer Go that gopls may need.\nGo on? [Y/n] ")
		a, err := in.ReadString('\n')
		if err != nil {
			return errors.New("stopped before anything was done")
		}
		if a = strings.ToLower(strings.TrimSpace(a)); a != "" && a[0] != 'y' {
			return nil
		}
	}
	o.Live = console()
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
