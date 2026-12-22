package ui

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/port-labs/port-cli/internal/api"
	"github.com/port-labs/port-cli/internal/auth"
	"github.com/port-labs/port-cli/internal/modules/factory"
)

// fakePort answers work item requests and records the ones that change something.
type fakePort struct {
	status  int
	answer  string
	actions []string
}

func newTestModel(t *testing.T, items ...factory.WorkItem) (Model, *fakePort) {
	t.Helper()
	fake := &fakePort{status: http.StatusOK, answer: `{}`}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id, isItem := strings.CutPrefix(r.URL.Path, "/factory/work-items/")
		switch {
		case isItem && r.Method == http.MethodGet:
			_, _ = io.WriteString(w, `{"workItem":{"identifier":"`+id+`","state":"running","stage":"code"}}`)
		case isItem:
			body, _ := io.ReadAll(r.Body)
			fake.actions = append(fake.actions, id+" "+string(body))
			w.WriteHeader(fake.status)
			_, _ = io.WriteString(w, fake.answer)
		default:
			_, _ = io.WriteString(w, `{"entities":[]}`)
		}
	}))
	t.Cleanup(srv.Close)

	token := &auth.Token{Token: "t", Claims: auth.Claims{Expiry: time.Now().Add(time.Hour)}}
	client := api.NewClient(api.ClientOpts{Token: token, APIURL: srv.URL})
	m := New(Options{Service: factory.NewService(client, srv.URL)})
	m.width, m.height = 120, 40
	m.list().setPresetCount(1)
	m.list().setItems(0, items, false, nil)
	return m, fake
}

func workItem(id string, state factory.State) factory.WorkItem {
	return factory.WorkItem{Identifier: id, Title: "Title " + id, State: state}
}

func update(m Model, msg tea.Msg) (Model, tea.Cmd) {
	next, cmd := m.Update(msg)
	return next.(Model), cmd
}

func press(m Model, key rune) (Model, tea.Cmd) {
	msg := tea.KeyPressMsg{Code: key}
	if key >= ' ' && key < 0x7f {
		msg.Text = string(key)
	}
	return update(m, msg)
}

func selectedID(m Model) string {
	item, _ := m.list().selected()
	return item.Identifier
}

func TestRetryAndCancelAskFirst(t *testing.T) {
	for key, want := range map[rune]string{'r': `a/retry {"do_it_myself":false}`, 'c': `a/cancel {}`} {
		for _, no := range []rune{'n', 'q', tea.KeyEscape} {
			m, fake := newTestModel(t, workItem("a", factory.StateFailed))
			m, cmd := press(m, key)
			if m.modal == nil || cmd != nil {
				t.Fatalf("%c: want a dialog and nothing sent", key)
			}
			if !strings.Contains(m.modal.body, "Title a") {
				t.Errorf("%c: the dialog doesn't name the item: %q", key, m.modal.body)
			}
			if m, cmd = press(m, no); m.modal != nil || cmd != nil || len(fake.actions) != 0 {
				t.Errorf("%c then %q: dialog %v, sent %v", key, no, m.modal != nil, fake.actions)
			}
		}
		for _, yes := range []rune{'y', tea.KeyEnter} {
			m, fake := newTestModel(t, workItem("a", factory.StateFailed))
			m, _ = press(m, key)
			m, cmd := press(m, yes)
			if cmd == nil {
				t.Fatalf("%c then %q: nothing sent", key, yes)
			}
			done := cmd()
			if len(fake.actions) != 1 || fake.actions[0] != want {
				t.Errorf("%c then %q: sent %v, want %s", key, yes, fake.actions, want)
			}
			if m, _ = update(m, done); m.toastErr || m.toast == "" {
				t.Errorf("%c: toast = %q, error = %v", key, m.toast, m.toastErr)
			}
		}
	}
}

func TestAFailedActionShowsTheError(t *testing.T) {
	m, fake := newTestModel(t, workItem("a", factory.StateFailed))
	fake.status, fake.answer = http.StatusForbidden, `{"message":"not allowed"}`
	m, _ = press(m, 'c')
	m, cmd := press(m, 'y')
	if m, _ = update(m, cmd()); !m.toastErr || !strings.Contains(m.toast, "not allowed") {
		t.Errorf("toast = %q, error = %v", m.toast, m.toastErr)
	}
}

