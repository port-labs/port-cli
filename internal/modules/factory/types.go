package factory

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/port-labs/port-cli/internal/modules/factory/port"
)

const (
	WorkItemBlueprint = "_factory_work_item"
	StageBlueprint    = "_factory_stage"
	LineBlueprint     = "_factory_line"
	UserBlueprint     = "_user"
)

type State string

const (
	StateQueued        State = "queued"
	StateRunning       State = "running"
	StateAwaitingInput State = "awaiting_input"
	StateFailed        State = "failed"
	StateDone          State = "done"
	StateCancelled     State = "cancelled"
)

func (s State) Label() string {
	switch s {
	case StateQueued:
		return "Queued"
	case StateRunning:
		return "Running"
	case StateAwaitingInput:
		return "Awaiting input"
	case StateFailed:
		return "Failed"
	case StateDone:
		return "Done"
	case StateCancelled:
		return "Cancelled"
	default:
		return string(s)
	}
}

// CanCancel, CanTakeOver and CanRetry mirror getAvailableActions.
func (s State) CanCancel() bool {
	switch s {
	case StateQueued, StateRunning, StateAwaitingInput, StateFailed:
		return true
	}
	return false
}

func (s State) CanTakeOver() bool { return s == StateRunning || s == StateFailed }
func (s State) CanRetry() bool    { return s == StateFailed }

type WorkItem struct {
	Identifier     string
	Title          string
	State          State
	Stage          string // stage entity identifier, "<line>.<stage>"
	Line           string
	SourceURL      string
	Progress       string
	OutcomeReason  string
	UpdatedAt      time.Time
	WaitingSince   time.Time
	AssigneeID     string
	RequestedByID  string
	WaitingOnUsers []string
	WaitingOnTeams []string
}

type entity struct {
	Identifier string          `json:"identifier"`
	Title      string          `json:"title"`
	UpdatedAt  time.Time       `json:"updatedAt"`
	Team       []string        `json:"team"`
	Properties json.RawMessage `json:"properties"`
	Relations  json.RawMessage `json:"relations"`
}

func decodeFields(raw json.RawMessage, out any) error {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return err
	}
	port.CleanStrings(out)
	return nil
}

func (e entity) toWorkItem() (WorkItem, error) {
	var props struct {
		State            State    `json:"state"`
		LineIdentifier   string   `json:"line_identifier"`
		SourceURL        string   `json:"source_url"`
		Progress         string   `json:"progress"`
		OutcomeReason    string   `json:"outcome_reason"`
		AssigneeID       string   `json:"assignee_id"`
		RequestedByID    string   `json:"requested_by_id"`
		WaitingOnUserIDs []string `json:"waiting_on_user_ids"`
		WaitingOnTeamIDs []string `json:"waiting_on_team_ids"`
		WaitingSince     string   `json:"waiting_since"`
	}
	var relations struct {
		Stage       string `json:"stage"`
		FactoryLine string `json:"factory_line"`
	}
	if err := decodeFields(e.Properties, &props); err != nil {
		return WorkItem{}, fmt.Errorf("work item %s properties: %w", e.Identifier, err)
	}
	if err := decodeFields(e.Relations, &relations); err != nil {
		return WorkItem{}, fmt.Errorf("work item %s relations: %w", e.Identifier, err)
	}

	item := WorkItem{
		Identifier:     e.Identifier,
		Title:          e.Title,
		State:          props.State,
		Stage:          relations.Stage,
		Line:           props.LineIdentifier,
		SourceURL:      props.SourceURL,
		Progress:       props.Progress,
		OutcomeReason:  props.OutcomeReason,
		UpdatedAt:      e.UpdatedAt,
		AssigneeID:     props.AssigneeID,
		RequestedByID:  props.RequestedByID,
		WaitingOnUsers: props.WaitingOnUserIDs,
		WaitingOnTeams: props.WaitingOnTeamIDs,
	}
	if props.WaitingSince != "" {
		since, err := time.Parse(time.RFC3339, props.WaitingSince)
		if err != nil {
			return WorkItem{}, fmt.Errorf("work item %s waiting_since: %w", e.Identifier, err)
		}
		item.WaitingSince = since
	}
	if item.Line == "" {
		item.Line = relations.FactoryLine
	}
	return item, nil
}

