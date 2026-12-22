package ui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"charm.land/bubbles/v2/viewport"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/port-labs/port-cli/internal/modules/factory"
)

// Wide terminals get WorkItemOverviewLayout's three columns; narrow ones stack them.

const (
	wideMinWidth = 120
	railWidth    = 30
	sideWidth    = 42
	detailHead   = 3
)

type detailModel struct {
	identifier string
	title      string
	viewer     *factory.Viewer
	email      string
	open       bool
	data       *factory.Detail
	err        error
	vp         viewport.Model
	width      int
	height     int

	// Once the work item moves on, the panel follows the current stage again, like the web page.
	stage    string
	stageFor string

	md     *markdown
	stages factory.Stages

	prs pullRequests
}

type pullRequests struct {
	items  []factory.PullRequest
	loaded bool
	err    error
}

// The p and P keys need one pull request to open; with several, the cards' links pick one.
func (d *detailModel) lonePullRequest() (pr factory.PullRequest, problem string) {
	switch n := len(d.prs.items); {
	case !d.prs.loaded:
		return pr, "Still loading the pull requests…"
	case n == 0:
		return pr, "This work item has no pull requests"
	case n > 1:
		return pr, fmt.Sprintf("This work item has %d pull requests. Click one in the stage panel to open it", n)
	}
	return d.prs.items[0], ""
}

// A failed refresh keeps the pull requests already shown.
func (d *detailModel) setPullRequests(items []factory.PullRequest, err error) {
	if err != nil {
		if !d.prs.loaded {
			d.prs.err = err
		}
	} else {
		d.prs = pullRequests{items: items, loaded: true}
	}
	d.rebuild(d.md, d.stages)
}

func newDetailModel(identifier, title string) detailModel {
	vp := viewport.New()
	vp.MouseWheelEnabled = true
	return detailModel{identifier: identifier, title: title, vp: vp}
}

func (d *detailModel) setViewer(viewer *factory.Viewer, email string) {
	d.viewer, d.email = viewer, email
	d.rebuild(d.md, d.stages)
}

func (d *detailModel) live() bool {
	if d.data == nil {
		return true
	}
	switch d.data.WorkItem.State {
	case factory.StateDone, factory.StateCancelled:
		return false
	}
	return true
}

func (d *detailModel) wide() bool { return d.width >= wideMinWidth }

func (d *detailModel) centerWidth() int {
	if d.wide() {
		return d.width - railWidth - sideWidth - 4 // borders and gutters
	}
	return d.width
}

func (d *detailModel) bodyHeight() int { return max(d.height-detailHead, 1) }

func (d *detailModel) resize(width, height int, md *markdown, stages factory.Stages) {
	d.width, d.height = width, height
	d.vp.SetWidth(d.centerWidth())
	d.vp.SetHeight(d.bodyHeight())
	d.rebuild(md, stages)
}

func (d *detailModel) setData(data *factory.Detail, md *markdown, stages factory.Stages) {
	d.data, d.err = data, nil
	if data.WorkItem.Title != "" {
		d.title = data.WorkItem.Title
	}
	d.rebuild(md, stages)
}

func (d *detailModel) update(msg tea.Msg) tea.Cmd {
	var cmd tea.Cmd
	d.vp, cmd = d.vp.Update(msg)
	return cmd
}

func (d *detailModel) selectedStage() string {
	if d.data == nil {
		return ""
	}
	if d.stage != "" && d.stageFor == d.data.WorkItem.Stage {
		return d.stage
	}
	return d.data.WorkItem.Stage
}

func (d *detailModel) moveStage(delta int) {
	if d.data == nil {
		return
	}
	rs := d.data.RunStages(d.stages)
	if len(rs) == 0 {
		return
	}
	cur := 0
	for i, s := range rs {
		if s.Identifier == d.selectedStage() {
			cur = i
		}
	}
	next := min(max(cur+delta, 0), len(rs)-1)
	if next == cur {
		return
	}
	d.stage, d.stageFor = rs[next].Identifier, d.data.WorkItem.Stage
	d.rebuild(d.md, d.stages)
	d.vp.GotoTop()
}

func (d *detailModel) panel() (factory.StagePanel, bool) {
	if d.data == nil {
		return factory.StagePanel{}, false
	}
	return d.data.Panel(d.selectedStage(), d.stages), true
}

