package settings

import (
	"os"
	"path/filepath"
	"testing"
)

func write(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "factory.toml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoad(t *testing.T) {
	c, err := Load(write(t, `
theme = "mine"

[themes.mine]
base = "classic"
accent = "#ff79c6"
awaiting_input = "#f1fa8c"
`))
	if err != nil {
		t.Fatal(err)
	}
	if c.Theme != "mine" || c.Themes["mine"].Accent != "#ff79c6" || c.Themes["mine"].AwaitingInput != "#f1fa8c" {
		t.Errorf("got %+v", c)
	}
}

func TestLoadMissingFile(t *testing.T) {
	got, err := Load(filepath.Join(t.TempDir(), "factory.toml"))
	if err != nil || got.Theme != "" || got.Themes != nil {
		t.Errorf("a missing file means empty settings, got %+v, %v", got, err)
	}
}

func TestLoadUnreadableFile(t *testing.T) {
	if _, err := Load(write(t, "theme = ")); err == nil {
		t.Error("a broken file is an error")
	}
}

func TestPathIsNextToTheCLIConfig(t *testing.T) {
	dir := t.TempDir()
	if got, want := Path(filepath.Join(dir, "config.yaml")), filepath.Join(dir, "factory.toml"); got != want {
		t.Errorf("Path = %q, want %q", got, want)
	}
}

func TestLoadRejectsUnknownSettings(t *testing.T) {
	if _, err := Load(write(t, "[themes.mine]\naccnet = \"#fff\"\n")); err == nil {
		t.Error("a misspelled setting should be an error")
	}
}
