package factory

import (
	"encoding/json"
	"reflect"
	"testing"
)

func run(id, stage string, try int, state RunState, outcome Outcome, createdAt string) StageRun {
	return StageRun{Identifier: id, Stage: stage, Try: try, State: state, Outcome: outcome, CreatedAt: createdAt}
}

func statuses(rs []RunStage) []RunStageStatus {
	out := make([]RunStageStatus, len(rs))
	for i, s := range rs {
		out[i] = s.Status
	}
	return out
}

func TestRunStagesMirrorsBuildRunStages(t *testing.T) {
	d := &Detail{
		WorkItem:   DetailWorkItem{Line: "l", Stage: "review", State: StateAwaitingInput, LatestStageRun: "wi-3"},
		StageOrder: []string{"plan", "code", "review", "merge", "code"},
		StageRuns: []StageRun{
			run("wi-1", "plan", 1, "closed", "success", "2026-01-01T00:00:00Z"),
			run("wi-2", "code", 1, "closed", "failed", "2026-01-02T00:00:00Z"),
			run("wi-3", "review", 2, "awaiting_input", "", "2026-01-03T00:00:00Z"),
		},
	}
	rs := d.RunStages(Stages{"l.review": {Title: "Review", MaxTries: 5}})
	want := []RunStageStatus{StageSuccess, StageSkipped, StageAwaiting, StageNotStarted}
	if got := statuses(rs); !reflect.DeepEqual(got, want) {
		t.Fatalf("statuses = %v, want %v (stage order is deduplicated)", got, want)
	}
	if !rs[2].IsCurrent || rs[2].Title != "Review" || rs[2].TryNumber != 2 || rs[2].MaxTries != 5 {
		t.Errorf("current stage = %+v", rs[2])
	}
	if rs[3].Title != "merge" || rs[3].TryNumber != 0 {
		t.Errorf("unknown stage falls back to its identifier with no try: %+v", rs[3])
	}

	d.WorkItem.State = StateDone
	if got := statuses(d.RunStages(nil)); !reflect.DeepEqual(got, []RunStageStatus{StageSuccess, StageNotStarted, StageNotStarted, StageNotStarted}) {
		t.Errorf("done item: only stages with a successful run succeed, got %v", got)
	}
}

func TestRunStagesOutOfTries(t *testing.T) {
	d := &Detail{
		WorkItem:   DetailWorkItem{Stage: "code", State: StateFailed, LatestStageRun: "wi-2"},
		Stage:      &DetailStage{Identifier: "code", MaxTries: 2},
		StageOrder: []string{"code"},
		StageRuns:  []StageRun{run("wi-2", "code", 2, "closed", "error", "2026-01-01T00:00:00Z")},
	}
	if rs := d.RunStages(nil); !rs[0].OutOfTries || rs[0].Status != StageFailed {
		t.Errorf("got %+v", rs[0])
	}
}

func TestCurrentRunIgnoresQueuedAndOtherStages(t *testing.T) {
	d := &Detail{
		WorkItem:  DetailWorkItem{Stage: "code", State: StateRunning, LatestStageRun: "wi-1"},
		StageRuns: []StageRun{run("wi-1", "code", 1, "running", "", "")},
	}
	if d.CurrentRun() == nil {
		t.Fatal("want the latest run")
	}
	d.WorkItem.State = StateQueued
	if d.CurrentRun() != nil {
		t.Error("a queued item has no current run")
	}
	d.WorkItem.State, d.WorkItem.Stage = StateRunning, "review"
	if d.CurrentRun() != nil {
		t.Error("the latest run of another stage isn't current")
	}
}

func TestFailedTriesStopAtTheLatestRetryLoop(t *testing.T) {
	d := &Detail{StageRuns: []StageRun{
		run("wi-1", "code", 1, "closed", "failed", "2026-01-01T00:00:00Z"),
		run("wi-2", "code", 1, "closed", "success", "2026-01-02T00:00:00Z"), // a new loop starts after this
		run("wi-3", "code", 1, "closed", "rejected", "2026-01-03T00:00:00Z"),
		run("wi-4", "code", 2, "closed", "error", "2026-01-04T00:00:00Z"),
		run("wi-5", "code", 3, "running", "", "2026-01-05T00:00:00Z"),
	}}
	var got []string
	for _, f := range d.FailedTries("code") {
		got = append(got, f.Identifier)
	}
	if want := []string{"wi-3", "wi-4"}; !reflect.DeepEqual(got, want) {
		t.Errorf("failed tries = %v, want %v", got, want)
	}
}

