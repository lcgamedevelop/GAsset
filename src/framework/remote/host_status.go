package remote

import (
	"context"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

type HostStatus struct {
	StateDirectory    string                  `json:"state_directory"`
	Socket            string                  `json:"socket"`
	StartupScan       bool                    `json:"startup_scan"`
	OpenedWorkspaces  int                     `json:"opened_workspaces"`
	BackgroundPlugins []string                `json:"background_plugins"`
	TransferPolicy    *library.TransferPolicy `json:"transfer_policy,omitempty"`
	TransferDefaults  *library.TransferPolicy `json:"transfer_policy_defaults,omitempty"`
	PolicyRevision    string                  `json:"transfer_policy_revision,omitempty"`
}

// HostStatus reads application-scope launch settings with the existing server
// and account pin. The server checks the account's host administration grant.
func (c *Client) HostStatus(ctx context.Context) (HostStatus, error) {
	var result HostStatus
	err := c.tool(ctx, "server.status", Workspace{}, struct{}{}, &result)
	if err != nil {
		return HostStatus{}, err
	}
	if result.StateDirectory == "" || result.OpenedWorkspaces < 0 {
		return HostStatus{}, ErrProtocol
	}
	if result.TransferPolicy != nil {
		revision := result.TransferPolicy.Revision()
		if result.TransferPolicy.Validate() != nil || result.PolicyRevision != "" && result.PolicyRevision != revision {
			return HostStatus{}, ErrProtocol
		}
		result.PolicyRevision = revision
	}
	if result.TransferDefaults != nil && result.TransferDefaults.Validate() != nil {
		return HostStatus{}, ErrProtocol
	}
	return result, nil
}

func (c *Client) SetHostTransferPolicy(ctx context.Context, revision string, policy library.TransferPolicy) (library.TransferPolicy, error) {
	var saved library.TransferPolicy
	err := c.tool(ctx, "server.set_transfer_policy", Workspace{}, struct {
		Revision string                 `json:"revision"`
		Policy   library.TransferPolicy `json:"policy"`
	}{revision, policy}, &saved)
	if err == nil && saved != policy {
		err = ErrProtocol
	}
	return saved, err
}
