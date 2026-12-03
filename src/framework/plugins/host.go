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
	"github.com/lcgamedevelop/GAsset/src/framework/plugins/bundles"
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
	bundles      bundles.Source
	workers      map[workerKey]*worker
	closedScopes map[string]bool
	unity        *UnityService

	startup StartupReport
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
		packages[index].locales = source[index].locales
		packages[index].icon = source[index].icon
		packages[index].paused = source[index].paused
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
		if candidate.ID == provider && candidate.Active() {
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

const archiveLimit = bundles.ArchiveLimit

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
		pkg := Package{Manifest: manifest}
		err = readPackagePresentation(context.Background(), archive, &pkg)
	}
	return Candidate{Manifest: manifest, digest: digest}, err
}

func (h *Host) PrepareInstall(path string) (Candidate, error) {
	if !h.CanActivate() {
		return Candidate{}, errors.New("plugin activation is suspended in safe mode")
	}
	candidate, err := ReadPackage(path)
	if err != nil {
		return Candidate{}, err
	}
	if err := h.validateExternal(candidate.Manifest); err != nil {
		return Candidate{}, err
	}
	for _, plugin := range h.Packages() {
		if plugin.ID == candidate.ID && !plugin.Displaced {
			candidate.ExpectedGeneration = plugin.Generation
		}
	}
	return candidate, nil
}

func (h *Host) CanActivate() bool { return !h.startup.SafeMode }

func (h *Host) validateExternal(manifest sdk.Manifest) error {
	if h.reserved(manifest.ID) || slices.ContainsFunc(h.Packages(), func(pkg Package) bool { return pkg.ID == manifest.ID && pkg.Builtin }) {
		return errors.New("plugin identifier is reserved for a built-in package")
	}
	if len(manifest.Bindings) > 0 || slices.ContainsFunc(manifest.Views, func(view sdk.UIContribution) bool { return view.Kind != "collection" }) ||
		slices.ContainsFunc(manifest.Settings, func(page sdk.SettingsPage) bool { return page.Kind == "unity" }) {
		return errors.New("external package requests a reserved core binding")
	}
	if manifest.ID == "files" && slices.ContainsFunc(manifest.Views, func(view sdk.UIContribution) bool { return view.Navigation }) {
		return errors.New("external package uses a reserved workspace route")
	}
	return nil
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
	if !h.CanActivate() {
		return errors.New("plugin activation is suspended in safe mode")
	}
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
	if err := h.validateExternal(manifest); err != nil {
		return err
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
	plugin, err := h.stagePackage(archive, manifest, false, true)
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
		plugin.Enabled = previous.Enabled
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
	current := next[index]
	if current.Enabled == enabled && (!enabled || current.Active()) {
		return nil
	}
	var retired, staged CleanupRecord
	if enabled {
		if !h.CanActivate() {
			return errors.New("plugin activation is suspended in safe mode")
		}
		if !current.Builtin && current.Protocol != sdk.ProtocolVersion {
			return errors.New("plugin needs a matching SDK package")
		}
		checked, reason, notice := h.checkStartupPackage(current)
		if reason != "" {
			return fmt.Errorf("plugin activation failed: %s", reason)
		}
		if notice != nil && notice.Disposition == CandidateUnavailable {
			return fmt.Errorf("plugin activation failed: %s", notice.Reason)
		}
		if checked.InstallationID != current.InstallationID {
			retired = cleanupFor(current)
			staged = cleanupFor(checked)
		}
		checked.Problem, checked.paused = "", false
		next[index] = checked
	}
	next[index].Enabled = enabled
	next[index].Generation = rand.Text()
	if err := h.publish(next, id, retired); err != nil {
		_ = h.discard(staged)
		return err
	}
	_ = h.cleanup(retired)
	return nil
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
	if generation != "" {
		index = slices.IndexFunc(next, func(pkg Package) bool { return pkg.ID == id && pkg.Generation == generation })
	}
	if index < 0 {
		return Removal{}, errors.New("choose an installed package")
	}
	if generation != "" && next[index].Generation != generation {
		return Removal{}, errors.New("provider generation changed")
	}
	removed := next[index]
	if removed.Builtin {
		return Removal{}, errors.New("built-in plugins can only be disabled")
	}
	next = slices.Delete(next, index, index+1)
	record := cleanupFor(removed)
	if removed.Displaced {
		id = ""
	}
	if err := h.publish(next, id, record); err != nil {
		return Removal{}, err
	}
	return Removal{Removed: true, InstallationID: record.InstallationID, CleanupPending: h.cleanup(record) != nil}, nil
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
	var retired []*worker
	if id != "" {
		retired = h.retire("", id)
	}
	h.mu.Unlock()
	drain(retired)
	return nil
}

func (h *Host) save(packages []Package, revision string, cleanup []CleanupRecord) error {
	jsonData, err := json.MarshalIndent(packageRegistry{Version: registryVersion, Packages: packages, Revision: revision, Cleanup: cleanup}, "", "  ")
	if err != nil {
		return err
	}
	return library.ReplaceFile(filepath.Join(h.directory, "packages.json"), func(file *os.File) error {
		_, err := file.Write(jsonData)
		return err
	})
}

func packageIndex(packages []Package, id string) int {
	return slices.IndexFunc(packages, func(item Package) bool { return item.ID == id && !item.Displaced })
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
	if index < 0 || !h.packages[index].Active() || h.packages[index].Generation != entry.generation ||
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
	if index < 0 || !h.packages[index].Active() || !slices.Contains(h.packages[index].Actions, action) ||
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
	executable := filepath.Join(plugin.Source, filepath.FromSlash(plugin.Executables[platform()]))
	cmd := exec.CommandContext(ctx, executable)
	cmd.Dir = plugin.Source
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
	if err := cmd.Start(); err != nil {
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
	if len(manifest.Actions) == 0 {
		return nil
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
	for _, command := range manifest.Commands {
		if !slices.ContainsFunc(tools.Tools, func(tool *mcp.Tool) bool {
			return tool.Name == command.Action && tool.InputSchema != nil && tool.OutputSchema != nil
		}) {
			return fmt.Errorf("public plugin action %q requires input and output schemas", command.Action)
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
