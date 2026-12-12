package plugins

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/plugins/bundles"
	"github.com/lcgamedevelop/GAsset/src/sdk"
)

type StartupReason string

const (
	PackageUnavailable       StartupReason = "package_unavailable"
	WorkerStartFailed        StartupReason = "worker_start_failed"
	ProtocolMismatch         StartupReason = "protocol_mismatch"
	TargetMismatch           StartupReason = "target_mismatch"
	ReservedID               StartupReason = "reserved_id"
	StartupRecordUnavailable StartupReason = "startup_record_unavailable"
	RegistrySaveFailed       StartupReason = "registry_save_failed"
)

type StartupFailure struct {
	ID             string        `json:"id"`
	Name           string        `json:"name"`
	BuiltIn        bool          `json:"built_in"`
	Reason         StartupReason `json:"reason"`
	Disabled       bool          `json:"disabled"`
	InstallationID string        `json:"installation_id,omitempty"`
	Generation     string        `json:"generation"`
}

type StartupReport struct {
	SafeMode    bool             `json:"safe_mode"`
	Interrupted bool             `json:"interrupted"`
	Problem     StartupReason    `json:"problem,omitempty"`
	Failures    []StartupFailure `json:"failures,omitempty"`
	Refreshes   []RefreshNotice  `json:"refresh_notices,omitempty"`
}

type RefreshDisposition string

const (
	PreviousKept         RefreshDisposition = "previous_kept"
	CandidateUnavailable RefreshDisposition = "candidate_unavailable"
)

type RefreshNotice struct {
	ID          string             `json:"id"`
	Name        string             `json:"name"`
	Reason      StartupReason      `json:"reason"`
	Disposition RefreshDisposition `json:"disposition"`
}

func (report StartupReport) HasNotice() bool {
	return report.SafeMode || report.Problem != "" || len(report.Failures) != 0 || len(report.Refreshes) != 0
}

func (h *Host) StartupReport() StartupReport {
	report := h.startup
	report.Failures = slices.Clone(report.Failures)
	report.Refreshes = slices.Clone(report.Refreshes)
	return report
}

type startupAttempt struct {
	Pending  bool             `json:"pending"`
	Failures []StartupFailure `json:"failures,omitempty"`
}

