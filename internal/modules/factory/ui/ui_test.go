package ui

import (
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/port-labs/port-cli/internal/modules/factory"
)

func TestWebURLOnlyAcceptsHTTPLinks(t *testing.T) {
	for target, ok := range map[string]bool{
		"https://github.com/org/repo/pull/1": true,
		"http://jira.example.com/browse/X-1": true,
		"file:///etc/passwd":                 false,
		"/Applications/Calculator.app":       false,
		"--args":                             false,
		"javascript:alert(1)":                false,
		"https://":                           false,
		"":                                   false,
	} {
		if _, err := factory.WebURL(target); (err == nil) != ok {
			t.Errorf("WebURL(%q) error = %v, want ok=%v", target, err, ok)
		}
	}
}

func TestExecutorText(t *testing.T) {
	if executorName(factory.ExecutorClaude) != "Claude agent" || executorName("") != "No executor" || executorName("custom") != "custom" {
		t.Error("executorName")
	}
	if expectedArtifactsHint(factory.ExecutorHuman) != "The assignee hands these over when they report the stage." || expectedArtifactsHint(factory.ExecutorNone) != "" {
		t.Error("expectedArtifactsHint")
	}
}

func TestCheckpointLabel(t *testing.T) {
	for result, want := range map[factory.CheckpointResult]string{
		factory.ResultNotYet:            "",
		factory.ResultNotReached:        "Not reached",
		factory.ResultPassed:            "Passed",
		factory.CheckpointResult("x_y"): "X y",
	} {
		if got := checkpointLabel(result); got != want {
			t.Errorf("checkpointLabel(%q) = %q, want %q", result, got, want)
		}
	}
}

func TestRenderTakenOverMirrorsTakenOverNotice(t *testing.T) {
	one := float64(1)
	run := &factory.StageRun{State: factory.RunRunning, Executor: factory.ExecutorHuman, HumanInterventions: &one}
	for workedBy, want := range map[string]string{"": "Taken over", "me@x.io": "Taken over by you", "them@x.io": "Taken over by them@x.io"} {
		run.WorkedBy = workedBy
		got := ansi.Strip(renderTakenOver(run, "me@x.io", 80))
		if !strings.Contains(got, want+" ") {
			t.Errorf("workedBy %q: %q, want %q", workedBy, got, want)
		}
		if hint := strings.Contains(got, "Report the stage"); hint != (workedBy == "me@x.io") {
			t.Errorf("workedBy %q: hint shown = %v", workedBy, hint)
		}
	}
}

func TestItemActionIgnoresOtherKeys(t *testing.T) {
	if _, _, ok := New(Options{}).itemAction("x", itemRef{identifier: "wi"}); ok {
		t.Error("x isn't an item action")
	}
	if _, _, ok := New(Options{}).itemAction("r", itemRef{identifier: "wi", state: factory.StateDone}); !ok {
		t.Error("r is an item action, even when it only explains why it can't run")
	}
}

func TestCheckPendingInputsSkipsItemsAlreadyBeingChecked(t *testing.T) {
	m := New(Options{})
	items := []factory.WorkItem{
		{Identifier: "a", State: factory.StateAwaitingInput},
		{Identifier: "b", State: factory.StateRunning},
	}
	if m.checkPendingInputs(items) == nil || !m.checking["a"] || m.checking["b"] {
		t.Fatalf("first check: checking = %v", m.checking)
	}
	if m.checkPendingInputs(items) != nil {
		t.Error("a second preset with the same item fetches it again")
	}
	next, _ := m.onDetailLoaded(detailLoadedMsg{identifier: "a", detail: &factory.Detail{}, pendingCheck: true})
	if next.(Model).checking["a"] {
		t.Error("a finished check can run again")
	}
}

func TestListGroupsByFactoryLine(t *testing.T) {
	l := newListModel()
	l.setPresetCount(1)
	l.lines = factory.Lines{"b": "Alpha line", "a": "Beta line"}
	l.setItems(0, []factory.WorkItem{ // newest first, as the service returns them
		{Identifier: "1", Line: "a"},
		{Identifier: "2"},
		{Identifier: "3", Line: "b"},
		{Identifier: "4", Line: "a"},
		{Identifier: "5", Line: "b"},
	}, false, nil)
	var got []string
	for _, item := range l.visible() {
		got = append(got, item.Identifier)
	}
	if want := "3 5 1 4 2"; strings.Join(got, " ") != want {
		t.Errorf("order = %v, want %s (lines by title, no line last, newest first within one)", got, want)
	}
	view := ansi.Strip(l.view(120, 30, []factory.Preset{{Title: "P"}}, factory.Stages{}, nil, true))
	for _, header := range []string{"▾ Alpha line 2", "▾ Beta line 2", "▾ No line 1"} {
		if !strings.Contains(view, header) {
			t.Errorf("missing group header %q in\n%s", header, view)
		}
	}
}

