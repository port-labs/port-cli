package ui

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/port-labs/port-cli/internal/modules/factory"
	"github.com/port-labs/port-cli/internal/modules/factory/theme"
)

const (
	listRefreshEvery   = 30 * time.Second
	detailRefreshEvery = 10 * time.Second
	requestTimeout     = 30 * time.Second
	maxPendingChecks   = 25
)

type screen int

const (
	screenList screen = iota
	screenDetail
	screenForm
)

type Options struct {
	Service  *factory.Service
	AsUser   string
	DarkMode bool
	// The zero value is Port's theme.
	Theme theme.Palette
}

type Model struct {
	svc     *factory.Service
	asUser  string
	md      *markdown
	spinner spinner.Model
	width   int
	height  int
	screen  screen
	user    factory.User // whose work My work shows
	me      factory.User // who is signed in
	org     string
	viewer  *factory.Viewer // nil until the profile loads
	subject factory.Subject
	ready   bool

	dashboards []dashboard
	dash       int
	fatalErr   error

	stages     factory.Stages
	details    map[string]*factory.Detail
	answerable map[string]bool
	checking   map[string]bool
	lastCheck  map[string]int // checkSeq when an item was last checked
	checkSeq   int
	refreshed  map[string]bool // items checked since the last refresh started

	detailTickSeq int // only the newest detail refresh chain keeps ticking

	detail detailModel
	form   *formModel
	modal  *modal

	inFlight int
	toast    string
	toastErr bool
	toastSeq int
}

func New(opts Options) Model {
	if opts.Theme.Name == "" {
		opts.Theme = theme.Port(opts.DarkMode)
	}
	setTheme(opts.Theme)
	return Model{
		svc:        opts.Service,
		asUser:     opts.AsUser,
		md:         newMarkdown(opts.DarkMode),
		spinner:    spinner.New(spinner.WithSpinner(spinner.MiniDot), spinner.WithStyle(lipgloss.NewStyle().Foreground(colorAccent))),
		stages:     factory.Stages{},
		details:    map[string]*factory.Detail{},
		answerable: map[string]bool{},
		checking:   map[string]bool{},
		lastCheck:  map[string]int{},
		refreshed:  map[string]bool{},
		dashboards: []dashboard{
			{title: "My work", list: newListModel()},
			{title: "Factory work", presets: factory.FactoryWorkPresets(), list: newListModel()},
		},
	}
}

type dashboard struct {
	title   string
	presets []factory.Preset
	list    listModel
}

const myWorkDashboard = 0

func (m *Model) activeDashboard() *dashboard { return &m.dashboards[m.dash] }

func (m *Model) list() *listModel { return &m.activeDashboard().list }

func (m *Model) findItem(identifier string) (factory.WorkItem, bool) {
	for i := range m.dashboards {
		if item, ok := m.dashboards[i].list.find(identifier); ok {
			return item, true
		}
	}
	return factory.WorkItem{}, false
}

type userLoadedMsg struct {
	user    factory.User
	me      factory.User
	subject factory.Subject
	err     error
}

type sessionLoadedMsg struct {
	org    string
	viewer *factory.Viewer
}

type linesLoadedMsg struct {
	lines factory.Lines
	err   error
}

type stagesLoadedMsg struct {
	stages factory.Stages
	err    error
}

type itemsLoadedMsg struct {
	dash      int
	preset    int
	items     []factory.WorkItem
	truncated bool
	err       error
}

type detailLoadedMsg struct {
	identifier string
	detail     *factory.Detail
	err        error
	// Background checks only update the cache and never surface errors.
	pendingCheck bool
	takeOver     bool
	// Background checks skip the pull requests.
	pullRequests    []factory.PullRequest
	pullRequestsErr error
}

type actionDoneMsg struct {
	identifier string
	success    string
	err        error
}

type (
	listTickMsg   struct{}
	detailTickMsg struct {
		identifier string
		seq        int
	}
)
type toastExpiredMsg struct{ seq int }

func withTimeout() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), requestTimeout)
}