func (d *detailModel) view() string {
	head := styleBold.Render(fit(oneLine(d.title), max(d.width-2, 1)))
	meta := styleMuted.Render(d.identifier)
	if d.data != nil {
		meta = stateBadge(d.data.WorkItem.State) + "  " + meta
		if line := d.data.WorkItem.Line; line != "" {
			meta += styleMuted.Render("  ·  " + line)
		}
	}
	top := head + "\n" + fit(meta, d.width) + "\n\n"
	if !d.wide() || d.data == nil {
		return top + d.vp.View()
	}

	h := d.bodyHeight()
	rail := lipgloss.NewStyle().Width(railWidth).Height(h).MaxHeight(h).
		Border(lipgloss.NormalBorder(), false, true, false, false).BorderForeground(colorBorder).
		Render(renderRail(d.data.RunStages(d.stages), d.selectedStage(), railWidth-2))
	side := lipgloss.NewStyle().Width(sideWidth).Height(h).MaxHeight(h).PaddingLeft(1).
		Border(lipgloss.NormalBorder(), false, false, false, true).BorderForeground(colorBorder).
		Render(renderSide(d.data, d.prs, sideWidth-2))
	center := lipgloss.NewStyle().PaddingLeft(1).PaddingRight(1).Render(d.vp.View())
	return top + lipgloss.JoinHorizontal(lipgloss.Top, rail, center, side)
}

func (d *detailModel) rebuild(md *markdown, stages factory.Stages) {
	d.md, d.stages = md, stages
	if d.width == 0 {
		return
	}
	d.vp.SetWidth(d.centerWidth())
	switch {
	case d.data == nil && d.err != nil:
		d.vp.SetContent(styleError.Render("Couldn't load this work item: " + d.err.Error()))
		return
	case d.data == nil:
		d.vp.SetContent(styleMuted.Render("Loading…"))
		return
	}

	w := d.centerWidth()
	p, _ := d.panel()
	var b strings.Builder
	if !d.wide() {
		w = d.width - 1
		b.WriteString(renderRailInline(d.data.RunStages(stages), d.selectedStage(), w) + "\n\n")
	}
	b.WriteString(renderPanel(d.data, p, d.prs, w, md, d.email, d.viewer.CanAnswer(p.PendingInput)))
	if !d.wide() {
		b.WriteString(section("Details") + renderSide(d.data, d.prs, w))
	}
	if desc := strings.TrimSpace(d.data.WorkItem.Description); desc != "" {
		b.WriteString(section("Description") + md.render(desc, w))
	}
	d.vp.SetContent(strings.TrimRight(b.String(), "\n"))
}

// The stage rail mirrors VerticalRunStagesGraph.

// stageMarker mirrors RunStageStatusMarker.
func stageMarker(s factory.RunStageStatus) string {
	switch s {
	case factory.StageSuccess:
		return "✓"
	case factory.StageFailed:
		return "✕"
	case factory.StageRunning:
		return lipgloss.NewStyle().Foreground(colorLive).Render("◉")
	case factory.StageAwaiting:
		return lipgloss.NewStyle().Foreground(colorAwaiting).Render("◆")
	}
	return lipgloss.NewStyle().Foreground(colorFaint).Render("○")
}

// tryLabel mirrors getTryLabel.
func tryLabel(s factory.RunStage) string {
	if s.OutOfTries {
		return "Out of tries"
	}
	if s.TryNumber > 1 {
		return fmt.Sprintf("Try %d", s.TryNumber)
	}
	return ""
}

func renderRail(stages []factory.RunStage, selected string, width int) string {
	var b strings.Builder
	b.WriteString(styleHeader.Render("Stages") + "\n\n")
	for i, s := range stages {
		title := s.Title
		titleStyle := lipgloss.NewStyle()
		if s.Status.Pending() {
			titleStyle = lipgloss.NewStyle().Foreground(colorFaint)
		}
		label := tryLabel(s)
		titleWidth := width - 3 - lipgloss.Width(label)
		if label != "" {
			titleWidth--
		}
		cell := titleStyle.Render(fit(title, titleWidth))
		if label != "" {
			cell += " " + styleMuted.Render(label)
		}
		prefix := " "
		if s.Identifier == selected {
			prefix = lipgloss.NewStyle().Foreground(colorAccent).Bold(true).Render("▌")
			cell = lipgloss.NewStyle().Bold(true).Render(cell)
		}
		b.WriteString(prefix + stageMarker(s.Status) + " " + cell + "\n")
		if i < len(stages)-1 {
			color := colorBorder
			if s.Status == factory.StageSuccess {
				color = colorDone
			}
			b.WriteString(" " + lipgloss.NewStyle().Foreground(color).Render("│") + "\n")
		}
	}
	return b.String()
}

