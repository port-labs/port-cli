package ui

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/port-labs/port-cli/internal/modules/factory"
)

type presetData struct {
	items     []factory.WorkItem
	truncated bool
	err       error
	loaded    bool
}

type listModel struct {
	active     int
	data       []presetData
	cursor     int
	selectedID string // keeps the selection across refreshes
	offset     int
	filter     textinput.Model
	filtering  bool
	loadedAt   time.Time
	lines      factory.Lines
}

func newListModel() listModel {
	f := textinput.New()
	f.Prompt = "/ "
	f.Placeholder = "filter by title or identifier"
	return listModel{filter: f}
}

func (l *listModel) setPresetCount(n int) { l.data = make([]presetData, n) }

func (l *listModel) setItems(preset int, items []factory.WorkItem, truncated bool, err error) {
	if preset >= len(l.data) {
		return
	}
	if err != nil {
		// Keep the last good data on a failed refresh.
		l.data[preset].err = err
		l.data[preset].loaded = true
		return
	}
	l.data[preset] = presetData{items: items, truncated: truncated, loaded: true}
	l.loadedAt = time.Now()
	if preset == l.active {
		l.restoreSelection()
	}
}

func (l *listModel) current() presetData {
	if l.active < len(l.data) {
		return l.data[l.active]
	}
	return presetData{}
}

// visible groups by factory line, like the web pages' groupBy.
func (l *listModel) visible() []factory.WorkItem {
	q := strings.ToLower(strings.TrimSpace(l.filter.Value()))
	var out []factory.WorkItem
	for _, item := range l.current().items {
		if q != "" && !strings.Contains(strings.ToLower(item.Title), q) && !strings.Contains(strings.ToLower(item.Identifier), q) {
			continue
		}
		out = append(out, item)
	}
	// Stable, so items keep the service's newest-first order within a line.
	slices.SortStableFunc(out, l.compareLines)
	return out
}

func (l *listModel) compareLines(a, b factory.WorkItem) int {
	switch {
	case a.Line == b.Line:
		return 0
	case a.Line == "":
		return 1
	case b.Line == "":
		return -1
	}
	return cmp.Or(
		strings.Compare(strings.ToLower(l.lines.Title(a.Line)), strings.ToLower(l.lines.Title(b.Line))),
		strings.Compare(a.Line, b.Line),
	)
}

func (l *listModel) groupTitle(line string) string {
	if line == "" {
		return "No line"
	}
	return l.lines.Title(line)
}

func (l *listModel) selected() (factory.WorkItem, bool) {
	items := l.visible()
	if l.cursor < 0 || l.cursor >= len(items) {
		return factory.WorkItem{}, false
	}
	return items[l.cursor], true
}

func (l *listModel) find(identifier string) (factory.WorkItem, bool) {
	for _, d := range l.data {
		for _, item := range d.items {
			if item.Identifier == identifier {
				return item, true
			}
		}
	}
	return factory.WorkItem{}, false
}

func (l *listModel) move(delta int) {
	l.selectAt(l.cursor + delta)
}

// selectAt remembers the item under the cursor, so a refresh that reorders the list can't swap it for another.
func (l *listModel) selectAt(i int) {
	items := l.visible()
	l.cursor, l.selectedID = min(max(i, 0), max(len(items)-1, 0)), ""
	if len(items) > 0 {
		l.selectedID = items[l.cursor].Identifier
	}
}

func (l *listModel) setLines(lines factory.Lines) {
	l.lines = lines
	l.restoreSelection()
}

func (l *listModel) restoreSelection() { l.keepSelection(l.cursor) }

// keepSelection selects row fallback when the selected item is no longer visible.
func (l *listModel) keepSelection(fallback int) {
	for i, item := range l.visible() {
		if item.Identifier == l.selectedID {
			l.cursor = i
			return
		}
	}
	l.selectAt(fallback)
}

func (l *listModel) switchPreset(delta int) {
	if len(l.data) == 0 {
		return
	}
	l.selectPreset((l.active + delta + len(l.data)) % len(l.data))
}

func (l *listModel) selectPreset(i int) {
	if i < 0 || i >= len(l.data) || i == l.active {
		return
	}
	l.active, l.offset = i, 0
	l.selectAt(0)
}

func (l *listModel) startFilter() tea.Cmd {
	l.filtering = true
	return l.filter.Focus()
}

func (l *listModel) clearFilter() {
	l.filter.SetValue("")
	l.offset = 0
	l.keepSelection(0)
}

func (l *listModel) updateFilter(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "enter":
		l.filtering = false
		l.filter.Blur()
		return nil
	case "esc":
		l.filtering = false
		l.filter.Blur()
		l.clearFilter()
		return nil
	}
	var cmd tea.Cmd
	l.filter, cmd = l.filter.Update(msg)
	l.offset = 0
	l.keepSelection(0)
	return cmd
}

type columns struct{ title, action, state, stage, source int }

