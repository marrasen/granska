// Package servers fetches the language servers: fixed versions, checked against a checksum kept here.
package servers

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"go/version"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/marrasen/granska/internal/proc"
)

// Versions of the servers. A new one is a choice: measure it, and try the planted repositories on it.
const (
	Gopls      = "v0.25.0"
	TypeScript = "7.0.2"
	PHPantom   = "1.1.0"
)

type archive struct{ url, sum string }

var (
	typescript = map[string]archive{
		"windows/amd64": {"https://registry.npmjs.org/@typescript/typescript-win32-x64/-/typescript-win32-x64-7.0.2.tgz",
			"sha512-0BQ3HkAHHlKLSp1qRvf3SUhGpGsDuhB/jgFw75guyqbxJqEaS0Cw/VFO8i2nHglJUzQCRtMMR/IBAKE3ETMC4g=="},
		"linux/amd64": {"https://registry.npmjs.org/@typescript/typescript-linux-x64/-/typescript-linux-x64-7.0.2.tgz",
			"sha512-EYdf2cNg7rgCWJnxCdJ+F3V39O8ihb37eHAu1LK8oAFizgTQbPOK7zHHXbPt8rX24COqODXeI3sIf0fCXG7H/A=="},
	}
	phpantom = map[string]archive{
		"windows/amd64": {"https://github.com/PHPantom-dev/phpantom_lsp/releases/download/1.1.0/phpantom_lsp-x86_64-pc-windows-msvc.zip",
			"sha256:9b5b93400171881517a36dc34ac330db733399a6faaec7e88eec18d3189d11bd"},
		"linux/amd64": {"https://github.com/PHPantom-dev/phpantom_lsp/releases/download/1.1.0/phpantom_lsp-x86_64-unknown-linux-gnu.tar.gz",
			"sha256:f374e72ebd51d5e991bb0e7e395ec3a49b3dc75f101e69e4743f908515e9d7e7"},
	}
)

func exe(name string) string {
	if proc.Windows {
		return name + ".exe"
	}
	return name
}

// Dir holds the servers, one folder for each version.
type Dir string

// Download is a server that is a file to download: what to call it, and how to start it once it is here.
type Download struct {
	Name, Size string
	Spec       proc.Spec

	from    map[string]archive
	to, bin string
}

// TypeScript is TypeScript's own server, for JavaScript too.
func (d Dir) TypeScript() Download {
	to := filepath.Join(string(d), "typescript-"+TypeScript)
	s := Download{Name: "the TypeScript language server", Size: "about 10 MB", from: typescript, to: to, bin: filepath.Join(to, "package", "lib", exe("tsc"))}
	s.Spec = proc.Spec{Kind: proc.Server, Path: s.bin, Args: []string{"--lsp", "--stdio"}}
	return s
}

// PHPantom is the PHP server.
func (d Dir) PHPantom() Download {
	to := filepath.Join(string(d), "phpantom-"+PHPantom)
	s := Download{Name: "PHPantom", Size: "20 MB", from: phpantom, to: to, bin: filepath.Join(to, exe("phpantom_lsp"))}
	s.Spec = proc.Spec{Kind: proc.Server, Path: s.bin}
	return s
}

// Here reports whether the server has been downloaded.
func (s Download) Here() bool {
	_, err := os.Stat(s.bin)
	return err == nil
}

// Get downloads the server, if it isn't here, and checks it. say hears how far it is, and may be nil.
func (s Download) Get(ctx context.Context, say func(string)) error {
	return fetch(ctx, s.from, s.to, s.bin, say)
}

// Gopls is the path of gopls, built if it isn't here. Go's own checksum database vouches for its source. It may need a
// newer Go than the user has, which Go then fetches for this build alone. Nothing of a merge request is near.
func (d Dir) Gopls(ctx context.Context) (string, error) {
	to := filepath.Join(string(d), "gopls-"+Gopls)
	bin := filepath.Join(to, exe("gopls"))
	if _, err := os.Stat(bin); err == nil {
		return bin, nil
	}
	if err := os.MkdirAll(to, 0o755); err != nil {
		return "", err
	}
	_, err := proc.Run(ctx, proc.Spec{Kind: proc.GoDownload, Dir: to, Path: "go",
		Args: []string{"install", "golang.org/x/tools/gopls@" + Gopls}, Env: []string{"GOBIN=" + to, "GOTOOLCHAIN=auto"}})
	return bin, err
}

// GoVersion is the oldest Go that merge requests are read with. gopls needs it too.
const GoVersion = "1.27.5"

