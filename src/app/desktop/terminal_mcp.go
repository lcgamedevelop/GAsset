package desktop

import (
	"context"
	"errors"

	"github.com/lcgamedevelop/GAsset/src/app/mcpcli"
)

func (d *Desktop) resolveTerminalMCP(ctx context.Context) (mcpcli.Target, error) {
	type selected struct {
		target mcpTarget
		title  string
		closed bool
	}
	current := make(chan selected, 1)
	d.window.Update(func() {
		if d.closing {
			current <- selected{closed: true}
			return
		}
		if view, ok := d.remote.views[d.remote.active]; ok {
			target := mcpTarget{Connection: d.remote.connections[view.profile.ID].client, Workspace: view.workspace}
			current <- selected{target: target, title: view.profile.Name + " / " + view.workspace.Name, closed: !target.assigned()}
			return
		}
		value := selected{target: mcpTarget{Session: d.session}}
		if d.session != nil {
			value.title = d.session.Workspace.Name
		}
		current <- value
	})
	select {
	case value := <-current:
		if value.closed {
			return mcpcli.Target{}, errors.New("the selected MCP endpoint is unavailable")
		}
		target, err := value.target.resolve(ctx, d.localMCP)
		target.Name = value.title
		return target, err
	case <-ctx.Done():
		return mcpcli.Target{}, ctx.Err()
	}
}