func TestTakeOverSendsTheGuidance(t *testing.T) {
	m, fake := newTestModel(t, workItem("a", factory.StateRunning))
	m, load := press(m, 't')
	if m, _ = update(m, load()); m.modal == nil || len(fake.actions) != 0 {
		t.Fatalf("dialog %v, sent %v: want a dialog and nothing sent", m.modal != nil, fake.actions)
	}
	if closed, _ := press(m, tea.KeyEscape); closed.modal != nil || len(fake.actions) != 0 {
		t.Errorf("esc: dialog %v, sent %v", closed.modal != nil, fake.actions)
	}
	m, _ = press(m, 'x')
	_, cmd := press(m, tea.KeyEnter)
	cmd()
	if want := `a/take-over {"guidance":"x"}`; len(fake.actions) != 1 || fake.actions[0] != want {
		t.Errorf("sent %v, want %s", fake.actions, want)
	}
}

func TestTakeOverDialogStaysClosedAfterMovingOn(t *testing.T) {
	for name, moveOn := range map[string]func(Model) Model{
		"another item": func(m Model) Model { m, _ = press(m, 'j'); return m },
		"the filter":   func(m Model) Model { m, _ = press(m, '/'); return m },
		"another dialog": func(m Model) Model {
			m, _ = press(m, 'c')
			return m
		},
		"another item's page": func(m Model) Model {
			m, _ = press(m, 'j')
			m, _ = press(m, tea.KeyEnter)
			return m
		},
	} {
		m, _ := newTestModel(t, workItem("a", factory.StateRunning), workItem("b", factory.StateRunning))
		m, load := press(m, 't')
		reply := load()
		m = moveOn(m)
		before := m.modal
		if m, _ = update(m, reply); m.modal != before {
			t.Errorf("%s: a late take-over dialog opened", name)
		}
	}
}

func TestTheCursorStaysOnItsItem(t *testing.T) {
	a, b, c := workItem("a", factory.StateRunning), workItem("b", factory.StateRunning), workItem("c", factory.StateRunning)
	a.Line, b.Line = "one", "two"

	m, _ := newTestModel(t, a, b)
	m.list().setItems(0, []factory.WorkItem{c, b, a}, false, nil)
	if got := selectedID(m); got != "a" {
		t.Errorf("after a refresh: %q, want the untouched cursor on a", got)
	}

	m, _ = update(m, linesLoadedMsg{lines: factory.Lines{"one": "Z", "two": "A"}})
	if got := selectedID(m); got != "a" {
		t.Errorf("after the line titles load: %q, want a", got)
	}

	m, _ = press(m, '/')
	m, _ = press(m, 'b')
	m, _ = press(m, tea.KeyEnter)
	m.list().setItems(0, []factory.WorkItem{{Identifier: "b2", Title: "b2"}, b, a}, false, nil)
	if got := selectedID(m); got != "b" {
		t.Errorf("after filtering and a refresh: %q, want b", got)
	}

	m.list().setItems(0, nil, false, nil)
	if got := selectedID(m); got != "" {
		t.Errorf("an empty list selects %q", got)
	}
}

func inputForm(m Model, id string) Model {
	m.form = newFormModel(m.svc, id, id, factory.PendingInput{
		StageRun: id + "-1", Checkpoint: "approve",
		Schema: factory.InputSchema{
			Properties: map[string]factory.InputProperty{"reason": {Type: "string"}},
			Order:      []string{"reason"},
			Required:   []string{"reason"},
			Buttons:    []factory.InputButton{{Identifier: "ok", Label: "Approve", Variant: factory.ButtonPrimary}},
		},
	}, m.md)
	m.form.resize(m.width, m.bodyHeight(), m.md)
	m.form.init()
	m.screen = screenForm
	return m
}

func TestInputFormSendsTheAnswer(t *testing.T) {
	m, fake := newTestModel(t)
	m = inputForm(m, "a")

	m, _ = press(m, tea.KeyTab)
	if m, cmd := press(m, tea.KeyEnter); cmd != nil || !strings.Contains(m.form.err, "required") {
		t.Fatalf("an empty required field was sent, or has no error: %q", m.form.err)
	}
	m, _ = press(m, tea.KeyTab)
	m, _ = press(m, 'x')
	m, _ = press(m, tea.KeyTab)

	fake.status, fake.answer = http.StatusBadRequest, `{"message":"bad reason"}`
	m, cmd := press(m, tea.KeyEnter)
	if _, again := press(m, tea.KeyEnter); again != nil {
		t.Error("a second enter sends the answer twice")
	}
	m, _ = update(m, cmd())
	if m.form == nil || m.form.submitting || !strings.Contains(m.form.err, "bad reason") {
		t.Fatal("an API error should keep the form open and show it")
	}

	fake.status, fake.answer = http.StatusOK, `{"ignored":true}`
	m, cmd = press(m, tea.KeyEnter)
	m, _ = update(m, cmd())
	if m.form != nil || m.screen != screenList || !strings.Contains(m.toast, "already answered") {
		t.Errorf("form open %v, toast %q", m.form != nil, m.toast)
	}
	want := `a/decision {"button":"ok","stage_run":"a-1","checkpoint":"approve","fields":{"reason":"x"}}`
	if len(fake.actions) != 2 || fake.actions[1] != want {
		t.Errorf("sent %v, want %s", fake.actions, want)
	}
}