func (m Model) loadUser() tea.Cmd {
	svc, asUser := m.svc, m.asUser
	return func() tea.Msg {
		ctx, cancel := withTimeout()
		defer cancel()
		if asUser != "" {
			u, err := svc.User(ctx, asUser)
			// Without a user behind the token, --user still works and the header shows no name.
			me, _ := svc.CurrentUser(ctx)
			return userLoadedMsg{user: u, me: me, subject: factory.Subject{Identifier: u.Identifier, Teams: u.Teams}, err: err}
		}
		u, err := svc.CurrentUser(ctx)
		return userLoadedMsg{user: u, me: u, err: err}
	}
}

// Optional, so errors are dropped: without a profile the server decides who can answer.
func (m Model) loadSession() tea.Cmd {
	svc := m.svc
	return func() tea.Msg {
		ctx, cancel := withTimeout()
		defer cancel()
		org, err := svc.Organization(ctx)
		if err != nil {
			return sessionLoadedMsg{}
		}
		msg := sessionLoadedMsg{org: org.Name}
		if v, err := svc.Viewer(ctx, org.ID); err == nil {
			msg.viewer = &v
		}
		return msg
	}
}

func (m Model) loadLines() tea.Cmd {
	svc := m.svc
	return func() tea.Msg {
		ctx, cancel := withTimeout()
		defer cancel()
		lines, err := svc.Lines(ctx)
		return linesLoadedMsg{lines: lines, err: err}
	}
}

func (m Model) loadStages() tea.Cmd {
	svc := m.svc
	return func() tea.Msg {
		ctx, cancel := withTimeout()
		defer cancel()
		stages, err := svc.Stages(ctx)
		return stagesLoadedMsg{stages: stages, err: err}
	}
}

func (m *Model) loadPreset(dash, i int) tea.Cmd {
	m.inFlight++
	svc, preset := m.svc, m.dashboards[dash].presets[i]
	return func() tea.Msg {
		ctx, cancel := withTimeout()
		defer cancel()
		items, truncated, err := svc.ListWorkItems(ctx, preset)
		return itemsLoadedMsg{dash: dash, preset: i, items: items, truncated: truncated, err: err}
	}
}

// The other dashboards refresh when switched to.
func (m *Model) loadAllPresets() tea.Cmd {
	clear(m.refreshed)
	presets := m.activeDashboard().presets
	cmds := make([]tea.Cmd, len(presets))
	for i := range presets {
		cmds[i] = m.loadPreset(m.dash, i)
	}
	return tea.Batch(cmds...)
}

// The other tabs refresh when switched to.
func (m *Model) loadActivePreset() tea.Cmd {
	if !m.ready {
		return nil
	}
	clear(m.refreshed)
	return m.loadPreset(m.dash, m.list().active)
}

func (m *Model) switchTab(move func(*listModel)) tea.Cmd {
	before := m.list().active
	move(m.list())
	if m.list().active == before {
		return nil
	}
	return m.loadActivePreset()
}

func (m *Model) switchDashboard(delta int) tea.Cmd {
	n := len(m.dashboards)
	m.dash = (m.dash + delta + n) % n
	if !m.ready {
		return nil
	}
	return m.loadAllPresets()
}

func (m *Model) loadDetail(identifier string, pendingCheck bool) tea.Cmd {
	if !pendingCheck {
		m.inFlight++
	}
	svc := m.svc
	return func() tea.Msg {
		ctx, cancel := withTimeout()
		defer cancel()
		msg := detailLoadedMsg{identifier: identifier, pendingCheck: pendingCheck}
		var wg sync.WaitGroup
		if !pendingCheck {
			wg.Go(func() { msg.pullRequests, msg.pullRequestsErr = svc.PullRequests(ctx, identifier) })
		}
		msg.detail, msg.err = svc.Detail(ctx, identifier)
		wg.Wait()
		return msg
	}
}

// Fresh, since whether the viewer holds the try decides what the dialog offers.
func (m *Model) loadTakeOver(identifier string) tea.Cmd {
	load := m.loadDetail(identifier, false)
	return func() tea.Msg {
		msg, ok := load().(detailLoadedMsg)
		if !ok {
			return nil
		}
		msg.takeOver = true
		return msg
	}
}

