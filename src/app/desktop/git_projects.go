package desktop

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/plugins/builtin/gitproject"
)

type gitRegistration struct {
	scope     gitScope
	workspace string
	root      string
	path      string
	open      bool
	checking  bool
	saving    bool
	operation context.CancelFunc
	candidate gitproject.Candidate
	problem   string
	discovery *gitRegistrationDiscovery
}

type gitRegistrationDiscovery struct {
	repositories []gitproject.Discovered
	selected     map[string]bool
	unreadable   int
	list         ui.ListState
	problems     map[gitproject.Backend]string
}

func versionControlBackendName(backend gitproject.Backend) string {
	if backend == gitproject.SVN {
		return "SVN"
	}
	return "Git"
}

func registrationKey(candidate gitproject.Candidate) string {
	return string(candidate.Backend) + ":" + candidate.Identity
}

func (d *Desktop) gitWorkspaceName(scope gitScope) string {
	if scope.Session != nil {
		if workspace, ok := d.workspaceByID(scope.Session.Workspace.ID); ok {
			return workspace.Name
		}
		return scope.Session.Workspace.Name
	}
	if scope.Site != "" {
		return scope.Site + " / " + scope.Workspace.Name
	}
	return scope.Workspace.Name
}

func (d *Desktop) gitProjectsPage(c *ui.Context, width, headerHeight, gap float32) {
	name := d.gitWorkspaceName(d.git.scope)
	colors := paletteColors(c)
	ui.Column(c.Key("git-projects")).Fill().MinWidth(0).MinHeight(0).Gap(gap).Children(func() {
		ui.Row(c.Key("git-projects-header")).MinHeight(32).FillWidth().Shrink(0).Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
			ui.Row(c).Basis(0).Grow(1).MinWidth(0).Clip().Height(28).Padding(0, 6).Gap(8).AlignItems(ui.Center).Children(func() {
				d.applicationIcon(c, "git", 16)
				ui.Text(c, gitLabel(c, "projects")).Bold().SingleLine().MinWidth(0)
				ui.Text(c, name).TextColor(colors.muted).SingleLine().MinWidth(0).Tooltip(name)
			})
			d.iconRow(c.Key("git-add"), gitLabel(c, "add_project"), "plus", false, false).
				Height(28).Padding(0, 8).Radius(4).Border(1, colors.divider).Shrink(0).
				Disabled(d.git.scope.ReadOnly && !d.git.scope.svn.register).OnClick(d.addGitProject)
		})
		if d.git.scope.ReadOnly && !d.git.scope.svn.register {
			ui.Text(c, gitLabel(c, "readonly")).Padding(2, 8).TextColor(colors.muted)
		}
		workspaceFrame(c, ui.Column(c)).FillWidth().Grow(1).Children(func() {
			if len(d.git.list.Repositories) == 0 {
				ui.Column(c).Fill().MinHeight(0).Center().Padding(8).Gap(6).Children(func() {
					message := gitLabel(c, "empty_projects")
					if d.git.busy {
						message = gitLabel(c, "reading")
					} else if d.git.message != "" || d.git.svn.problem != "" {
						message = gitError(c, d.git.message, false)
						if message == "" {
							message = "SVN · " + gitError(c, d.git.svn.problem, false)
						}
						ui.Button(c, gitLabel(c, "retry")).OnClick(d.loadGitProjects)
					}
					ui.Text(c, message).Wrap().TextColor(colors.muted)
				})
				return
			}
			nameWidth := min(318, max(72, width*0.30))
			ui.Row(c).Height(headerHeight).FillWidth().Shrink(0).Padding(0, 8).Gap(4).
				AlignItems(ui.Center).Background(colors.raised).BorderWidth(0, 0, 1, 0).BorderColor(colors.divider).
				Children(func() {
					ui.Text(c, gitLabel(c, "project_name")).Width(nameWidth).Padding(0, 6).Shrink(0).SingleLine().
						FontWeight(600).TextColor(colors.muted)
					ui.Text(c, gitLabel(c, "backend")).Width(62).Shrink(0).SingleLine().FontWeight(600).TextColor(colors.muted)
					ui.Text(c, gitLabel(c, "repository_root")).Grow(1).MinWidth(0).SingleLine().
						FontWeight(600).TextColor(colors.muted)
				})
			ui.Scroll(c.Key("git-repositories")).FillWidth().Grow(1).MinHeight(0).Children(func() {
				for _, repository := range d.git.list.Repositories {
					d.gitProjectRow(c.Key(repository.ID), repository, nameWidth)
				}
			})
			if d.git.message != "" {
				ui.Text(c, gitError(c, d.git.message, false)).Padding(8).Wrap()
			}
			if d.git.svn.problem != "" {
				ui.Text(c, "SVN · "+gitError(c, d.git.svn.problem, false)).Padding(8).Wrap()
			}
		})
	})
}

