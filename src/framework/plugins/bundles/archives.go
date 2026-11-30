package bundles

import (
	"embed"
	"errors"
	"io/fs"
	"runtime"
)

//go:embed payload
var payload embed.FS

func Read() ([][]byte, error) {
	directory := "payload/" + runtime.GOOS + "-" + runtime.GOARCH
	entries, err := payload.ReadDir(directory)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var archives [][]byte
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		data, err := payload.ReadFile(directory + "/" + entry.Name())
		if err != nil {
			return nil, err
		}
		archives = append(archives, data)
	}
	return archives, nil
}
