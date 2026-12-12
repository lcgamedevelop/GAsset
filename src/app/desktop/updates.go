package desktop

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/automation"
	"github.com/lcgamedevelop/GAsset/src/framework/host"
)

const (
	updateUnavailable = "unavailable"
	updateIdle        = "idle"
	updateChecking    = "checking"
	updateCurrent     = "current"
	updateAvailable   = "available"
	updateInstalling  = "installing"
	updateRestart     = "restart_required"
	updateFailed      = "failed"
)

var errUpdateExecutableName = errors.New("the executable must retain its packaged name")

type desktopUpdateState struct {
	status      automation.DesktopUpdateStatus
	candidate   *mygo.Update
	done        chan struct{}
	installLock *os.File
	restart     bool
	rename      bool
}

func desktopApplicationName() string {
	if mygo.App.IsPackaged() {
		return mygo.App.Name()
	}
	return "GAsset"
}

func (d *Desktop) initializeUpdates(executable string) {
	mygo.Updater.SetPrereleases(desktopApplicationName() == "GAsset Dev")
	d.updates.status = automation.DesktopUpdateStatus{CurrentVersion: mygo.App.Version(), Phase: updateUnavailable}
	go func() {
		err := desktopUpdateAvailability(executable, d.runtime.Installation)
		d.window.Update(func() {
			if d.closing {
				return
			}
			state := &d.updates
			state.rename = errors.Is(err, errUpdateExecutableName)
			if err == nil {
				state.status.Enabled, state.status.Phase = true, updateIdle
			} else {
				state.status.Error = err.Error()
			}
		})
	}()
}

func desktopUpdateAvailability(executable string, installation *host.Installation) error {
	if (runtime.GOOS != "windows" && runtime.GOOS != "darwin") || installation == nil || !mygo.Updater.Enabled() {
		return mygo.ErrUpdatesDisabled
	}
	if runtime.GOOS == "windows" {
		name := desktopApplicationName() + ".exe"
		if !strings.EqualFold(filepath.Base(executable), name) || !strings.EqualFold(filepath.Base(installation.Executable()), name) {
			return fmt.Errorf("%w: use %s", errUpdateExecutableName, name)
		}
	}
	return nil
}

func (d *Desktop) requestUpdateCheck() error {
	state := &d.updates
	if d.closing || state.status.Phase == updateInstalling || state.status.Phase == updateRestart {
		return errors.New("the application is closing or installing an update")
	}
	if !state.status.Enabled {
		return mygo.ErrUpdatesDisabled
	}
	if state.status.Phase == updateChecking {
		return nil
	}
	state.candidate = nil
	state.status.Phase, state.status.Error = updateChecking, ""
	state.status.AvailableVersion, state.status.Notes = "", ""
	state.status.Downloaded, state.status.Total = 0, 0
	done := make(chan struct{})
	state.done = done
	go func() {
		defer close(done)
		ctx, cancel := context.WithTimeout(d.context, 30*time.Second)
		defer cancel()
		candidate, err := mygo.Updater.Check(ctx)
		d.window.Update(func() {
			if d.closing {
				return
			}
			state.done = nil
			state.candidate = candidate
			switch {
			case err != nil:
				state.status.Phase, state.status.Error = updateFailed, err.Error()
			case candidate == nil:
				state.status.Phase = updateCurrent
			default:
				state.status.Phase = updateAvailable
				state.status.AvailableVersion, state.status.Notes = candidate.Version, candidate.Notes
			}
		})
	}()
	return nil
}

func (d *Desktop) prepareUpdateInstall(version string) (func(), error) {
	state := &d.updates
	if d.closing || state.status.Phase == updateChecking || state.status.Phase == updateInstalling {
		return nil, errors.New("the application is closing or an update operation is already running")
	}
	if !state.status.Enabled || state.candidate == nil || version != state.candidate.Version {
		return nil, errors.New("the requested version does not match an available update")
	}
	if d.palettes.writeDone != nil || d.palettes.discard || d.palettes.editor != nil && d.palettes.editor.dirty() {
		return nil, errors.New("save or discard the palette draft before installing the update")
	}
	if state.status.Phase == updateRestart {
		return func() { d.window.Update(d.restartUpdatedApplication) }, nil
	}

	candidate := state.candidate
	state.status.Phase, state.status.Error = updateInstalling, ""
	state.status.Downloaded, state.status.Total = 0, 0
	return func() {
		d.window.Update(func() {
			if d.closing || state.done != nil || state.status.Phase != updateInstalling {
				return
			}
			done := make(chan struct{})
			state.done = done
			go d.installCheckedUpdate(candidate, done)
		})
	}, nil
}

