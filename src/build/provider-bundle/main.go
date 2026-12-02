package main

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lcgamedevelop/GAsset/src/plugins/builtin/catalog"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

const resources = "src/plugins/builtin/catalog"

func main() {
	if len(os.Args) != 6 {
		log.Fatal("expected target, output directory, built-in worker, Version Control worker, and decoder directory")
	}
	if err := bundle(os.Args[1], os.Args[2], os.Args[3], os.Args[4], os.Args[5]); err != nil {
		log.Fatal(err)
	}
}

func bundle(target, directory, worker, git, decoder string) error {
	var versionControl sdk.Manifest
	if err := readJSON("src/plugins/gitworker/manifest.json", &versionControl); err != nil {
		return err
	}
	if versionControl.Protocol != sdk.ProtocolVersion {
		return errors.New("Version Control manifest uses an unsupported SDK")
	}
	catalog.Configure(&versionControl)
	var chinese map[string]map[string]string
	if err := readJSON(filepath.Join(resources, "zh-Hans.json"), &chinese); err != nil {
		return err
	}
	manifests := append(catalog.Builtins(), versionControl)
	slices.SortFunc(manifests, func(a, b sdk.Manifest) int {
		return a.Index - b.Index
	})
	suffix := ""
	if strings.HasPrefix(target, "windows/") {
		suffix = ".exe"
	}
	for index := range manifests {
		manifest := &manifests[index]
		executable := "bin/" + manifest.ID + suffix
		manifest.Executables = map[string]string{target: executable}
		workerPath := worker
		if manifest.ID == versionControl.ID {
			workerPath = git
		}
		files := map[string]fileSource{executable: {workerPath, 0o700}}
		for _, kind := range manifest.Types {
			if kind.Icon != "" {
				files[kind.Icon] = fileSource{filepath.Join(resources, kind.Icon), 0o600}
			}
		}
		if manifest.Icon != "" {
			files[manifest.Icon] = fileSource{filepath.Join(resources, manifest.Icon), 0o600}
		}
		if manifest.ID == "production-media" {
			name := "ffmpeg" + suffix
			manifest.RuntimeFiles = []string{"bin/" + name}
			files[manifest.RuntimeFiles[0]] = fileSource{filepath.Join(decoder, name), 0o700}
			files["FFmpeg-NOTICE.txt"] = fileSource{filepath.Join(decoder, "build.txt"), 0o600}
		}
		if err := writeArchive(filepath.Join(directory, manifest.ID+".zip"), *manifest, files, chinese[manifest.ID]); err != nil {
			return err
		}
	}
	data, err := json.Marshal(manifests)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(directory, "catalog.json"), data, 0o600)
}

func readJSON(path string, target any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, target)
}

type fileSource struct {
	path string
	mode os.FileMode
}

func writeArchive(path string, manifest sdk.Manifest, files map[string]fileSource, chinese map[string]string) (err error) {
	file, err := os.Create(path)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	archive := zip.NewWriter(file)
	defer func() { err = errors.Join(err, archive.Close()) }()

	metadata := []struct {
		name  string
		value any
	}{
		{"manifest.json", manifest},
		{manifest.Locales["en"], map[string]string{"name": manifest.Name}},
		{manifest.Locales["zh-Hans"], chinese},
	}
	for _, entry := range metadata {
		target, err := archive.Create(entry.name)
		if err != nil {
			return err
		}
		if err := json.NewEncoder(target).Encode(entry.value); err != nil {
			return err
		}
	}
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		source := files[name]
		header := &zip.FileHeader{Name: name, Method: zip.Deflate}
		header.SetMode(source.mode)
		entry, err := archive.CreateHeader(header)
		if err != nil {
			return err
		}
		input, err := os.Open(source.path)
		if err != nil {
			return err
		}
		_, err = io.Copy(entry, input)
		if err := errors.Join(err, input.Close()); err != nil {
			return err
		}
	}
	return nil
}
