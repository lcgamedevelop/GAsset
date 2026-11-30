package remote

import (
	"context"
	"errors"
	"io"
	"os"
	"path"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"github.com/pkg/sftp"
)

type SFTPSource struct {
	Client    *Client
	Workspace Workspace
	Root      Root
	Entry     Entry
}

type SFTPDestination struct {
	Workspace Workspace
	Root      Root
	Directory string
	KeepBoth  bool
}

// CopySFTP relays a pinned source snapshot between independently authorized
// servers and publishes only via the destination's MCP commit.
func (c *Client) CopySFTP(ctx context.Context, source SFTPSource, destination SFTPDestination) (TransferResult, error) {
	return c.relaySFTP(ctx, source, destination, nil)
}

// MoveSFTP publishes a file or directory at the destination and then asks the
// original server to recoverably remove the unchanged source.
func (c *Client) MoveSFTP(ctx context.Context, source SFTPSource, destination SFTPDestination) (TransferResult, library.Receipt, error) {
	var removed library.Receipt
	if source.Entry.Kind != "file" && source.Entry.Kind != "directory" {
		return TransferResult{}, removed, ErrPermission
	}
	copied, err := c.relaySFTP(ctx, source, destination, &removed)
	return copied, removed, err
}

func (c *Client) relaySFTP(ctx context.Context, source SFTPSource, destination SFTPDestination, move *library.Receipt) (TransferResult, error) {
	if source.Client == nil || source.Client.Identity().ServerID == c.Identity().ServerID ||
		source.Root.ID == "" || destination.Root.ID == "" || !destination.Root.Contains(destination.Directory) ||
		!source.Root.Contains(source.Entry.Path) || source.Entry.AssetID <= 0 || source.Entry.Revision == "" ||
		!validTransferName(source.Entry.Name) || source.Entry.Name != path.Base(source.Entry.Path) {
		return TransferResult{}, ErrPermission
	}
	tree := source.Entry.Kind == "directory"
	if !tree && source.Entry.Kind != "file" {
		return TransferResult{}, ErrPermission
	}
	sourceContext, err := source.Client.TransferContext(ctx, source.Workspace)
	if err != nil {
		return TransferResult{}, err
	}
	destinationContext, err := c.TransferContext(ctx, destination.Workspace)
	if err != nil {
		return TransferResult{}, err
	}
	sourcePolicy, _ := library.ActiveTransferPolicy(sourceContext)
	destinationPolicy, _ := library.ActiveTransferPolicy(destinationContext)
	input, reader, err := source.Client.beginSFTP(sourceContext, source.Workspace, "sftp_download_begin", map[string]any{
		"root_id": source.Root.ID, "path": source.Entry.Path, "tree": tree,
		"asset_id": source.Entry.AssetID, "revision": source.Entry.Revision, "move": move != nil,
	})
	if err != nil {
		return TransferResult{}, err
	}
	defer source.Client.cancelSFTP(source.Workspace, input.ID)
	if input.Name != source.Entry.Name || input.Bytes < 0 || input.Bytes > sourcePolicy.PayloadLimit(tree) ||
		(!tree && input.Bytes != source.Entry.Bytes) || !validTransferDigest(input.Digest) {
		return TransferResult{}, ErrProtocol
	}
	if input.Bytes > destinationPolicy.PayloadLimit(tree) {
		return TransferResult{}, errors.New("the snapshot exceeds the destination transfer size setting")
	}
	output, writer, err := c.beginSFTP(destinationContext, destination.Workspace, "sftp_upload_begin", map[string]any{
		"root_id": destination.Root.ID, "directory": destination.Directory, "name": input.Name,
		"bytes": input.Bytes, "sha256": input.Digest, "tree": tree, "keep_both": destination.KeepBoth,
	})
	if err != nil {
		return TransferResult{}, err
	}
	defer c.cancelSFTP(destination.Workspace, output.ID)
	if output.Name != input.Name || output.Bytes != input.Bytes || output.Digest != input.Digest {
		return TransferResult{}, ErrProtocol
	}
	if err := relaySFTPPayload(ctx, reader, writer, input.Bytes); err != nil {
		return TransferResult{}, err
	}
	result, err := c.commitUpload(ctx, destination.Workspace, output.ID, true)
	if err != nil && result.Path == "" {
		return TransferResult{}, err
	}
	if result.Bytes != input.Bytes || result.Digest != input.Digest || !validTransferName(result.Name) ||
		result.Path != path.Join(destination.Directory, result.Name) || !destination.KeepBoth && result.Name != input.Name {
		return TransferResult{}, ErrProtocol
	}
	if err != nil {
		return result, errors.Join(ErrTransferPublished, err)
	}
	if move != nil {
		err := source.Client.tool(ctx, "transfer.sftp_move_finalize", source.Workspace, map[string]string{"transfer_id": input.ID}, move)
		if err != nil || move.UndoToken == "" {
			return result, errors.Join(errors.New("the destination was committed but source cleanup needs verification"), err)
		}
	}
	return result, nil
}

func relaySFTPPayload(ctx context.Context, source, destination sftpEndpoint, size int64) error {
	return source.withClient(ctx, func(reader *sftp.Client) error {
		input, err := reader.Open(sftpPayload)
		if err != nil {
			return err
		}
		defer input.Close()
		info, err := input.Stat()
		if err != nil || !info.Mode().IsRegular() || info.Size() != size {
			return errors.New("the SFTP source snapshot changed")
		}
		return destination.withClient(ctx, func(writer *sftp.Client) error {
			output, err := writer.OpenFile(sftpPayload, os.O_WRONLY)
			if err != nil {
				return err
			}
			info, err := output.Stat()
			if err != nil || !info.Mode().IsRegular() || info.Size() != 0 {
				_ = output.Close()
				return errors.New("the SFTP destination stage changed")
			}
			_, err = io.CopyN(output, input, size)
			return errors.Join(err, output.Close())
		})
	})
}
