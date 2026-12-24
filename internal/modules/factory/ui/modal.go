package ui

import (
	"strings"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
)

type modal struct {
	notice   bool
	title    string
	body     string
	yes, no  string
	onYes    tea.Cmd
	onSubmit func(text string) tea.Cmd
	area     *textarea.Model
	width    int
}

func newConfirmModal(title, body, yes, no string, onYes tea.Cmd) *modal {
	return &modal{title: title, body: body, yes: yes, no: no, onYes: onYes, width: 60}
}

func newNoticeModal(title, body string) *modal {
	return &modal{notice: true, title: title, body: body, no: "close", width: 60}
}

func takeOverTitle(stage string) string {
	if stage == "" {
		stage = "current" // TakeOverDialog's fallback
	}
	return "Take over the \"" + stage + "\" stage?"
}

func newTakeOverModal(stage string, onSubmit func(guidance string) tea.Cmd, screenWidth int) *modal {
	title := takeOverTitle(stage)
	width := min(70, max(screenWidth-8, 30))
	a := textarea.New()
	a.ShowLineNumbers = false
	a.Placeholder = "What will you do differently from the executor? (optional)"
	a.SetWidth(width)
	a.SetHeight(3)
	a.KeyMap.InsertNewline = key.NewBinding(key.WithKeys("ctrl+j", "alt+enter"))
	return &modal{
		title:    title,
		body:     "The executor stops its try. You do the stage yourself, and the item moves on only when the stage's checkpoints pass. Your take over is recorded as your decision.",
		yes:      "Take over",
		no:       "Cancel",
		onSubmit: onSubmit,
		area:     &a,
		width:    width,
	}
}

func (m *modal) init() tea.Cmd {
	if m.area != nil {
		return m.area.Focus()
	}
	return nil
}

func (m *modal) handleKey(msg tea.KeyPressMsg) (closed bool, action tea.Cmd, cmd tea.Cmd) {
	if msg.String() == "esc" {
		return true, nil, nil
	}
	if m.notice {
		switch msg.String() {
		case "enter", "q":
			return true, nil, nil
		}
		return false, nil, nil
	}
	if m.area != nil {
		if msg.String() == "enter" {
			return true, m.onSubmit(strings.TrimSpace(m.area.Value())), nil
		}
		var a textarea.Model
		a, cmd = m.area.Update(msg)
		m.area = &a
		return false, nil, cmd
	}
	switch msg.String() {
	case "y", "Y", "enter":
		return true, m.onYes, nil
	case "n", "N", "q":
		return true, nil, nil
	}
	return false, nil, nil
}

func (m *modal) update(msg tea.Msg) tea.Cmd {
	if m.area == nil {
		return nil
	}
	a, cmd := m.area.Update(msg)
	m.area = &a
	return cmd
}

func (m *modal) view() string {
	parts := []string{
		styleTitle.Render(m.title),
		"",
		lipgloss.NewStyle().Width(m.width).Render(m.body),
	}
	switch {
	case m.notice:
		parts = append(parts, "", keyHelp("esc", m.no))
	case m.area != nil:
		parts = append(parts, "", m.area.View(), "", keyHelp("enter", m.yes, "ctrl+j", "new line", "esc", m.no))
	default:
		parts = append(parts, "", keyHelp("y", m.yes, "n", m.no))
	}
	return styleModal.Render(strings.Join(parts, "\n"))
}
