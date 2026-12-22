package ui

import (
	"fmt"
	"slices"
	"strings"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/textarea"
	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/port-labs/port-cli/internal/modules/factory"
)

type fieldKind int

const (
	fieldReadOnly fieldKind = iota
	fieldText
	fieldEnum
	fieldUnsupported
)

type formField struct {
	name     string
	prop     factory.InputProperty
	required bool
	kind     fieldKind
	area     textarea.Model
	options  []string
	choice   int // index into options; -1 when nothing is chosen
	rendered string
}

func (f *formField) value() string {
	switch f.kind {
	case fieldText:
		return strings.TrimSpace(f.area.Value())
	case fieldEnum:
		if f.choice >= 0 {
			return f.options[f.choice]
		}
	}
	return ""
}

func (f *formField) label() string {
	if f.prop.Title != "" {
		return f.prop.Title
	}
	return f.name
}

type decisionDoneMsg struct {
	identifier string
	button     string
	ignored    bool
	err        error
}

type formModel struct {
	svc        *factory.Service
	identifier string
	itemTitle  string
	input      factory.PendingInput
	fields     []*formField
	buttons    []factory.InputButton
	focus      int
	vp         viewport.Model
	width      int
	height     int
	md         *markdown
	err        string
	submitting bool
	focusLine  int
}

// buttonOrder mirrors sortPendingInputButtons.
var buttonOrder = map[factory.ButtonVariant]int{factory.ButtonSecondary: 0, factory.ButtonDanger: 1, factory.ButtonPrimary: 2}

func newFormModel(svc *factory.Service, identifier, itemTitle string, input factory.PendingInput, md *markdown) *formModel {
	f := &formModel{svc: svc, identifier: identifier, itemTitle: itemTitle, input: input, md: md}

	for _, name := range input.Schema.FieldOrder() {
		prop := input.Schema.Properties[name]
		field := &formField{name: name, prop: prop, required: input.Schema.IsRequired(name), choice: -1}
		switch {
		case prop.ReadOnly:
			field.kind = fieldReadOnly
		case len(prop.Enum) > 0:
			field.kind = fieldEnum
			field.options = prop.EnumOptions()
			def := prop.DefaultString()
			for i, o := range field.options {
				if o == def {
					field.choice = i
				}
			}
		case prop.Type == "" || prop.Type == "string":
			field.kind = fieldText
			field.area = newFieldArea(prop)
		default:
			field.kind = fieldUnsupported
		}
		f.fields = append(f.fields, field)
	}

	f.buttons = slices.Clone(input.Schema.Buttons)
	slices.SortStableFunc(f.buttons, func(a, b factory.InputButton) int {
		return buttonOrder[a.Variant] - buttonOrder[b.Variant]
	})

	f.vp = viewport.New()
	f.vp.MouseWheelEnabled = true
	return f
}

func newFieldArea(prop factory.InputProperty) textarea.Model {
	a := textarea.New()
	a.ShowLineNumbers = false
	a.Prompt = "│ "
	a.Placeholder = prop.Description
	if a.Placeholder == "" {
		a.Placeholder = "Type here…"
	}
	a.SetValue(prop.DefaultString())
	a.SetHeight(4)
	a.CharLimit = 0
	a.KeyMap.InsertNewline = key.NewBinding(key.WithKeys("enter", "ctrl+j"))
	return a
}

func (f *formModel) init() tea.Cmd { return f.applyFocus() }

func (f *formModel) editable() []*formField {
	var out []*formField
	for _, field := range f.fields {
		if field.kind == fieldText || field.kind == fieldEnum {
			out = append(out, field)
		}
	}
	return out
}

func (f *formModel) focusCount() int { return len(f.editable()) + len(f.buttons) }

func (f *formModel) focusedButton() int {
	if i := f.focus - len(f.editable()); i >= 0 && i < len(f.buttons) {
		return i
	}
	return -1
}

