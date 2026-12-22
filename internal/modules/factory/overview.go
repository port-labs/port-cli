package factory

import (
	"cmp"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Mirrors the frontend's WorkItemOverview widget and RunStages utils.

// DefaultMaxTries mirrors DEFAULT_MAX_TRIES.
const DefaultMaxTries = 3

type StageInfo struct {
	Title    string
	MaxTries int
}

// Stages is keyed by stage entity identifier, "<line>.<stage>".
type Stages map[string]StageInfo

func (s Stages) Title(key string) string {
	if info, ok := s[key]; ok && info.Title != "" {
		return info.Title
	}
	return key
}

// RunStageStatus mirrors FactoryRunStageStatus.
type RunStageStatus string

const (
	StageNotStarted RunStageStatus = ""
	StageSuccess    RunStageStatus = "success"
	StageRunning    RunStageStatus = "running"
	StageAwaiting   RunStageStatus = "awaiting"
	StageFailed     RunStageStatus = "failed"
	StageCancelled  RunStageStatus = "cancelled"
	StageQueued     RunStageStatus = "queued"
	StageSkipped    RunStageStatus = "skipped"
)

// Label mirrors STATUS_LABELS.
func (s RunStageStatus) Label() string {
	switch s {
	case StageSuccess:
		return "Success"
	case StageRunning:
		return "Running"
	case StageAwaiting:
		return "Awaiting input"
	case StageFailed:
		return "Failed"
	case StageCancelled:
		return "Canceled"
	case StageQueued:
		return "Queued"
	case StageSkipped:
		return "Skipped"
	default:
		return "Not started"
	}
}

// Pending mirrors isPendingStatus.
func (s RunStageStatus) Pending() bool {
	switch s {
	case StageNotStarted, StageCancelled, StageQueued, StageSkipped:
		return true
	}
	return false
}

// RunStage mirrors FactoryRunStage.
type RunStage struct {
	Identifier string
	Title      string
	MaxTries   int
	Status     RunStageStatus
	IsCurrent  bool
	TryNumber  int
	OutOfTries bool
}

var runNumberRE = regexp.MustCompile(`-(\d+)$`)

// runNumberOf mirrors runNumberOf.
func runNumberOf(identifier string) (int, bool) {
	m := runNumberRE.FindStringSubmatch(identifier)
	if m == nil {
		return 0, false
	}
	n, err := strconv.Atoi(m[1])
	return n, err == nil
}

func isSuccessRun(r StageRun) bool { return r.State == RunClosed && r.Outcome == OutcomeSuccess }

func (r StageRun) failed() bool { return r.State == RunClosed && r.Outcome != OutcomeSuccess }

// latestRunOf mirrors latestRunOf in buildRunStages.
func latestRunOf(runs []StageRun) *StageRun {
	var latest *StageRun
	best := -1
	for i := range runs {
		n, _ := runNumberOf(runs[i].Identifier)
		if n > best {
			latest, best = &runs[i], n
		}
	}
	return latest
}

var currentStageStatus = map[State]RunStageStatus{
	StateQueued:        StageQueued,
	StateRunning:       StageRunning,
	StateAwaitingInput: StageAwaiting,
	StateFailed:        StageFailed,
	StateCancelled:     StageCancelled,
}

func (d *Detail) stageKey(stage string) string { return d.WorkItem.Line + "." + stage }

// stageInfo mirrors buildLineStages: a stage without an entity has no max tries.
func (d *Detail) stageInfo(stage string, stages Stages) StageInfo {
	info := StageInfo{Title: stage}
	sources := []StageInfo{stages[d.stageKey(stage)]}
	if d.Stage != nil && d.Stage.Identifier == stage {
		sources = append(sources, StageInfo{Title: d.Stage.Title, MaxTries: d.Stage.MaxTries})
	}
	for _, src := range sources { // later sources win
		if src.Title != "" {
			info.Title = src.Title
		}
		if src.MaxTries > 0 {
			info.MaxTries = src.MaxTries
		}
	}
	return info
}

func (d *Detail) StageTitle(stage string, stages Stages) string {
	return d.stageInfo(stage, stages).Title
}

// RunStages mirrors buildRunStages.
func (d *Detail) RunStages(stages Stages) []RunStage {
	var order []string
	for _, id := range d.StageOrder {
		if !slices.Contains(order, id) {
			order = append(order, id)
		}
	}
	if len(order) == 0 && d.WorkItem.Stage != "" {
		order = []string{d.WorkItem.Stage}
	}

	runsByStage := map[string][]StageRun{}
	for _, r := range d.StageRuns {
		if _, ok := runNumberOf(r.Identifier); ok && slices.Contains(order, r.Stage) {
			runsByStage[r.Stage] = append(runsByStage[r.Stage], r)
		}
	}
	state := d.WorkItem.State
	currentIndex := slices.Index(order, d.WorkItem.Stage)
	isDone := state == StateDone

	statusOf := func(stage string, index int) RunStageStatus {
		runs := runsByStage[stage]
		if isDone {
			if slices.ContainsFunc(runs, isSuccessRun) {
				return StageSuccess
			}
			return StageNotStarted
		}
		if currentIndex == -1 || index > currentIndex {
			return StageNotStarted
		}
		if index == currentIndex {
			return currentStageStatus[state]
		}
		if latest := latestRunOf(runs); latest != nil && isSuccessRun(*latest) {
			return StageSuccess
		}
		return StageSkipped
	}

	out := make([]RunStage, len(order))
	for i, id := range order {
		latest := latestRunOf(runsByStage[id])
		info := d.stageInfo(id, stages)
		rs := RunStage{
			Identifier: id,
			Title:      info.Title,
			MaxTries:   info.MaxTries,
			Status:     statusOf(id, i),
			IsCurrent:  !isDone && i == currentIndex,
		}
		if rs.Status != StageNotStarted && latest != nil {
			rs.TryNumber = latest.Try
		}
		rs.OutOfTries = rs.IsCurrent && latest != nil && latest.failed() && rs.TryNumber > 0 && rs.MaxTries > 0 && rs.TryNumber >= rs.MaxTries
		out[i] = rs
	}
	return out
}

// CurrentRun mirrors findCurrentRun.
func (d *Detail) CurrentRun() *StageRun {
	for i := range d.StageRuns {
		r := &d.StageRuns[i]
		if r.Identifier == d.WorkItem.LatestStageRun {
			if d.WorkItem.State != StateQueued && r.Stage == d.WorkItem.Stage {
				return r
			}
			return nil
		}
	}
	return nil
}

// LatestStageRun mirrors getLatestStageRun.
func (d *Detail) LatestStageRun(stage string) *StageRun {
	var latest *StageRun
	for i := range d.StageRuns {
		r := &d.StageRuns[i]
		if r.Stage != stage {
			continue
		}
		if latest == nil || r.CreatedAt > latest.CreatedAt || (r.CreatedAt == latest.CreatedAt && r.Try > latest.Try) {
			latest = r
		}
	}
	return latest
}

func (d *Detail) runsOf(stage string) []StageRun {
	var out []StageRun
	for _, r := range d.StageRuns {
		if r.Stage == stage {
			out = append(out, r)
		}
	}
	return out
}

// Try mirrors CurrentTry.
type Try struct {
	WorkItemState State
	StageTitle    string
	Number        int
	MaxTries      int
	State         RunState
	Outcome       Outcome
	OutOfTries    bool
	FinishedAt    string
}

// FailedTry mirrors FailedTry.
type FailedTry struct {
	Identifier    string
	Number        int
	Outcome       Outcome
	OutcomeReason string
	Progress      string
	StoppedBy     string
	AnsweredBy    []string
}

// isEarlierTryOfSameLoop mirrors getFailedTries: answering a question re-runs the same try.
func isEarlierTryOfSameLoop(older, newer StageRun) bool {
	return older.Try < newer.Try || (older.Try == newer.Try && older.Outcome == OutcomeNeedsInfo)
}

// FailedTries mirrors getFailedTries.
func (d *Detail) FailedTries(stage string) []FailedTry {
	runs := d.runsOf(stage)
	slices.SortStableFunc(runs, func(a, b StageRun) int {
		return cmp.Or(strings.Compare(a.CreatedAt, b.CreatedAt), cmp.Compare(a.Try, b.Try))
	})
	var out []FailedTry
	for i := len(runs) - 1; i >= 0; i-- {
		run := runs[i]
		if i+1 < len(runs) {
			newer := runs[i+1]
			if !isEarlierTryOfSameLoop(run, newer) {
				break
			}
		}
		if run.State != RunClosed {
			continue
		}
		if !run.Outcome.Failed() {
			break
		}
		stopping := []CheckpointResult{ResultRejected, ResultFailed}
		if run.Outcome == OutcomeNeedsInfo {
			stopping = []CheckpointResult{ResultAnswered}
		}
		ft := FailedTry{Identifier: run.Identifier, Number: run.Try, Outcome: run.Outcome, OutcomeReason: run.OutcomeReason, Progress: run.Progress}
		for _, c := range run.Checkpoints {
			if slices.Contains(stopping, c.Result) {
				ft.StoppedBy = c.Title
				if ft.StoppedBy == "" {
					ft.StoppedBy = c.Identifier
				}
				ft.AnsweredBy = c.By
				break
			}
		}
		out = append(out, ft)
	}
	slices.Reverse(out)
	return out
}

// CheckpointStatus mirrors CheckpointStatus.
type CheckpointStatus struct {
	Identifier string
	Title      string
	Result     CheckpointResult
	Responders *Responders
	Progress   string
}

// checkpointStatuses mirrors getCheckpointStatuses.
func checkpointStatuses(stage *DetailStage, run *StageRun) []CheckpointStatus {
	if run == nil {
		return nil
	}
	type source struct {
		identifier string
		typ        CheckpointType
		title      string
	}
	var sources []source
	if stage != nil {
		for _, c := range stage.Checkpoints {
			sources = append(sources, source{c.Identifier, c.Type, c.Title})
		}
	}
	for _, r := range run.Checkpoints {
		if !slices.ContainsFunc(sources, func(s source) bool { return s.identifier == r.Identifier }) {
			sources = append(sources, source{r.Identifier, r.Type, r.Title})
		}
	}
	out := make([]CheckpointStatus, len(sources))
	for i, src := range sources {
		row := CheckpointStatus{Identifier: src.identifier, Title: src.title}
		idx := slices.IndexFunc(run.Checkpoints, func(r CheckpointRunResult) bool { return r.Identifier == src.identifier })
		if idx >= 0 {
			r := run.Checkpoints[idx]
			row.Result = r.Result
			if row.Title == "" {
				row.Title = r.Title
			}
			if r.Result == ResultPending && src.typ == CheckpointHumanInput {
				row.Responders = r.Responders
			}
			if r.Result == ResultPending && src.typ == CheckpointEntityCondition {
				row.Progress = r.Progress
			}
		} else if run.failed() {
			row.Result = ResultNotReached
		}
		if row.Title == "" {
			row.Title = src.identifier
		}
		out[i] = row
	}
	return out
}

func PassedCount(rows []CheckpointStatus) int {
	n := 0
	for _, r := range rows {
		if r.Result.Passed() {
			n++
		}
	}
	return n
}

// ExpectedArtifact mirrors ExpectedArtifact.
type ExpectedArtifact struct {
	Key   string
	Title string
	Type  string
}

type StageArtifact struct {
	Artifact
	Title string
}

var keySeparatorRE = regexp.MustCompile(`[_-]+`)

// Humanize mirrors humanizeKey.
func Humanize(key string) string {
	return upperFirst(strings.TrimSpace(keySeparatorRE.ReplaceAllString(key, " ")))
}

func upperFirst(s string) string {
	if s == "" {
		return s
	}
	first, size := utf8.DecodeRuneInString(s)
	return string(unicode.ToUpper(first)) + s[size:]
}

// expectedArtifacts mirrors getExpectedArtifacts.
func expectedArtifacts(stage *DetailStage) []ExpectedArtifact {
	if stage == nil {
		return nil
	}
	for _, c := range stage.Checkpoints {
		if c.Type != CheckpointSchema || c.Schema == nil {
			continue
		}
		var out []ExpectedArtifact
		for _, key := range c.Schema.FieldOrder() {
			p := c.Schema.Properties[key]
			typ := "string"
			switch {
			case p.Format == "markdown" || p.Format == "url":
				typ = p.Format
			case p.Type == "array":
				typ = "array"
			case p.Type == "object":
				typ = "json"
			}
			title := p.Title
			if title == "" {
				title = Humanize(key)
			}
			out = append(out, ExpectedArtifact{Key: key, Title: title, Type: typ})
		}
		return out
	}
	return nil
}

// StagePanel mirrors WorkItemStagePanel.
type StagePanel struct {
	Stage           string
	IsCurrent       bool
	Run             *StageRun
	Try             Try
	PendingInput    *PendingInput
	Cost            *float64
	Tries           []FailedTry
	EarlierFailures []FailedTry
	Artifacts       []StageArtifact
	Expected        []ExpectedArtifact
	Checkpoints     []CheckpointStatus
}

// Panel mirrors getShownTry and WorkItemStagePanel; "" means the current stage.
func (d *Detail) Panel(stage string, stages Stages) StagePanel {
	w := d.WorkItem
	p := StagePanel{Stage: stage}
	if stage == "" || stage == w.Stage {
		p.Stage, p.IsCurrent = w.Stage, true
		p.Run = d.CurrentRun()
		p.Try = d.currentTry(p.Run)
		p.PendingInput = d.PendingInput
	} else {
		status := StageNotStarted
		for _, rs := range d.RunStages(stages) {
			if rs.Identifier == stage {
				status = rs.Status
			}
		}
		if status != StageNotStarted {
			p.Run = d.LatestStageRun(stage)
		}
		info := d.stageInfo(stage, stages)
		p.Try = stageTry(w.State, info.Title, info.MaxTries, p.Run)
	}

	runs := d.runsOf(p.Stage)
	isClosed := p.Try.State == RunClosed
	hasFailed := isClosed && p.Try.Outcome != OutcomeSuccess
	if isClosed {
		var total float64
		var hasCost bool
		for _, r := range runs {
			if r.CostUSD != nil {
				total += *r.CostUSD
				hasCost = true
			}
		}
		if hasCost {
			p.Cost = &total
		}
	}
	if hasFailed {
		p.Tries = d.FailedTries(p.Stage)
		slices.Reverse(p.Tries)
	} else {
		p.EarlierFailures = d.FailedTries(p.Stage)
	}

	var expected []ExpectedArtifact
	var stageEntity *DetailStage
	if p.IsCurrent {
		stageEntity = d.Stage
		expected = expectedArtifacts(d.Stage)
	}
	titles := map[string]string{}
	for _, e := range expected {
		titles[e.Key] = e.Title
	}
	for _, a := range d.Artifacts {
		if a.StageRun == "" || !slices.ContainsFunc(runs, func(r StageRun) bool { return r.Identifier == a.StageRun }) {
			continue
		}
		title := titles[a.Key]
		if title == "" {
			title = Humanize(a.Key)
		}
		p.Artifacts = append(p.Artifacts, StageArtifact{Artifact: a, Title: title})
	}
	if p.IsCurrent && p.Run != nil && !isClosed && len(p.Artifacts) == 0 {
		p.Expected = expected
	}
	p.Checkpoints = checkpointStatuses(stageEntity, p.Run)
	return p
}

// currentTry mirrors getCurrentTry.
func (d *Detail) currentTry(run *StageRun) Try {
	w := d.WorkItem
	t := Try{WorkItemState: w.State, StageTitle: w.Stage}
	if d.Stage != nil && d.Stage.Title != "" {
		t.StageTitle = d.Stage.Title
	}
	if run == nil {
		return t
	}
	t.Number, t.State = run.Try, run.State
	t.MaxTries = run.Try
	if d.Stage != nil && d.Stage.MaxTries > 0 {
		t.MaxTries = d.Stage.MaxTries
	}
	if run.State == RunClosed {
		t.Outcome, t.FinishedAt = run.Outcome, run.ClosedAt
		t.OutOfTries = d.Stage != nil && run.failed() && run.Try >= t.MaxTries
	}
	return t
}

// stageTry mirrors getStageTry.
func stageTry(state State, title string, maxTries int, run *StageRun) Try {
	t := Try{WorkItemState: state, StageTitle: title}
	if run == nil {
		return t
	}
	t.Number, t.MaxTries, t.State = run.Try, maxTries, run.State
	if maxTries == 0 {
		t.MaxTries = run.Try
	}
	if run.State == RunClosed {
		t.Outcome, t.FinishedAt = run.Outcome, run.ClosedAt
	}
	return t
}

// IsTakenOver mirrors isTakenOverRun.
func (r *StageRun) IsTakenOver() bool {
	return r != nil && r.State != RunClosed && r.Executor == ExecutorHuman && r.HumanInterventions != nil && *r.HumanInterventions > 0
}

// IsHeldBy mirrors isHeldByUser.
func (r *StageRun) IsHeldBy(email string) bool {
	return r != nil && r.State != RunClosed && r.Executor == ExecutorHuman && email != "" && r.WorkedBy == email
}

// PendingCheckpoint mirrors getPendingCheckpoint.
func (r *StageRun) PendingCheckpoint() *CheckpointRunResult {
	if r == nil {
		return nil
	}
	for i := range r.Checkpoints {
		if r.Checkpoints[i].Result == ResultPending {
			return &r.Checkpoints[i]
		}
	}
	return nil
}