func (d *Desktop) gitProjectRow(c *ui.Context, repository gitproject.Registered, nameWidth float32) {
	colors := paletteColors(c)
	selected := d.git.list.Selected == repository.ID
	nameInk, pathInk := colors.text, colors.muted
	if !repository.Available {
		nameInk, pathInk = colors.disabled, colors.disabled
	}
	row := ui.Row(c).FillWidth().Height(max(34, c.Theme().FontSize+12)).Padding(0, 8).Gap(4).AlignItems(ui.Center).
		BorderWidth(0, 0, 1, 0).BorderColor(colors.divider)
	if selected {
		row.Background(colors.selected)
	}
	row.Children(func() {
		shellRowWithIcon(c.Key("git-open-project"), repository.Name, selected, nameInk, func() { d.applicationIcon(c, "git", 16) }).
			Width(nameWidth).MinWidth(0).Shrink(1).Clip().Radius(4).Tooltip(repository.Name).
			DimDisabled(false).Disabled(d.git.busy || !repository.Available).OnClick(func() { d.openGitRepository(repository) })
		ui.Text(c, versionControlBackendName(repository.Backend)).Width(62).Shrink(0).SingleLine().TextColor(pathInk)
		location := repository.RootPath
		if location == "" {
			location = repository.RelativePath
		}
		ui.Text(c, location).SingleLine().Grow(1).MinWidth(0).TextColor(pathInk).Tooltip(location)
		if !repository.Available {
			message := gitError(c, repository.Error, false)
			ui.Text(c, message).SingleLine().MinWidth(0).Shrink(1).TextColor(colors.muted).Tooltip(message)
			diagramTextButton(c, "git-retry", gitLabel(c, "retry"), d.git.busy).OnClick(d.loadGitProjects)
		}
		actions := fmt.Sprintf(gitLabel(c, "project_actions"), repository.Name)
		readOnly := d.git.scope.ReadOnly
		if repository.Backend == gitproject.SVN {
			readOnly = !d.git.scope.svn.remove
		}
		shellRow(c.Key("git-project-menu"), "…", nil, false).Size(28, 28).Shrink(0).Justify(ui.Center).
			Label(actions).Tooltip(actions).Disabled(d.git.busy || readOnly).
			PopoverMenuButton(func(menu *ui.Menu) {
				if menu.Item(gitLabel(c, "remove_project")).ID("remove").Chosen() {
					d.removeGitRepository(repository)
				}
			})
	})
}

func (d *Desktop) gitDirectoryAction(c *ui.Context, menu *ui.Menu, pane *browser, root, relative string) {
	if run := d.gitDirectoryCommand(pane, root, relative); run != nil &&
		menu.Item(gitLabel(c, "add_project")).ID("git-add-project").Chosen() {
		run()
	}
}

func (d *Desktop) gitDirectoryCommand(pane *browser, root, relative string) func() {
	session := d.paneSession(pane)
	if session == nil || root == "" {
		return nil
	}
	if _, available := d.providers.Find(gitproject.ProviderID); available {
		return func() { d.beginGitRegistration(session, root, relative) }
	}
	return nil
}

func (d *Desktop) addGitProject() {
	scope := d.git.scope
	if !d.git.show || !scope.assigned() || scope.ReadOnly && !scope.svn.register || d.closing || d.git.registration != nil && d.git.registration.saving {
		return
	}
	if scope.Session != nil || scope.BatchRegistration || scope.svn.batch {
		d.closeGitRegistration()
		draft := &gitRegistration{
			scope: scope, workspace: d.gitWorkspaceName(scope), open: true,
			discovery: &gitRegistrationDiscovery{selected: make(map[string]bool)},
		}
		d.git.registration = draft
		d.loadGitRegistration(draft)
		return
	}
	if view, ok := d.remote.views[d.remote.active]; ok && view.root.ID != "" {
		d.beginGitScopeRegistration(scope, d.gitWorkspaceName(scope), view.root.ID, view.directory)
	}
}

func (d *Desktop) beginGitRegistration(session *library.Session, root, path string) {
	owner, ok := d.providers.Find(gitproject.ProviderID)
	if !ok || session == nil || session.Context.Err() != nil {
		return
	}
	name := session.Workspace.Name
	if workspace, ok := d.workspaceByID(session.Workspace.ID); ok {
		name = workspace.Name
	}
	d.beginGitScopeRegistration(gitScope{mcpTarget: mcpTarget{Session: session}, Generation: owner.Generation,
		svn: localSVNCapabilities(owner.Actions)}, name, root, path)
}

