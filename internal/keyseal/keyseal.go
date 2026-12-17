// Package keyseal keeps the GitLab token on disk, sealed as well as the computer lets it. On Windows only this user, on
// this computer, can open it. Elsewhere it is a file only the user may read.
package keyseal

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// Write puts secret in file.
func Write(file string, secret string) error {
	b, err := seal([]byte(secret))
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	part := file + ".part"
	if err := os.WriteFile(part, b, 0o600); err != nil {
		return err
	}
	return os.Rename(part, file)
}

// Read is the secret in file, or nothing if there is no file.
func Read(file string) (string, error) {
	b, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	b, err = open(b)
	return string(b), err
}