type User struct {
	Identifier string
	Title      string
	Teams      []string
}

type Viewer struct {
	Email string
	Teams []string
	Roles []string // in the current organization
}

// CanAnswer mirrors useCanProvideInput; without a profile or responders the server decides.
func (v *Viewer) CanAnswer(in *PendingInput) bool {
	switch {
	case in == nil:
		return false
	case v == nil || in.Responders == nil:
		return true
	}
	return in.Responders.Includes(*v)
}

type Lines map[string]string

func (l Lines) Title(identifier string) string {
	if t := l[identifier]; t != "" {
		return t
	}
	return identifier
}

// FirstName mirrors the frontend's "<firstName>'s work" page title.
func (u User) FirstName() string {
	first, _, _ := strings.Cut(u.Title, " ")
	return first
}

type Detail struct {
	WorkItem     DetailWorkItem `json:"workItem"`
	Stage        *DetailStage   `json:"stage"`
	StageRuns    []StageRun     `json:"stageRuns"`
	Artifacts    []Artifact     `json:"artifacts"`
	PendingInput *PendingInput  `json:"pendingInput"`
	StageOrder   []string       `json:"stageOrder"` // the line's stages, bare identifiers
}

type DetailWorkItem struct {
	Identifier         string   `json:"identifier"`
	Title              string   `json:"title"`
	Description        string   `json:"description"`
	State              State    `json:"state"`
	Line               string   `json:"line"`
	Stage              string   `json:"stage"`
	LatestStageRun     string   `json:"latestStageRun"`
	WaitingOnUsers     []string `json:"waitingOnUsers"`
	WaitingOnTeams     []string `json:"waitingOnTeams"`
	OutcomeReason      string   `json:"outcomeReason"`
	LeadTimeSeconds    *float64 `json:"leadTimeSeconds"`
	CostUSD            *float64 `json:"costUsd"`
	HumanInterventions *float64 `json:"humanInterventions"`
	Progress           string   `json:"progress"`
	Assignee           string   `json:"assignee"`
	RequestedBy        string   `json:"requestedBy"`
	Team               []string `json:"team"`
	Source             struct {
		System string `json:"system"`
		URL    string `json:"url"`
	} `json:"source"`
	CreatedAt string `json:"createdAt"`
	ClosedAt  string `json:"closedAt"`
}

type DetailStage struct {
	Identifier  string       `json:"identifier"`
	Title       string       `json:"title"`
	Executor    Executor     `json:"executor"`
	MaxTries    int          `json:"maxTries"`
	Checkpoints []Checkpoint `json:"checkpoints"`
}

type CheckpointType string

const (
	CheckpointHumanInput      CheckpointType = "human_input"
	CheckpointEntityCondition CheckpointType = "entity_condition"
	CheckpointSchema          CheckpointType = "schema"
)

type Checkpoint struct {
	Identifier string         `json:"identifier"`
	Type       CheckpointType `json:"type"`
	Title      string         `json:"title"`
	RejectTo   string         `json:"rejectTo"`
	Schema     *InputSchema   `json:"schema"` // the expected artifacts, on "schema" checkpoints
}

type RunState string

const (
	RunNotStarted    RunState = ""
	RunRunning       RunState = "running"
	RunAwaitingInput RunState = "awaiting_input"
	RunClosed        RunState = "closed"
)

type Outcome string

