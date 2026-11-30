package automation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/lcgamedevelop/GAsset/src/framework/host"
	"github.com/lcgamedevelop/GAsset/src/framework/library"
	"golang.org/x/crypto/ssh"
)

type sftpHostSettings struct {
	Address        string                 `json:"address"`
	HostKey        string                 `json:"host_key"`
	CAKeyFile      string                 `json:"ca_key_file"`
	AdmissionDir   string                 `json:"admission_directory"`
	SlotRoot       string                 `json:"slot_root"`
	DrainCommand   string                 `json:"drain_command"`
	Slots          int                    `json:"slots"`
	ValidityDays   int                    `json:"ssh_credential_validity_days"`
	TransferPolicy library.TransferPolicy `json:"transfer_policy"`
}

// SFTPHost manages a pool of OS accounts and chroots provisioned for the
// existing OpenSSH service. An unavailable slot remains reserved until its
// admission has been removed and all SSH sessions have been drained.
type SFTPHost struct {
	settings  sftpHostSettings
	ca        ssh.Signer
	mu        sync.Mutex
	busy      map[string]bool
	ownership *os.File
	protected []string
}

func OpenSFTPHost(ctx context.Context, settingsPath string) (result *SFTPHost, err error) {
	if settingsPath == "" {
		return nil, nil
	}
	if runtime.GOOS != "linux" {
		return nil, errors.New("the OpenSSH SFTP host requires Linux")
	}
	data, err := os.ReadFile(settingsPath)
	if err != nil {
		return nil, err
	}
	settings := sftpHostSettings{TransferPolicy: library.DefaultTransferPolicy()}
	if err := json.Unmarshal(data, &settings); err != nil {
		return nil, err
	}
	if err := settings.TransferPolicy.Validate(); err != nil {
		return nil, err
	}
	hostname, port, err := net.SplitHostPort(settings.Address)
	if err != nil || hostname == "" || port == "" || settings.Slots < 1 || settings.Slots > 64 ||
		!filepath.IsAbs(settings.CAKeyFile) || !filepath.IsAbs(settings.AdmissionDir) ||
		!filepath.IsAbs(settings.SlotRoot) || !filepath.IsAbs(settings.DrainCommand) {
		return nil, errors.New("invalid SFTP host settings")
	}
	key, _, options, rest, err := ssh.ParseAuthorizedKey([]byte(settings.HostKey))
	if err != nil || len(options) != 0 || len(strings.TrimSpace(string(rest))) != 0 {
		return nil, errors.New("invalid SFTP host public key")
	}
	settings.HostKey = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
	if settings.ValidityDays == 0 {
		settings.ValidityDays = defaultSSHCredentialDays
	}
	if settings.ValidityDays < 1 || settings.ValidityDays > 3650 {
		return nil, errors.New("invalid SSH credential lifetime")
	}
	info, err := os.Lstat(settings.CAKeyFile)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 {
		return nil, errors.New("SFTP CA private key must be a private regular file")
	}
	raw, err := os.ReadFile(settings.CAKeyFile)
	if err != nil {
		return nil, err
	}
	ca, err := ssh.ParsePrivateKey(raw)
	clear(raw)
	if err != nil {
		return nil, errors.New("invalid SFTP CA private key")
	}
	ownership, err := host.AcquireOwnership(settings.AdmissionDir)
	if err != nil {
		return nil, err
	}
	defer func() {
		if err != nil {
			_ = ownership.Close()
		}
	}()
	result = &SFTPHost{settings: settings, ca: ca, busy: make(map[string]bool), ownership: ownership}
	for _, path := range []string{settingsPath, settings.CAKeyFile, settings.AdmissionDir, settings.SlotRoot, settings.DrainCommand} {
		resolved, err := filepath.EvalSymlinks(path)
		if err != nil {
			return nil, err
		}
		resolved, err = filepath.Abs(resolved)
		if err != nil {
			return nil, err
		}
		result.protected = append(result.protected, resolved)
	}
	for index := 1; index <= settings.Slots; index++ {
		slot := fmt.Sprintf("gasset-sftp-%d", index)
		folder := filepath.Dir(result.payload(slot))
		physical, err := filepath.EvalSymlinks(folder)
		if err != nil || physical != folder {
			return nil, fmt.Errorf("SFTP slot %s requires a provisioned physical transfer directory", slot)
		}
		if err := result.retire(ctx, slot); err != nil {
			return nil, fmt.Errorf("prepare SFTP slot %s: %w", slot, err)
		}
		if err := removeSFTPFile(result.payload(slot)); err != nil {
			return nil, err
		}
	}
	return result, nil
}

func (host *SFTPHost) validateMounts(paths []string) error {
	if host == nil {
		return nil
	}
	for _, path := range paths {
		canonical, err := filepath.EvalSymlinks(path)
		if err != nil {
			return err
		}
		canonical, err = filepath.Abs(canonical)
		if err != nil {
			return err
		}
		for _, protected := range host.protected {
			underMount, _ := filepath.Rel(canonical, protected)
			underProtected, _ := filepath.Rel(protected, canonical)
			if filepath.IsLocal(underMount) || filepath.IsLocal(underProtected) {
				return errors.New("workspace mount overlaps protected SFTP host storage")
			}
		}
	}
	return nil
}

func (host *SFTPHost) Close() error {
	if host == nil || host.ownership == nil {
		return nil
	}
	return host.ownership.Close()
}

func (host *SFTPHost) payload(slot string) string {
	return filepath.Join(host.settings.SlotRoot, slot, "transfer", "payload")
}

func (host *SFTPHost) reserve() (string, error) {
	host.mu.Lock()
	defer host.mu.Unlock()
	for index := 1; index <= host.settings.Slots; index++ {
		slot := fmt.Sprintf("gasset-sftp-%d", index)
		if !host.busy[slot] {
			host.busy[slot] = true
			return slot, nil
		}
	}
	return "", errors.New("resource_exhausted")
}

func (host *SFTPHost) retire(ctx context.Context, slot string) error {
	if err := removeSFTPFile(filepath.Join(host.settings.AdmissionDir, slot+".json")); err != nil {
		return err
	}
	// The helper must wait for pending login attempts and all live OpenSSH
	// sessions for this dedicated OS account before returning success.
	drain, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := exec.CommandContext(drain, host.settings.DrainCommand, slot).Run(); err != nil {
		return fmt.Errorf("drain OpenSSH slot %s: %w", slot, err)
	}
	return nil
}

func (host *SFTPHost) release(ctx context.Context, slot string) error {
	if err := host.retire(ctx, slot); err != nil {
		return err
	}
	if err := removeSFTPFile(host.payload(slot)); err != nil {
		return err
	}
	host.mu.Lock()
	delete(host.busy, slot)
	host.mu.Unlock()
	return nil
}

func removeSFTPFile(file string) error {
	err := os.Remove(file)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
