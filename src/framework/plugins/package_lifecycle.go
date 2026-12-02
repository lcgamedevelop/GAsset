package plugins

import (
	"archive/zip"
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"

	"github.com/lcgamedevelop/GAsset/src/framework/plugins/bundles"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

type packageBundle struct {
	archive  *zip.Reader
	manifest sdk.Manifest
	digest   string
	err      error
}

var readBundles = sync.OnceValues(readBundleCatalog)

func readBundleCatalog() ([]packageBundle, error) {
	data, err := bundles.Read()
	if err != nil {
		return nil, err
	}
	var result []packageBundle
	for _, spec := range data {
		bundle := packageBundle{manifest: spec.Manifest, err: spec.Err}
		if bundle.err == nil {
			bundle.archive, bundle.err = zip.NewReader(bytes.NewReader(spec.Data), int64(len(spec.Data)))
		}
		if bundle.err == nil {
			manifest, err := manifestFromArchive(bundle.archive)
			bundle.err = err
			if err == nil && !reflect.DeepEqual(manifest, spec.Manifest) {
				bundle.err = errors.New("built-in package does not match its catalog entry")
			}
		}
		if bundle.err == nil {
			bundle.digest = fmt.Sprintf("%x", sha256.Sum256(spec.Data))
		}
		result = append(result, bundle)
	}
	return result, nil
}

func (h *Host) bundle(id string) (packageBundle, bool) {
	for _, bundle := range h.bundles {
		if bundle.manifest.ID == id {
			return bundle, true
		}
	}
	return packageBundle{}, false
}

func (h *Host) reserved(id string) bool {
	_, reserved := h.bundle(id)
	return reserved
}

var errWorkerStart = errors.New("plugin worker did not start")

func startupErrorReason(err error) StartupReason {
	if errors.Is(err, errWorkerStart) {
		return WorkerStartFailed
	}
	return PackageUnavailable
}

func (h *Host) stagePackage(archive *zip.Reader, manifest sdk.Manifest, builtin, enabled bool) (Package, error) {
	pkg := Package{Manifest: manifest, Builtin: builtin, Enabled: true, Generation: rand.Text()}
	installationID := rand.Text()
	store, err := os.OpenRoot(h.directory)
	if err != nil {
		return Package{}, err
	}
	defer store.Close()
	if err := store.MkdirAll(manifest.ID, 0o700); err != nil {
		return Package{}, err
	}
	relative := filepath.Join(manifest.ID, installationID)
	if err := store.Mkdir(relative, 0o700); err != nil {
		return Package{}, err
	}
	committed := false
	defer func() {
		if !committed {
			_ = store.RemoveAll(relative)
		}
	}()
	directory := filepath.Join(h.directory, relative)
	for _, item := range archive.File {
		if err := h.ctx.Err(); err != nil {
			return Package{}, err
		}
		target := filepath.Join(directory, filepath.FromSlash(item.Name))
		if item.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o700); err != nil {
				return Package{}, err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return Package{}, err
		}
		if err := extractItem(item, target); err != nil {
			return Package{}, err
		}
	}
	pkg.Source, pkg.InstallationID = directory, installationID
	if err := h.loadInstalled(&pkg); err != nil {
		return Package{}, err
	}
	if enabled {
		if err := h.probe(pkg); err != nil {
			return Package{}, fmt.Errorf("%w: %w", errWorkerStart, err)
		}
	}
	pkg.Enabled = enabled
	committed = true
	return pkg, nil
}

func (h *Host) probe(pkg Package) error {
	worker := h.startWorker(pkg)
	<-worker.ready
	worker.stop()
	<-worker.done
	return worker.err
}

type CleanupRecord struct {
	ProviderID     string `json:"provider_id"`
	InstallationID string `json:"installation_id"`
	Legacy         bool   `json:"legacy,omitempty"`
}

type Removal struct {
	Removed        bool   `json:"removed"`
	InstallationID string `json:"installation_id,omitempty"`
	CleanupPending bool   `json:"cleanup_pending"`
}

func cleanupFor(pkg Package) CleanupRecord {
	if pkg.Source == "" {
		return CleanupRecord{}
	}
	if pkg.InstallationID != "" {
		return CleanupRecord{ProviderID: pkg.ID, InstallationID: pkg.InstallationID}
	}
	return CleanupRecord{ProviderID: pkg.ID, InstallationID: filepath.Base(pkg.Source), Legacy: true}
}

func (h *Host) discard(record CleanupRecord) error {
	if record.InstallationID == "" {
		return nil
	}
	if !validID(record.ProviderID) || !filepath.IsLocal(record.InstallationID) ||
		record.InstallationID != filepath.Base(record.InstallationID) {
		return errors.New("retired package directory is outside the provider store")
	}
	relative := filepath.Join(record.ProviderID, record.InstallationID)
	if record.Legacy {
		if !strings.HasPrefix(record.InstallationID, record.ProviderID+"-") {
			return errors.New("retired package directory is outside the provider store")
		}
		relative = record.InstallationID
	}
	store, err := os.OpenRoot(h.directory)
	if err != nil {
		return err
	}
	defer store.Close()
	return store.RemoveAll(relative)
}

func (h *Host) cleanup(record CleanupRecord) error {
	if record.InstallationID == "" {
		return nil
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if !slices.Contains(h.pending, record) {
		return nil
	}
	if slices.ContainsFunc(h.packages, func(pkg Package) bool { return cleanupFor(pkg) == record }) {
		return errors.New("the package installation is active")
	}
	if err := h.discard(record); err != nil {
		return err
	}
	pending := slices.DeleteFunc(slices.Clone(h.pending), func(item CleanupRecord) bool { return item == record })
	if err := h.save(h.packages, h.revision, pending); err != nil {
		return err
	}
	h.pending = pending
	return nil
}

func (h *Host) PendingCleanup() []CleanupRecord {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return slices.Clone(h.pending)
}

func (h *Host) RetryCleanup(id, installation string) error {
	h.edit.Lock()
	defer h.edit.Unlock()
	for _, record := range h.PendingCleanup() {
		if record.ProviderID == id && record.InstallationID == installation {
			return h.cleanup(record)
		}
	}
	return nil
}