func (m *Model) showToast(text string, isErr bool) tea.Cmd {
	m.toastSeq++
	m.toast, m.toastErr = text, isErr
	seq := m.toastSeq
	wait := 4 * time.Second
	if isErr {
		wait = 8 * time.Second
	}
	return tea.Tick(wait, func(time.Time) tea.Msg { return toastExpiredMsg{seq: seq} })
}

func listTick() tea.Cmd {
	return tea.Tick(listRefreshEvery, func(time.Time) tea.Msg { return listTickMsg{} })
}

func (m *Model) detailTick(identifier string) tea.Cmd {
	m.detailTickSeq++
	seq := m.detailTickSeq
	return tea.Tick(detailRefreshEvery, func(time.Time) tea.Msg { return detailTickMsg{identifier: identifier, seq: seq} })
}

func (m *Model) refreshesDetail(identifier string) bool {
	return m.detail.open && m.detail.identifier == identifier && m.detail.live()
}

func (m Model) Init() tea.Cmd {
	return tea.Batch(m.loadUser(), m.loadSession(), m.loadStages(), m.loadLines(), m.spinner.Tick, listTick())
}

func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.detail.resize(m.width, m.bodyHeight(), m.md, m.stages)
		if m.form != nil {
			m.form.resize(m.width, m.bodyHeight(), m.md)
		}
		return m, nil

	case spinner.TickMsg:
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd

	case userLoadedMsg:
		if msg.err != nil {
			m.fatalErr = msg.err
			return m, nil
		}
		m.user, m.me, m.subject, m.ready = msg.user, msg.me, msg.subject, true
		m.dashboards[myWorkDashboard].presets = m.subject.Presets()
		if name := m.user.FirstName(); name != "" {
			m.dashboards[myWorkDashboard].title = name + "'s work"
		}
		for i := range m.dashboards {
			m.dashboards[i].list.setPresetCount(len(m.dashboards[i].presets))
		}
		return m, m.loadAllPresets()

	case sessionLoadedMsg:
		m.org, m.viewer = msg.org, msg.viewer
		for id, d := range m.details {
			m.answerable[id] = m.viewer.CanAnswer(d.PendingInput)
		}
		m.detail.setViewer(m.viewer, m.viewerEmail())
		return m, nil

	case linesLoadedMsg:
		if msg.err != nil {
			return m, m.showToast("Couldn't load factory lines: "+msg.err.Error(), true)
		}
		for i := range m.dashboards {
			m.dashboards[i].list.setLines(msg.lines)
		}
		return m, nil

	case stagesLoadedMsg:
		if msg.err != nil {
			return m, m.showToast("Couldn't load stage titles: "+msg.err.Error(), true)
		}
		m.stages = msg.stages
		m.detail.rebuild(m.md, m.stages)
		return m, nil

	case itemsLoadedMsg:
		m.inFlight--
		m.dashboards[msg.dash].list.setItems(msg.preset, msg.items, msg.truncated, msg.err)
		return m, m.checkPendingInputs(msg.items)

	case detailLoadedMsg:
		return m.onDetailLoaded(msg)

	case actionDoneMsg:
		m.inFlight--
		if msg.err != nil {
			return m, m.showToast(msg.err.Error(), true)
		}
		cmds := []tea.Cmd{m.showToast(msg.success, false), m.loadAllPresets()}
		if m.screen != screenList && m.detail.identifier == msg.identifier {
			cmds = append(cmds, m.loadDetail(msg.identifier, false))
		}
		return m, tea.Batch(cmds...)

	case decisionDoneMsg:
		return m.onDecisionDone(msg)

	case listTickMsg:
		if !m.ready {
			return m, listTick()
		}
		return m, tea.Batch(m.loadActivePreset(), listTick())

	case detailTickMsg:
		if msg.seq != m.detailTickSeq || !m.refreshesDetail(msg.identifier) {
			return m, nil
		}
		if m.screen != screenDetail {
			return m, m.detailTick(msg.identifier) // wait for the input form to close
		}
		return m, m.loadDetail(msg.identifier, false)

	case linkFailedMsg:
		return m, m.showToast(msg.err.Error(), true)

	case toastExpiredMsg:
		if msg.seq == m.toastSeq {
			m.toast = ""
		}
		return m, nil

	case tea.KeyPressMsg:
		return m.onKey(msg)
	}

	return m.forward(msg)
}

