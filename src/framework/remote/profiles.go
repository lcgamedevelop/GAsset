package remote

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/lcgamedevelop/GAsset/src/framework/library"
)

type Profile struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Address    string   `json:"endpoint"`
	Credential string   `json:"credential_ref,omitempty"`
	Identity   Identity `json:"identity"`
}

var ErrProfileNeedsKey = errors.New("enter an MCP key to connect this server")

func (p Profile) NeedsKey() bool { return p.ID != "" && p.Credential == "" }

type profileSettings struct {
	Version  int       `json:"version"`
	Profiles []Profile `json:"profiles"`
}

type Profiles struct {
	mu    sync.Mutex
	file  string
	items []Profile
}

func OpenProfiles(stateDir string) (*Profiles, error) {
	result := &Profiles{file: filepath.Join(stateDir, "remote-profiles.json")}
	body, err := os.ReadFile(result.file)
	if errors.Is(err, os.ErrNotExist) {
		return result, nil
	}
	if err != nil {
		return nil, err
	}
	var settings profileSettings
	if err := json.Unmarshal(body, &settings); err != nil {
		return nil, errors.New("invalid remote profile settings")
	}
	if settings.Version != 1 {
		return nil, errors.New("unsupported remote profile settings version")
	}
	result.items = settings.Profiles
	return result, nil
}

func (s *Profiles) List() []Profile {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.items)
}

func (s *Profiles) Save(ctx context.Context, previous Profile, name, address, key string) (Profile, *Client, []Workspace, error) {
	name, address, key = strings.TrimSpace(name), strings.TrimSpace(address), strings.TrimSpace(key)
	if previous.NeedsKey() && key == "" {
		return Profile{}, nil, nil, ErrProfileNeedsKey
	}
	if name == "" {
		url, err := url.Parse(address)
		if err != nil {
			return Profile{}, nil, nil, errors.New("invalid remote MCP address")
		}
		name = url.Host
	}
	if previous.ID != "" && key == "" && address == previous.Address {
		updated := previous
		updated.Name = name
		if err := s.commit(ctx, previous, &updated); err != nil {
			return Profile{}, nil, nil, err
		}
		return updated, nil, nil, nil
	}
	var expected Identity
	if previous.NeedsKey() && address == previous.Address {
		expected = previous.Identity
	}
	client, workspaces, err := Connect(ctx, address, key, expected)
	if err != nil {
		return Profile{}, nil, nil, err
	}
	next := Profile{ID: previous.ID, Name: name, Address: client.Address(), Credential: rand.Text(),
		Identity: Identity{ServerID: client.Identity().ServerID, AccountID: client.Identity().AccountID}}
	if next.ID == "" {
		next.ID = rand.Text()
	}
	if err := putCredential(next.Credential, key); err != nil {
		client.Close()
		return Profile{}, nil, nil, err
	}
	if err := s.commit(ctx, previous, &next); err != nil {
		client.Close()
		return Profile{}, nil, nil, errors.Join(err, removeCredential(next.Credential))
	}
	var cleanup error
	if previous.Credential != "" {
		cleanup = removeCredential(previous.Credential)
	}
	s.bindSFTPProfile(client, next)
	if previous.ID != "" && sftpProfileReference(previous) != client.sftpReference {
		cleanup = errors.Join(cleanup, removeSFTPProfileCredentials(previous))
	}
	return next, client, workspaces, cleanup
}

func (s *Profiles) Connect(ctx context.Context, profile Profile) (*Client, []Workspace, error) {
	if profile.NeedsKey() {
		return nil, nil, ErrProfileNeedsKey
	}
	key, err := getCredential(profile.Credential)
	if err != nil {
		return nil, nil, err
	}
	client, workspaces, err := Connect(ctx, profile.Address, key, profile.Identity)
	if err != nil {
		return nil, nil, err
	}
	s.bindSFTPProfile(client, profile)
	return client, workspaces, nil
}

func (s *Profiles) bindSFTPProfile(client *Client, profile Profile) {
	client.sftpReference = sftpProfileReference(profile)
	client.recoveryDirectoryPath = filepath.Join(filepath.Dir(s.file), "remote-transfer-recovery", client.sftpReference)
}

// Remove commits the registration removal before cleaning up its credential.
// A cleanup failure leaves the removal committed and returns true.
func (s *Profiles) Remove(ctx context.Context, profile Profile) (bool, error) {
	if err := s.commit(ctx, profile, nil); err != nil {
		return false, err
	}
	var cleanup error
	if profile.Credential != "" {
		cleanup = removeCredential(profile.Credential)
	}
	return true, errors.Join(cleanup, removeSFTPProfileCredentials(profile))
}

func sftpProfileReference(profile Profile) string {
	sum := sha256.Sum256([]byte(profile.ID + "\x00" + profile.Identity.ServerID + "\x00" + profile.Identity.AccountID))
	return "sftp-" + hex.EncodeToString(sum[:])
}

func removeSFTPProfileCredentials(profile Profile) error {
	ref := sftpProfileReference(profile)
	var result error
	for _, name := range []string{ref + "-key", ref + "-host"} {
		if _, err := getCredential(name); err == nil {
			result = errors.Join(result, removeCredential(name))
		}
	}
	return result
}

func (s *Profiles) commit(ctx context.Context, previous Profile, updated *Profile) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	next := slices.Clone(s.items)
	if previous.ID == "" {
		if updated != nil {
			next = append(next, *updated)
		}
	} else {
		pos := slices.Index(next, previous)
		if pos < 0 {
			return errors.New("the remote profile changed; open it again")
		}
		if updated == nil {
			next = slices.Delete(next, pos, pos+1)
		} else {
			next[pos] = *updated
		}
	}
	err := library.ReplaceFileContext(ctx, s.file, func(file *os.File) error {
		return json.NewEncoder(file).Encode(profileSettings{Version: 1, Profiles: next})
	})
	if err == nil {
		s.items = next
	}
	return err
}
