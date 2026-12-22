package theme

import (
	"strings"
	"testing"

	"charm.land/lipgloss/v2"
)

func TestResolveBuiltins(t *testing.T) {
	for _, name := range []string{"", "port", "classic"} {
		p, err := Resolve(name, nil, true)
		if err != nil {
			t.Fatalf("%q: %v", name, err)
		}
		if p.Accent == nil || p.Running.FG == nil || p.Tab.LabelFG == nil {
			t.Errorf("%q: incomplete palette %+v", name, p)
		}
	}
	if p, _ := Resolve("", nil, true); p.Name != "port" {
		t.Errorf("default theme = %q, want port", p.Name)
	}
}

func TestPortThemeDiffersByBackground(t *testing.T) {
	if Port(true).Muted == Port(false).Muted {
		t.Error("port's muted text should differ on light and dark backgrounds")
	}
}

func TestCustomThemeOverridesItsBase(t *testing.T) {
	custom := map[string]Spec{"mine": {Base: "classic", Accent: "#ff0000", Running: "6"}}
	p, err := Resolve("mine", custom, true)
	if err != nil {
		t.Fatal(err)
	}
	if p.Name != "mine" || p.Accent != lipgloss.Color("#ff0000") {
		t.Errorf("accent = %v", p.Accent)
	}
	if p.Tab.FG != lipgloss.Color("#ff0000") || p.Tab.LabelBG == nil {
		t.Error("the accent also colors the active tab, as a tinted chip")
	}
	if p.Running.FG != lipgloss.Color("6") || p.Running.LabelBG != nil {
		t.Error("an ANSI color can't be tinted, so its chip has no background")
	}
	if p.Done != Classic().Done {
		t.Error("colors not set come from the base theme")
	}
}

func TestResolveErrors(t *testing.T) {
	cases := map[string]map[string]Spec{
		"unknown theme": nil,
		"bad color":     {"bad color": {Accent: "purple"}},
		"bad base":      {"bad base": {Base: "solarized"}},
		"bad bg":        {"bad bg": {Background: "12"}},
	}
	for name, custom := range cases {
		if _, err := Resolve(name, custom, true); err == nil {
			t.Errorf("%s: want an error", name)
		}
	}
	_, err := Resolve("nope", map[string]Spec{"mine": {}}, true)
	if err == nil || !strings.Contains(err.Error(), "port, classic, mine") {
		t.Errorf("the error should list the available themes, got %v", err)
	}
}