func (d *Desktop) beginGitScopeRegistration(scope gitScope, name, root, path string) {
	if scope.ReadOnly && !scope.svn.register || root == "" || d.git.registration != nil && d.git.registration.saving {
		return
	}
	d.closeGitRegistration()
	if path == "" {
		path = "."
	}
	draft := &gitRegistration{
		scope:     scope,
		workspace: name, root: root, path: path, open: true,
	}
	if scope.svn.register {
		draft.discovery = &gitRegistrationDiscovery{selected: make(map[string]bool)}
	}
	d.git.registration = draft
	d.loadGitRegistration(draft)
}

func (d *Desktop) closeGitRegistration() {
	if draft := d.git.registration; draft != nil {
		if !draft.saving && draft.operation != nil {
			draft.operation()
		}
		d.git.registration = nil
	}
}

func (d *Desktop) loadGitRegistration(draft *gitRegistration) {
	if draft.checking || draft.saving {
		return
	}
	draft.candidate, draft.problem = gitproject.Candidate{}, ""
	draft.checking = true
	ctx, cancel := context.WithCancel(draft.scope.context(d.context))
	draft.operation = cancel
	scope, root, path, discovery := draft.scope, draft.root, draft.path, draft.discovery
	go func() {
		defer cancel()
		var candidate gitproject.Candidate
		var page gitproject.DiscoveryPage
		var problems map[gitproject.Backend]string
		client, closeClient, err := scope.connect(ctx, d.localMCP)
		defer closeClient()
		if err == nil {
			if discovery != nil {
				page, problems = discoverVersionControl(ctx, client, scope, root, path)
			} else {
				inspectCtx, stop := context.WithTimeout(ctx, 10*time.Second)
				candidate, err = client.Inspect(inspectCtx, root, path)
				stop()
			}
		}
		d.window.Update(func() {
			if d.closing || d.git.registration != draft || !draft.open {
				return
			}
			draft.operation, draft.checking, draft.candidate = nil, false, candidate
			if err != nil {
				draft.problem = err.Error()
			} else if discovery != nil {
				selected := make(map[string]bool)
				for _, repository := range page.Repositories {
					key := registrationKey(repository.Candidate)
					if !repository.Registered && (discovery.selected[key] || root != "" && len(page.Repositories) == 1) {
						selected[key] = true
					}
				}
				discovery.repositories, discovery.selected, discovery.unreadable = page.Repositories, selected, page.Unreadable
				discovery.problems = problems
			}
		})
	}()
}

func discoverVersionControl(ctx context.Context, client gitproject.Client, scope gitScope, root, path string) (gitproject.DiscoveryPage, map[gitproject.Backend]string) {
	var result gitproject.DiscoveryPage
	problems := make(map[gitproject.Backend]string)
	for _, backend := range []gitproject.Backend{gitproject.Git, gitproject.SVN} {
		if backend == gitproject.SVN && !(root != "" && scope.svn.register || root == "" && scope.svn.batch) ||
			backend == gitproject.Git && (scope.ReadOnly || root == "" && scope.Session == nil && !scope.BatchRegistration) {
			continue
		}
		client.Backend = backend
		if root == "" {
			page, err := client.Discover(ctx)
			if err != nil {
				problems[backend] = err.Error()
				continue
			}
			result.Repositories = append(result.Repositories, page.Repositories...)
			result.Unreadable += page.Unreadable
			continue
		}
		candidate, err := client.Inspect(ctx, root, path)
		if errors.Is(err, gitproject.ErrNotRepository) {
			continue
		}
		if err != nil {
			problems[backend] = err.Error()
			continue
		}
		saved, err := client.List(ctx)
		if err != nil {
			problems[backend] = err.Error()
		}
		registered := slices.ContainsFunc(saved.Repositories, func(project gitproject.Registered) bool {
			return project.Identity == candidate.Identity
		})
		result.Repositories = append(result.Repositories, gitproject.Discovered{Candidate: candidate, Registered: registered})
	}
	return result, problems
}

func (draft *gitRegistration) selectionCount() int {
	if draft.discovery != nil {
		return len(draft.discovery.selected)
	}
	if draft.candidate.Identity != "" {
		return 1
	}
	return 0
}