func renderRailInline(stages []factory.RunStage, selected string, width int) string {
	var parts []string
	for _, s := range stages {
		title := s.Title
		st := lipgloss.NewStyle()
		if s.Status.Pending() {
			st = lipgloss.NewStyle().Foreground(colorFaint)
		}
		if s.Identifier == selected {
			st = st.Bold(true).Underline(true).Foreground(colorAccent)
		}
		parts = append(parts, stageMarker(s.Status)+" "+st.Render(title))
	}
	return lipgloss.NewStyle().Width(width).Render(strings.Join(parts, styleMuted.Render(" ─ ")))
}

// The stage panel mirrors WorkItemStagePanel.

func section(title string) string { return styleSection.Render(title) + "\n" }

// outcomeChip stands in for TryOutcomeChip and TryStateChip.
func outcomeChip(p factory.StagePanel) string {
	t := p.Try
	switch {
	case t.State == factory.RunAwaitingInput:
		return chip(pal.Awaiting, "◆ Awaiting input")
	case t.State == factory.RunClosed && t.Outcome != "":
		return chip(outcomeHue(t.Outcome), factory.Humanize(string(t.Outcome)))
	}
	return ""
}

func renderPanel(data *factory.Detail, p factory.StagePanel, prs pullRequests, width int, md *markdown, email string, canAnswer bool) string {
	wrap := lipgloss.NewStyle().Width(width)
	var b strings.Builder

	title := styleBold.Render("⎇ " + p.Try.StageTitle)
	if p.Try.StageTitle == "" {
		title = styleBold.Render("No stage yet")
	}
	right := ""
	if p.Cost != nil {
		right = styleMuted.Render(fmt.Sprintf("Stage cost $%.2f", *p.Cost))
	}
	gap := max(width-lipgloss.Width(title)-lipgloss.Width(right), 1)
	b.WriteString(title + strings.Repeat(" ", gap) + right + "\n")
	b.WriteString(lipgloss.NewStyle().Foreground(colorBorder).Render(strings.Repeat("─", width)) + "\n\n")

	headline := lipgloss.NewStyle().Bold(true).Foreground(colorAccent).Render(stageHeadline(p))
	if chip := outcomeChip(p); chip != "" {
		headline += "  " + chip
	}
	b.WriteString(wrap.Render(headline) + "\n")
	if progress := stageProgress(p.Run); progress != "" {
		b.WriteString(lipgloss.NewStyle().Foreground(colorDone).Render("● ") +
			lipgloss.NewStyle().Width(width-2).Render(progress) + "\n")
	}
	if meta := stageMeta(p); len(meta) > 0 {
		b.WriteString(wrap.Foreground(colorMuted).Render(strings.Join(meta, " • ")) + "\n")
	}
	if run := p.Run; run != nil {
		var who []string
		if run.Executor != "" && run.Executor != factory.ExecutorNone {
			who = append(who, executorName(run.Executor))
		}
		if run.WorkedBy != "" {
			who = append(who, "worked by "+run.WorkedBy)
		}
		if run.ExecutorURL != "" {
			who = append(who, lipgloss.NewStyle().Foreground(colorLink).Hyperlink(run.ExecutorURL).Render("session ↗")+
				styleMuted.Render(" (e)"))
		}
		if len(who) > 0 {
			b.WriteString(styleMuted.Render(strings.Join(who, " · ")) + "\n")
		}
	}
	if p.Run.IsTakenOver() {
		b.WriteString(renderTakenOver(p.Run, email, width))
	}

	if in := p.PendingInput; in != nil {
		b.WriteString("\n" + renderPendingInput(in, canAnswer, min(width, 100)) + "\n")
	}

	if len(p.Tries) > 0 {
		b.WriteString(section("Tries"))
		for _, t := range p.Tries {
			b.WriteString(renderFailedTry(t, width))
		}
	}

	if p.IsCurrent {
		b.WriteString(renderPullRequests(prs, width))
	}

	if len(p.Artifacts) > 0 {
		b.WriteString(section(fmt.Sprintf("Artifacts  %s", styleMuted.Render(fmt.Sprint(len(p.Artifacts))))))
		for i, a := range p.Artifacts {
			if i > 0 {
				b.WriteString("\n")
			}
			b.WriteString(renderArtifact(a, width, md))
		}
	}

	if len(p.Expected) > 0 {
		b.WriteString(section("Expected artifacts"))
		var executor factory.Executor
		if data.Stage != nil {
			executor = data.Stage.Executor
		}
		if hint := expectedArtifactsHint(executor); hint != "" {
			b.WriteString(styleMuted.Render(hint) + "\n")
		}
		for _, e := range p.Expected {
			b.WriteString(styleMuted.Render("○ ") + e.Title + styleMuted.Render("  "+e.Type) + "\n")
		}
	}

	if len(p.Checkpoints) > 0 || len(p.EarlierFailures) > 0 {
		heading := "Checks"
		if n := len(p.Checkpoints); n > 0 {
			heading += "  " + styleMuted.Render(fmt.Sprintf("%d/%d passed", factory.PassedCount(p.Checkpoints), n))
		}
		b.WriteString(section(heading))
		for _, c := range p.Checkpoints {
			b.WriteString(renderCheckpoint(c, width))
		}
		for _, t := range p.EarlierFailures {
			line := fmt.Sprintf("Try %d failed", t.Number)
			if t.OutcomeReason != "" {
				line += ": " + t.OutcomeReason
			}
			b.WriteString(lipgloss.NewStyle().Foreground(colorFailed).Render("↻ ") +
				lipgloss.NewStyle().Width(width-2).Foreground(colorMuted).Render(line) + "\n")
		}
	}
	return b.String()
}