func (m Model) forward(msg tea.Msg) (tea.Model, tea.Cmd) {
	var cmd tea.Cmd
	switch {
	case m.modal != nil:
		cmd = m.modal.update(msg)
	case m.screen == screenForm && m.form != nil:
		cmd = m.form.update(msg)
	case m.screen == screenDetail:
		cmd = m.detail.update(msg)
	}
	return m, cmd
}

// checkPendingInputs mirrors AwaitingInputActionCell: Provide input needs an open input.
func (m *Model) checkPendingInputs(items []factory.WorkItem) tea.Cmd {
	var due []string
	for _, item := range items {
		// Presets overlap, so the same item can arrive from several at once.
		if item.State == factory.StateAwaitingInput && !m.checking[item.Identifier] && !m.refreshed[item.Identifier] {
			due = append(due, item.Identifier)
		}
	}
	// Longest unchecked first, so every item gets its turn when there are more than one refresh can check.
	slices.SortStableFunc(due, func(a, b string) int { return cmp.Compare(m.lastCheck[a], m.lastCheck[b]) })

	var cmds []tea.Cmd
	for _, identifier := range due[:min(len(due), max(maxPendingChecks-len(m.refreshed), 0))] {
		m.checkSeq++
		m.lastCheck[identifier] = m.checkSeq
		m.checking[identifier] = true
		m.refreshed[identifier] = true
		cmds = append(cmds, m.loadDetail(identifier, true))
	}
	return tea.Batch(cmds...)
}

func (m Model) onDetailLoaded(msg detailLoadedMsg) (tea.Model, tea.Cmd) {
	if msg.pendingCheck {
		delete(m.checking, msg.identifier)
	} else {
		m.inFlight--
	}
	if !msg.pendingCheck && m.detail.identifier == msg.identifier && m.screen != screenList {
		m.detail.setPullRequests(msg.pullRequests, msg.pullRequestsErr)
	}
	if msg.err != nil {
		if msg.pendingCheck {
			return m, nil
		}
		if m.screen == screenDetail && m.detail.identifier == msg.identifier {
			m.detail.err = msg.err
			m.detail.rebuild(m.md, m.stages)
		}
		cmds := []tea.Cmd{m.showToast(msg.err.Error(), true)}
		if m.refreshesDetail(msg.identifier) {
			cmds = append(cmds, m.detailTick(msg.identifier))
		}
		return m, tea.Batch(cmds...)
	}

	m.details[msg.identifier] = msg.detail
	m.answerable[msg.identifier] = m.viewer.CanAnswer(msg.detail.PendingInput)

	var cmds []tea.Cmd
	// The user may have moved on while it loaded, and the dialog would take their next enter.
	if msg.takeOver && m.focusedItem() == msg.identifier {
		cmds = append(cmds, m.openTakeOver(msg.identifier))
	}
	if m.detail.identifier == msg.identifier && m.screen != screenList {
		m.detail.setData(msg.detail, m.md, m.stages)
		if m.refreshesDetail(msg.identifier) && !msg.pendingCheck {
			cmds = append(cmds, m.detailTick(msg.identifier))
		}
	}
	return m, tea.Batch(cmds...)
}

// focusedItem is the work item that item actions apply to, or "" while a dialog, form or filter has the keyboard.
func (m *Model) focusedItem() string {
	switch {
	case m.modal != nil:
		return ""
	case m.screen == screenDetail:
		return m.detail.identifier
	case m.screen == screenList && !m.list().filtering:
		item, _ := m.list().selected()
		return item.Identifier
	}
	return ""
}

func (m Model) viewerEmail() string {
	if m.viewer != nil && m.viewer.Email != "" {
		return m.viewer.Email
	}
	return m.me.Identifier
}

