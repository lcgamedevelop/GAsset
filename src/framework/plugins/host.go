package plugins

import (
	"archive/zip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"time"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/sdk"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type Host struct {
	mu           sync.RWMutex
	edit         sync.Mutex
	ctx          context.Context
	directory    string
	packages     []Package
	revision     string
	pending      []CleanupRecord
	builtins     []Package
	bundles      []packageBundle
	workers      map[workerKey]*worker
	closedScopes map[string]bool
	unity        *UnityService

	startEmbedded func(func() error) error
}

type workerKey struct{ scope, plugin string }

type worker struct {
	client     *mcp.ClientSession
	err        error
	stop       context.CancelFunc
	ready      chan struct{}
	done       chan struct{}
	generation string
	publishing sync.WaitGroup
}

func OpenHost(ctx context.Context, stateDir, executable string) (*Host, error) {
	directory, err := filepath.Abs(filepath.Join(stateDir, "providers"))
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return nil, err
	}
	host := &Host{ctx: ctx, directory: directory, workers: make(map[workerKey]*worker), closedScopes: make(map[string]bool)}
	host.unity = openUnityService(stateDir, host)
	host.bundles, err = readBundles()
	if err != nil {
		return nil, err
	}
	bundled := builtinPackages(executable)
	for index := range bundled {
		icons, err := readResourceIcons(ctx, bundledResourceIcons, bundled[index].Types, true)
		if err != nil {
			return nil, err
		}
		bundled[index].resourceIcons = icons
	}
	host.builtins = bundled
	data, err := os.ReadFile(filepath.Join(directory, "packages.json"))
	if errors.Is(err, os.ErrNotExist) {
		host.packages = slices.Clone(bundled)
		for index := range host.packages {
			host.packages[index].Generation = rand.Text()
		}
		for _, bundle := range host.bundles {
			pkg, err := host.stagePackage(bundle.archive, bundle.manifest, true)
			if err != nil {
				return nil, err
			}
			host.packages = append(host.packages, pkg)
		}
		host.revision = rand.Text()
		if err := host.save(host.packages, host.revision, nil); err != nil {
			return nil, err
		}
		return host, nil
	}
	if err != nil {
		return nil, err
	}
	registry, needsExplorer, err := readPackageRegistry(data)
	if err != nil {
		return nil, err
	}
	installed := registry.Packages
	pending := slices.Clone(registry.Cleanup)
	var staged []CleanupRecord
	saved := false
	defer func() {
		if !saved {
			for _, record := range staged {
				_ = host.discard(record)
			}
		}
	}()
	registryChanged := needsExplorer || registry.Revision == ""
	if needsExplorer && packageIndex(installed, ExplorerID) < 0 {
		installed = append(installed, explorerPackage())
	}
	for index := range installed {
		if installed[index].Builtin {
			prior := installed[index]
			if bundle, ok := host.bundle(prior.ID); ok && (prior.Source == "" || gitBundleUpgrade(prior, bundle.manifest)) {
				pkg, err := host.stagePackage(bundle.archive, bundle.manifest, true)
				if err != nil {
					return nil, err
				}
				if retired := cleanupFor(prior); retired.InstallationID != "" {
					pending = append(pending, retired)
				}
				staged = append(staged, cleanupFor(pkg))
				pkg.Enabled = prior.Enabled
				installed[index] = pkg
				registryChanged = true
			}
			if bundledIndex := packageIndex(bundled, installed[index].ID); bundledIndex >= 0 {
				if !reflect.DeepEqual(installed[index].Manifest, bundled[bundledIndex].Manifest) {
					installed[index].Generation = rand.Text()
					registryChanged = true
				}
				installed[index].Manifest = bundled[bundledIndex].Manifest
				installed[index].resourceIcons = bundled[bundledIndex].resourceIcons
			}
		}
		if installed[index].Source != "" && installed[index].resourceIcons == nil {
			installed[index].resourceIcons = host.restoreResourceIcons(installed[index])
		}
		if installed[index].Generation == "" {
			installed[index].Generation = rand.Text()
			registryChanged = true
		}
	}
	host.packages, host.pending, host.revision = installed, pending, registry.Revision
	if registryChanged {
		host.revision = rand.Text()
		if err := host.save(installed, host.revision, host.pending); err != nil {
			return nil, err
		}
	}
	saved = true
	for _, record := range slices.Clone(host.pending) {
		_ = host.cleanup(record)
	}
	return host, nil
}