func TestPanelArtifactsAndChecks(t *testing.T) {
	var schema InputSchema
	if err := json.Unmarshal([]byte(`{"properties": {"pr_url": {"type": "string", "format": "url", "title": "Pull request"}, "notes_md": {"type": "string", "format": "markdown"}}}`), &schema); err != nil {
		t.Fatal(err)
	}
	d := &Detail{
		WorkItem: DetailWorkItem{Stage: "code", State: StateAwaitingInput, LatestStageRun: "wi-2"},
		Stage: &DetailStage{Identifier: "code", Title: "Code", MaxTries: 3, Checkpoints: []Checkpoint{
			{Identifier: "artifacts", Type: CheckpointArtifact, Schema: &schema},
			{Identifier: "approve", Type: "human_input", Title: "Approve?"},
			{Identifier: "merged", Type: "entity_condition", Title: "Merged"},
		}},
		StageRuns: []StageRun{
			run("wi-1", "code", 1, "closed", "failed", "2026-01-01T00:00:00Z"),
			{Identifier: "wi-2", Stage: "code", Try: 2, State: "awaiting_input", CreatedAt: "2026-01-02T00:00:00Z", Checkpoints: []CheckpointRunResult{
				{Identifier: "artifacts", Result: "passed"},
				{Identifier: "approve", Result: "pending", Responders: &Responders{Teams: []string{"t"}}},
			}},
		},
		Artifacts: []Artifact{
			{Key: "pr_url", StageRun: "wi-2"},
			{Key: "notes_md", StageRun: "wi-1"},
			{Key: "elsewhere", StageRun: "other-1"},
		},
	}
	p := d.Panel("", nil)
	if !p.IsCurrent || p.Try.Number != 2 || p.Try.MaxTries != 3 || p.Try.State != "awaiting_input" {
		t.Errorf("try = %+v", p.Try)
	}
	var titles []string
	for _, a := range p.Artifacts {
		titles = append(titles, a.Title)
	}
	if want := []string{"Pull request", "Notes md"}; !reflect.DeepEqual(titles, want) {
		t.Errorf("artifact titles = %v, want %v", titles, want)
	}
	if p.Expected != nil {
		t.Error("expected artifacts hide once the stage handed any over")
	}
	if len(p.EarlierFailures) != 1 || p.Tries != nil {
		t.Errorf("an open try lists earlier failures, got tries %v, earlier %v", p.Tries, p.EarlierFailures)
	}
	results := []CheckpointResult{}
	for _, c := range p.Checkpoints {
		results = append(results, c.Result)
	}
	if want := []CheckpointResult{ResultPassed, ResultPending, ResultNotYet}; !reflect.DeepEqual(results, want) {
		t.Errorf("checkpoint results = %v, want %v", results, want)
	}
	if p.Checkpoints[1].Responders == nil {
		t.Error("a pending human input lists its responders")
	}
	if PassedCount(p.Checkpoints) != 1 {
		t.Error("PassedCount")
	}

	if other := d.Panel("review", nil); other.IsCurrent || other.Run != nil || other.Try.StageTitle != "review" {
		t.Errorf("an unstarted stage has no run: %+v", other)
	}
}

func TestTheRailAndThePanelAgreeOnOutOfTries(t *testing.T) {
	for name, tt := range map[string]struct {
		outcome  Outcome
		maxTries int
		want     bool
	}{
		"failed at the max":     {OutcomeFailed, 2, true},
		"failed below the max":  {OutcomeFailed, 3, false},
		"no max":                {OutcomeFailed, 0, false},
		"taken over at the max": {OutcomeTakenOver, 2, false},
	} {
		d := &Detail{
			WorkItem:   DetailWorkItem{Stage: "code", State: StateFailed, LatestStageRun: "wi-2"},
			Stage:      &DetailStage{Identifier: "code", MaxTries: tt.maxTries},
			StageOrder: []string{"code"},
			StageRuns:  []StageRun{run("wi-2", "code", 2, RunClosed, tt.outcome, "2026-01-01T00:00:00Z")},
		}
		rail, panel := d.RunStages(nil)[0].OutOfTries, d.Panel("", nil).Try.OutOfTries
		if rail != tt.want || panel != tt.want {
			t.Errorf("%s: rail %v, panel %v, want %v", name, rail, panel, tt.want)
		}
	}
}