func (f *formModel) focusedField() *formField {
	if e := f.editable(); f.focus < len(e) {
		return e[f.focus]
	}
	return nil
}

func (f *formModel) applyFocus() tea.Cmd {
	var cmd tea.Cmd
	for _, field := range f.editable() {
		if field.kind == fieldText {
			field.area.Blur()
		}
	}
	if field := f.focusedField(); field != nil && field.kind == fieldText {
		cmd = field.area.Focus()
	}
	f.render()
	f.ensureFocusVisible()
	return cmd
}

func (f *formModel) resize(width, height int, md *markdown) {
	f.width, f.height, f.md = width, height, md
	f.vp.SetWidth(width)
	f.vp.SetHeight(max(height-5, 3)) // title block above, buttons below
	for _, field := range f.fields {
		field.rendered = ""
		if field.kind == fieldText {
			field.area.SetWidth(f.textWidth())
		}
	}
	f.render()
}

func (f *formModel) textWidth() int { return min(max(f.width-4, 20), 120) }

func (f *formModel) update(msg tea.Msg) tea.Cmd {
	// The wheel scrolls the form; blinks and pastes go to the focused field.
	if _, ok := msg.(tea.MouseWheelMsg); ok {
		var cmd tea.Cmd
		f.vp, cmd = f.vp.Update(msg)
		return cmd
	}
	if field := f.focusedField(); field != nil && field.kind == fieldText {
		var cmd tea.Cmd
		field.area, cmd = field.area.Update(msg)
		f.render()
		return cmd
	}
	return nil
}

func (f *formModel) handleKey(msg tea.KeyPressMsg) (submit tea.Cmd, cmd tea.Cmd) {
	if f.submitting {
		return nil, nil
	}
	n := f.focusCount()
	if n == 0 && (msg.String() == "tab" || msg.String() == "shift+tab") {
		return nil, nil
	}
	switch msg.String() {
	case "tab":
		f.focus = (f.focus + 1) % n
		return nil, f.applyFocus()
	case "shift+tab":
		f.focus = (f.focus - 1 + n) % n
		return nil, f.applyFocus()
	// Scroll even inside a text field: not every keyboard has pgup/pgdown.
	case "ctrl+u", "pgup":
		f.vp.HalfPageUp()
		return nil, nil
	case "ctrl+d", "pgdown":
		f.vp.HalfPageDown()
		return nil, nil
	}

	if b := f.focusedButton(); b >= 0 {
		switch msg.String() {
		case "left", "h":
			if b > 0 {
				f.focus--
			}
			f.render()
		case "right", "l":
			if b < len(f.buttons)-1 {
				f.focus++
			}
			f.render()
		case "up", "k":
			f.vp.ScrollUp(1)
		case "down", "j":
			f.vp.ScrollDown(1)
		case "enter", "space":
			return f.submit(f.buttons[b]), nil
		}
		return nil, nil
	}

	field := f.focusedField()
	if field == nil {
		return nil, nil
	}
	if field.kind == fieldEnum {
		switch msg.String() {
		case "left", "h", "up", "k":
			field.choice = max(field.choice-1, 0)
		case "right", "l", "down", "j", "space":
			field.choice = (field.choice + 1) % len(field.options)
		case "enter":
			f.focus = (f.focus + 1) % n
			return nil, f.applyFocus()
		}
		f.render()
		return nil, nil
	}

	field.area, cmd = field.area.Update(msg)
	f.render()
	f.ensureFocusVisible()
	return nil, cmd
}