func gitBundleUpgrade(current Package, bundled sdk.Manifest) bool {
	if current.ID != "git" || bundled.Version == current.Version {
		return false
	}
	return current.Version == "1.2.0" || sdk.SupportsGitComparison(bundled.Actions) && (!sdk.SupportsGitComparison(current.Actions) || current.Version == "1.1.0") ||
		slices.Contains(bundled.Actions, sdk.GitBranchesAction) && !slices.Contains(current.Actions, sdk.GitBranchesAction) ||
		sdk.SupportsSVN(bundled.Actions) && !sdk.SupportsSVN(current.Actions)
}

func (h *Host) Packages() []Package {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return clonePackages(h.packages)
}

func clonePackages(source []Package) []Package {
	data, _ := json.Marshal(source)
	var packages []Package
	_ = json.Unmarshal(data, &packages)
	for index := range packages {
		packages[index].resourceIcons = source[index].resourceIcons
	}
	return packages
}

func (h *Host) Classify(path string) library.FileType {
	h.mu.RLock()
	packages := h.packages
	h.mu.RUnlock()
	return classify(packages, path, nil)
}

// ClassifyExtension recognizes a filename without probing a mounted source.
func (h *Host) ClassifyExtension(name string) library.FileType {
	h.mu.RLock()
	defer h.mu.RUnlock()
	return classifyResource(h.packages, name, nil, func() string { return "" })
}

func (h *Host) Unity() *UnityService { return h.unity }

func (h *Host) Find(provider string) (Package, bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for _, candidate := range h.packages {
		if candidate.Enabled && candidate.ID == provider {
			data, _ := json.Marshal(candidate)
			var snapshot Package
			_ = json.Unmarshal(data, &snapshot)
			return snapshot, true
		}
	}
	return Package{}, false
}

type Candidate struct {
	sdk.Manifest
	ExpectedGeneration string
	digest             [sha256.Size]byte
}

const archiveLimit = packageLimit + (16 << 20)

func ReadPackage(path string) (Candidate, error) {
	file, err := os.Open(path)
	if err != nil {
		return Candidate{}, err
	}
	defer file.Close()
	size, digest, err := readArchive(file, io.Discard)
	if err != nil {
		return Candidate{}, err
	}
	archive, err := zip.NewReader(file, size)
	if err != nil {
		return Candidate{}, err
	}
	manifest, err := manifestFromArchive(archive)
	if err == nil {
		_, err = readResourceIcons(context.Background(), archive, manifest.Types, true)
	}
	return Candidate{Manifest: manifest, digest: digest}, err
}

func (h *Host) PrepareInstall(path string) (Candidate, error) {
	candidate, err := ReadPackage(path)
	if err != nil {
		return Candidate{}, err
	}
	for _, plugin := range h.Packages() {
		if plugin.ID == candidate.ID {
			candidate.ExpectedGeneration = plugin.Generation
		}
	}
	return candidate, nil
}

func readArchive(file *os.File, dst io.Writer) (int64, [sha256.Size]byte, error) {
	hash := sha256.New()
	size, err := io.Copy(io.MultiWriter(dst, hash), io.LimitReader(file, archiveLimit+1))
	if err == nil && size > archiveLimit {
		err = errors.New("plugin archive exceeds the allowed size")
	}
	var digest [sha256.Size]byte
	copy(digest[:], hash.Sum(nil))
	return size, digest, err
}

