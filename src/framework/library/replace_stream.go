package library

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"runtime"
)

type replacementFile struct {
	info   fs.FileInfo
	proof  operationProof
	digest string
}

func inspectReplacementFile(ctx context.Context, directory *os.Root, name string) (replacementFile, error) {
	info, err := directory.Lstat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() < 0 || info.Size() > maxTransferPayloadBytes {
		return replacementFile{}, errors.Join(ErrUndoChanged, err)
	}
	digest, err := new(undoFileHasher).read(ctx, directory, name, info, "")
	if err != nil || checkedIdentity(directory, name, info, true) != nil {
		return replacementFile{}, errors.Join(ErrUndoChanged, err)
	}
	proof, err := proofForOperation(directory, name, []undoItem{{relative: ".", info: info, digest: digest}})
	return replacementFile{info, proof, hex.EncodeToString(digest[:])}, err
}

func verifyReplacementFile(ctx context.Context, directory *os.Root, name string, proof operationProof) (replacementFile, error) {
	file, err := inspectReplacementFile(ctx, directory, name)
	if err != nil || file.proof != proof {
		return replacementFile{}, errors.Join(ErrUndoChanged, err)
	}
	return file, nil
}

func copyReplacementFile(ctx context.Context, output io.Writer, input *os.Root, name string, expected replacementFile) error {
	file, err := input.Open(name)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !sameUndoObservation(expected.info, info) {
		return errors.Join(ErrUndoChanged, err)
	}
	hash := sha256.New()
	err = CopyTransferPayload(ctx, io.MultiWriter(output, hash), file, info.Size(), false)
	if err != nil || hex.EncodeToString(hash.Sum(nil)) != expected.digest {
		return errors.Join(ErrUndoChanged, err)
	}
	return checkedIdentity(input, name, expected.info, true)
}

func inspectReplaceSidecar(ctx context.Context, workspace *os.Root, id UndoToken, digest string) (replacementFile, error) {
	if !validOperationToken(id) {
		return replacementFile{}, ErrUndoUnavailable
	}
	file, err := inspectReplacementFile(ctx, workspace, string(id)+".body")
	if err != nil || file.digest != digest || runtime.GOOS != "windows" && file.info.Mode().Perm()&0o077 != 0 {
		return replacementFile{}, errors.Join(ErrUndoChanged, err)
	}
	return file, nil
}

func writeReplaceSidecar(ctx context.Context, workspace *os.Root, id UndoToken, input *os.Root, name string, expected replacementFile) error {
	if !validOperationToken(id) {
		return ErrUndoUnavailable
	}
	err := writeRootFileContext(ctx, workspace, string(id)+".body", func(file *os.File) error {
		return copyReplacementFile(ctx, file, input, name, expected)
	}, false)
	if errors.Is(err, fs.ErrExist) {
		_, err = inspectReplaceSidecar(ctx, workspace, id, expected.digest)
	}
	if err != nil {
		return err
	}
	return syncRecoveryDirectory(workspace)
}