func (d *Desktop) saveGitRegistration(draft *gitRegistration) {
	if draft.saving || draft.checking || draft.selectionCount() == 0 ||
		draft.discovery == nil && draft.problem != "" {
		return
	}
	draft.saving = true
	expected := draft.candidate
	var selected []gitproject.Candidate
	if discovery := draft.discovery; discovery != nil {
		selected = make([]gitproject.Candidate, 0, len(discovery.selected))
		for _, repository := range discovery.repositories {
			if discovery.selected[registrationKey(repository.Candidate)] {
				selected = append(selected, repository.Candidate)
			}
		}
	}
	go func() {
		ctx, cancel := context.WithTimeout(draft.scope.context(d.context), 35*time.Second)
		defer cancel()
		client, closeClient, err := draft.scope.connect(ctx, d.localMCP)
		defer closeClient()
		added := make(map[string]bool)
		if err == nil {
			if selected != nil {
				for _, backend := range []gitproject.Backend{gitproject.Git, gitproject.SVN} {
					client.Backend = backend
					group := make([]gitproject.Candidate, 0, len(selected))
					for _, candidate := range selected {
						if candidate.Backend == backend {
							group = append(group, candidate)
						}
					}
					if len(group) == 0 {
						continue
					}
					var failure error
					if draft.root != "" && len(group) == 1 {
						candidate := group[0]
						_, failure = client.Register(ctx, candidate.RootID, candidate.RelativePath, candidate)
					} else {
						_, failure = client.RegisterMany(ctx, group)
					}
					if failure != nil {
						err = errors.Join(err, failure)
						continue
					}
					for _, candidate := range group {
						added[registrationKey(candidate)] = true
					}
				}
			} else {
				_, err = client.Register(ctx, expected.RootID, expected.RelativePath, expected)
			}
		}
		d.window.Update(func() {
			if d.closing || d.git.registration != draft {
				return
			}
			draft.saving = false
			if err != nil {
				draft.problem = err.Error()
				if discovery := draft.discovery; discovery != nil {
					for i := range discovery.repositories {
						repository := &discovery.repositories[i]
						key := registrationKey(repository.Candidate)
						if added[key] {
							repository.Registered = true
							delete(discovery.selected, key)
						}
					}
					if len(added) > 0 && d.git.show && d.git.scope == draft.scope {
						d.loadGitProjects()
					}
				}
				return
			}
			d.closeGitRegistration()
			if d.git.show && d.git.scope == draft.scope {
				d.loadGitProjects()
			}
		})
	}()
}

func (d *Desktop) gitRegistrationDialog(c *ui.Context) {
	draft := d.git.registration
	if draft == nil {
		return
	}
	colors := paletteColors(c)
	ui.Modal(c.Key("git-registration"), &draft.open, func() {
		windowWidth, _ := c.Size()
		width := float32(510)
		if draft.discovery != nil {
			width = 650
		}
		ui.Column(c).Width(min(width, max(0, windowWidth-32))).Padding(20).Gap(12).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
				ui.Text(c, gitLabel(c, "add_project")).FontSize(15).Bold().Grow(1)
				d.settingsActionIcon(c.Key("git-dismiss"), "close", gitLabel(c, "cancel")).
					Disabled(draft.saving).OnClick(d.closeGitRegistration)
			})
			gitRegistrationValue(c, gitLabel(c, "workspace"), draft.workspace)
			if draft.discovery != nil {
				gitDiscoveryList(c, draft)
				if len(draft.discovery.problems) != 0 {
					label := "retry_discovery"
					if draft.root != "" {
						label = "retry_inspection"
					}
					ui.Button(c.Key("git-retry-scan"), gitLabel(c, label)).Disabled(draft.saving || draft.checking).
						OnClick(func() { d.loadGitRegistration(draft) })
				}
			} else if draft.checking {
				ui.Text(c, gitLabel(c, "inspecting")).TextColor(colors.muted)
			} else if draft.candidate.Identity != "" {
				gitRegistrationValue(c, gitLabel(c, "project_name"), draft.candidate.Name)
				gitRegistrationValue(c, gitLabel(c, "repository_root"), draft.candidate.RelativePath)
			}
			if draft.problem != "" {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
					ui.Text(c, gitError(c, draft.problem, true)).Wrap().Grow(1).TextColor(c.Theme().Danger)
					if draft.problem == string(gitproject.ErrSelectionTooLarge) {
						return
					}
					label := "retry_inspection"
					if draft.discovery != nil {
						label = "retry_discovery"
					}
					ui.Button(c.Key("git-retry-registration"), gitLabel(c, label)).OnClick(func() { d.loadGitRegistration(draft) })
				})
			}
			ui.Divider(c)
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				if draft.saving {
					ui.Text(c, gitLabel(c, "saving_registration")).Wrap().TextColor(colors.muted)
				} else if draft.discovery != nil && !draft.checking && len(draft.discovery.repositories) > 0 {
					ui.Text(c, fmt.Sprintf(gitLabel(c, "selected_projects"), draft.selectionCount())).Wrap().TextColor(colors.muted)
				}
				ui.Spacer(c)
				ui.Button(c.Key("git-cancel-registration"), gitLabel(c, "cancel")).Disabled(draft.saving).OnClick(d.closeGitRegistration)
				ui.PrimaryButton(c.Key("git-confirm-add"), gitLabel(c, "add")).
					Disabled(draft.saving || draft.checking || draft.selectionCount() == 0 || draft.discovery == nil && draft.problem != "").
					OnClick(func() { d.saveGitRegistration(draft) })
			})
		})
	})
	if !draft.open {
		if draft.saving {
			draft.open = true
		} else {
			d.closeGitRegistration()
		}
	}
}