func TestALateAnswerLeavesOtherFormsAlone(t *testing.T) {
	m, _ := newTestModel(t)
	m = inputForm(m, "b")
	for _, msg := range []decisionDoneMsg{{identifier: "a", button: "Approve"}, {identifier: "a", err: io.ErrUnexpectedEOF}} {
		got, _ := update(m, msg)
		if got.form == nil || got.screen != screenForm || got.form.err != "" {
			t.Errorf("a's result (err %v) changed b's form", msg.err)
		}
		if got.toastErr != (msg.err != nil) || got.toast == "" {
			t.Errorf("a's result (err %v): toast = %q, error = %v", msg.err, got.toast, got.toastErr)
		}
	}
}

func TestAFormWithNothingToFocusIgnoresTab(t *testing.T) {
	f := newFormModel(nil, "a", "a", factory.PendingInput{}, newMarkdown(true))
	for _, key := range []tea.KeyPressMsg{{Code: tea.KeyTab}, {Code: tea.KeyTab, Mod: tea.ModShift}, {Code: tea.KeyEnter}} {
		if submit, _ := f.handleKey(key); submit != nil {
			t.Errorf("%s sent an answer", key)
		}
	}
}

func TestAnOpenItemKeepsRefreshing(t *testing.T) {
	m, _ := newTestModel(t, workItem("a", factory.StateRunning))
	m, _ = press(m, tea.KeyEnter)

	seq := m.detailTickSeq
	m, _ = update(m, detailLoadedMsg{identifier: "a", err: io.ErrUnexpectedEOF})
	if m.detailTickSeq == seq {
		t.Error("a failed load stops the refresh")
	}

	m = inputForm(m, "a")
	seq = m.detailTickSeq
	if m, _ = update(m, detailTickMsg{identifier: "a", seq: seq}); m.detailTickSeq == seq {
		t.Error("a refresh that comes due behind the form stops the refresh")
	}
	seq = m.detailTickSeq
	if m, _ = update(m, detailLoadedMsg{identifier: "a", detail: heldDetail("", 0)}); m.detailTickSeq == seq {
		t.Error("a load that finishes behind the form stops the refresh")
	}

	m, _ = press(m, tea.KeyEscape) // the form
	m, _ = press(m, tea.KeyEscape) // the item
	seq = m.detailTickSeq
	if m, cmd := update(m, detailTickMsg{identifier: "a", seq: seq}); cmd != nil || m.detailTickSeq != seq {
		t.Error("a closed item still refreshes")
	}
}

func TestEveryPendingInputGetsChecked(t *testing.T) {
	m := New(Options{})
	var items []factory.WorkItem
	for i := range 2*maxPendingChecks + 5 {
		items = append(items, workItem(string(rune('A'+i)), factory.StateAwaitingInput))
	}
	checks := map[string]int{}
	for range 6 {
		clear(m.refreshed) // a new refresh
		m.checkPendingInputs(items)
		if len(m.checking) != maxPendingChecks {
			t.Fatalf("checking %d items at once, want %d", len(m.checking), maxPendingChecks)
		}
		for id := range m.checking {
			checks[id]++
			delete(m.checking, id)
		}
		if m.checkPendingInputs(items); len(m.checking) != 0 {
			t.Fatalf("an overlapping tab checks %d more items in the same refresh", len(m.checking))
		}
	}
	for _, item := range items {
		if checks[item.Identifier] < 2 {
			t.Errorf("%s was checked %d times in 6 refreshes", item.Identifier, checks[item.Identifier])
		}
	}
}

func TestDetailLinksOnlyOpenHTTP(t *testing.T) {
	md := newMarkdown(true)
	links := func(url string) map[string]string {
		detail := &factory.Detail{}
		detail.WorkItem.Source.URL = url
		run := &factory.StageRun{Executor: factory.ExecutorClaude, ExecutorURL: url}
		return map[string]string{
			"artifact": artifactValue(factory.Artifact{Type: "url", Value: []byte(`"` + url + `"`)}, 80, md),
			"source":   renderSide(detail, pullRequests{}, 60),
			"session":  renderPanel(detail, factory.StagePanel{Run: run}, pullRequests{}, 80, md, "", false),
		}
	}
	const osc8 = "\x1b]8;"
	for name, got := range links("file:///etc/passwd") {
		if strings.Contains(got, osc8) {
			t.Errorf("%s: a file URL is a terminal link: %q", name, got)
		}
	}
	for name, got := range links("https://example.com/a") {
		if !strings.Contains(got, osc8) {
			t.Errorf("%s: an https URL isn't a terminal link: %q", name, got)
		}
	}
}

