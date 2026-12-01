package mcpcli

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/lcgamedevelop/GAsset/src/framework/remote"
)

const help = "tools [--host] | call [--host] TOOL [JSON] | help | exit"

type Target struct {
	Client    *remote.Client
	Workspace remote.Workspace
	Name      string
	Release   func()
}

type viewKey struct {
	host       remote.Identity
	workspace  string
	generation string
}

type clientView struct {
	id     string
	target Target
}

type Runner struct {
	Resolve func(context.Context) (Target, error)
	views   map[viewKey]clientView
}

func (r *Runner) Execute(ctx context.Context, line string, output io.Writer) error {
	command, rest := word(line)
	if command == "help" {
		_, err := fmt.Fprintln(output, help)
		return err
	}
	if command != "call" && command != "tools" {
		return errors.New(help)
	}
	scope, remaining := word(rest)
	onHost := scope == "--host"
	if onHost {
		rest = remaining
	}
	target, err := r.Resolve(ctx)
	if err != nil {
		return err
	}
	if target.Release != nil {
		defer target.Release()
	}
	if onHost {
		target.Workspace = remote.Workspace{}
	}
	if target.Name != "" {
		if _, err := fmt.Fprintln(output, target.Name); err != nil {
			return err
		}
	}
	if command == "tools" {
		if rest != "" {
			return errors.New(help)
		}
		tools, err := target.Client.Tools(ctx, target.Workspace)
		if err != nil {
			return err
		}
		for _, tool := range tools {
			if _, err := fmt.Fprintln(output, tool.Name); err != nil {
				return err
			}
		}
		return nil
	}
	tool, raw := word(rest)
	if tool == "" {
		return errors.New(help)
	}
	args := map[string]json.RawMessage{}
	if raw != "" && (json.Unmarshal([]byte(raw), &args) != nil || args == nil) {
		return errors.New("tool arguments must be a JSON object")
	}
	fileViewTool := strings.HasPrefix(tool, "gasset.framework.view.files.")
	if (fileViewTool || tool == "gasset.framework.view.state" || tool == "gasset.git.select_repository" ||
		tool == "gasset.git.list_repositories" || tool == "gasset.svn.select_repository" ||
		tool == "gasset.svn.list_repositories") && args["view_session_id"] == nil {
		view, err := r.view(ctx, target)
		if err != nil {
			return err
		}
		args["view_session_id"], _ = json.Marshal(view.ID)
		if args["revision"] == nil && usesFileViewRevision(tool, args) {
			args["revision"], _ = json.Marshal(view.Revision)
		}
	}
	if journaledCommand(tool) && args["request_id"] == nil {
		requestID := rand.Text()
		if _, err := fmt.Fprintf(output, "Request ID %s\n", requestID); err != nil {
			return err
		}
		args["request_id"], _ = json.Marshal(requestID)
	}
	var result json.RawMessage
	if err := target.Client.CallTool(ctx, tool, target.Workspace, args, &result); err != nil {
		return err
	}
	_, err = fmt.Fprintln(output, string(result))
	return err
}

func journaledCommand(tool string) bool {
	switch tool {
	case "gasset.git.commit", "gasset.framework.view.files.paste_confirm",
		"gasset.svn.commit", "gasset.svn.add", "gasset.svn.update", "gasset.svn.switch":
		return true
	}
	return false
}

func usesFileViewRevision(tool string, args map[string]json.RawMessage) bool {
	switch tool {
	case "gasset.framework.view.files.update", "gasset.framework.view.files.paste_preview":
		return true
	case "gasset.framework.view.files.clipboard":
		var action string
		_ = json.Unmarshal(args["action"], &action)
		return action == "copy" || action == "cut" || action == "clear"
	}
	return false
}

func word(input string) (string, string) {
	input = strings.TrimSpace(input)
	i := strings.IndexAny(input, " \t")
	if i < 0 {
		return input, ""
	}
	return input[:i], strings.TrimSpace(input[i:])
}

func (r *Runner) view(ctx context.Context, target Target) (library.LogicalView, error) {
	key := viewKey{target.Client.Identity(), target.Workspace.ID, target.Workspace.Generation}
	var view library.LogicalView
	if existing, ok := r.views[key]; ok {
		err := target.Client.CallTool(ctx, "gasset.framework.view.state", target.Workspace,
			map[string]string{"view_session_id": existing.id}, &view)
		if err == nil {
			return view, nil
		}
		if !errors.Is(err, remote.ErrStale) {
			return library.LogicalView{}, err
		}
	}
	if err := target.Client.CallTool(ctx, "gasset.framework.view.open", target.Workspace, struct{}{}, &view); err != nil {
		return library.LogicalView{}, err
	}
	if r.views == nil {
		r.views = make(map[viewKey]clientView)
	}
	r.views[key] = clientView{view.ID, target}
	return view, nil
}

func (r *Runner) Close() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	for _, view := range r.views {
		var result map[string]bool
		_ = view.target.Client.CallTool(ctx, "gasset.framework.view.close", view.target.Workspace,
			map[string]string{"view_session_id": view.id}, &result)
	}
	clear(r.views)
}
