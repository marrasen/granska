// Package store keeps what granska remembers in small JSON files: the settings, and which files of a change were viewed.
package store

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/marrasen/granska/internal/model"
)

// Store is the folder the files are in.
type Store struct{ Dir string }

// Settings are what the user has chosen.
type Settings struct {
	Folder string `json:"folder"` // where projects are cloned to
	Last   string `json:"last"`   // the address opened last
}

// write replaces a file whole, so a crash leaves the old one or the new one.
func (s Store) write(name string, v any) error {
	b, err := json.MarshalIndent(v, "", "\t")
	if err != nil {
		return err
	}
	file := filepath.Join(s.Dir, name)
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(file+".part", b, 0o600); err != nil {
		return err
	}
	return os.Rename(file+".part", file)
}

// read fills v from a file, and leaves it as it is if there is none.
func (s Store) read(name string, v any) error {
	b, err := os.ReadFile(filepath.Join(s.Dir, name))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

// Settings reads the settings.
func (s Store) Settings() (v Settings, err error) { return v, s.read("settings.json", &v) }

// SetSettings writes them.
func (s Store) SetSettings(v Settings) error { return s.write("settings.json", v) }

// changed names the file for one merge request, or for one local repository.
func changed(mr model.MR) string {
	b, _ := json.Marshal([]any{mr.Server, mr.Project, mr.IID})
	h := sha256.Sum256(b)
	return filepath.Join("viewed", hex.EncodeToString(h[:12])+".json")
}

// viewed is a file on disk: which change it is about, for a person reading it, and the files viewed.
type viewed struct {
	Project string          `json:"project"`
	IID     int             `json:"iid"`
	Files   map[string]bool `json:"files"`
}

// Viewed is what SetViewed kept for a merge request.
func (s Store) Viewed(mr model.MR) (map[string]bool, error) {
	var v viewed
	err := s.read(changed(mr), &v)
	if v.Files == nil {
		v.Files = map[string]bool{}
	}
	return v.Files, err
}

// SetViewed keeps which files of a merge request were viewed, by keys that the caller makes.
func (s Store) SetViewed(mr model.MR, files map[string]bool) error {
	return s.write(changed(mr), viewed{mr.Project, mr.IID, files})
}