const (
	OutcomeSuccess          Outcome = "success"
	OutcomeFailed           Outcome = "failed"
	OutcomeError            Outcome = "error"
	OutcomeRejected         Outcome = "rejected"
	OutcomeChangesRequested Outcome = "changes_requested"
	OutcomeNeedsInfo        Outcome = "needs_info"
	OutcomeTakenOver        Outcome = "taken_over"
)

// Failed mirrors FAILED_OUTCOMES.
func (o Outcome) Failed() bool {
	switch o {
	case OutcomeFailed, OutcomeError, OutcomeRejected, OutcomeChangesRequested, OutcomeNeedsInfo:
		return true
	}
	return false
}

type Executor string

const (
	ExecutorNone      Executor = "none"
	ExecutorHuman     Executor = "human"
	ExecutorWorkflow  Executor = "custom_workflow"
	ExecutorClaude    Executor = "claude_managed_agent"
	ExecutorDevin     Executor = "devin_managed_agent"
	ExecutorFactoryAI Executor = "factory_ai_managed_agent"
	ExecutorFoundry   Executor = "foundry_managed_agent"
)

type StageRun struct {
	Identifier         string                `json:"identifier"`
	Stage              string                `json:"stage"`
	Try                int                   `json:"try"`
	State              RunState              `json:"state"`
	Outcome            Outcome               `json:"outcome"`
	OutcomeReason      string                `json:"outcomeReason"`
	Progress           string                `json:"progress"`
	CostUSD            *float64              `json:"costUsd"`
	CreatedAt          string                `json:"createdAt"`
	ClosedAt           string                `json:"closedAt"`
	Executor           Executor              `json:"executor"`
	WorkedBy           string                `json:"workedBy"`
	Checkpoints        []CheckpointRunResult `json:"checkpoints"`
	TimeoutAt          string                `json:"timeoutAt"`
	HumanInterventions *float64              `json:"humanInterventions"`
	ExecutorURL        string                `json:"executorUrl"`
}

type CheckpointResult string

const (
	ResultNotYet      CheckpointResult = ""
	ResultPending     CheckpointResult = "pending"
	ResultPassed      CheckpointResult = "passed"
	ResultApproved    CheckpointResult = "approved"
	ResultAnswered    CheckpointResult = "answered"
	ResultFailed      CheckpointResult = "failed"
	ResultRejected    CheckpointResult = "rejected"
	ResultSkipped     CheckpointResult = "skipped"
	ResultCancelled   CheckpointResult = "cancelled"
	ResultNotAnswered CheckpointResult = "not_answered"
	// ResultNotReached isn't from the API: the try failed before the checkpoint.
	ResultNotReached CheckpointResult = "not_reached"
)

func (r CheckpointResult) Passed() bool { return r == ResultPassed || r == ResultApproved }

type CheckpointRunResult struct {
	Identifier string           `json:"identifier"`
	Type       CheckpointType   `json:"type"`
	Title      string           `json:"title"`
	Result     CheckpointResult `json:"result"`
	By         []string         `json:"by"`
	At         string           `json:"at"`
	Progress   string           `json:"progress"`
	Notes      string           `json:"notes"`
	Responders *Responders      `json:"responders"`
}

type Artifact struct {
	Key      string          `json:"key"`
	Type     string          `json:"type"`
	Value    json.RawMessage `json:"value"`
	State    string          `json:"state"`
	StageRun string          `json:"stageRun"`
}

func (a Artifact) Text() string { return jsonText(a.Value) }

func jsonText(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return port.CleanText(s)
	}
	return string(raw)
}

type PendingInput struct {
	StageRun   string      `json:"stageRun"`
	Checkpoint string      `json:"checkpoint"`
	Kind       string      `json:"kind"`
	Title      string      `json:"title"`
	Responders *Responders `json:"responders"`
	Schema     InputSchema `json:"schema"`
}

func (p PendingInput) DisplayTitle() string {
	if p.Title != "" {
		return p.Title
	}
	return "Waiting for input"
}