func layoutColumns(width int) columns {
	c := columns{action: 16, state: 17, stage: 26, source: 34}
	const minTitle = 30
	gaps := 4
	if width-(c.action+c.state+c.stage+c.source+gaps+2) < minTitle {
		c.source = 0
		gaps--
	}
	if width-(c.action+c.state+c.stage+c.source+gaps+2) < minTitle {
		c.stage = 0
		gaps--
	}
	c.title = max(width-(c.action+c.state+c.stage+c.source+gaps+2), 10)
	return c
}

func (c columns) row(title, action, state, stage, source string) string {
	cells := []string{fit(title, c.title), fit(action, c.action), fit(state, c.state)}
	if c.stage > 0 {
		cells = append(cells, fit(stage, c.stage))
	}
	if c.source > 0 {
		cells = append(cells, fit(source, c.source))
	}
	return "  " + strings.Join(cells, " ")
}

func (l *listModel) view(width, height int, presets []factory.Preset, stages factory.Stages, answerable map[string]bool, ready bool) string {
	tabs := l.tabs(presets)
	top := tabs
	if l.filtering || l.filter.Value() != "" {
		top += "   " + l.filter.View()
	}
	lines := []string{fit(top, width), ""}

	cur := l.current()
	switch {
	case !ready || !cur.loaded:
		return strings.Join(append(lines, styleMuted.Render("  Loading work items…")), "\n")
	case cur.err != nil && len(cur.items) == 0:
		return strings.Join(append(lines, styleError.Render("  Couldn't load work items: "+cur.err.Error())), "\n")
	}

	items := l.visible()
	if len(items) == 0 {
		msg := "  Nothing here. "
		if l.filter.Value() != "" {
			msg += "No work items match the filter."
		} else if l.active < len(presets) {
			msg += presets[l.active].Empty
		}
		return strings.Join(append(lines, styleMuted.Render(msg)), "\n")
	}

	cols := layoutColumns(width)
	lines = append(lines, styleHeader.Render(cols.row("Title", "Action", "State", "Stage", "Source")))

	var body []string
	cursorLine := 0
	for i, item := range items {
		if i == 0 || item.Line != items[i-1].Line {
			count := 0
			for _, it := range items {
				if it.Line == item.Line {
					count++
				}
			}
			if i > 0 {
				body = append(body, "")
			}
			body = append(body, styleGroup.Render("▾ "+l.groupTitle(item.Line))+styleMuted.Render(fmt.Sprintf(" %d", count)))
		}
		if i == l.cursor {
			cursorLine = len(body)
		}
		body = append(body, l.renderRow(item, cols, width, i == l.cursor, stages, answerable))
	}

	footer := ""
	if cur.truncated {
		footer = styleMuted.Render(fmt.Sprintf("  Only %d work items are loaded. Newer ones can be missing.", len(cur.items)))
	} else if cur.err != nil {
		footer = styleError.Render("  Refresh failed: " + cur.err.Error())
	}

	avail := height - len(lines)
	if footer != "" {
		avail--
	}
	avail = max(avail, 1)
	// Keep the cursor visible; at the top, show the first group header too.
	if cursorLine < l.offset {
		l.offset = cursorLine
	}
	if cursorLine >= l.offset+avail {
		l.offset = cursorLine - avail + 1
	}
	if l.cursor == 0 {
		l.offset = 0
	}
	l.offset = min(l.offset, max(len(body)-avail, 0))
	end := min(l.offset+avail, len(body))
	lines = append(lines, body[l.offset:end]...)
	if footer != "" {
		lines = append(lines, footer)
	}
	return strings.Join(lines, "\n")
}

func (l *listModel) tabs(presets []factory.Preset) string {
	var parts []string
	for i, p := range presets {
		label := fmt.Sprintf("%d %s", i+1, p.Title)
		if i < len(l.data) && l.data[i].loaded {
			n := len(l.data[i].items)
			suffix := fmt.Sprint(n)
			if l.data[i].truncated {
				suffix += "+"
			}
			label += " (" + suffix + ")"
		}
		if i == l.active {
			parts = append(parts, styleActiveTab(label))
		} else {
			parts = append(parts, styleTab.Render(label))
		}
	}
	return lipgloss.JoinHorizontal(lipgloss.Top, parts...)
}

func (l *listModel) renderRow(item factory.WorkItem, cols columns, width int, selected bool, stages factory.Stages, answerable map[string]bool) string {
	action := ""
	switch item.State {
	case factory.StateAwaitingInput:
		if can, known := answerable[item.Identifier]; !known {
			action = styleMuted.Render("…")
		} else if can {
			action = styleAction.Foreground(colorAwaiting).Render("▶ Provide input")
		}
	case factory.StateFailed:
		action = styleAction.Foreground(colorFailed).Render("↻ Retry")
	}

	stage := stages.Title(item.Stage)

	title := oneLine(item.Title)
	if selected {
		title = styleBold.Render(title)
	}
	row := cols.row(title, action, stateText(item.State), stage, styleMuted.Render(shortURL(item.SourceURL)))
	if selected {
		row = lipgloss.NewStyle().Foreground(colorAccent).Bold(true).Render("▌") + row[1:]
	}
	return row
}