func (m *Model) openTakeOver(identifier string) tea.Cmd {
	d := m.details[identifier]
	if !d.WorkItem.State.CanTakeOver() {
		return m.showToast("You can take over running or failed work items only", true)
	}
	stage := d.StageTitle(d.WorkItem.Stage, m.stages)
	if run := d.CurrentRun(); run.IsHeldBy(m.viewerEmail()) {
		body := "This stage is already yours, so there is nothing to take over."
		if run.IsTakenOver() {
			body = "You already took over this stage, so there is nothing more to take over."
		}
		m.modal = newNoticeModal(takeOverTitle(stage), body)
		return nil
	}
	svc := m.svc
	m.modal = newTakeOverModal(stage, func(guidance string) tea.Cmd {
		return func() tea.Msg {
			ctx, cancel := withTimeout()
			defer cancel()
			return actionDoneMsg{identifier: identifier, success: "You took over this stage", err: svc.TakeOver(ctx, identifier, guidance)}
		}
	}, m.width)
	return m.modal.init()
}

func (m Model) onDecisionDone(msg decisionDoneMsg) (tea.Model, tea.Cmd) {
	m.inFlight--
	// The user may have closed the form, or opened another item's, while the answer was sent.
	formOpen := m.form != nil && m.form.identifier == msg.identifier
	if msg.err != nil {
		if !formOpen {
			return m, m.showToast("Couldn't send the answer: "+msg.err.Error(), true)
		}
		m.form.submitting = false
		m.form.err = msg.err.Error()
		m.form.render()
		return m, nil
	}

	text := fmt.Sprintf("Sent %q", msg.button)
	if msg.ignored {
		text = "This input was already answered, nothing changed"
	}
	if formOpen {
		m.form = nil
		m.screen = m.returnScreen()
	}
	cmds := []tea.Cmd{m.showToast(text, false), m.loadAllPresets()}
	if m.detail.identifier == msg.identifier {
		cmds = append(cmds, m.loadDetail(msg.identifier, false))
	}
	return m, tea.Batch(cmds...)
}

func (m Model) returnScreen() screen {
	if m.detail.identifier != "" && m.detail.open {
		return screenDetail
	}
	return screenList
}

func (m Model) onKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if msg.String() == "ctrl+c" {
		return m, tea.Quit
	}
	if m.fatalErr != nil {
		if msg.String() == "q" || msg.String() == "esc" {
			return m, tea.Quit
		}
		return m, nil
	}
	if m.modal != nil {
		closed, action, cmd := m.modal.handleKey(msg)
		if closed {
			m.modal = nil
		}
		if action != nil {
			m.inFlight++ // decremented by actionDoneMsg
			return m, action
		}
		return m, cmd
	}

	switch m.screen {
	case screenForm:
		return m.onFormKey(msg)
	case screenDetail:
		return m.onDetailKey(msg)
	default:
		return m.onListKey(msg)
	}
}

func (m Model) onListKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if m.list().filtering {
		return m, m.list().updateFilter(msg)
	}

	item, hasItem := m.list().selected()
	switch msg.String() {
	case "q":
		return m, tea.Quit
	case "esc":
		if m.list().filter.Value() != "" {
			m.list().clearFilter()
		}
		return m, nil
	case "/":
		return m, m.list().startFilter()
	case "tab", "right", "l":
		return m, m.switchTab(func(l *listModel) { l.switchPreset(1) })
	case "shift+tab", "left", "h":
		return m, m.switchTab(func(l *listModel) { l.switchPreset(-1) })
	case "d":
		return m, m.switchDashboard(1)
	case "D":
		return m, m.switchDashboard(-1)
	case "1", "2", "3", "4", "5", "6", "7", "8", "9":
		return m, m.switchTab(func(l *listModel) { l.selectPreset(int(msg.String()[0] - '1')) })
	case "up", "k":
		m.list().move(-1)
	case "down", "j":
		m.list().move(1)
	case "ctrl+u", "pgup":
		m.list().move(-max(m.listPageSize()/2, 1))
	case "ctrl+d", "pgdown":
		m.list().move(max(m.listPageSize()/2, 1))
	case "home", "g":
		m.list().move(-1 << 30)
	case "end", "G":
		m.list().move(1 << 30)
	case "R", "ctrl+r":
		if !m.ready {
			return m, nil
		}
		return m, m.loadAllPresets()
	case "enter":
		if hasItem {
			return m, m.openDetail(item.Identifier, item.Title)
		}
	default:
		if hasItem {
			if model, cmd, ok := m.itemAction(msg.String(), itemRef{item.Identifier, item.Title, item.State, item.SourceURL}); ok {
				return model, cmd
			}
		}
	}
	return m, nil
}