func TestActionsFromTheItemPageNameThatItem(t *testing.T) {
	m, fake := newTestModel(t, workItem("a", factory.StateFailed), workItem("b", factory.StateFailed))
	m, _ = press(m, 'j')
	m, _ = press(m, tea.KeyEnter)
	detail := &factory.Detail{WorkItem: factory.DetailWorkItem{Identifier: "b", Title: "Title b", State: factory.StateFailed}}
	m, _ = update(m, detailLoadedMsg{identifier: "b", detail: detail})
	if m.screen != screenDetail {
		t.Fatal("the item page isn't open")
	}
	for key, want := range map[rune]string{'r': `b/retry {"do_it_myself":false}`, 'c': `b/cancel {}`} {
		fake.actions = nil
		asked, _ := press(m, key)
		_, cmd := press(asked, 'y')
		if cmd == nil {
			t.Fatalf("%c: nothing sent", key)
		}
		cmd()
		if len(fake.actions) != 1 || fake.actions[0] != want {
			t.Errorf("%c: sent %v, want %s", key, fake.actions, want)
		}
	}
}

func TestInputFormSendsTheChosenOption(t *testing.T) {
	for name, tt := range map[string]struct {
		def  string
		keys []rune
		want string // "" means the form refuses to send
	}{
		"the default":       {`"m"`, nil, "m"},
		"a changed choice":  {`"m"`, []rune{tea.KeyRight}, "l"},
		"back from default": {`"m"`, []rune{tea.KeyLeft}, "s"},
		"nothing chosen":    {``, nil, ""},
	} {
		t.Run(name, func(t *testing.T) {
			m, fake := newTestModel(t)
			m.form = newFormModel(m.svc, "a", "a", factory.PendingInput{StageRun: "a-1", Checkpoint: "size", Schema: factory.InputSchema{
				Properties: map[string]factory.InputProperty{"size": {
					Type: "string", Default: []byte(tt.def), Enum: []json.RawMessage{[]byte(`"s"`), []byte(`"m"`), []byte(`"l"`)},
				}},
				Required: []string{"size"},
				Buttons:  []factory.InputButton{{Identifier: "ok"}},
			}}, m.md)
			m.form.resize(m.width, m.bodyHeight(), m.md)
			m.form.init()
			m.screen = screenForm
			for _, key := range tt.keys {
				m, _ = press(m, key)
			}
			m, _ = press(m, tea.KeyTab)
			m, cmd := press(m, tea.KeyEnter)
			if tt.want == "" {
				if cmd != nil || !strings.Contains(m.form.err, "required") {
					t.Errorf("sent without a choice, or no error: %q", m.form.err)
				}
				return
			}
			if cmd == nil {
				t.Fatalf("nothing sent: %q", m.form.err)
			}
			cmd()
			want := `a/decision {"button":"ok","stage_run":"a-1","checkpoint":"size","fields":{"size":"` + tt.want + `"}}`
			if len(fake.actions) != 1 || fake.actions[0] != want {
				t.Errorf("sent %v, want %s", fake.actions, want)
			}
		})
	}
}

func TestFilteringKeepsTheCursorOnAVisibleItem(t *testing.T) {
	m, _ := newTestModel(t, workItem("a1", factory.StateRunning), workItem("b1", factory.StateRunning))
	m, _ = press(m, 'j')
	m, _ = press(m, '/')
	if m, _ = press(m, '1'); selectedID(m) != "b1" {
		t.Errorf("while filtering: %q, want b1", selectedID(m))
	}
	if m, _ = press(m, tea.KeyEscape); selectedID(m) != "b1" {
		t.Errorf("after clearing the filter: %q, want b1", selectedID(m))
	}
}

func TestARefreshLoadsOnlyTheOpenTab(t *testing.T) {
	m, _ := newTestModel(t)
	next, _ := update(m, userLoadedMsg{user: factory.User{Identifier: "me"}})
	m = next
	m.inFlight = 0
	if m, _ = update(m, listTickMsg{}); m.inFlight != 1 {
		t.Errorf("a tick loads %d tabs, want 1", m.inFlight)
	}
	m.inFlight = 0
	m, cmd := press(m, tea.KeyTab)
	if cmd == nil || m.inFlight != 1 {
		t.Fatalf("switching tabs loads %d tabs, want 1", m.inFlight)
	}
	if msg, ok := cmd().(itemsLoadedMsg); !ok || msg.preset != 1 {
		t.Errorf("loaded %+v, want the opened tab", msg)
	}
	if _, cmd := press(m, '2'); cmd != nil {
		t.Error("choosing the open tab again loads it")
	}
}