// renderTakenOver mirrors TakenOverNotice.
func renderTakenOver(run *factory.StageRun, email string, width int) string {
	isMine := run.WorkedBy != "" && run.WorkedBy == email
	text := "Taken over by " + run.WorkedBy
	switch {
	case isMine:
		text = "Taken over by you"
	case run.WorkedBy == "":
		text = "Taken over"
	}
	out := chip(pal.TakenOver, "⚑ "+text) + "\n"
	if isMine && run.State == factory.RunRunning {
		out += lipgloss.NewStyle().Width(width).Foreground(colorMuted).
			Render("The executor stopped. Report the stage to move the work item on.") + "\n"
	}
	return out
}

func renderPendingInput(p *factory.PendingInput, canAnswer bool, width int) string {
	content := styleAction.Foreground(colorAwaiting).Render("◆ "+p.DisplayTitle()) + "\n" + styleMuted.Render(factory.Humanize(p.Kind))
	if canAnswer {
		content += styleMuted.Render(" · press ") + styleKey.Render("i") + styleMuted.Render(" to answer")
	}
	if who := p.Responders.All(); len(who) > 0 {
		content += "\n" + styleMuted.Render("Can answer: "+strings.Join(who, ", "))
	}
	return lipgloss.NewStyle().Border(lipgloss.RoundedBorder()).BorderForeground(colorAwaiting).
		Padding(0, 1).Width(width).Render(content)
}

func renderFailedTry(t factory.FailedTry, width int) string {
	indent := lipgloss.NewStyle().PaddingLeft(2).Width(width)
	var b strings.Builder
	b.WriteString(lipgloss.NewStyle().Foreground(colorFailed).Render(fmt.Sprintf("✕ Try %d", t.Number)) +
		styleMuted.Render("  "+factory.Humanize(string(t.Outcome))) + "\n")
	if t.OutcomeReason != "" {
		b.WriteString(indent.Render(t.OutcomeReason) + "\n")
	}
	if t.StoppedBy != "" {
		stopped := "Stopped at " + t.StoppedBy
		if len(t.AnsweredBy) > 0 {
			stopped += " by " + strings.Join(t.AnsweredBy, ", ")
		}
		b.WriteString(indent.Foreground(colorMuted).Render(stopped) + "\n")
	}
	return b.String()
}