func heldDetail(workedBy string, interventions float64) *factory.Detail {
	return &factory.Detail{
		WorkItem: factory.DetailWorkItem{Identifier: "wi", State: factory.StateRunning, Stage: "code", LatestStageRun: "wi-1"},
		StageRuns: []factory.StageRun{{
			Identifier: "wi-1", Stage: "code", Try: 1, State: factory.RunRunning,
			Executor: factory.ExecutorHuman, WorkedBy: workedBy, HumanInterventions: &interventions,
		}},
	}
}

func TestTakeOverTellsWhoAlreadyHoldsTheTry(t *testing.T) {
	for _, tc := range []struct {
		name     string
		detail   *factory.Detail
		wantBody string // "" means the take-over dialog
	}{
		{"assigned to me", heldDetail("me@x.io", 0), "This stage is already yours"},
		{"taken over by me", heldDetail("me@x.io", 1), "You already took over this stage"},
		{"someone else's", heldDetail("them@x.io", 1), ""},
	} {
		m := New(Options{})
		m.viewer = &factory.Viewer{Email: "me@x.io"}
		m.details["wi"] = tc.detail
		m.openTakeOver("wi")
		if m.modal == nil {
			t.Fatalf("%s: no dialog", tc.name)
		}
		if tc.wantBody == "" {
			if m.modal.notice || m.modal.area == nil {
				t.Errorf("%s: want the take-over dialog, got %+v", tc.name, m.modal)
			}
			continue
		}
		if !m.modal.notice || !strings.HasPrefix(m.modal.body, tc.wantBody) {
			t.Errorf("%s: body = %q, want a notice starting %q", tc.name, m.modal.body, tc.wantBody)
		}
		if closed, action, _ := m.modal.handleKey(tea.KeyPressMsg{Code: tea.KeyEnter}); !closed || action != nil {
			t.Errorf("%s: enter closes the notice without taking over", tc.name)
		}
	}
}

func TestOnlyRespondersGetTheInputAction(t *testing.T) {
	m := New(Options{})
	m.viewer = &factory.Viewer{Email: "me@x.io"}
	detail := &factory.Detail{
		WorkItem:     factory.DetailWorkItem{Identifier: "wi", State: factory.StateAwaitingInput},
		PendingInput: &factory.PendingInput{Responders: &factory.Responders{Teams: []string{"platform"}}},
	}
	next, _ := m.onDetailLoaded(detailLoadedMsg{identifier: "wi", detail: detail, pendingCheck: true})
	m = next.(Model)
	if m.answerable["wi"] {
		t.Error("someone outside the responders sees Provide input")
	}
	next, _, _ = m.itemAction("i", itemRef{identifier: "wi", state: factory.StateAwaitingInput})
	if got := next.(Model); got.form != nil || !strings.Contains(got.toast, "waiting on platform") {
		t.Errorf("form opened = %v, toast = %q", got.form != nil, got.toast)
	}

	m.viewer.Teams = []string{"platform"}
	next, _ = m.onDetailLoaded(detailLoadedMsg{identifier: "wi", detail: detail, pendingCheck: true})
	if !next.(Model).answerable["wi"] {
		t.Error("a responder's team doesn't see Provide input")
	}
}

func TestOnlyTheNewestDetailRefreshKeepsTicking(t *testing.T) {
	m := New(Options{})
	m.screen = screenDetail
	m.detail = newDetailModel("wi", "")
	m.detail.open = true
	_ = m.detailTick("wi")
	stale := m.detailTickSeq
	_ = m.detailTick("wi") // a manual refresh re-arms the timer
	if _, cmd := m.Update(detailTickMsg{identifier: "wi", seq: stale}); cmd != nil {
		t.Error("a superseded refresh chain is still polling")
	}
	if _, cmd := m.Update(detailTickMsg{identifier: "wi", seq: m.detailTickSeq}); cmd == nil {
		t.Error("the newest refresh chain stopped")
	}
}

