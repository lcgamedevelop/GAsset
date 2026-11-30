package main

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"

	"github.com/lcgamedevelop/GAsset/src/sdk"
)

func main() {
	if len(os.Args) != 6 {
		log.Fatal("expected manifest, worker, platform, executable path, and archive")
	}
	if err := bundle(os.Args[1], os.Args[2], os.Args[3], os.Args[4], os.Args[5]); err != nil {
		log.Fatal(err)
	}
}

func bundle(manifestFile, workerFile, platform, executable, target string) (err error) {
	data, err := os.ReadFile(manifestFile)
	if err != nil {
		return err
	}
	var manifest sdk.Manifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return err
	}
	if manifest.Protocol != sdk.ProtocolVersion {
		return fmt.Errorf("unsupported provider protocol %d", manifest.Protocol)
	}
	manifest.Executables = map[string]string{platform: executable}
	worker, err := os.Open(workerFile)
	if err != nil {
		return err
	}
	defer worker.Close()
	file, err := os.Create(target)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	archive := zip.NewWriter(file)
	defer func() { err = errors.Join(err, archive.Close()) }()
	entry, err := archive.Create("manifest.json")
	if err != nil {
		return err
	}
	if err := json.NewEncoder(entry).Encode(manifest); err != nil {
		return err
	}
	header := &zip.FileHeader{Name: executable, Method: zip.Deflate}
	header.SetMode(0o700)
	entry, err = archive.CreateHeader(header)
	if err != nil {
		return err
	}
	_, err = io.Copy(entry, worker)
	return err
}