func renderCheckpoint(c factory.CheckpointStatus, width int) string {
	icon, color := "○", colorMuted
	switch c.Result {
	case factory.ResultPassed, factory.ResultApproved, factory.ResultAnswered:
		icon, color = "✓", colorDone
	case factory.ResultFailed, factory.ResultRejected:
		icon, color = "✕", colorFailed
	case factory.ResultPending:
		icon, color = "◆", colorAwaiting
	case factory.ResultNotReached, factory.ResultSkipped, factory.ResultCancelled, factory.ResultNotAnswered:
		icon = "–"
	}
	status := lipgloss.NewStyle().Foreground(color).Render(fit(icon+" "+checkpointLabel(c.Result), 14))
	b := status + " " + lipgloss.NewStyle().Width(max(width-15, 10)).Render(c.Title) + "\n"
	indent := lipgloss.NewStyle().PaddingLeft(15).Width(width).Foreground(colorMuted)
	if who := c.Responders.All(); len(who) > 0 {
		b += indent.Render("Can answer: "+strings.Join(who, ", ")) + "\n"
	}
	if c.Progress != "" {
		b += indent.Render(c.Progress) + "\n"
	}
	return b
}

// renderPullRequests mirrors WorkItemStagePullRequestsSection.
func renderPullRequests(prs pullRequests, width int) string {
	switch {
	case !prs.loaded && prs.err != nil:
		return section("Pull requests") +
			lipgloss.NewStyle().Width(width).Foreground(colorFailed).Render("Couldn't load pull requests: "+prs.err.Error()) + "\n"
	case !prs.loaded:
		return section("Pull requests") + styleMuted.Render("Loading…") + "\n"
	case len(prs.items) == 0:
		return ""
	}
	var b strings.Builder
	b.WriteString(section(fmt.Sprintf("Pull requests  %s", styleMuted.Render(fmt.Sprint(len(prs.items))))))
	for i, pr := range prs.items {
		if i > 0 {
			b.WriteString("\n")
		}
		b.WriteString(renderPullRequest(pr, width, len(prs.items) == 1))
	}
	return b.String()
}

// renderPullRequest mirrors WorkItemStagePullRequestCard. Only a lone pull request gets the p and P keys.
func renderPullRequest(pr factory.PullRequest, width int, withKeys bool) string {
	inner := max(width-2, 10)
	title := styleBold.Render(pr.DisplayTitle())
	if pr.Number != nil {
		title += styleMuted.Render(fmt.Sprintf(" #%d", *pr.Number))
	}
	chips := []string{pullRequestStatusChip(pr.Status)}
	if pr.ReviewStatus != "" {
		chips = append(chips, labelChip(factory.LabelFor(factory.ReviewStatusLabels, pr.ReviewStatus)))
	}
	if pr.ChecksStatus != "" {
		chips = append(chips, labelChip(factory.LabelFor(factory.ChecksStatusLabels, pr.ChecksStatus)))
	}
	lines := []string{lipgloss.NewStyle().Width(inner).Render(title), strings.Join(chips, " ")}
	if origin := pr.Origin(); origin != "" {
		lines = append(lines, lipgloss.NewStyle().Width(inner).Foreground(colorMuted).Render(origin))
	}
	provider := hyperlink("Open in "+pr.ProviderLabel()+" ↗", pr.URL)
	page := hyperlink("Open pull request page ↗", pr.PageURL)
	if withKeys {
		provider += styleMuted.Render(" (p)")
		page += styleMuted.Render(" (P)")
	}
	lines = append(lines, provider+styleMuted.Render("  ·  ")+page)
	card := lipgloss.NewStyle().Border(lipgloss.NormalBorder(), false, false, false, true).
		BorderForeground(colorBorder).PaddingLeft(1)
	return card.Render(strings.Join(lines, "\n")) + "\n"
}

// renderArtifact mirrors WorkItemStageArtifactCard.
func renderArtifact(a factory.StageArtifact, width int, md *markdown) string {
	head := styleBold.Render(a.Title) + styleMuted.Render("  "+a.Type)
	if a.State != "" && a.State != "accepted" {
		head += styleMuted.Render(" · " + a.State)
	}
	card := lipgloss.NewStyle().Border(lipgloss.NormalBorder(), false, false, false, true).
		BorderForeground(colorBorder).PaddingLeft(1)
	inner := max(width-2, 10)
	return card.Render(head+"\n"+artifactValue(a.Artifact, inner, md)) + "\n"
}