func (m Model) onDetailKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "esc", "q", "backspace":
		m.screen = screenList
		m.detail.open = false
		return m, nil
	case "R", "ctrl+r":
		return m, m.loadDetail(m.detail.identifier, false)
	case "left", "h":
		m.detail.moveStage(-1)
		return m, nil
	case "right", "l":
		m.detail.moveStage(1)
		return m, nil
	case "e":
		p, ok := m.detail.panel()
		if !ok || p.Run == nil || p.Run.ExecutorURL == "" {
			return m, m.showToast("This stage has no session to open", true)
		}
		return m, m.openLink(p.Run.ExecutorURL)
	case "p", "P":
		pr, problem := m.detail.lonePullRequest()
		if problem != "" {
			return m, m.showToast(problem, true)
		}
		target := pr.URL
		if msg.String() == "P" {
			target = pr.PageURL
		}
		return m, m.openLink(target)
	}
	if d := m.detail.data; d != nil {
		source := d.WorkItem.Source.URL
		if item, ok := m.findItem(d.WorkItem.Identifier); ok && source == "" {
			source = item.SourceURL
		}
		if model, cmd, ok := m.itemAction(msg.String(), itemRef{d.WorkItem.Identifier, d.WorkItem.Title, d.WorkItem.State, source}); ok {
			return model, cmd
		}
	}
	return m, m.detail.update(msg)
}

func (m Model) onFormKey(msg tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	if msg.String() == "esc" {
		m.form = nil
		m.screen = m.returnScreen()
		return m, nil
	}
	submit, cmd := m.form.handleKey(msg)
	if submit != nil {
		m.inFlight++
		return m, submit
	}
	return m, cmd
}

type itemRef struct {
	identifier string
	title      string
	state      factory.State
	sourceURL  string
}

func (m Model) itemAction(key string, item itemRef) (model tea.Model, cmd tea.Cmd, ok bool) {
	svc, identifier, title := m.svc, item.identifier, item.title
	switch key {
	case "o":
		return m, m.openLink(svc.WorkItemURL(identifier)), true
	case "s":
		if item.sourceURL == "" {
			return m, m.showToast("This work item has no source link", true), true
		}
		return m, m.openLink(item.sourceURL), true
	case "i":
		if item.state != factory.StateAwaitingInput {
			return m, m.showToast("This work item isn't waiting for input", true), true
		}
		d, ok := m.details[identifier]
		if !ok {
			return m, m.showToast("Still checking what this work item is waiting for…", false), true
		}
		if d.PendingInput == nil {
			return m, m.showToast("This work item is no longer waiting for input. It may have been answered or moved on.", true), true
		}
		if !m.viewer.CanAnswer(d.PendingInput) {
			msg := "You can't answer this input"
			if who := d.PendingInput.Responders.All(); len(who) > 0 {
				msg += ". It's waiting on " + strings.Join(who, ", ")
			}
			return m, m.showToast(msg, true), true
		}
		m.form = newFormModel(svc, identifier, d.WorkItem.Title, *d.PendingInput, m.md)
		m.form.resize(m.width, m.bodyHeight(), m.md)
		m.screen = screenForm
		return m, m.form.init(), true
	case "r":
		if !item.state.CanRetry() {
			return m, m.showToast("Only failed work items can be retried", true), true
		}
		m.modal = newConfirmModal("Retry work item?", m.retryBody(identifier, title), "Retry", "Not now",
			func() tea.Msg {
				ctx, cancel := withTimeout()
				defer cancel()
				return actionDoneMsg{identifier: identifier, success: "Retrying the work item", err: svc.Retry(ctx, identifier)}
			},
		)
	case "c":
		if !item.state.CanCancel() {
			return m, m.showToast("This work item is already closed", true), true
		}
		// Copy from WorkItemActions' cancel dialog, plus the title.
		m.modal = newConfirmModal(
			"Cancel this work item?",
			fmt.Sprintf("%q: its open try stops and the work item ends. This cannot be undone.", title),
			"Cancel work item", "Keep work item",
			func() tea.Msg {
				ctx, cancel := withTimeout()
				defer cancel()
				return actionDoneMsg{identifier: identifier, success: "Work item cancelled", err: svc.Cancel(ctx, identifier)}
			},
		)
	case "t":
		if !item.state.CanTakeOver() {
			return m, m.showToast("You can take over running or failed work items only", true), true
		}
		return m, m.loadTakeOver(identifier), true
	default:
		return m, nil, false
	}
	return m, nil, true
}

