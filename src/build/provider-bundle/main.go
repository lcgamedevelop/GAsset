package main

import (
	"archive/zip"
	"debug/buildinfo"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/lcgamedevelop/GAsset/src/framework/plugins/bundles"
	"github.com/lcgamedevelop/GAsset/src/plugins/builtin/catalog"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

const resources = "src/plugins/builtin/catalog"

func main() {
	if err := run(os.Args[1:]); err != nil {
		log.Fatal(err)
	}
}

func run(args []string) error {
	if len(args) < 3 {
		return errors.New("expected roster <target> <channel> or archive <target> <plugin> <destination> <worker> <decoder>")
	}
	var versionControl sdk.Manifest
	if err := readJSON("src/plugins/gitworker/manifest.json", &versionControl); err != nil {
		return err
	}
	if versionControl.Protocol != sdk.ProtocolVersion {
		return errors.New("Version Control manifest uses an unsupported SDK")
	}
	catalog.Configure(&versionControl)
	manifests := append(catalog.Builtins(), versionControl)
	if args[0] == "roster" && len(args) == 3 {
		slices.SortFunc(manifests, func(a, b sdk.Manifest) int { return a.Index - b.Index })
		roster := bundles.Roster{LayoutVersion: 1, Target: args[1], Channel: args[2]}
		for _, manifest := range manifests {
			roster.Packages = append(roster.Packages, bundles.Entry{ID: manifest.ID, Name: manifest.Name, Bindings: manifest.Bindings})
		}
		return json.NewEncoder(os.Stdout).Encode(roster)
	}
	if args[0] != "archive" || len(args) != 6 {
		return errors.New("invalid package builder command")
	}
	for _, manifest := range manifests {
		if manifest.ID == args[2] {
			return bundle(args[1], manifest, args[3], args[4], args[5])
		}
	}
	return fmt.Errorf("unknown official plugin %q", args[2])
}

func bundle(target string, manifest sdk.Manifest, destination, worker, decoder string) error {
	info, err := buildinfo.ReadFile(worker)
	if err != nil {
		return err
	}
	platform := make(map[string]string)
	for _, value := range info.Settings {
		platform[value.Key] = value.Value
	}
	if platform["GOOS"]+"/"+platform["GOARCH"] != target {
		return fmt.Errorf("worker %s does not match target %s", manifest.ID, target)
	}
	var chinese map[string]map[string]string
	if err := readJSON(filepath.Join(resources, "zh-Hans.json"), &chinese); err != nil {
		return err
	}
	suffix := ""
	if strings.HasPrefix(target, "windows/") {
		suffix = ".exe"
	}
	executable := "bin/" + manifest.ID + suffix
	manifest.Executables = map[string]string{target: executable}
	files := map[string]fileSource{executable: {worker, 0o700}}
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
	return writeArchive(destination, manifest, files, chinese[manifest.ID])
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