func (h *Host) Install(archivePath string, expected Candidate) error {
	h.edit.Lock()
	defer h.edit.Unlock()
	file, err := os.Open(archivePath)
	if err != nil {
		return err
	}
	defer file.Close()
	snapshot, err := os.CreateTemp(h.directory, ".package-*.zip")
	if err != nil {
		return err
	}
	defer os.Remove(snapshot.Name())
	defer snapshot.Close()
	size, digest, err := readArchive(file, snapshot)
	if err != nil {
		return err
	}
	if digest != expected.digest {
		return errors.New("package changed after confirmation")
	}
	archive, err := zip.NewReader(snapshot, size)
	if err != nil {
		return err
	}
	manifest, err := manifestFromArchive(archive)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(manifest, expected.Manifest) {
		return errors.New("package changed after confirmation")
	}
	next := h.Packages()
	index := packageIndex(next, manifest.ID)
	generation := ""
	if index >= 0 {
		generation = next[index].Generation
	}
	if generation != expected.ExpectedGeneration {
		return errors.New("provider changed after package confirmation")
	}
	plugin, err := h.stagePackage(archive, manifest, false)
	if err != nil {
		return err
	}
	committed := false
	defer func() {
		if !committed {
			_ = h.discard(cleanupFor(plugin))
		}
	}()
	var previous Package
	if index < 0 {
		next = append(next, plugin)
	} else {
		previous = next[index]
		next[index] = plugin
	}
	if err := h.publish(next, manifest.ID, cleanupFor(previous)); err != nil {
		return err
	}
	committed = true
	_ = h.cleanup(cleanupFor(previous))
	return nil
}

func extractItem(item *zip.File, target string) error {
	src, err := item.Open()
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o700)
	if err != nil {
		return err
	}
	_, err = io.Copy(dst, src)
	return errors.Join(err, dst.Close())
}

func (h *Host) SetEnabled(id string, enabled bool) error {
	return h.setEnabled(id, "", enabled)
}

func (h *Host) SetEnabledExpected(id, generation string, enabled bool) error {
	if generation == "" {
		return errors.New("provider generation is required")
	}
	return h.setEnabled(id, generation, enabled)
}

func (h *Host) setEnabled(id, generation string, enabled bool) error {
	h.edit.Lock()
	defer h.edit.Unlock()
	next := h.Packages()
	index := packageIndex(next, id)
	if index < 0 {
		return errors.New("plugin is no longer installed")
	}
	if generation != "" && next[index].Generation != generation {
		return errors.New("provider generation changed")
	}
	if next[index].Enabled == enabled {
		return nil
	}
	if enabled && next[index].Source != "" {
		if err := h.probe(next[index]); err != nil {
			return err
		}
	}
	next[index].Enabled = enabled
	next[index].Generation = rand.Text()
	return h.publish(next, id, CleanupRecord{})
}

func (h *Host) Remove(id string) error {
	_, err := h.remove(id, "")
	return err
}

func (h *Host) RemoveExpected(id, generation string) (Removal, error) {
	if generation == "" {
		return Removal{}, errors.New("provider generation is required")
	}
	return h.remove(id, generation)
}

func (h *Host) remove(id, generation string) (Removal, error) {
	h.edit.Lock()
	defer h.edit.Unlock()
	next := h.Packages()
	index := packageIndex(next, id)
	if index < 0 {
		return Removal{}, errors.New("choose an installed package")
	}
	if generation != "" && next[index].Generation != generation {
		return Removal{}, errors.New("provider generation changed")
	}
	removed := next[index]
	next = slices.Delete(next, index, index+1)
	record := cleanupFor(removed)
	if err := h.publish(next, id, record); err != nil {
		return Removal{}, err
	}
	return Removal{Removed: true, InstallationID: record.InstallationID, CleanupPending: h.cleanup(record) != nil}, nil
}

func (h *Host) RestorableBundles() []Package {
	installed := h.Packages()
	var result []Package
	for _, provider := range clonePackages(h.builtins) {
		if packageIndex(installed, provider.ID) < 0 {
			result = append(result, provider)
		}
	}
	for _, bundle := range h.bundles {
		if packageIndex(installed, bundle.manifest.ID) < 0 {
			result = append(result, Package{Manifest: bundle.manifest, Builtin: true})
		}
	}
	return result
}