func OpenHost(ctx context.Context, stateDir string, safeMode bool, source ...bundles.Source) (*Host, error) {
	directory, err := filepath.Abs(filepath.Join(stateDir, "providers"))
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(directory, 0o700); err != nil {
		return nil, err
	}
	host := &Host{ctx: ctx, directory: directory, workers: make(map[workerKey]*worker), closedScopes: make(map[string]bool)}
	host.unity = openUnityService(stateDir, host)
	if len(source) != 0 {
		host.bundles = source[0]
	} else {
		host.bundles, err = developmentBundles()
	}
	if err != nil {
		host.startup.Problem = PackageUnavailable
		host.startup.SafeMode = true
	}
	registry, fresh, err := host.readRegistry()
	if err != nil {
		return nil, err
	}
	previous, interrupted, err := host.readAttempt()
	host.startup.SafeMode = host.startup.SafeMode || safeMode || interrupted || err != nil
	host.startup.Interrupted = interrupted
	if err != nil {
		host.startup.Problem = StartupRecordUnavailable
	}
	packages := clonePackages(registry.Packages)
	pending := slices.Clone(registry.Cleanup)
	changed := fresh || registry.Version != registryVersion || registry.Revision == ""
	packages, changed = host.reconcileBundles(packages, fresh, registry.Version, changed)
	if fresh {
		// Give fresh built-ins stable identities before the first worker can fail.
		revision := rand.Text()
		if err := host.save(packages, revision, pending); err != nil {
			host.startup.SafeMode = true
			host.startup.Problem = RegistrySaveFailed
		} else {
			registry.Packages, registry.Revision = clonePackages(packages), revision
			changed = false
		}
	}
	attempt := startupAttempt{Pending: true}
	for _, failure := range previous.Failures {
		if index := failurePackage(packages, failure); index >= 0 {
			if packages[index].Enabled {
				disableStartupPackage(&packages[index], failure.Reason)
				changed = true
			}
			failure.Disabled = true
			attempt.Failures = append(attempt.Failures, failure)
		}
	}
	if err := host.writeAttempt(attempt); err != nil {
		host.startup.SafeMode = true
		host.startup.Problem = StartupRecordUnavailable
	}
	var staged []CleanupRecord
	committed := false
	defer func() {
		if !committed {
			for _, record := range staged {
				_ = host.discard(record)
			}
		}
	}()
	if !host.startup.SafeMode {
		uninstalled := make(map[string]bool)
		for check := range host.checkStartupPackages(packages) {
			pkg := packages[check.index]
			if check.reason == "" && check.pkg.InstallationID != pkg.InstallationID {
				staged = append(staged, cleanupFor(check.pkg))
			}
			if ctx.Err() != nil {
				continue
			}
			if check.notice != nil {
				host.startup.Refreshes = append(host.startup.Refreshes, *check.notice)
				if pkg.Source == "" && pkg.Builtin {
					uninstalled[pkg.ID] = true
					changed = true
				}
			}
			if check.reason == "" {
				packages[check.index] = check.pkg
				if check.pkg.InstallationID != pkg.InstallationID {
					if retired := cleanupFor(pkg); retired.InstallationID != "" {
						pending = append(pending, retired)
					}
					changed = true
				}
				continue
			}
			failure := StartupFailure{ID: pkg.ID, Name: pkg.Name, BuiltIn: pkg.Builtin, Reason: check.reason,
				InstallationID: pkg.InstallationID, Generation: pkg.Generation, Disabled: true}
			attempt.Failures = append(attempt.Failures, failure)
			if err := host.writeAttempt(attempt); err != nil {
				host.startup.Problem = StartupRecordUnavailable
			}
			disableStartupPackage(&packages[check.index], check.reason)
			changed = true
		}
		if err := ctx.Err(); err != nil {
			_ = host.writeAttempt(startupAttempt{Failures: attempt.Failures})
			return nil, err
		}
		packages = slices.DeleteFunc(packages, func(pkg Package) bool { return pkg.Builtin && uninstalled[pkg.ID] })
	}
	slices.SortFunc(attempt.Failures, func(a, b StartupFailure) int {
		if a.BuiltIn != b.BuiltIn {
			if a.BuiltIn {
				return -1
			}
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})
	host.startup.Failures = attempt.Failures
	revision := registry.Revision
	if changed {
		revision = rand.Text()
		if err := host.save(packages, revision, pending); err != nil {
			host.startup.Problem = RegistrySaveFailed
			host.retainPriorReplacements(packages, registry.Packages)
			packages, pending, revision = host.unsavedStartup(packages, registry)
		} else {
			committed = true
		}
	}
	slices.SortFunc(host.startup.Refreshes, func(a, b RefreshNotice) int { return strings.Compare(a.ID, b.ID) })
	if host.startup.SafeMode {
		for index := range packages {
			packages[index].paused = true
		}
	}
	host.packages, host.pending, host.revision = packages, pending, revision
	remaining := slices.DeleteFunc(slices.Clone(host.startup.Failures), func(failure StartupFailure) bool { return failure.Disabled })
	if err := host.writeAttempt(startupAttempt{Failures: remaining}); err != nil && host.startup.Problem == "" {
		host.startup.Problem = StartupRecordUnavailable
	}
	for _, record := range host.PendingCleanup() {
		_ = host.cleanup(record)
	}
	return host, nil
}

func (h *Host) readRegistry() (packageRegistry, bool, error) {
	data, err := os.ReadFile(filepath.Join(h.directory, "packages.json"))
	if errors.Is(err, os.ErrNotExist) {
		return packageRegistry{Version: registryVersion}, true, nil
	}
	if err != nil {
		return packageRegistry{}, false, err
	}
	registry, _, err := readPackageRegistry(data)
	return registry, false, err
}

func (h *Host) readAttempt() (startupAttempt, bool, error) {
	var attempt startupAttempt
	data, err := os.ReadFile(filepath.Join(h.directory, "startup.json"))
	if errors.Is(err, os.ErrNotExist) {
		return attempt, false, nil
	}
	if err == nil {
		err = json.Unmarshal(data, &attempt)
	}
	return attempt, attempt.Pending, err
}

func (h *Host) writeAttempt(attempt startupAttempt) error {
	return library.ReplaceFile(filepath.Join(h.directory, "startup.json"), func(file *os.File) error {
		return json.NewEncoder(file).Encode(attempt)
	})
}

func (h *Host) reconcileBundles(packages []Package, fresh bool, version int, changed bool) ([]Package, bool) {
	replaced := make(map[string]bool)
	for index := range packages {
		pkg := &packages[index]
		if pkg.Generation == "" {
			pkg.Generation = rand.Text()
			changed = true
		}
		if !pkg.Builtin && !pkg.Displaced {
			switch {
			case h.reserved(pkg.ID):
				replaced[pkg.ID] = pkg.Enabled
				pkg.Enabled, pkg.Displaced, pkg.Problem = false, true, ReservedID
				changed = true
			case pkg.Protocol != sdk.ProtocolVersion && pkg.Problem != ProtocolMismatch:
				pkg.Problem = ProtocolMismatch
				changed = true
			}
		}
	}
	if h.startup.SafeMode {
		return packages, changed
	}
	for _, entry := range h.bundles.Roster.Packages {
		if packageIndex(packages, entry.ID) < 0 && h.bundles.HasArchive(entry) {
			manifest := sdk.Manifest{ID: entry.ID, Name: entry.Name, Protocol: sdk.ProtocolVersion}
			packages = append(packages, Package{Manifest: manifest, Builtin: true, Enabled: fresh || version == registryVersion || replaced[entry.ID], Generation: rand.Text()})
			changed = true
		}
	}
	return packages, changed
}

type startupCheck struct {
	index  int
	pkg    Package
	reason StartupReason
	notice *RefreshNotice
}

func (h *Host) checkStartupPackages(packages []Package) <-chan startupCheck {
	// Keep ZIP extraction and handshakes independent without starting all workers at once.
	jobs := make(chan startupCheck, len(packages))
	results := make(chan startupCheck, len(packages))
	for index, pkg := range packages {
		if pkg.Active() {
			jobs <- startupCheck{index: index, pkg: pkg}
		}
	}
	close(jobs)
	var workers sync.WaitGroup
	for range min(3, len(jobs)) {
		workers.Go(func() {
			for check := range jobs {
				if h.ctx.Err() != nil {
					return
				}
				check.pkg, check.reason, check.notice = h.checkStartupPackage(check.pkg)
				results <- check
			}
		})
	}
	go func() {
		workers.Wait()
		close(results)
	}()
	return results
}

func (h *Host) checkStartupPackage(pkg Package) (Package, StartupReason, *RefreshNotice) {
	var notice *RefreshNotice
	if entry, found := h.officialEntry(pkg.ID); pkg.Builtin && found {
		candidate := openBundle(h.bundles, entry)
		if candidate.err == nil && (pkg.Source == "" || pkg.BundleDigest != candidate.digest) {
			staged, err := h.stagePackage(candidate.archive, candidate.manifest, true, true)
			if err == nil {
				staged.BundleDigest = candidate.digest
				return staged, "", nil
			}
			candidate.err = err
		}
		if candidate.err != nil && (!errors.Is(candidate.err, fs.ErrNotExist) || pkg.Source == "") {
			notice = &RefreshNotice{ID: pkg.ID, Name: pkg.Name, Reason: startupErrorReason(candidate.err), Disposition: CandidateUnavailable}
		}
	}
	if pkg.Builtin && pkg.Source == "" {
		if notice == nil {
			notice = &RefreshNotice{ID: pkg.ID, Name: pkg.Name, Reason: PackageUnavailable, Disposition: CandidateUnavailable}
		}
		return pkg, "", notice
	}
	reason := h.validateInstalled(&pkg)
	if notice != nil && reason == "" {
		notice.Disposition = PreviousKept
	}
	return pkg, reason, notice
}

func (h *Host) validateInstalled(pkg *Package) StartupReason {
	if pkg.Protocol != sdk.ProtocolVersion {
		return ProtocolMismatch
	}
	if err := h.loadInstalled(pkg); err != nil {
		return PackageUnavailable
	}
	if err := h.probe(*pkg); err != nil {
		return WorkerStartFailed
	}
	return ""
}

func (h *Host) retainPriorReplacements(attempted, saved []Package) {
	for index, replacement := range attempted {
		prior := packageIndex(saved, replacement.ID)
		if prior < 0 || !replacement.Builtin || replacement.InstallationID == saved[prior].InstallationID {
			continue
		}
		previous := saved[prior]
		if previous.Source != "" && h.validateInstalled(&previous) == "" {
			attempted[index] = previous
			h.startup.Refreshes = append(h.startup.Refreshes, RefreshNotice{ID: previous.ID, Name: previous.Name,
				Reason: RegistrySaveFailed, Disposition: PreviousKept})
		}
	}
}

func disableStartupPackage(pkg *Package, reason StartupReason) {
	pkg.Enabled, pkg.Problem, pkg.Generation = false, reason, rand.Text()
}

func failurePackage(packages []Package, failure StartupFailure) int {
	return slices.IndexFunc(packages, func(pkg Package) bool {
		return pkg.ID == failure.ID && pkg.Builtin == failure.BuiltIn && pkg.InstallationID == failure.InstallationID &&
			(pkg.Generation == failure.Generation || !pkg.Enabled)
	})
}

func (h *Host) unsavedStartup(attempted []Package, registry packageRegistry) ([]Package, []CleanupRecord, string) {
	packages := clonePackages(registry.Packages)
	for index := range packages {
		packages[index].paused = packages[index].Enabled
	}
	for _, pkg := range attempted {
		index := slices.IndexFunc(packages, func(prior Package) bool {
			return prior.ID == pkg.ID && prior.Builtin == pkg.Builtin && prior.InstallationID == pkg.InstallationID
		})
		if index >= 0 {
			packages[index].resourceIcons, packages[index].locales, packages[index].icon = pkg.resourceIcons, pkg.locales, pkg.icon
			packages[index].Problem = pkg.Problem
			packages[index].paused = !pkg.Active() && packages[index].Enabled
		} else if pkg.Source == "" {
			pkg.paused, pkg.Enabled = true, true
			packages = append(packages, pkg)
		}
	}
	for index, failure := range h.startup.Failures {
		if previous := failurePackage(registry.Packages, failure); previous < 0 || registry.Packages[previous].Enabled {
			h.startup.Failures[index].Disabled = false
		}
	}
	for index := range packages {
		if packages[index].Protocol != sdk.ProtocolVersion || !packages[index].Builtin && h.reserved(packages[index].ID) {
			packages[index].paused = true
		}
	}
	return packages, slices.Clone(registry.Cleanup), registry.Revision
}