func TestPullRequestsRendering(t *testing.T) {
	n := 487
	pr := factory.PullRequest{
		Identifier: "github:1", Title: "Fix overflow", URL: "https://github.com/acme/webapp/pull/487",
		PageURL: "https://app.getport.io/_pull_requestEntity?identifier=github%3A1", Number: &n,
		Repository: "acme/webapp", Status: factory.PullRequestOpen, ReviewStatus: "approved", ChecksStatus: "failure",
	}
	card := ansi.Strip(renderPullRequests(pullRequests{items: []factory.PullRequest{pr}, loaded: true}, 80))
	for _, want := range []string{"Pull requests", "Fix overflow #487", "Open", "Approved", "Failure", "acme/webapp", "Open in GitHub", "(p)", "Open pull request page", "(P)"} {
		if !strings.Contains(card, want) {
			t.Errorf("card misses %q:\n%s", want, card)
		}
	}
	if renderPullRequests(pullRequests{loaded: true}, 80) != "" {
		t.Error("no pull requests hide the section")
	}
	if !strings.Contains(ansi.Strip(renderPullRequests(pullRequests{}, 80)), "Loading") {
		t.Error("loading")
	}

	three := pullRequests{items: []factory.PullRequest{pr, pr, pr}, loaded: true}
	if got := ansi.Strip(pullRequestLinks(three)); got != "⎇ #487 ⎇ #487 +1" {
		t.Errorf("links = %q", got)
	}
	if got := ansi.Strip(pullRequestLinks(pullRequests{loaded: true})); got != "None yet" {
		t.Errorf("empty = %q", got)
	}
	if strings.Contains(ansi.Strip(renderPullRequests(three, 80)), "(p)") {
		t.Error("only a lone pull request offers the p key")
	}
}

func TestOpenLinkReportsFailures(t *testing.T) {
	original := openURL
	t.Cleanup(func() { openURL = original })
	var opened []string
	openURL = func(url string) error {
		opened = append(opened, url)
		return errors.New("no browser")
	}

	m := New(Options{})
	m.openLink("file:///etc/passwd")
	if len(opened) != 0 || !strings.Contains(m.toast, "only http and https") {
		t.Errorf("opened %v, toast %q: want an unsafe link refused", opened, m.toast)
	}
	updated, _ := m.Update(m.openLink("https://example.com")())
	if got := updated.(Model).toast; len(opened) != 1 || !strings.Contains(got, "no browser") {
		t.Errorf("opened %v, toast %q: want the browser error", opened, got)
	}
}

func TestTheHeaderAlwaysSaysExperimental(t *testing.T) {
	m, _ := newTestModel(t)
	m.org = "An organization with quite a long name"
	m.me = factory.User{Identifier: "dev@acme.io", Title: "Demo Dev"}
	for _, width := range []int{40, 80, 130} {
		m.width = width
		lines := strings.Split(ansi.Strip(m.header()), "\n")
		if len(lines) != 2 || !strings.Contains(lines[1], "Experimental") {
			t.Fatalf("width %d: header = %q, want two lines with the label on the second", width, lines)
		}
		if got := ansi.StringWidth(lines[1]); got != width {
			t.Errorf("width %d: the rule is %d wide", width, got)
		}
	}
}

func TestMarkdownDropsEncodedControlCharacters(t *testing.T) {
	md := newMarkdown(true)
	for _, text := range []string{
		"&#27;]52;c;aGk=&#7;", "&#x1B;]0;x", "&#27]0;x", "`&#27;]0;x`", "# &#27;]0;x", "[&#27;]0;x](https://x.io)",
		"&#2&#27;7;]0;x", "&#4294967323;]0;x", "- &#27;]0;x",
	} {
		got := md.render(text, 60)
		if strings.Contains(ansi.Strip(strings.ReplaceAll(got, "\x1b[m", "")), "\x1b") || strings.Contains(got, "\x1b]0") || strings.Contains(got, "\x1b]52") || strings.Contains(got, "\x1b\x1b") {
			t.Errorf("%q renders a control sequence: %q", text, got)
		}
	}
	if got := ansi.Strip(md.render("a &amp; b &#169;", 60)); !strings.Contains(got, "a & b ©") {
		t.Errorf("harmless entities changed: %q", got)
	}
}