func artifactValue(a factory.Artifact, width int, md *markdown) string {
	text := strings.TrimSpace(a.Text())
	switch {
	case text == "" || text == "null":
		return styleMuted.Render("empty")
	case a.Type == "markdown":
		return strings.Trim(md.render(text, width), "\n")
	case a.Type == "url" || (strings.HasPrefix(text, "http") && !strings.ContainsAny(text, " \n")):
		return lipgloss.NewStyle().Foreground(colorLink).Hyperlink(text).Render(text)
	case a.Type == "json" || a.Type == "array":
		var buf bytes.Buffer
		if json.Indent(&buf, a.Value, "", "  ") == nil {
			return lipgloss.NewStyle().Width(width).Foreground(colorMuted).Render(buf.String())
		}
	}
	if t, ok := parseTime(text); ok {
		return t.Local().Format("Jan 2, 2006 15:04") + styleMuted.Render("  "+ago(t))
	}
	return lipgloss.NewStyle().Width(width).Render(text)
}

// renderSide mirrors WORK_ITEM_DETAILS_FIELD_ORDER, plus waiting-on and lead time, then the pull requests.
func renderSide(data *factory.Detail, prs pullRequests, width int) string {
	w := data.WorkItem
	const labelWidth = 15
	valueWidth := max(width-labelWidth, 10)
	row := func(label, value string) string {
		if strings.TrimSpace(value) == "" {
			return ""
		}
		return lipgloss.JoinHorizontal(lipgloss.Top,
			styleMuted.Width(labelWidth).Render(label),
			lipgloss.NewStyle().Width(valueWidth).Render(value)) + "\n"
	}

	var b strings.Builder
	if src := w.Source.URL; src != "" {
		b.WriteString(row("Source", lipgloss.NewStyle().Foreground(colorLink).Hyperlink(src).Render(fit(shortURL(src), valueWidth-4))+styleMuted.Render(" (s)")))
	}
	b.WriteString(row("Line", fit(w.Line, valueWidth)))
	b.WriteString(row("Requested by", w.RequestedBy))
	b.WriteString(row("Assignee", w.Assignee))
	b.WriteString(row("Team", strings.Join(w.Team, ", ")))
	if t, ok := parseTime(w.CreatedAt); ok {
		b.WriteString(row("Created", ago(t)))
	}
	if w.CostUSD != nil {
		b.WriteString(row("Cost", fmt.Sprintf("$%.2f", *w.CostUSD)))
	}
	if w.State != factory.StateDone && w.State != factory.StateCancelled {
		b.WriteString(row("Waiting on", strings.Join(slices.Concat(w.WaitingOnUsers, w.WaitingOnTeams), ", ")))
	}
	if w.LeadTimeSeconds != nil {
		b.WriteString(row("Lead time", duration(*w.LeadTimeSeconds)))
	}
	if w.HumanInterventions != nil && *w.HumanInterventions > 0 {
		b.WriteString(row("Interventions", fmt.Sprintf("%.0f", *w.HumanInterventions)))
	}
	if t, ok := parseTime(w.ClosedAt); ok {
		b.WriteString(row("Closed", ago(t)))
	}
	if w.OutcomeReason != "" && !slices.ContainsFunc(data.StageRuns, func(r factory.StageRun) bool { return r.OutcomeReason == w.OutcomeReason }) {
		b.WriteString(row("Outcome", w.OutcomeReason))
	}
	b.WriteString(row("Pull requests", pullRequestLinks(prs)))
	return b.String()
}

// maxVisiblePullRequests mirrors MAX_VISIBLE_PULL_REQUESTS.
const maxVisiblePullRequests = 2

// pullRequestLinks mirrors WorkItemDetailsPullRequests.
func pullRequestLinks(prs pullRequests) string {
	switch {
	case !prs.loaded && prs.err != nil:
		return lipgloss.NewStyle().Foreground(colorFailed).Render("Couldn't load")
	case !prs.loaded:
		return styleMuted.Render("Loading…")
	case len(prs.items) == 0:
		return styleMuted.Render("None yet")
	}
	var parts []string
	for i, pr := range prs.items {
		if i == maxVisiblePullRequests {
			parts = append(parts, styleMuted.Render(fmt.Sprintf("+%d", len(prs.items)-i)))
			break
		}
		text := "⎇ " + fit(pr.DisplayTitle(), 16)
		if pr.Number != nil {
			text = fmt.Sprintf("⎇ #%d", *pr.Number)
		}
		parts = append(parts, hyperlink(text, pr.PageURL))
	}
	return strings.Join(parts, " ")
}
