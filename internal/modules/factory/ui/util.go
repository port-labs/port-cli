package ui

import (
	"fmt"
	"html"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/glamour/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/cli/browser"

	"github.com/port-labs/port-cli/internal/modules/factory"
)

func fit(s string, width int) string {
	if width <= 0 {
		return ""
	}
	s = ansi.Truncate(s, width, "…")
	if pad := width - ansi.StringWidth(s); pad > 0 {
		s += strings.Repeat(" ", pad)
	}
	return s
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

func ago(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	case d < 30*24*time.Hour:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	default:
		return t.Local().Format("Jan 2, 2006")
	}
}

func parseTime(ts string) (time.Time, bool) {
	if ts == "" {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339, ts)
	return t, err == nil
}

func shortDuration(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", max(int(d.Seconds()), 0))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	}
}

func decimalDuration(seconds float64) string {
	d := time.Duration(seconds) * time.Second
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%.1fh", d.Hours())
	default:
		return fmt.Sprintf("%.1fd", d.Hours()/24)
	}
}

func shortURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return raw
	}
	s := strings.TrimPrefix(u.Host, "www.") + u.Path
	if u.RawQuery != "" {
		s += "?" + u.RawQuery
	}
	return s
}

// hyperlink makes text a terminal link, for http(s) targets only.
func hyperlink(text, target string) string {
	if _, err := factory.WebURL(target); err != nil {
		return styleMuted.Render(text)
	}
	return lipgloss.NewStyle().Foreground(colorLink).Hyperlink(target).Render(text)
}

// Replaced in tests.
var openURL = browser.OpenURL

type linkFailedMsg struct{ err error }

// openLink opens the browser in the background, since some openers block until the browser closes.
func (m *Model) openLink(target string) tea.Cmd {
	link, err := factory.WebURL(target)
	if err != nil {
		return m.showToast(err.Error(), true)
	}
	return func() tea.Msg {
		if err := openURL(link); err != nil {
			return linkFailedMsg{fmt.Errorf("opening %s: %w", link, err)}
		}
		return nil
	}
}

var numericEntityRE = regexp.MustCompile(`&#(?:[xX][0-9a-fA-F]+|[0-9]+);?`)

// The renderer decodes entities after the text was cleaned. Replaced, since removing one can join up another.
func replaceControlEntities(text string) string {
	return numericEntityRE.ReplaceAllStringFunc(text, func(entity string) string {
		if factory.HasUnsafeControl(html.UnescapeString(entity)) {
			return "\uFFFD"
		}
		return entity
	})
}

type markdown struct {
	mu        sync.Mutex
	style     string
	renderers map[int]*glamour.TermRenderer
}

func newMarkdown(dark bool) *markdown {
	style := "light"
	if dark {
		style = "dark"
	}
	return &markdown{style: style, renderers: map[int]*glamour.TermRenderer{}}
}

func (m *markdown) render(text string, width int) string {
	if strings.TrimSpace(text) == "" {
		return ""
	}
	if width < 20 {
		width = 20
	}
	m.mu.Lock()
	r, ok := m.renderers[width]
	if !ok {
		var err error
		r, err = glamour.NewTermRenderer(glamour.WithStandardStyle(m.style), glamour.WithWordWrap(width))
		if err != nil {
			m.mu.Unlock()
			return text
		}
		m.renderers[width] = r
	}
	m.mu.Unlock()

	out, err := r.Render(replaceControlEntities(text))
	if err != nil {
		return text
	}
	return strings.Trim(out, "\n")
}
