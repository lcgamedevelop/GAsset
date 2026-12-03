package bundles

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"strings"
)

const RosterPath = "assets/official-packages.json"
const ArchiveLimit = (256 + 16) << 20

type Entry struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Bindings []string `json:"bindings,omitempty"`
}

type Roster struct {
	LayoutVersion int     `json:"layout_version"`
	Target        string  `json:"target"`
	Channel       string  `json:"channel"`
	Packages      []Entry `json:"packages"`
}

type Source struct {
	Roster Roster
	files  fs.FS
}

func Open(files fs.FS, target, channel string) (Source, error) {
	index, err := fs.ReadFile(files, RosterPath)
	if err != nil {
		return Source{}, err
	}
	var roster Roster
	if err := json.Unmarshal(index, &roster); err != nil {
		return Source{}, fmt.Errorf("read official package roster: %w", err)
	}
	if roster.LayoutVersion != 1 || roster.Target != target || roster.Channel != channel || len(roster.Packages) == 0 {
		return Source{}, fmt.Errorf("%s does not describe the %s %s installation", RosterPath, channel, target)
	}
	ids := make(map[string]bool)
	for _, entry := range roster.Packages {
		id := strings.ToLower(entry.ID)
		if !fs.ValidPath(entry.ID) || entry.ID == "." || strings.ContainsAny(entry.ID, "/\\:") || ids[id] || entry.Name == "" {
			return Source{}, errors.New("invalid or duplicate official package identifier")
		}
		ids[id] = true
	}
	return Source{Roster: roster, files: files}, nil
}

func (s Source) Archive(entry Entry) (fs.File, error) {
	return s.files.Open(s.path(entry))
}

func (s Source) HasArchive(entry Entry) bool {
	_, err := fs.Stat(s.files, s.path(entry))
	return !errors.Is(err, fs.ErrNotExist)
}

func (s Source) path(entry Entry) string {
	return "plugins/" + entry.ID + "-" + s.Roster.Target + ".zip"
}