func (h *Host) RestoreBundled(id string) error {
	h.edit.Lock()
	defer h.edit.Unlock()
	next := h.Packages()
	if packageIndex(next, id) >= 0 {
		return errors.New("provider is already installed")
	}
	if bundle, ok := h.bundle(id); ok {
		pkg, err := h.stagePackage(bundle.archive, bundle.manifest, true)
		if err != nil {
			return err
		}
		if err := h.publish(append(next, pkg), id, CleanupRecord{}); err != nil {
			_ = h.discard(cleanupFor(pkg))
			return err
		}
		return nil
	}
	for _, provider := range h.builtins {
		if provider.ID == id {
			provider.Generation = rand.Text()
			return h.publish(append(next, provider), id, CleanupRecord{})
		}
	}
	return errors.New("unknown bundled provider")
}

func (h *Host) publish(next []Package, id string, cleanup CleanupRecord) error {
	h.mu.Lock()
	if err := h.ctx.Err(); err != nil {
		h.mu.Unlock()
		return err
	}
	pending := h.pending
	if cleanup.InstallationID != "" {
		pending = append(slices.Clone(pending), cleanup)
	}
	revision := rand.Text()
	if err := h.save(next, revision, pending); err != nil {
		h.mu.Unlock()
		return err
	}
	h.packages, h.revision, h.pending = next, revision, pending
	retired := h.retire("", id)
	h.mu.Unlock()
	drain(retired)
	return nil
}

func (h *Host) save(packages []Package, revision string, cleanup []CleanupRecord) error {
	jsonData, err := json.MarshalIndent(packageRegistry{Version: 1, Packages: packages, Revision: revision, Cleanup: cleanup}, "", "  ")
	if err != nil {
		return err
	}
	return library.ReplaceFile(filepath.Join(h.directory, "packages.json"), func(file *os.File) error {
		_, err := file.Write(jsonData)
		return err
	})
}

func packageIndex(packages []Package, id string) int {
	return slices.IndexFunc(packages, func(item Package) bool { return item.ID == id })
}

func (h *Host) Call(ctx context.Context, scope, provider, action string, args any, out any) error {
	return h.CallOwned(ctx, sdk.OwnerRef{Scope: scope, ProviderID: provider}, action, args, out, false)
}