func (m Model) stageOf(identifier string) factory.StageInfo {
	if d, ok := m.details[identifier]; ok && d.Stage != nil {
		return factory.StageInfo{Title: d.Stage.Title, MaxTries: d.Stage.MaxTries}
	}
	if item, ok := m.findItem(identifier); ok {
		return factory.StageInfo{Title: m.stages.Title(item.Stage), MaxTries: m.stages[item.Stage].MaxTries}
	}
	return factory.StageInfo{}
}

// retryBody mirrors WorkItemsService.retry, which resets tries and counts a human intervention.
func (m Model) retryBody(identifier, title string) string {
	stage := m.stageOf(identifier)
	what := fmt.Sprintf("%q runs its current stage again", title)
	if stage.Title != "" {
		what = fmt.Sprintf("%q runs the %q stage again", title, stage.Title)
	}
	if stage.MaxTries > 0 {
		what += fmt.Sprintf(", starting over at try 1/%d", stage.MaxTries)
	}
	return what + ". This counts as a human intervention."
}

func (m *Model) openDetail(identifier, title string) tea.Cmd {
	m.screen = screenDetail
	m.detail = newDetailModel(identifier, title)
	m.detail.setViewer(m.viewer, m.viewerEmail())
	m.detail.open = true
	m.detail.resize(m.width, m.bodyHeight(), m.md, m.stages)
	if d, ok := m.details[identifier]; ok {
		m.detail.setData(d, m.md, m.stages)
	}
	return m.loadDetail(identifier, false)
}

const (
	headerHeight = 2
	footerHeight = 2
)

func (m Model) bodyHeight() int { return max(m.height-headerHeight-footerHeight, 3) }

func (m Model) listPageSize() int { return max(m.bodyHeight()-2, 1) }

func (m Model) View() tea.View {
	v := tea.NewView(m.render())
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	v.WindowTitle = "Port Factory"
	return v
}

func (m Model) render() string {
	if m.width == 0 {
		return ""
	}
	if m.fatalErr != nil {
		return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center,
			styleModal.BorderForeground(colorFailed).Render(
				styleError.Bold(true).Render("Couldn't start")+"\n\n"+
					lipgloss.NewStyle().Width(min(70, m.width-8)).Render(m.fatalErr.Error())+"\n\n"+
					styleMuted.Render("q to quit")))
	}

	var body, help string
	switch m.screen {
	case screenForm:
		body, help = m.form.view(), m.form.help()
	case screenDetail:
		body, help = m.detail.view(), m.detailHelp()
	default:
		body = m.list().view(m.width, m.bodyHeight(), m.activeDashboard().presets, m.stages, m.answerable, m.ready)
		help = m.listHelp()
	}

	if m.modal != nil {
		body = lipgloss.Place(m.width, m.bodyHeight(), lipgloss.Center, lipgloss.Center, m.modal.view())
	}

	body = lipgloss.NewStyle().Height(m.bodyHeight()).MaxHeight(m.bodyHeight()).Render(body)
	return lipgloss.JoinVertical(lipgloss.Left, m.header(), body, m.footer(help))
}

