package theme

import (
	"cmp"
	"fmt"
	"image/color"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"charm.land/lipgloss/v2"
)

const Default = "port"

// builtins are in the order errors list them.
var builtins = []struct {
	name    string
	palette func(dark bool) Palette
}{
	{"port", Port},
	{"classic", func(bool) Palette { return Classic() }},
}

func builtin(name string, dark bool) (Palette, bool) {
	for _, b := range builtins {
		if b.name == name {
			return b.palette(dark), true
		}
	}
	return Palette{}, false
}

// A nil LabelBG renders a chip as bold text without a background.
type Hue struct {
	FG, LabelFG, LabelBG color.Color
}

type Palette struct {
	Name string

	Accent     color.Color
	Muted      color.Color
	Faint      color.Color
	Border     color.Color
	Link       color.Color
	Button     color.Color
	ButtonText color.Color
	Danger     color.Color

	Tab       Hue
	Queued    Hue
	Running   Hue
	Awaiting  Hue
	Failed    Hue
	Done      Hue
	Cancelled Hue
	Rejected  Hue
	TakenOver Hue
	Live      Hue
	PROpen    Hue
	PRMerged  Hue
}

// Anchor's alpha tokens are flattened onto Port's background, since terminals have no alpha.
type anchorHue struct {
	medium              string
	highLight, highDark string
}

var (
	anchorPurple    = anchorHue{"#868dff", "#4a3585", "#bcbcff"}
	anchorBlue      = anchorHue{"#3cb3f6", "#393ab2", "#b2d5ff"}
	anchorOceanBlue = anchorHue{"#447cea", "#1f3a6d", "#c6d7f9"}
	anchorTurquoise = anchorHue{"#29c7d1", "#066971", "#8be0e7"}
	anchorGreen     = anchorHue{"#4fcd44", "#046b15", "#d0ffb4"}
	anchorYellow    = anchorHue{"#f6c23c", "#745507", "#fcf08c"}
	anchorOrange    = anchorHue{"#ff9a3d", "#792902", "#ffd0a5"}
	anchorRed       = anchorHue{"#ff6f55", "#6f2518", "#ffbdb4"}
	anchorGrey      = anchorHue{"#c7c7c7", "#5d5d5d", "#e9e9e9"}
	anchorSilver    = anchorHue{"#aac6db", "#495762", "#dbe6ef"}
)

const (
	portDarkBg  = "#1e1c25" // --color-dark-400
	portLightBg = "#ffffff"
)

// Like Anchor's Label; icons use the high shade on light backgrounds, where medium is too pale.
func (a anchorHue) hue(dark bool) Hue {
	if dark {
		return Hue{FG: lipgloss.Color(a.medium), LabelFG: lipgloss.Color(a.highDark), LabelBG: blend(a.medium, portDarkBg, 0.15)}
	}
	return Hue{FG: lipgloss.Color(a.highLight), LabelFG: lipgloss.Color(a.highLight), LabelBG: blend(a.medium, portLightBg, 0.15)}
}

// Port mirrors ENUM_COLORS_TO_LABELS_COLOR: lightGray is grey, darkGray is silver.
func Port(dark bool) Palette {
	p := Palette{
		Name:      "port",
		Accent:    anchorPurple.hue(dark).FG,
		Tab:       anchorPurple.hue(dark),
		Queued:    anchorGrey.hue(dark),
		Running:   anchorBlue.hue(dark),
		Awaiting:  anchorYellow.hue(dark),
		Failed:    anchorRed.hue(dark),
		Done:      anchorGreen.hue(dark),
		Cancelled: anchorSilver.hue(dark),
		Rejected:  anchorOrange.hue(dark),
		TakenOver: anchorPurple.hue(dark),
		Live:      anchorTurquoise.hue(dark),
		// PULL_REQUEST_STATUS_COLORS
		PROpen:   anchorOceanBlue.hue(dark),
		PRMerged: anchorPurple.hue(dark),
	}
	if dark {
		p.Muted = blend("#ffffff", portDarkBg, 0.7) // --text-medium
		p.Faint = blend("#ffffff", portDarkBg, 0.4) // --text-low
		p.Border = lipgloss.Color("#444444")        // --border-neutral-low
		p.Link = lipgloss.Color("#3cb3f6")          // --text-link
		p.Button, p.ButtonText = lipgloss.Color("#ffffff"), lipgloss.Color(portDarkBg)
		p.Danger = lipgloss.Color(anchorRed.medium) // --color-alert
	} else {
		p.Muted = blend("#000000", portLightBg, 0.6)
		p.Faint = blend("#000000", portLightBg, 0.2)
		p.Border = lipgloss.Color("#e3e3e3")
		p.Link = lipgloss.Color("#0969da")
		p.Button, p.ButtonText = lipgloss.Color("#000000"), lipgloss.Color("#ffffff")
		p.Danger = lipgloss.Color("#dc2a2a")
	}
	return p
}