func (h *Host) CallOwned(ctx context.Context, owner sdk.OwnerRef, action string, args, out any, publishing bool) error {
	entry, err := h.acquireExpected(ctx, workerKey{scope: owner.Scope, plugin: owner.ProviderID}, action, owner.Generation, publishing)
	if err != nil {
		return err
	}
	if publishing {
		defer entry.publishing.Done()
	}
	resp, err := entry.client.CallTool(ctx, &mcp.CallToolParams{Name: action, Arguments: args})
	if err != nil {
		return err
	}
	if resp.IsError {
		for _, content := range resp.Content {
			if text, ok := content.(*mcp.TextContent); ok {
				return errors.New(text.Text)
			}
		}
		return errors.New("provider failed")
	}
	bytes, err := json.Marshal(resp.StructuredContent)
	if err != nil {
		return err
	}
	if publishing {
		return json.Unmarshal(bytes, out)
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	index := packageIndex(h.packages, owner.ProviderID)
	if index < 0 || !h.packages[index].Enabled || h.packages[index].Generation != entry.generation ||
		h.closedScopes[owner.Scope] || ctx.Err() != nil {
		return errors.New("provider result belongs to an expired generation")
	}
	return json.Unmarshal(bytes, out)
}

func (h *Host) acquire(ctx context.Context, key workerKey, action string) (*worker, error) {
	return h.acquireExpected(ctx, key, action, "", false)
}

func (h *Host) acquireExpected(ctx context.Context, key workerKey, action, generation string, publishing bool) (*worker, error) {
	h.mu.Lock()
	if err := ctx.Err(); err != nil {
		h.mu.Unlock()
		return nil, err
	}
	if err := h.ctx.Err(); err != nil {
		h.mu.Unlock()
		return nil, err
	}
	if h.closedScopes[key.scope] {
		h.mu.Unlock()
		return nil, errors.New("provider workspace scope is closed")
	}
	index := packageIndex(h.packages, key.plugin)
	if index < 0 || !h.packages[index].Enabled || !slices.Contains(h.packages[index].Actions, action) ||
		generation != "" && h.packages[index].Generation != generation {
		h.mu.Unlock()
		return nil, errors.New("provider action is unavailable")
	}
	entry := h.workers[key]
	if entry != nil {
		select {
		case <-entry.done:
			entry = nil
		default:
		}
	}
	if entry == nil {
		entry = h.startWorker(h.packages[index])
		h.workers[key] = entry
	}
	if publishing {
		entry.publishing.Add(1)
	}
	h.mu.Unlock()
	select {
	case <-entry.ready:
		if entry.err != nil && publishing {
			entry.publishing.Done()
		}
		return entry, entry.err
	case <-ctx.Done():
		if publishing {
			entry.publishing.Done()
		}
		return nil, ctx.Err()
	}
}

// GuardEmbeddedWorkerStarts supplies the runtime's launch guard before the host is used.
func (h *Host) GuardEmbeddedWorkerStarts(guard func(func() error) error) {
	h.startEmbedded = guard
}

func (h *Host) startWorker(plugin Package) *worker {
	workerCtx, stop := context.WithCancel(h.ctx)
	entry := &worker{stop: stop, ready: make(chan struct{}), done: make(chan struct{}), generation: plugin.Generation}
	go func() {
		defer close(entry.done)
		defer stop()
		client, stopped, err := h.connectWorker(workerCtx, plugin)
		if err == nil {
			entry.client = client
		}
		entry.err = err
		close(entry.ready)
		if stopped != nil {
			if err != nil {
				stop()
			}
			<-stopped
		}
		if client != nil {
			_ = client.Close()
		}
	}()
	return entry
}

func (h *Host) connectWorker(ctx context.Context, plugin Package) (*mcp.ClientSession, <-chan struct{}, error) {
	executable := plugin.Executables[platform()]
	var args []string
	if plugin.Source == "" {
		args = []string{"--provider", plugin.ID}
	} else {
		executable = filepath.Join(plugin.Source, filepath.FromSlash(executable))
	}
	cmd := exec.CommandContext(ctx, executable, args...)
	if plugin.Source != "" {
		cmd.Dir = plugin.Source
	}
	configureProviderProcess(cmd)
	cmd.Stderr = io.Discard
	input, err := cmd.StdinPipe()
	if err != nil {
		return nil, nil, err
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		_ = input.Close()
		return nil, nil, err
	}
	start := cmd.Start
	if plugin.Source == "" && h.startEmbedded != nil {
		start = func() error { return h.startEmbedded(cmd.Start) }
	}
	if err := start(); err != nil {
		_ = input.Close()
		_ = output.Close()
		return nil, nil, err
	}
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	startup, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	client := mcp.NewClient(&mcp.Implementation{Name: "gasset-host", Version: "1"}, nil)
	session, err := client.Connect(startup, &mcp.IOTransport{Reader: output, Writer: input, MaxLineLength: sdk.FrameLimit}, nil)
	if err == nil {
		err = verifyActions(startup, session, plugin.Manifest)
	}
	return session, done, err
}

func verifyActions(ctx context.Context, client *mcp.ClientSession, manifest sdk.Manifest) error {
	initial := client.InitializeResult()
	if initial == nil || initial.ServerInfo == nil || initial.ServerInfo.Name != manifest.ID {
		return errors.New("provider identity does not match the manifest")
	}
	tools, err := client.ListTools(ctx, nil)
	if err != nil {
		return err
	}
	for _, action := range manifest.Actions {
		if !slices.ContainsFunc(tools.Tools, func(tool *mcp.Tool) bool { return tool.Name == action }) {
			return fmt.Errorf("provider action %q is missing", action)
		}
	}
	return nil
}

func (h *Host) CloseScope(scope string) {
	h.mu.Lock()
	if scope != "" {
		h.closedScopes[scope] = true
	}
	retired := h.retire(scope, "")
	h.mu.Unlock()
	drain(retired)
}

func (h *Host) retire(scope, provider string) []*worker {
	var retired []*worker
	for key, entry := range h.workers {
		if (scope == "" || scope == key.scope) && (provider == "" || provider == key.plugin) {
			delete(h.workers, key)
			retired = append(retired, entry)
		}
	}
	return retired
}

func drain(retired []*worker) {
	for _, entry := range retired {
		entry.publishing.Wait()
		entry.stop()
		<-entry.done
	}
}
