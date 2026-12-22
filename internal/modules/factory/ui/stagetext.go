package ui

import (
	"fmt"
	"slices"
	"time"

	"github.com/port-labs/port-cli/internal/modules/factory"
)

// Stage panel copy mirrors getStageHeadline, getStageMeta and getStageProgress.

func workItemHeadline(state factory.State, stage string) string {
	switch state {
	case factory.StateQueued:
		return "Waiting for a stage to start"
	case factory.StateRunning:
		return "Starting " + stage
	case factory.StateAwaitingInput:
		return "Waiting for input on " + stage
	case factory.StateFailed:
		return "Work item failed"
	case factory.StateDone:
		return "Work item is done"
	case factory.StateCancelled:
		return "Work item was cancelled"
	}
	return string(state)
}

func stageHeadline(p factory.StagePanel) string {
	t := p.Try
	stage := t.StageTitle
	if stage == "" {
		stage = "this stage"
	}
	switch t.State {
	case factory.RunNotStarted:
		if p.IsCurrent {
			return workItemHeadline(t.WorkItemState, stage)
		}
		return stage + " hasn't started"
	case factory.RunRunning:
		return "Working on " + stage
	case factory.RunAwaitingInput:
		if p.PendingInput != nil && p.PendingInput.Title != "" {
			return p.PendingInput.Title
		}
		if c := p.Run.PendingCheckpoint(); c != nil && c.Title != "" {
			return "Waiting on " + c.Title
		}
		return "Waiting for input on " + stage
	case factory.RunClosed:
		if t.Outcome == factory.OutcomeSuccess {
			if p.Run != nil && p.Run.Progress != "" {
				return p.Run.Progress
			}
			return stage + " passed"
		}
		if t.OutOfTries && t.Number > 0 {
			return fmt.Sprintf("%s failed %d times and is waiting on its owners", stage, t.Number)
		}
		return stage + " didn't pass"
	}
	return stage
}

func formatTry(t factory.Try) string {
	if t.Number > 0 && t.MaxTries > 0 {
		return fmt.Sprintf("Try %d/%d", t.Number, t.MaxTries)
	}
	return ""
}

func stageMeta(p factory.StagePanel) []string {
	run, t := p.Run, p.Try
	if run == nil {
		return nil
	}
	var parts []string
	switch run.State {
	case factory.RunRunning:
		if at, ok := parseTime(run.CreatedAt); ok {
			parts = append(parts, "Started "+ago(at))
		}
		parts = append(parts, formatTry(t))
		if at, ok := parseTime(run.TimeoutAt); ok && at.After(time.Now()) {
			parts = append(parts, "Times out in "+span(time.Until(at)))
		}
	case factory.RunAwaitingInput:
		c := run.PendingCheckpoint()
		since := run.CreatedAt
		if c != nil && c.At != "" {
			since = c.At
		}
		if at, ok := parseTime(since); ok {
			parts = append(parts, "Waiting "+span(time.Since(at)))
		}
		parts = append(parts, formatTry(t))
		if p.PendingInput != nil && c != nil {
			parts = append(parts, c.Title)
		}
	case factory.RunClosed:
		if t.Outcome == factory.OutcomeSuccess {
			passed := fmt.Sprintf("Passed on try %d", run.Try)
			if run.Try == 1 {
				passed = "Passed on the first try"
			}
			start, ok1 := parseTime(run.CreatedAt)
			end, ok2 := parseTime(run.ClosedAt)
			if ok1 && ok2 {
				passed += " in " + span(end.Sub(start))
			}
			return []string{passed}
		}
		if at, ok := parseTime(run.ClosedAt); ok {
			parts = append(parts, ago(at))
		}
		if t.OutOfTries {
			parts = append(parts, "Out of tries")
		} else {
			parts = append(parts, formatTry(t))
		}
	}
	return slices.DeleteFunc(parts, func(s string) bool { return s == "" })
}

func stageProgress(run *factory.StageRun) string {
	if run == nil {
		return ""
	}
	switch run.State {
	case factory.RunRunning:
		if run.Progress != "" {
			return run.Progress
		}
		return "In progress"
	case factory.RunAwaitingInput:
		if c := run.PendingCheckpoint(); c != nil {
			return c.Progress
		}
	}
	return ""
}

// checkpointLabel mirrors CHECKPOINT_OUTCOME_LABELS.
func checkpointLabel(result factory.CheckpointResult) string {
	switch result {
	case factory.ResultNotReached:
		return "Not reached"
	case factory.ResultNotAnswered:
		return "Not answered"
	case factory.ResultNotYet:
		return "" // CheckpointRow shows no chip without a result
	}
	return factory.Humanize(string(result))
}

type executorText struct {
	name string
	// hint mirrors getExpectedArtifactsHint.
	hint string
}

// executors mirrors EXECUTOR_FALLBACK_NAMES.
var executors = map[factory.Executor]executorText{
	factory.ExecutorClaude:    {"Claude agent", "The agent hands these over when it reports."},
	factory.ExecutorFoundry:   {"Foundry agent", "The agent hands these over when it reports."},
	factory.ExecutorDevin:     {"Devin agent", "The agent hands these over when it reports."},
	factory.ExecutorFactoryAI: {"Factory.ai agent", "The agent hands these over when it reports."},
	factory.ExecutorWorkflow:  {"Workflow", "The workflow hands these over when it reports."},
	factory.ExecutorHuman:     {"People", "The assignee hands these over when they report the stage."},
	factory.ExecutorNone:      {name: "No executor"},
	"":                        {name: "No executor"},
}

func executorName(e factory.Executor) string {
	if t, ok := executors[e]; ok {
		return t.name
	}
	return string(e)
}

func expectedArtifactsHint(e factory.Executor) string { return executors[e].hint }
