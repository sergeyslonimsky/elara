// Package credentials keeps the elara CLI's login: which server it talks to
// and the session it presents there. The file is a bearer credential for
// that server, so it is written owner-only and replaced atomically.
package credentials

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

const (
	fileName = "credentials"
	dirMode  = 0o700
	fileMode = 0o600
	// groupOtherBits are the permission bits that let anyone but the owner
	// near the file.
	groupOtherBits = 0o077
)

var (
	// ErrNotLoggedIn is a missing credentials file.
	ErrNotLoggedIn = errors.New("not logged in: run `elara auth login`")

	errNoHomeDir = errors.New("credentials: cannot determine the home directory")
)

// Credentials is the stored CLI login.
type Credentials struct {
	Server    string `json:"server"`
	SessionID string `json:"session_id"`
}

// DefaultPath is ~/.elara/credentials: the Elara home directory local
// installs already use for their config and data.
func DefaultPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "", errNoHomeDir
	}

	return filepath.Join(home, ".elara", fileName), nil
}

// Load reads the credentials at path. A missing file is ErrNotLoggedIn.
// insecure reports a file that group or others can access; the caller warns,
// since refusing would lock the user out of `elara auth logout`.
func Load(path string) (Credentials, bool, error) {
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return Credentials{}, false, ErrNotLoggedIn
	}

	if err != nil {
		return Credentials{}, false, fmt.Errorf("credentials: stat: %w", err)
	}

	data, err := os.ReadFile(path) //nolint:gosec // path is the CLI's own credentials file
	if err != nil {
		return Credentials{}, false, fmt.Errorf("credentials: read: %w", err)
	}

	var creds Credentials
	if err := json.Unmarshal(data, &creds); err != nil {
		return Credentials{}, false, fmt.Errorf("credentials: parse %s: %w", path, err)
	}

	if creds.Server == "" || creds.SessionID == "" {
		return Credentials{}, false, fmt.Errorf("credentials: %s is incomplete: %w", path, ErrNotLoggedIn)
	}

	return creds, info.Mode().Perm()&groupOtherBits != 0, nil
}

// Save writes creds to path with mode 0600, creating the directory with mode
// 0700. It writes a temporary file next to path and renames it over, so a
// reader never sees a half-written file and a crash leaves the old one.
func Save(path string, creds Credentials) error {
	data, err := json.MarshalIndent(creds, "", "  ")
	if err != nil {
		return fmt.Errorf("credentials: encode: %w", err)
	}

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return fmt.Errorf("credentials: create %s: %w", dir, err)
	}

	tmp, err := os.CreateTemp(dir, "."+fileName+"-*")
	if err != nil {
		return fmt.Errorf("credentials: create temp file: %w", err)
	}

	tmpName := tmp.Name()

	if err := writeAndClose(tmp, data); err != nil {
		_ = os.Remove(tmpName)

		return err
	}

	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)

		return fmt.Errorf("credentials: replace %s: %w", path, err)
	}

	return nil
}

// Remove deletes the credentials file. A missing file is not an error.
func Remove(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("credentials: remove %s: %w", path, err)
	}

	return nil
}

func writeAndClose(f *os.File, data []byte) error {
	// CreateTemp already uses 0600; Chmod states it rather than relying on it.
	if err := f.Chmod(fileMode); err != nil {
		_ = f.Close()

		return fmt.Errorf("credentials: chmod: %w", err)
	}

	if _, err := f.Write(data); err != nil {
		_ = f.Close()

		return fmt.Errorf("credentials: write: %w", err)
	}

	if err := f.Sync(); err != nil {
		_ = f.Close()

		return fmt.Errorf("credentials: sync: %w", err)
	}

	if err := f.Close(); err != nil {
		return fmt.Errorf("credentials: close: %w", err)
	}

	return nil
}