func (f *formModel) submit(button factory.InputButton) tea.Cmd {
	values := map[string]string{}
	for _, field := range f.fields {
		if field.kind == fieldReadOnly {
			continue
		}
		v := field.value()
		if field.required && v == "" && field.kind != fieldUnsupported {
			f.err = fmt.Sprintf("%s is required", field.label())
			f.render()
			return nil
		}
		values[field.name] = v
	}

	f.err = ""
	f.submitting = true
	f.render()
	svc, identifier, input := f.svc, f.identifier, f.input
	return func() tea.Msg {
		ctx, cancel := withTimeout()
		defer cancel()
		ignored, err := svc.Decide(ctx, identifier, input, button.Identifier, values)
		return decisionDoneMsg{identifier: identifier, button: button.DisplayLabel(), ignored: ignored, err: err}
	}
}

func (f *formModel) render() {
	if f.width == 0 {
		return
	}
	textWidth := f.textWidth()
	var lines []string
	focused := f.focusedField()
	f.focusLine = -1

	for _, field := range f.fields {
		if field == focused {
			f.focusLine = len(lines)
		}
		label := styleBold.Render(field.label())
		if field.required && field.kind != fieldReadOnly {
			label += styleError.Render(" *")
		}
		if field == focused {
			label = styleKey.Render("› ") + label
		}
		lines = append(lines, label)

		switch field.kind {
		case fieldReadOnly:
			if field.rendered == "" {
				field.rendered = f.md.render(field.prop.DefaultString(), textWidth)
			}
			lines = append(lines, strings.Split(field.rendered, "\n")...)
		case fieldText:
			lines = append(lines, strings.Split(field.area.View(), "\n")...)
		case fieldEnum:
			var opts []string
			for i, o := range field.options {
				if i == field.choice {
					opts = append(opts, chip(pal.Tab, lipgloss.NewStyle().Bold(true).Render(o)))
				} else {
					opts = append(opts, styleMuted.Padding(0, 1).Render(o))
				}
			}
			lines = append(lines, "  "+strings.Join(opts, " "))
		case fieldUnsupported:
			lines = append(lines, styleMuted.Render(fmt.Sprintf("  (%s field: answer it in Port, press esc and then o)", field.prop.Type)))
		}
		if field.prop.Description != "" && field.kind != fieldText {
			lines = append(lines, styleMuted.Render("  "+field.prop.Description))
		}
		lines = append(lines, "")
	}
	f.vp.SetContent(strings.Join(lines, "\n"))
}

func (f *formModel) ensureFocusVisible() {
	if f.focusLine < 0 {
		f.vp.GotoBottom()
		return
	}
	top, h := f.vp.YOffset(), f.vp.Height()
	if f.focusLine < top || f.focusLine+6 > top+h {
		f.vp.SetYOffset(max(f.focusLine-1, 0))
	}
}

func (f *formModel) view() string {
	head := styleAction.Foreground(colorAwaiting).Render("◆ "+f.input.DisplayTitle()) + "\n" +
		styleMuted.Render(fit(oneLine(f.itemTitle), max(f.width-2, 1))) + "\n"

	var buttons []string
	for i, b := range f.buttons {
		buttons = append(buttons, buttonLabel(b.DisplayLabel(), b.Variant, f.focusedButton() == i))
	}
	status := ""
	switch {
	case f.submitting:
		status = styleMuted.Render("Sending…")
	case f.err != "":
		status = styleError.Render(f.err)
	case f.vp.TotalLineCount() > f.vp.Height():
		status = styleMuted.Render(fmt.Sprintf("%3.0f%%", f.vp.ScrollPercent()*100))
	}
	footer := lipgloss.JoinHorizontal(lipgloss.Center, strings.Join(buttons, "  "), "   ", status)
	return head + "\n" + f.vp.View() + "\n" + footer
}

func (f *formModel) help() string {
	if f.focusedButton() >= 0 {
		return keyHelp("←→", "choose", "enter", "send", "tab", "next", "ctrl+d/u", "scroll", "esc", "close")
	}
	if field := f.focusedField(); field != nil && field.kind == fieldEnum {
		return keyHelp("←→", "choose", "tab", "next", "esc", "close")
	}
	return keyHelp("tab", "next field / buttons", "ctrl+d/u", "scroll", "esc", "close")
}
