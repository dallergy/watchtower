// Package credentials keeps registry logins that were added at runtime, for example through the
// web dashboard, and persists them to a file so they survive restarts.
package credentials

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dallergy/watchtower/pkg/registry/helpers"
)

// fileVersion is written to the credentials file, to allow its format to change later on
const fileVersion = 1

// Credential is a login for a single registry
type Credential struct {
	Registry  string    `json:"registry"`
	Username  string    `json:"username"`
	Password  string    `json:"password"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// Summary describes a stored credential without its password
type Summary struct {
	Registry  string    `json:"registry"`
	Username  string    `json:"username"`
	UpdatedAt time.Time `json:"updatedAt"`
}

type fileContent struct {
	Version     int          `json:"version"`
	Credentials []Credential `json:"credentials"`
}

// Store holds registry credentials, keyed by the normalized registry host
type Store struct {
	path  string
	mutex sync.RWMutex
	creds map[string]Credential
}

// ErrNoPath is returned when trying to save to a store that has no file to save to
var ErrNoPath = errors.New("no credentials file has been configured")

// NewStore creates a store that is persisted to path. Credentials already saved there are loaded.
// A missing file is not an error: it is created on the first save.
func NewStore(path string) (*Store, error) {
	store := &Store{path: path, creds: map[string]Credential{}}
	if path == "" {
		return store, nil
	}

	content, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return store, nil
	}
	if err != nil {
		return store, fmt.Errorf("failed to read registry credentials from %s: %w", path, err)
	}

	var file fileContent
	if err := json.Unmarshal(content, &file); err != nil {
		return store, fmt.Errorf("failed to parse registry credentials in %s: %w", path, err)
	}
	for _, cred := range file.Credentials {
		registry, err := NormalizeRegistry(cred.Registry)
		if err != nil || cred.Username == "" || cred.Password == "" {
			continue
		}
		cred.Registry = registry
		store.creds[registry] = cred
	}
	return store, nil
}

// Path returns the file the store is persisted to
func (s *Store) Path() string {
	return s.path
}

// List returns the stored credentials, without their passwords, sorted by registry
func (s *Store) List() []Summary {
	s.mutex.RLock()
	defer s.mutex.RUnlock()

	list := make([]Summary, 0, len(s.creds))
	for _, cred := range s.creds {
		list = append(list, Summary{Registry: cred.Registry, Username: cred.Username, UpdatedAt: cred.UpdatedAt})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Registry < list[j].Registry })
	return list
}

// Get returns the credential stored for the given registry
func (s *Store) Get(registry string) (Credential, bool) {
	if s == nil {
		return Credential{}, false
	}
	host, err := NormalizeRegistry(registry)
	if err != nil {
		return Credential{}, false
	}

	s.mutex.RLock()
	defer s.mutex.RUnlock()
	cred, found := s.creds[host]
	return cred, found
}

// Set stores (or replaces) the credential for a registry, and saves the store to its file
func (s *Store) Set(registry, username, password string) (Credential, error) {
	host, err := NormalizeRegistry(registry)
	if err != nil {
		return Credential{}, err
	}
	if username == "" || password == "" {
		return Credential{}, errors.New("a username and a password or access token are required")
	}

	s.mutex.Lock()
	defer s.mutex.Unlock()

	cred := Credential{Registry: host, Username: username, Password: password, UpdatedAt: time.Now().UTC()}
	previous, existed := s.creds[host]
	s.creds[host] = cred
	if err := s.save(); err != nil {
		if existed {
			s.creds[host] = previous
		} else {
			delete(s.creds, host)
		}
		return Credential{}, err
	}
	return cred, nil
}

// Delete removes the credential for a registry, and saves the store to its file.
// It reports whether a credential was removed.
func (s *Store) Delete(registry string) (bool, error) {
	host, err := NormalizeRegistry(registry)
	if err != nil {
		return false, err
	}

	s.mutex.Lock()
	defer s.mutex.Unlock()

	previous, found := s.creds[host]
	if !found {
		return false, nil
	}
	delete(s.creds, host)
	if err := s.save(); err != nil {
		s.creds[host] = previous
		return false, err
	}
	return true, nil
}

// save writes the store to its file. The caller must hold the write lock.
func (s *Store) save() error {
	if s.path == "" {
		return ErrNoPath
	}

	file := fileContent{Version: fileVersion, Credentials: make([]Credential, 0, len(s.creds))}
	for _, cred := range s.creds {
		file.Credentials = append(file.Credentials, cred)
	}
	sort.Slice(file.Credentials, func(i, j int) bool { return file.Credentials[i].Registry < file.Credentials[j].Registry })

	content, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return err
	}

	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("failed to create %s for the registry credentials: %w", dir, err)
	}

	// Write to a temporary file first, so a crash never leaves a truncated file behind
	tmp, err := os.CreateTemp(dir, ".registries-*.json")
	if err != nil {
		return fmt.Errorf("failed to save the registry credentials in %s: %w", dir, err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()

	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err := tmp.Write(content); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), s.path); err != nil {
		return fmt.Errorf("failed to save the registry credentials to %s: %w", s.path, err)
	}
	return nil
}

// dockerHubAliases are the names commonly used for Docker Hub
var dockerHubAliases = map[string]bool{
	"":                        true,
	"docker.io":               true,
	"index.docker.io":         true,
	"registry-1.docker.io":    true,
	"registry.hub.docker.com": true,
	"hub.docker.com":          true,
	"docker.com":              true,
	"registry.docker.io":      true,
}

// NormalizeRegistry turns the ways a registry is commonly written (with a scheme, a path, or one of
// the Docker Hub aliases) into the host name used to look up its credentials.
func NormalizeRegistry(registry string) (string, error) {
	value := strings.ToLower(strings.TrimSpace(registry))

	if strings.Contains(value, "://") {
		parsed, err := url.Parse(value)
		if err != nil {
			return "", fmt.Errorf("invalid registry address %q", registry)
		}
		value = parsed.Host
	} else if host, _, found := strings.Cut(value, "/"); found {
		value = host
	}

	if dockerHubAliases[value] {
		return helpers.DefaultRegistryHost, nil
	}

	if !validHost(value) {
		return "", fmt.Errorf("invalid registry address %q", registry)
	}
	return value, nil
}

// validHost checks that value is a host name or IP address, optionally followed by a port
func validHost(value string) bool {
	host := value
	if h, port, err := net.SplitHostPort(value); err == nil {
		if port == "" || strings.Trim(port, "0123456789") != "" {
			return false
		}
		host = h
	}
	if host == "" || len(host) > 253 {
		return false
	}
	if net.ParseIP(host) != nil {
		return true
	}
	for _, label := range strings.Split(host, ".") {
		if label == "" || len(label) > 63 || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return false
		}
		for _, r := range label {
			if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
				return false
			}
		}
	}
	return true
}
