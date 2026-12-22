package ui

import (
	"image/color"

	"charm.land/lipgloss/v2"

	"github.com/port-labs/port-cli/internal/modules/factory"
	"github.com/port-labs/port-cli/internal/modules/factory/theme"
)

var pal theme.Palette

var (
	colorAccent   color.Color
	colorMuted    color.Color
	colorFaint    color.Color
	colorBorder   color.Color
	colorLink     color.Color
	colorAwaiting color.Color
	colorDone     color.Color
	colorFailed   color.Color
	colorLive     color.Color

	styleTitle   lipgloss.Style
	styleMuted   lipgloss.Style
	styleBold    lipgloss.Style
	styleError   lipgloss.Style
	styleSuccess lipgloss.Style
	styleHeader  lipgloss.Style
	styleGroup   lipgloss.Style
	styleTab     lipgloss.Style
	styleSection lipgloss.Style
	styleKey     lipgloss.Style
	styleModal   lipgloss.Style
	styleAction  lipgloss.Style
)

func init() { setTheme(theme.Port(true)) }

func setTheme(p theme.Palette) {
	pal = p
	colorAccent, colorMuted, colorFaint, colorBorder, colorLink = p.Accent, p.Muted, p.Faint, p.Border, p.Link
	colorAwaiting, colorDone, colorFailed, colorLive = p.Awaiting.FG, p.Done.FG, p.Failed.FG, p.Live.FG

	styleTitle = lipgloss.NewStyle().Bold(true).Foreground(colorAccent)
	styleMuted = lipgloss.NewStyle().Foreground(colorMuted)
	styleBold = lipgloss.NewStyle().Bold(true)
	styleError = lipgloss.NewStyle().Foreground(colorFailed)
	styleSuccess = lipgloss.NewStyle().Foreground(colorDone)
	styleHeader = lipgloss.NewStyle().Foreground(colorMuted).Bold(true)
	styleGroup = lipgloss.NewStyle().Foreground(colorAccent).Bold(true)
	styleTab = lipgloss.NewStyle().Padding(0, 1).Foreground(colorMuted)
	styleSection = lipgloss.NewStyle().Bold(true).Foreground(colorAccent).MarginTop(1)
	styleKey = lipgloss.NewStyle().Foreground(colorAccent).Bold(true)
	styleModal = lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(colorAccent).Padding(1, 2)
	styleAction = lipgloss.NewStyle().Bold(true)
}

// chip mirrors Port's Label component.
func chip(h theme.Hue, text string) string {
	st := lipgloss.NewStyle().Padding(0, 1).Foreground(h.LabelFG)
	if h.LabelBG != nil {
		st = st.Background(h.LabelBG)
	} else {
		st = st.Bold(true)
	}
	return st.Render(text)
}

func styleActiveTab(s string) string { return chip(pal.Tab, styleBold.Render(s)) }

// stateLook mirrors the _factory_work_item state enum colors.
func stateLook(s factory.State) (icon string, hue theme.Hue) {
	switch s {
	case factory.StateRunning:
		return "●", pal.Running
	case factory.StateAwaitingInput:
		return "◆", pal.Awaiting
	case factory.StateFailed:
		return "✕", pal.Failed
	case factory.StateDone:
		return "✓", pal.Done
	case factory.StateCancelled:
		return "⊘", pal.Cancelled
	default:
		return "○", pal.Queued
	}
}

// outcomeHue mirrors the _factory_stage_run outcome enum colors.
func outcomeHue(outcome factory.Outcome) theme.Hue {
	switch outcome {
	case factory.OutcomeSuccess:
		return pal.Done
	case factory.OutcomeFailed, factory.OutcomeError:
		return pal.Failed
	case factory.OutcomeChangesRequested, factory.OutcomeRejected:
		return pal.Rejected
	case factory.OutcomeNeedsInfo:
		return pal.Awaiting
	case factory.OutcomeTakenOver:
		return pal.TakenOver
	default:
		return pal.Cancelled
	}
}

// enumHue mirrors ENUM_COLORS_TO_LABELS_COLOR, onto the palette roles with the same colors.
func enumHue(color string) theme.Hue {
	switch color {
	case "green":
		return pal.Done
	case "red":
		return pal.Failed
	case "yellow":
		return pal.Awaiting
	case "orange":
		return pal.Rejected
	case "darkGray":
		return pal.Cancelled
	}
	return pal.Queued // lightGray, and DEFAULT_TAG_LABEL_COLOR
}

// labelIcons stands in for the Anchor icons the pull request labelConfigs use.
var labelIcons = map[string]string{
	"Check": "✓", "Declined": "✕", "Alert": "!", "Waiting": "◷", "InProgress": "●", "Minus": "–", "Info": "i",
}

// labelChip mirrors LabelValueChip.
func labelChip(o factory.LabelOption) string {
	text := o.Label
	if icon := labelIcons[o.Icon]; icon != "" {
		text = icon + " " + text
	}
	return chip(enumHue(o.Color), text)
}

// pullRequestStatusChip mirrors PULL_REQUEST_STATUS_COLORS and PULL_REQUEST_STATUS_ICONS.
func pullRequestStatusChip(s factory.PullRequestStatus) string {
	switch s {
	case factory.PullRequestOpen:
		return chip(pal.PROpen, "⎇ "+s.Label())
	case factory.PullRequestMerged:
		return chip(pal.PRMerged, "✓ "+s.Label())
	case factory.PullRequestClosed:
		return chip(pal.Failed, "✕ "+s.Label())
	}
	return chip(pal.Queued, s.Label())
}

func stateText(s factory.State) string {
	icon, hue := stateLook(s)
	return lipgloss.NewStyle().Foreground(hue.FG).Render(icon + " " + s.Label())
}

// stateBadge mirrors WorkItemStateChip.
func stateBadge(s factory.State) string {
	icon, hue := stateLook(s)
	return chip(hue, icon+" "+s.Label())
}

// buttonStyle mirrors Anchor's button variants.
func buttonStyle(variant factory.ButtonVariant, focused bool) lipgloss.Style {
	c := pal.Button
	switch variant {
	case factory.ButtonDanger:
		c = pal.Danger
	case factory.ButtonSecondary:
		c = colorMuted
	}
	if focused {
		return lipgloss.NewStyle().Bold(true).Padding(0, 2).Foreground(pal.ButtonText).Background(c)
	}
	return lipgloss.NewStyle().Foreground(c)
}

// Brackets keep unfocused buttons readable as buttons without a background.
func buttonLabel(label string, variant factory.ButtonVariant, focused bool) string {
	if focused {
		return buttonStyle(variant, true).Render(label)
	}
	return buttonStyle(variant, false).Render("[ " + label + " ]")
}
