package credentials_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/cli/credentials"
)

func TestDefaultPath(t *testing.T) {
	t.Parallel()

	home, err := os.UserHomeDir()
	require.NoError(t, err)

	got, err := credentials.DefaultPath()

	require.NoError(t, err)
	assert.Equal(t, filepath.Join(home, ".elara", "credentials"), got)
}

func TestSave(t *testing.T) {
	t.Parallel()

	creds := credentials.Credentials{Server: "https://elara.example.com", SessionID: "s-1"}

	tests := []struct {
		name string
		// setup prepares the directory and returns the path to save to.
		setup func(t *testing.T, dir string) string
		want  credentials.Credentials
	}{
		{
			name: "creates the directory owner-only",
			setup: func(t *testing.T, dir string) string {
				t.Helper()

				return filepath.Join(dir, ".elara", "credentials")
			},
			want: creds,
		},
		{
			name: "overwrites an existing file",
			setup: func(t *testing.T, dir string) string {
				t.Helper()

				path := filepath.Join(dir, ".elara", "credentials")
				old := credentials.Credentials{Server: "http://old", SessionID: "old"}
				require.NoError(t, credentials.Save(path, old))

				return path
			},
			want: creds,
		},
		{
			name: "tightens a previously world-readable file",
			setup: func(t *testing.T, dir string) string {
				t.Helper()

				path := filepath.Join(dir, ".elara", "credentials")
				require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o700))

				return writeFile(t, filepath.Dir(path), `{}`, 0o644)
			},
			want: creds,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			path := tt.setup(t, t.TempDir())

			require.NoError(t, credentials.Save(path, creds))

			fileInfo, err := os.Stat(path)
			require.NoError(t, err)
			assert.Equal(t, os.FileMode(0o600), fileInfo.Mode().Perm())

			dirInfo, err := os.Stat(filepath.Dir(path))
			require.NoError(t, err)
			assert.Equal(t, os.FileMode(0o700), dirInfo.Mode().Perm())

			entries, err := os.ReadDir(filepath.Dir(path))
			require.NoError(t, err)
			require.Len(t, entries, 1, "no temporary file is left behind")
			assert.Equal(t, "credentials", entries[0].Name())

			got, insecure, err := credentials.Load(path)
			require.NoError(t, err)
			assert.False(t, insecure)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestLoad(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// setup writes the file under test into dir and returns its path.
		setup        func(t *testing.T, dir string) string
		errIs        error
		wantErr      string
		want         credentials.Credentials
		wantInsecure bool
	}{
		{
			name: "owner-only file",
			setup: func(t *testing.T, dir string) string {
				t.Helper()

				return writeFile(t, dir, `{"server":"https://e.example.com","session_id":"s-1"}`, 0o600)
			},
			want: credentials.Credentials{Server: "https://e.example.com", SessionID: "s-1"},
		},
		{
			name: "group-readable file is loaded but flagged",
			setup: func(t *testing.T, dir string) string {
				t.Helper()

				return writeFile(t, dir, `{"server":"https://e.example.com","session_id":"s-1"}`, 0o644)
			},
			want:         credentials.Credentials{Server: "https://e.example.com", SessionID: "s-1"},
			wantInsecure: true,
		},
		{
			name: "missing file is not logged in",
			setup: func(t *testing.T, dir string) string {
				t.Helper()

				return filepath.Join(dir, "credentials")
			},
			errIs: credentials.ErrNotLoggedIn,
		},
		{
			name: "missing session id is not logged in",
			setup: func(t *testing.T, dir string) string {
				t.Helper()

				return writeFile(t, dir, `{"server":"https://e.example.com"}`, 0o600)
			},
			errIs: credentials.ErrNotLoggedIn,
		},
		{
			name: "missing server is not logged in",
			setup: func(t *testing.T, dir string) string {
				t.Helper()

				return writeFile(t, dir, `{"session_id":"s-1"}`, 0o600)
			},
			errIs: credentials.ErrNotLoggedIn,
		},
		{
			name: "malformed json",
			setup: func(t *testing.T, dir string) string {
				t.Helper()

				return writeFile(t, dir, `{not json`, 0o600)
			},
			wantErr: "credentials: parse ",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			path := tt.setup(t, t.TempDir())

			got, insecure, err := credentials.Load(path)

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)
				assert.Equal(t, credentials.Credentials{}, got)

				return
			}

			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				require.NotErrorIs(t, err, credentials.ErrNotLoggedIn)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
			assert.Equal(t, tt.wantInsecure, insecure)
		})
	}
}

func TestRemove(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		setup func(t *testing.T, dir string) string
	}{
		{
			name: "removes the file",
			setup: func(t *testing.T, dir string) string {
				t.Helper()

				return writeFile(t, dir, `{"server":"s","session_id":"s-1"}`, 0o600)
			},
		},
		{
			name: "missing file is fine",
			setup: func(t *testing.T, dir string) string {
				t.Helper()

				return filepath.Join(dir, "credentials")
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			path := tt.setup(t, t.TempDir())

			require.NoError(t, credentials.Remove(path))

			_, err := os.Stat(path)
			require.ErrorIs(t, err, os.ErrNotExist)
		})
	}
}

func writeFile(t *testing.T, dir, content string, mode os.FileMode) string {
	t.Helper()

	path := filepath.Join(dir, "credentials")
	require.NoError(t, os.WriteFile(path, []byte(content), mode))
	// WriteFile is subject to the umask; state the mode under test.
	require.NoError(t, os.Chmod(path, mode))

	return path
}
