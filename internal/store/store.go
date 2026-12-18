// Package store keeps what granska remembers in small JSON files: the settings, and which files of a change were viewed.
package store

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"net/url"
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
	Server string `json:"server"` // the GitLab whose merge requests are listed, or ""
	Model  string `json:"model"`  // the one that answers questions, or ""
	Effort string `json:"effort"` // how hard it thinks, or "" for its own
	Split  bool   `json:"split"`  // diffs are shown side by side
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

// Thread is the T3 Code thread that made a merge request, as the user has said, and SetThread keeps it.
func (s Store) Thread(mr model.MR) string {
	var all map[string]string
	_ = s.read("threads.json", &all) // without it the user is asked again
	return all[mr.URL]
}

// SetThread is told of with [Store.Thread].
func (s Store) SetThread(mr model.MR, name string) error {
	all := map[string]string{}
	if err := s.read("threads.json", &all); err != nil {
		return err
	}
	all[mr.URL] = name
	return s.write("threads.json", all)
}

// lenders are, by server and project, checkouts of the user's whose installed packages the code may use.
const lenders = "lenders.json"

func lender(mr model.MR) string { return mr.Server + " " + mr.Project }

// Lender is the checkout kept for a merge request's project, or "".
func (s Store) Lender(mr model.MR) string {
	var all map[string]string
	_ = s.read(lenders, &all) // without it the question is asked again
	return all[lender(mr)]
}

// SetLender keeps it.
func (s Store) SetLender(mr model.MR, dir string) error {
	all := map[string]string{}
	if err := s.read(lenders, &all); err != nil {
		return err
	}
	all[lender(mr)] = dir
	return s.write(lenders, all)
}

// Home reads what is known of a server's merge requests into v, and SetHome keeps it.
func (s Store) Home(server string, v any) error { return s.read(homeOf(server), v) }

// SetHome is told of with [Store.Home].
func (s Store) SetHome(server string, v any) error { return s.write(homeOf(server), v) }

func homeOf(server string) string { return "home-" + url.QueryEscape(server) + ".json" }

// Desk reads how the tabs of the main window were arranged into v, and SetDesk keeps it.
func (s Store) Desk(v any) error { return s.read("desk.json", v) }

// SetDesk is told of with [Store.Desk].
func (s Store) SetDesk(v any) error { return s.write("desk.json", v) }

// Board reads how the issues of a project are shown into v, and SetBoard keeps it.
func (s Store) Board(server, project string, v any) error { return s.read(boardOf(server, project), v) }

// SetBoard is told of with [Store.Board].
func (s Store) SetBoard(server, project string, v any) error {
	return s.write(boardOf(server, project), v)
}

func boardOf(server, project string) string {
	return named("boards", model.MR{Server: server, Project: project})
}

// Chat reads the conversation about a merge request into v, and SetChat keeps it.
func (s Store) Chat(mr model.MR, v any) error { return s.read(named("chats", mr), v) }

// SetChat is told of with [Store.Chat].
func (s Store) SetChat(mr model.MR, v any) error { return s.write(named("chats", mr), v) }

// Checked is the version of claude that was last found to keep to reading, and SetChecked keeps it.
func (s Store) Checked() (version string) {
	_ = s.read("claude.json", &version) // without it claude is checked again
	return version
}

// SetChecked is told of with [Store.Checked].
func (s Store) SetChecked(version string) error { return s.write("claude.json", version) }

// Layout is how the panes were arranged for a merge request, or else, with own false, for the one before. It is nil if
// nothing was kept.
func (s Store) Layout(mr model.MR) (layout json.RawMessage, own bool, err error) {
	if err := s.read(named("layouts", mr), &layout); err != nil || layout != nil {
		return layout, true, err
	}
	err = s.read("layout.json", &layout)
	return layout, false, err
}

// SetLayout keeps how the panes are arranged.
func (s Store) SetLayout(mr model.MR, layout json.RawMessage) error {
	return errors.Join(s.write(named("layouts", mr), layout), s.write("layout.json", layout))
}

// named names the file for one merge request, or for one local repository.
func named(folder string, mr model.MR) string {
	b, _ := json.Marshal([]any{mr.Server, mr.Project, mr.IID})
	h := sha256.Sum256(b)
	return filepath.Join(folder, hex.EncodeToString(h[:12])+".json")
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
	err := s.read(named("viewed", mr), &v)
	if v.Files == nil {
		v.Files = map[string]bool{}
	}
	return v.Files, err
}

// SetViewed keeps which files of a merge request were viewed, by keys that the caller makes.
func (s Store) SetViewed(mr model.MR, files map[string]bool) error {
	return s.write(named("viewed", mr), viewed{mr.Project, mr.IID, files})
}
