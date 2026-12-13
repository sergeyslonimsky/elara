package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/di/config"
)

const (
	localYAML = "config:\n  data:\n    path: /from-local\n"
	otherYAML = "config:\n  data:\n    path: /from-other\n"
)

type localFileCase struct {
	name string
	// homeYAML is written to <homeDir>/config.yaml; empty means no file.
	homeYAML string
	// noHome passes "" as homeDir.
	noHome bool
	// configFiles is the CONFIG_FILES value; "{other}" is replaced with
	// the path of a file holding otherYAML.
	configFiles string
	dataPathEnv string
	wantOpts    int
	// wantDefault expects the DataPath NewConfig yields with no options.
	wantDefault bool
	want        string
	wantErr     string
}

// TestLocalFileOptions drives the loader with environment variables;
// t.Setenv panics under t.Parallel, hence the serial cases.
//
//nolint:paralleltest // deliberately serial: setupLocalFileEnv calls t.Setenv
func TestLocalFileOptions(t *testing.T) {
	tests := []localFileCase{
		{
			name:     "home config.yaml is read when CONFIG_FILES is unset",
			homeYAML: localYAML,
			wantOpts: 1,
			want:     "/from-local",
		},
		{
			name:        "a missing home config.yaml is skipped",
			wantOpts:    1,
			wantDefault: true,
		},
		{
			name:        "no home directory adds no option",
			noHome:      true,
			wantOpts:    0,
			wantDefault: true,
		},
		{
			name:        "CONFIG_FILES naming a file wins over the home file",
			homeYAML:    localYAML,
			configFiles: "{other}",
			wantOpts:    0,
			want:        "/from-other",
		},
		{
			name:        "CONFIG_FILES of only separators selects nothing",
			homeYAML:    localYAML,
			configFiles: " , ",
			wantOpts:    1,
			want:        "/from-local",
		},
		{
			name:     "invalid home config.yaml fails the load",
			homeYAML: "config: [unclosed\n",
			wantOpts: 1,
			wantErr:  "load config",
		},
		{
			name:        "an environment variable overrides the home file",
			homeYAML:    localYAML,
			dataPathEnv: "/from-env",
			wantOpts:    1,
			want:        "/from-env",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			homeDir := setupLocalFileEnv(t, tt)

			opts := config.LocalFileOptions(os.LookupEnv, homeDir)
			require.Len(t, opts, tt.wantOpts)

			got, err := config.NewConfig(t.Context(), opts...)
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, wantDataPath(t, tt), got.DataPath)
		})
	}
}

// setupLocalFileEnv writes the case's files, sets CONFIG_FILES and
// CONFIG_DATA_PATH, and returns the home directory to pass to the loader.
func setupLocalFileEnv(t *testing.T, tt localFileCase) string {
	t.Helper()

	homeDir := t.TempDir()
	if tt.homeYAML != "" {
		writeFile(t, filepath.Join(homeDir, "config.yaml"), tt.homeYAML)
	}

	if tt.noHome {
		homeDir = ""
	}

	configFiles := tt.configFiles
	if configFiles == "{other}" {
		configFiles = filepath.Join(t.TempDir(), "other.yaml")
		writeFile(t, configFiles, otherYAML)
	}

	t.Setenv(config.EnvConfigFiles, configFiles)

	if tt.dataPathEnv != "" {
		t.Setenv("CONFIG_DATA_PATH", tt.dataPathEnv)
	} else {
		unsetEnv(t, "CONFIG_DATA_PATH")
	}

	return homeDir
}

// wantDataPath resolves the expected DataPath; for wantDefault it is what
// NewConfig yields with no options, read in the environment the case set up.
func wantDataPath(t *testing.T, tt localFileCase) string {
	t.Helper()

	if !tt.wantDefault {
		return tt.want
	}

	baseline, err := config.NewConfig(t.Context())
	require.NoError(t, err)
	require.NotEqual(t, "/from-local", baseline.DataPath, "test setup: default must differ from the home file value")

	return baseline.DataPath
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()

	require.NoError(t, os.WriteFile(path, []byte(content), 0o600))
}

// unsetEnv removes name for the test and restores it afterwards; t.Setenv
// registers the restore, os.Unsetenv makes the variable truly absent.
func unsetEnv(t *testing.T, name string) {
	t.Helper()

	t.Setenv(name, "")
	require.NoError(t, os.Unsetenv(name))
}