func (d *Desktop) installCheckedUpdate(candidate *mygo.Update, done chan struct{}) {
	defer close(done)
	var lastReport time.Time
	guard, err := d.runtime.Installation.Install(func() error {
		return candidate.Install(d.context, func(downloaded, total int64) {
			now := time.Now()
			if downloaded < total && now.Sub(lastReport) < 100*time.Millisecond {
				return
			}
			lastReport = now
			d.window.Update(func() {
				if !d.closing && d.updates.status.Phase == updateInstalling {
					d.updates.status.Downloaded, d.updates.status.Total = downloaded, total
				}
			})
		})
	})
	if err != nil {
		d.updateInstallFailed(err)
		return
	}
	d.window.Update(func() {
		// Keep ownership until the process exits. MyGo swaps a staged macOS bundle
		// during restart, after this host has released its workspace state.
		d.updates.installLock = guard
		d.updates.status.Phase = updateRestart
		d.restartUpdatedApplication()
	})
}

func (d *Desktop) updateInstallFailed(err error) {
	d.window.Update(func() {
		d.updates.done = nil
		if !d.closing {
			d.updates.status.Phase, d.updates.status.Error = updateFailed, err.Error()
		}
	})
}

func (d *Desktop) restartUpdatedApplication() {
	if d.closing || d.updates.status.Phase != updateRestart {
		return
	}
	d.leavePaletteEditor(func() {
		d.updates.restart = true
		d.shutdown()
	})
}

func (d *Desktop) onUpdateThread(ctx context.Context, command func() error) (automation.DesktopUpdateStatus, error) {
	var status automation.DesktopUpdateStatus
	err := errors.New("the desktop application is closing")
	mygo.RunOnMain(func() {
		if ctx.Err() != nil {
			err = ctx.Err()
			return
		}
		if d.closing || d.window == nil {
			return
		}
		err = command()
		status = d.updates.status
		d.window.Invalidate()
	})
	return status, err
}

func (d *Desktop) UpdateStatus(ctx context.Context) (automation.DesktopUpdateStatus, error) {
	return d.onUpdateThread(ctx, func() error { return nil })
}

func (d *Desktop) CheckForUpdates(ctx context.Context) (automation.DesktopUpdateStatus, error) {
	return d.onUpdateThread(ctx, d.requestUpdateCheck)
}

func (d *Desktop) PrepareUpdateInstall(ctx context.Context, version string) (automation.DesktopUpdateStatus, func(), error) {
	var start func()
	status, err := d.onUpdateThread(ctx, func() error {
		var err error
		start, err = d.prepareUpdateInstall(version)
		return err
	})
	return status, start, err
}

func (d *Desktop) softwareUpdateSettings(c *ui.Context) {
	state := &d.updates
	status := state.status
	if status.Phase == "" {
		return
	}
	label := func(key string) string { return settingsLabel(c, "updates."+key) }
	heading := ui.Column(c.Key("section")).FillWidth().MinWidth(0)
	if d.pluginUI.settings.focusedField == "software_updates" {
		heading.Background(paletteColors(c).selected)
	}
	heading.Children(func() { settingsSectionHeading(c, label("section")) })
	d.revealSetting("software_updates", heading)
	ui.Column(c.Key("status")).FillWidth().MinWidth(0).Padding(8, settingsFormInset).Gap(8).Children(func() {
		ui.Text(c, label("current_version")+" "+status.CurrentVersion).Wrap()
		phase := status.Phase
		if state.rename {
			phase = "rename"
		}
		if phase != updateIdle {
			message := label(phase)
			switch phase {
			case "rename":
				message = fmt.Sprintf(message, desktopApplicationName()+".exe")
			case updateAvailable, updateRestart:
				message += " " + status.AvailableVersion
			case updateInstalling:
				if status.Total > 0 {
					message += " · " + byteSize(status.Downloaded) + " / " + byteSize(status.Total)
				}
			}
			ui.Text(c, message).Wrap().TextColor(paletteColors(c).muted)
		}
		if phase == updateInstalling {
			progress := -1.0
			if status.Total > 0 {
				progress = float64(status.Downloaded) / float64(status.Total)
			}
			ui.Progress(c.Key("progress"), progress).FillWidth().Label(label("installing"))
		}
		if status.Error != "" && status.Phase == updateFailed {
			ui.Text(c, status.Error).Wrap().TextColor(c.Theme().Danger)
		}
		if status.Notes != "" && status.Phase == updateAvailable {
			ui.Text(c, status.Notes).Wrap()
		}
		settingsActionRow(c.Key("actions"), func() {
			busy := status.Phase == updateChecking || status.Phase == updateInstalling
			checkLabel := label("check")
			if status.Phase == updateFailed {
				checkLabel = label("retry")
			}
			settingsFlatButton(c.Key("check"), checkLabel, nil).
				Disabled(!status.Enabled || busy || status.Phase == updateRestart || d.closing).
				OnClick(func() { _ = d.requestUpdateCheck() })
			if state.candidate != nil && !busy {
				installLabel := label("install")
				if status.Phase == updateRestart {
					installLabel = label("restart")
				}
				settingsPrimaryButton(c.Key("install"), installLabel).Disabled(d.closing).OnClick(func() {
					d.leavePaletteEditor(func() {
						start, err := d.prepareUpdateInstall(status.AvailableVersion)
						if err == nil {
							start()
						}
					})
				})
			}
		})
	})
}