func solid(c string) Hue {
	return Hue{FG: lipgloss.Color(c), LabelFG: lipgloss.Color("#101114"), LabelBG: lipgloss.Color(c)}
}

func Classic() Palette {
	return Palette{
		Name:       "classic",
		Accent:     lipgloss.Color("#7c6cf2"),
		Muted:      lipgloss.Color("#8a8f98"),
		Faint:      lipgloss.Color("#8a8f98"),
		Border:     lipgloss.Color("#4a4f57"),
		Link:       lipgloss.Color("#4ea8f7"),
		Button:     lipgloss.Color("#7c6cf2"),
		ButtonText: lipgloss.Color("#101114"),
		Danger:     lipgloss.Color("#f2555a"),
		Tab:        solid("#7c6cf2"),
		Queued:     solid("#9aa0a6"),
		Running:    solid("#4ea8f7"),
		Awaiting:   solid("#f5a524"),
		Failed:     solid("#f2555a"),
		Done:       solid("#3fc07f"),
		Cancelled:  solid("#9aa0a6"),
		Rejected:   solid("#f28c38"),
		TakenOver:  solid("#7c6cf2"),
		Live:       solid("#4ea8f7"),
		PROpen:     solid("#4ea8f7"),
		PRMerged:   solid("#a371f7"),
	}
}

type Spec struct {
	Base string `toml:"base"`
	// The TUI never paints Background; it only tints chips.
	Background string `toml:"background"`

	Accent     string `toml:"accent"`
	Muted      string `toml:"muted"`
	Faint      string `toml:"faint"`
	Border     string `toml:"border"`
	Link       string `toml:"link"`
	Button     string `toml:"button"`
	ButtonText string `toml:"button_text"`
	Danger     string `toml:"danger"`

	Queued        string `toml:"queued"`
	Running       string `toml:"running"`
	AwaitingInput string `toml:"awaiting_input"`
	Failed        string `toml:"failed"`
	Done          string `toml:"done"`
	Cancelled     string `toml:"cancelled"`
	Rejected      string `toml:"rejected"`
	TakenOver     string `toml:"taken_over"`
	Live          string `toml:"live"`
	PROpen        string `toml:"pr_open"`
	PRMerged      string `toml:"pr_merged"`
}

func Resolve(name string, custom map[string]Spec, dark bool) (Palette, error) {
	if name == "" {
		name = Default
	}
	if spec, ok := custom[name]; ok {
		return spec.resolve(name, dark)
	}
	if p, ok := builtin(name, dark); ok {
		return p, nil
	}
	return Palette{}, fmt.Errorf("unknown theme %q (available: %s)", name, strings.Join(Names(custom), ", "))
}

func Names(custom map[string]Spec) []string {
	names := make([]string, 0, len(builtins)+len(custom))
	for _, b := range builtins {
		names = append(names, b.name)
	}
	var extra []string
	for name := range custom {
		if !slices.Contains(names, name) {
			extra = append(extra, name)
		}
	}
	slices.Sort(extra)
	return append(names, extra...)
}

