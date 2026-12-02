package automation

import (
	"context"
	"errors"

	"github.com/lcgamedevelop/GAsset/src/framework/tasks"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	TaskListTool = "gasset.framework.task.list"
	TaskStopTool = "gasset.framework.task.stop"
)

type TaskStopRequest struct {
	AllDemands bool   `json:"all_demands,omitempty" jsonschema:"host administrators may cancel all demands for a shared render"`
	ID         string `json:"task_id" jsonschema:"active attempt ID returned by the task list"`
}

type TaskListResult struct {
	Tasks []tasks.Record `json:"tasks"`
}

type TaskStopResult struct {
	Requested bool `json:"requested"`
}

func (h *hostRoutes) registerTasks(commands *mcp.Server) {
	if h.tasks == nil {
		return
	}
	remoteTool(commands, h.identity, false, TaskListTool, "List the active tasks visible to the current application grant.",
		func(_ context.Context, _ struct{}) (TaskListResult, error) {
			records := h.tasks.SnapshotFor(h.taskVisible)
			for i := range records {
				if !h.taskControllable(records[i]) {
					records[i].Control = ""
				}
				scope := &records[i].Scope
				scope.Generation = remoteWorkspaceGeneration(scope.Workspace + ":" + scope.Generation)
			}
			return TaskListResult{Tasks: records}, nil
		})
	remoteTool(commands, h.identity, false, TaskStopTool, "Request cancellation or pause of an active task using its attempt ID.",
		func(_ context.Context, request TaskStopRequest) (TaskStopResult, error) {
			if request.AllDemands {
				if !h.options.Administration || h.options.Remote.WorkspaceLimit != "" {
					return TaskStopResult{}, errors.New("permission_denied")
				}
				for _, task := range h.tasks.Snapshot() {
					if task.ID == request.ID && task.Kind == "cache.thumbnail" {
						return TaskStopResult{Requested: h.tasks.Stop(request.ID, nil)}, nil
					}
				}
				return TaskStopResult{}, nil
			}
			return TaskStopResult{Requested: h.tasks.Stop(request.ID, h.taskControllable)}, nil
		})
}

func (i remoteIdentity) taskOwner() string {
	return i.account + ":" + i.grantRevision()
}

func (h *hostRoutes) taskVisible(task tasks.Record) bool {
	if task.DesktopOnly || !h.allowed(task.Scope.Workspace) {
		return false
	}
	if task.Owner != "" {
		return task.Owner == h.identity.taskOwner() && (task.SourceWorkspace == "" || h.allowed(task.SourceWorkspace))
	}
	return h.options.Administration && h.options.Remote.WorkspaceLimit == ""
}

func (h *hostRoutes) taskControllable(task tasks.Record) bool {
	return task.Control != "" && h.taskVisible(task) && (h.writes || (task.Owner != "" && task.Control == "cancel"))
}
