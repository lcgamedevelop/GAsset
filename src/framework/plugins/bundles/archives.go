package bundles

import (
	"encoding/json"
	"errors"
	"io/fs"
	"runtime"

	"github.com/lcgamedevelop/GAsset/src/sdk"
)

type Archive struct {
	Manifest sdk.Manifest
	Data     []byte
	Err      error
}

func Read() ([]Archive, error) {
	directory := "payload/" + runtime.GOOS + "-" + runtime.GOARCH + "/"
	index, err := payload.ReadFile(directory + "catalog.json")
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var manifests []sdk.Manifest
	if err := json.Unmarshal(index, &manifests); err != nil {
		return nil, err
	}
	archives := make([]Archive, 0, len(manifests))
	for _, manifest := range manifests {
		if !fs.ValidPath(manifest.ID) || manifest.ID == "." {
			return nil, errors.New("invalid built-in package identifier")
		}
		data, err := payload.ReadFile(directory + manifest.ID + ".zip")
		archives = append(archives, Archive{Manifest: manifest, Data: data, Err: err})
	}
	return archives, nil
}
