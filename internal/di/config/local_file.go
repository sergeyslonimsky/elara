package config

import (
	"path/filepath"
	"strings"

	coreconfig "github.com/eidon-go/core/config"
)

const (
	// EnvConfigFiles selects the configuration files: a comma-separated list
	// of paths, read in order, later files winning.
	EnvConfigFiles = "CONFIG_FILES"

	localConfigFileName = "config.yaml"
)

// LocalFileOptions lets a bare binary run (go install / a downloaded release)
// pick up <homeDir>/config.yaml, the way ~/.docker/config.json or ~/.kube/config
// work for other CLI-shaped tools. homeDir is normally ElaraHomeDir().
//
// It adds nothing when the deployment selected files through CONFIG_FILES
// (lookupEnv reads it) or when there is no home directory. A missing file is
// skipped, so the container image, which has none there, never reads one.
func LocalFileOptions(lookupEnv func(name string) (string, bool), homeDir string) []coreconfig.Option {
	if homeDir == "" || filesSelected(lookupEnv) {
		return nil
	}

	return []coreconfig.Option{
		coreconfig.WithOptionalFiles(filepath.Join(homeDir, localConfigFileName)),
	}
}

// filesSelected reports whether CONFIG_FILES names at least one file. A value
// of only separators and spaces selects nothing, as the config loader reads it.
func filesSelected(lookupEnv func(name string) (string, bool)) bool {
	raw, ok := lookupEnv(EnvConfigFiles)
	if !ok {
		return false
	}

	for item := range strings.SplitSeq(raw, ",") {
		if strings.TrimSpace(item) != "" {
			return true
		}
	}

	return false
}