func (s Spec) resolve(name string, dark bool) (Palette, error) {
	p, ok := builtin(cmp.Or(s.Base, Default), dark)
	if !ok {
		return Palette{}, fmt.Errorf("theme %q: unknown base %q (available: %s)", name, s.Base, strings.Join(Names(nil), ", "))
	}
	bg := portLightBg
	if dark {
		bg = portDarkBg
	}
	p.Name = name
	if s.Background != "" {
		if !hexRE.MatchString(s.Background) {
			return Palette{}, fmt.Errorf("theme %q: background must be a #rrggbb color, not %q", name, s.Background)
		}
		bg = s.Background
	}

	colors := []struct {
		key, value string
		dst        *color.Color
	}{
		{"accent", s.Accent, &p.Accent},
		{"muted", s.Muted, &p.Muted},
		{"faint", s.Faint, &p.Faint},
		{"border", s.Border, &p.Border},
		{"link", s.Link, &p.Link},
		{"button", s.Button, &p.Button},
		{"button_text", s.ButtonText, &p.ButtonText},
		{"danger", s.Danger, &p.Danger},
	}
	for _, c := range colors {
		if c.value == "" {
			continue
		}
		v, err := parseColor(c.value)
		if err != nil {
			return Palette{}, fmt.Errorf("theme %q: %s: %w", name, c.key, err)
		}
		*c.dst = v
	}

	hues := []struct {
		key, value string
		dst        *Hue
	}{
		{"accent", s.Accent, &p.Tab},
		{"queued", s.Queued, &p.Queued},
		{"running", s.Running, &p.Running},
		{"awaiting_input", s.AwaitingInput, &p.Awaiting},
		{"failed", s.Failed, &p.Failed},
		{"done", s.Done, &p.Done},
		{"cancelled", s.Cancelled, &p.Cancelled},
		{"rejected", s.Rejected, &p.Rejected},
		{"taken_over", s.TakenOver, &p.TakenOver},
		{"live", s.Live, &p.Live},
		{"pr_open", s.PROpen, &p.PROpen},
		{"pr_merged", s.PRMerged, &p.PRMerged},
	}
	for _, h := range hues {
		if h.value == "" {
			continue
		}
		v, err := parseColor(h.value)
		if err != nil {
			return Palette{}, fmt.Errorf("theme %q: %s: %w", name, h.key, err)
		}
		// ANSI colors can't be blended, so their chips are bold text without a background.
		hue := Hue{FG: v, LabelFG: v}
		if hexRE.MatchString(h.value) {
			hue.LabelBG = blend(h.value, bg, 0.15)
		}
		*h.dst = hue
	}
	return p, nil
}

var hexRE = regexp.MustCompile(`^#([0-9a-fA-F]{3}|[0-9a-fA-F]{6})$`)

func parseColor(s string) (color.Color, error) {
	if hexRE.MatchString(s) {
		return lipgloss.Color(s), nil
	}
	if n, err := strconv.Atoi(s); err == nil && n >= 0 && n <= 255 {
		return lipgloss.Color(s), nil
	}
	return nil, fmt.Errorf("%q isn't a color: use #rrggbb, #rgb, or an ANSI color number 0-255", s)
}

func rgb(hex string) [3]float64 {
	hex = strings.TrimPrefix(hex, "#")
	if len(hex) == 3 {
		hex = string([]byte{hex[0], hex[0], hex[1], hex[1], hex[2], hex[2]})
	}
	var out [3]float64
	for i := range out {
		v, _ := strconv.ParseUint(hex[i*2:i*2+2], 16, 8)
		out[i] = float64(v)
	}
	return out
}

func blend(fg, bg string, alpha float64) color.Color {
	f, b := rgb(fg), rgb(bg)
	var out [3]uint8
	for i := range out {
		out[i] = uint8(f[i]*alpha + b[i]*(1-alpha) + 0.5)
	}
	return lipgloss.Color(fmt.Sprintf("#%02x%02x%02x", out[0], out[1], out[2]))
}