// Go is the folder of a Go new enough for a project whose go.mod says need, such as 1.27: the user's own, or one that Go
// fetches and checks. Lookups then run it by its path, since they may not fetch one themselves.
func (d Dir) Go(ctx context.Context, need string) (string, error) {
	need = enough(need)
	// Go picks by the go.mod of the folder it runs in, so it gets one of our own, not the merge request's.
	at := filepath.Join(string(d), "go-"+need)
	if err := os.MkdirAll(at, 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(at, "go.mod"), []byte("module granska\n\ngo "+need+"\n"), 0o644); err != nil {
		return "", err
	}
	out, err := proc.Run(ctx, proc.Spec{Kind: proc.GoDownload, Dir: at, Path: "go", Args: []string{"env", "GOROOT"}, Env: []string{"GOTOOLCHAIN=auto"}})
	return strings.TrimSpace(string(out)), err
}

// released is how Go's versions look. The one asked for comes from the code under review and goes into a file's name, so
// nothing else will do: Go itself takes 1.99.0-/../.. for a version.
var released = regexp.MustCompile(`^1\.\d{1,3}(?:\.\d{1,3}|(?:rc|beta)\d{1,2})?$`)

// enough is the version asked for, or the oldest that will do.
func enough(need string) string {
	if !released.MatchString(need) {
		return GoVersion
	}
	if strings.Count(need, ".") == 1 && !strings.ContainsAny(need, "rb") {
		need += ".0" // 1.27 alone was never released
	}
	if version.Compare("go"+need, "go"+GoVersion) < 0 {
		return GoVersion
	}
	return need
}

func fetch(ctx context.Context, from map[string]archive, to, bin string, say func(string)) error {
	if _, err := os.Stat(bin); err == nil {
		return nil
	}
	a, ok := from[runtime.GOOS+"/"+runtime.GOARCH]
	if !ok {
		return fmt.Errorf("no language server for %s/%s", runtime.GOOS, runtime.GOARCH)
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	r, err := http.NewRequestWithContext(ctx, http.MethodGet, a.url, nil)
	if err != nil {
		return err
	}
	res, err := http.DefaultClient.Do(r)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s", a.url, res.Status)
	}
	b, err := io.ReadAll(&counted{io.LimitReader(res.Body, 200<<20), res.ContentLength, 0, say})
	if err != nil {
		return err
	}
	if err := check(b, a.sum); err != nil {
		return fmt.Errorf("%s: %w", a.url, err)
	}
	// Unpacked beside its place and then moved there, so half a server is never found.
	part := to + ".part"
	if err := os.RemoveAll(part); err != nil {
		return err
	}
	if err := unpack(b, part); err != nil {
		return err
	}
	if err := os.RemoveAll(to); err != nil {
		return err
	}
	return os.Rename(part, to)
}

// counted tells how much of a download has come.
type counted struct {
	io.Reader
	of, got int64
	say     func(string)
}

func (c *counted) Read(b []byte) (int, error) {
	n, err := c.Reader.Read(b)
	was := c.got >> 20
	c.got += int64(n)
	if now := c.got >> 20; c.say != nil && now > was {
		c.say(fmt.Sprintf("%d of %d MB", now, (c.of+1<<20-1)>>20))
	}
	return n, err
}

func check(b []byte, sum string) error {
	got := ""
	if strings.HasPrefix(sum, "sha512-") {
		h := sha512.Sum512(b)
		got = "sha512-" + base64.StdEncoding.EncodeToString(h[:])
	} else {
		h := sha256.Sum256(b)
		got = "sha256:" + hex.EncodeToString(h[:])
	}
	if got != sum {
		return errors.New("the download doesn't match its checksum")
	}
	return nil
}

func unpack(b []byte, to string) error {
	if err := os.MkdirAll(to, 0o755); err != nil {
		return err
	}
	root, err := os.OpenRoot(to)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	put := func(name string, r io.Reader) error {
		name = path.Clean(strings.ReplaceAll(name, `\`, "/"))
		if err := root.MkdirAll(path.Dir(name), 0o755); err != nil {
			return err
		}
		f, err := root.OpenFile(name, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
		if err != nil {
			return err
		}
		_, err = io.Copy(f, r)
		return errors.Join(err, f.Close())
	}
	if bytes.HasPrefix(b, []byte("PK")) {
		z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
		if err != nil {
			return err
		}
		for _, e := range z.File {
			if !e.Mode().IsRegular() {
				continue
			}
			r, err := e.Open()
			if err != nil {
				return err
			}
			if err := errors.Join(put(e.Name, r), r.Close()); err != nil {
				return err
			}
		}
		return nil
	}
	g, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return err
	}
	t := tar.NewReader(g)
	for {
		h, err := t.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		if h.Typeflag == tar.TypeReg {
			if err := put(h.Name, t); err != nil {
				return err
			}
		}
	}
}