func (m Model) header() string {
	left := ""
	if m.org != "" {
		left = styleBold.Render(m.org) + styleMuted.Render("  ›  ")
	}
	left += styleTitle.Render("⚙ Port Factory") + styleMuted.Render("  ›  ")
	for i, d := range m.dashboards {
		if i > 0 {
			left += styleMuted.Render("  ")
		}
		if i == m.dash {
			left += styleBold.Underline(true).Render(d.title)
		} else {
			left += styleMuted.Render(d.title)
		}
	}
	if m.dash == myWorkDashboard && m.asUser != "" && m.user.Identifier != "" {
		left += styleMuted.Render("  (viewing as " + m.user.Identifier + ")")
	}

	status := ""
	if m.inFlight > 0 || !m.ready {
		status = m.spinner.View() + styleMuted.Render(" loading")
	} else if !m.list().loadedAt.IsZero() {
		status = styleMuted.Render("updated " + ago(m.list().loadedAt))
	}
	who := m.me.Title
	if who == "" {
		who = m.me.Identifier
	}
	right := status
	if who != "" {
		if right != "" {
			right += styleMuted.Render("  ·  ")
		}
		right += styleBold.Render(who)
		// On a narrow terminal the name wins over the refresh status.
		if lipgloss.Width(left)+lipgloss.Width(right)+1 > m.width {
			right = styleBold.Render(who)
		}
	}

	gap := max(m.width-lipgloss.Width(left)-lipgloss.Width(right), 1)
	line := left + strings.Repeat(" ", gap) + right
	// On the rule rather than the line above, which a narrow terminal cuts off.
	rule := styleMuted.Render("── ") + lipgloss.NewStyle().Foreground(colorAwaiting).Render("Experimental") + " "
	rule += styleMuted.Render(strings.Repeat("─", max(m.width-lipgloss.Width(rule), 0)))
	return fit(line, m.width) + "\n" + fit(rule, m.width)
}

func (m Model) footer(help string) string {
	status := ""
	if m.toast != "" {
		if m.toastErr {
			status = styleError.Render("✕ " + m.toast)
		} else {
			status = styleSuccess.Render("✓ " + m.toast)
		}
	}
	return fit(status, m.width) + "\n" + fit(help, m.width)
}

func keyHelp(pairs ...string) string {
	var parts []string
	for i := 0; i+1 < len(pairs); i += 2 {
		parts = append(parts, styleKey.Render(pairs[i])+" "+styleMuted.Render(pairs[i+1]))
	}
	return strings.Join(parts, styleMuted.Render(" · "))
}

func (m Model) listHelp() string {
	if m.list().filtering {
		return keyHelp("enter", "apply", "esc", "clear")
	}
	pairs := []string{"↑↓", "move", "tab", "preset", "enter", "open"}
	if item, ok := m.list().selected(); ok {
		pairs = append(pairs, itemActionHelp(item.State, m.answerable[item.Identifier], item.SourceURL != "")...)
	}
	pairs = append(pairs, "/", "filter", "d", "dashboard", "R", "refresh", "q", "quit")
	return keyHelp(pairs...)
}

func (m Model) detailHelp() string {
	pairs := []string{"↑↓", "scroll", "ctrl+d/u", "page", "←→", "stage", "esc", "back"}
	if d := m.detail.data; d != nil {
		pairs = append(pairs, itemActionHelp(d.WorkItem.State, m.viewer.CanAnswer(d.PendingInput), d.WorkItem.Source.URL != "")...)
		if p, ok := m.detail.panel(); ok && p.Run != nil && p.Run.ExecutorURL != "" {
			pairs = append(pairs, "e", "session")
		}
		if _, problem := m.detail.lonePullRequest(); problem == "" {
			pairs = append(pairs, "p/P", "pull request")
		}
	}
	pairs = append(pairs, "o", "open in Port", "R", "refresh")
	return keyHelp(pairs...)
}

func itemActionHelp(state factory.State, canAnswer, hasSource bool) []string {
	var pairs []string
	if state == factory.StateAwaitingInput && canAnswer {
		pairs = append(pairs, "i", "provide input")
	}
	if state.CanRetry() {
		pairs = append(pairs, "r", "retry")
	}
	if state.CanTakeOver() {
		pairs = append(pairs, "t", "take over")
	}
	if state.CanCancel() {
		pairs = append(pairs, "c", "cancel")
	}
	if hasSource {
		pairs = append(pairs, "s", "source")
	}
	return pairs
}