type Responders struct {
	Users []string `json:"users"`
	Teams []string `json:"teams"`
	Roles []string `json:"roles"`
}

// Includes mirrors isPendingInputResponder.
func (r *Responders) Includes(v Viewer) bool {
	if r == nil {
		return false
	}
	isUser := v.Email != "" && slices.ContainsFunc(r.Users, func(u string) bool { return strings.EqualFold(u, v.Email) })
	return isUser ||
		slices.ContainsFunc(r.Teams, func(t string) bool { return slices.Contains(v.Teams, t) }) ||
		slices.ContainsFunc(r.Roles, func(role string) bool { return slices.Contains(v.Roles, role) })
}

func (r *Responders) All() []string {
	if r == nil {
		return nil
	}
	return slices.Concat(r.Users, r.Teams, r.Roles)
}

type InputSchema struct {
	Properties map[string]InputProperty `json:"properties"`
	Required   []string                 `json:"required"`
	Order      []string                 `json:"order"`
	Buttons    []InputButton            `json:"buttons"`
	// propertyOrder is the order of Properties in the JSON, which a map loses.
	propertyOrder []string
}

func (s *InputSchema) UnmarshalJSON(data []byte) error {
	type plain InputSchema
	if err := json.Unmarshal(data, (*plain)(s)); err != nil {
		return err
	}
	var raw struct {
		Properties json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	order, err := objectKeys(raw.Properties)
	if err != nil {
		return fmt.Errorf("schema properties: %w", err)
	}
	s.propertyOrder = order
	return nil
}

func objectKeys(raw json.RawMessage) ([]string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if _, err := dec.Token(); err != nil {
		return nil, err
	}
	var keys []string
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, ok := tok.(string)
		if !ok {
			return nil, fmt.Errorf("unexpected %v in object", tok)
		}
		var skip json.RawMessage
		if err := dec.Decode(&skip); err != nil {
			return nil, err
		}
		keys = append(keys, port.CleanText(key))
	}
	return keys, nil
}

type InputProperty struct {
	Title       string            `json:"title"`
	Description string            `json:"description"`
	Type        string            `json:"type"`
	Format      string            `json:"format"`
	ReadOnly    bool              `json:"readOnly"`
	Default     json.RawMessage   `json:"default"`
	Enum        []json.RawMessage `json:"enum"`
}

func (p InputProperty) EnumOptions() []string {
	options := make([]string, len(p.Enum))
	for i, v := range p.Enum {
		options[i] = jsonText(v)
	}
	return options
}

func (p InputProperty) DefaultString() string {
	var s string
	if len(p.Default) > 0 && json.Unmarshal(p.Default, &s) == nil {
		return port.CleanText(s)
	}
	return ""
}

type ButtonVariant string

const (
	ButtonPrimary   ButtonVariant = "PRIMARY"
	ButtonDanger    ButtonVariant = "DANGER"
	ButtonSecondary ButtonVariant = "SECONDARY"
)

type InputButton struct {
	Identifier string        `json:"identifier"`
	Label      string        `json:"label"`
	Variant    ButtonVariant `json:"variant"`
}

func (b InputButton) DisplayLabel() string {
	if b.Label != "" {
		return b.Label
	}
	return b.Identifier
}

// FieldOrder puts schema.order first, then JSON order, like Object.entries.
func (s InputSchema) FieldOrder() []string {
	seen := map[string]bool{}
	var out []string
	for _, name := range slices.Concat(s.Order, s.propertyOrder) {
		if _, ok := s.Properties[name]; ok && !seen[name] {
			out = append(out, name)
			seen[name] = true
		}
	}
	var rest []string // properties the JSON order misses, such as in a literal
	for name := range s.Properties {
		if !seen[name] {
			rest = append(rest, name)
		}
	}
	slices.Sort(rest)
	return append(out, rest...)
}

func (s InputSchema) IsRequired(name string) bool {
	return slices.Contains(s.Required, name)
}