func gitDiscoveryList(c *ui.Context, draft *gitRegistration) {
	colors := paletteColors(c)
	if draft.checking {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Spinner(c).Size(16, 16).Label(gitLabel(c, "scanning_worktrees"))
			ui.Text(c, gitLabel(c, "scanning_worktrees")).Wrap().TextColor(colors.muted)
		})
		return
	}
	discovery := draft.discovery
	if len(discovery.repositories) == 0 {
		if draft.problem == "" {
			label := "no_worktrees"
			if discovery.unreadable > 0 {
				label = "no_readable_worktrees"
			}
			ui.Text(c, gitLabel(c, label)).Wrap().TextColor(colors.muted)
		}
	} else {
		_, height := c.Size()
		rowHeight := max(50, c.Theme().FontSize*2+18)
		discovery.list.RowHeight = rowHeight
		discovery.list.Key = func(index int) any { return registrationKey(discovery.repositories[index].Candidate) }
		ui.List(c.Key("git-discovered-worktrees"), &discovery.list, len(discovery.repositories), func(index int) {
			repository := discovery.repositories[index]
			key := registrationKey(repository.Candidate)
			checked := repository.Registered || discovery.selected[key]
			ui.Column(c.Key(key)).Height(rowHeight).FillWidth().Padding(3, 10).
				Justify(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(colors.divider).Children(func() {
				ui.Row(c).FillWidth().MinWidth(0).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Checkbox(c.Key("git-pick-worktree"), &checked, repository.Name).Grow(1).MinWidth(0).
						Tooltip(repository.Name).Disabled(repository.Registered || draft.saving).OnClick(func() {
						if checked {
							discovery.selected[key] = true
						} else {
							delete(discovery.selected, key)
						}
						if draft.problem == string(gitproject.ErrSelectionTooLarge) {
							draft.problem = ""
						}
					})
					ui.Text(c, versionControlBackendName(repository.Backend)).SingleLine().TextColor(colors.muted)
					if repository.Registered {
						ui.Text(c, gitLabel(c, "registered_project")).SingleLine().TextColor(colors.muted)
					}
				})
				ui.Text(c, repository.RootPath).Padding(0, 24).FillWidth().MinWidth(0).SingleLine().
					TextColor(colors.muted).Tooltip(repository.RootPath)
			})
		}).FillWidth().Height(min(float32(len(discovery.repositories))*rowHeight, 310, max(rowHeight, height-245))).
			Border(1, colors.divider).Radius(4)
	}
	if discovery.unreadable > 0 {
		ui.Text(c, fmt.Sprintf(gitLabel(c, "unreadable_directories"), discovery.unreadable)).Wrap().TextColor(colors.muted)
	}
	for _, backend := range []gitproject.Backend{gitproject.Git, gitproject.SVN} {
		if problem := discovery.problems[backend]; problem != "" {
			ui.Row(c.Key(string(backend))).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Text(c, versionControlBackendName(backend)+" · "+gitError(c, problem, true)).Wrap().Grow(1)
			})
		}
	}
}

func gitRegistrationValue(c *ui.Context, label, value string) {
	ui.Row(c).AlignItems(ui.Center).FillWidth().Gap(8).Children(func() {
		ui.Text(c, label).Width(96).TextColor(c.Theme().TextMuted).Wrap()
		ui.Scroll(c).MaxHeight(64).Grow(1).MinWidth(0).Children(func() {
			ui.Text(c, value).FillWidth().Wrap()
		})
	})
}
