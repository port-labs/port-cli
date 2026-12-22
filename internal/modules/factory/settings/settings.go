package settings

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"

	"github.com/BurntSushi/toml"

	"github.com/port-labs/port-cli/internal/modules/factory/theme"
)

type Settings struct {
	Theme  string                `toml:"theme"`
	Themes map[string]theme.Spec `toml:"themes"`
}

// Path is next to the CLI's config file, like creds.json.
func Path(cliConfigPath string) string {
	return filepath.Join(filepath.Dir(cliConfigPath), "factory.toml")
}

// Load returns empty settings when the file doesn't exist.
func Load(path string) (Settings, error) {
	var s Settings
	md, err := toml.DecodeFile(path, &s)
	if errors.Is(err, fs.ErrNotExist) {
		return Settings{}, nil
	}
	if err != nil {
		return Settings{}, fmt.Errorf("factory settings %s: %w", path, err)
	}
	if undecoded := md.Undecoded(); len(undecoded) > 0 {
		return Settings{}, fmt.Errorf("factory settings %s: unknown setting %q", path, undecoded[0].String())
	}
	return s, nil
}
