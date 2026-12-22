package factory

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/port-labs/port-cli/internal/modules/factory/port"
)

const (
	pageSize = 200
	maxPages = 5
)

type Service struct {
	client *port.Client
}

func NewService(client *port.Client) *Service { return &Service{client: client} }

// HomeURL mirrors useClientRoutes' FACTORY.ROOT. Without an orgID, the app opens the org the browser is signed in to.
func HomeURL(apiURL, orgID string) (string, error) {
	app, err := port.AppURL(apiURL)
	if err != nil {
		return "", err
	}
	if orgID != "" {
		app += "/" + url.PathEscape(orgID)
	}
	return app + "/factory", nil
}

func (s *Service) WorkItemURL(identifier string) string {
	return s.entityURL(WorkItemBlueprint, identifier)
}

// entityURL mirrors generateEntityURL.
func (s *Service) entityURL(blueprint, identifier string) string {
	return fmt.Sprintf("%s/%sEntity?identifier=%s", s.client.AppURL(), blueprint, url.QueryEscape(identifier))
}

type searchRequest struct {
	Query   Query    `json:"query"`
	Include []string `json:"include,omitempty"`
	Limit   int      `json:"limit"`
	From    string   `json:"from,omitempty"`
}

type searchResponse struct {
	Entities []entity `json:"entities"`
	Next     string   `json:"next"`
}

func (s *Service) search(ctx context.Context, blueprint string, req searchRequest) (entities []entity, truncated bool, err error) {
	req.Limit = pageSize
	path := fmt.Sprintf("/blueprints/%s/entities/search", url.PathEscape(blueprint))
	for page := 0; page < maxPages; page++ {
		var resp searchResponse
		if err := s.client.Do(ctx, http.MethodPost, path, req, &resp); err != nil {
			return nil, false, err
		}
		entities = append(entities, resp.Entities...)
		if resp.Next == "" {
			return entities, false, nil
		}
		req.From = resp.Next
	}
	return entities, true, nil
}

var workItemFields = []string{
	"$identifier", "$title", "$updatedAt",
	"state", "stage", "factory_line", "line_identifier", "source_url", "progress", "outcome_reason",
	"waiting_since", "assignee_id", "requested_by_id",
	"waiting_on_user_ids", "waiting_on_team_ids",
}

func (s *Service) ListWorkItems(ctx context.Context, preset Preset) ([]WorkItem, bool, error) {
	entities, truncated, err := s.search(ctx, WorkItemBlueprint, searchRequest{Query: preset.Query, Include: workItemFields})
	if err != nil {
		return nil, false, err
	}
	items := make([]WorkItem, 0, len(entities))
	for _, e := range entities {
		item, err := e.toWorkItem()
		if err != nil {
			return nil, false, err
		}
		items = append(items, item)
	}
	slices.SortStableFunc(items, func(a, b WorkItem) int { return b.UpdatedAt.Compare(a.UpdatedAt) })
	return items, truncated, nil
}

func (s *Service) CurrentUser(ctx context.Context) (User, error) {
	return s.findUser(ctx, Subject{}.user(), "the API token does not belong to a Port user")
}

func (s *Service) User(ctx context.Context, identifier string) (User, error) {
	return s.findUser(ctx, Text(identifier), fmt.Sprintf("no Port user %q", identifier))
}

func (s *Service) findUser(ctx context.Context, identifier Operand, notFound string) (User, error) {
	entities, _, err := s.search(ctx, UserBlueprint, searchRequest{
		Query:   both(Rule{Property: "$identifier", Operator: "=", Value: identifier}),
		Include: []string{"$identifier", "$title", "$team"},
	})
	if err != nil {
		return User{}, err
	}
	if len(entities) == 0 {
		return User{}, errors.New(notFound)
	}
	e := entities[0]
	return User{Identifier: e.Identifier, Title: e.Title, Teams: e.Team}, nil
}

type Organization struct {
	ID string
	// The portal title wins, like AppLayoutLogo.
	Name string
}

func (s *Service) Organization(ctx context.Context) (Organization, error) {
	var out struct {
		Organization struct {
			ID       string `json:"id"`
			Name     string `json:"name"`
			Settings struct {
				PortalTitle string `json:"portalTitle"`
			} `json:"settings"`
		} `json:"organization"`
	}
	if err := s.client.Do(ctx, http.MethodGet, "/organization", nil, &out); err != nil {
		return Organization{}, err
	}
	org := Organization{ID: out.Organization.ID, Name: out.Organization.Name}
	if t := strings.TrimSpace(out.Organization.Settings.PortalTitle); t != "" {
		org.Name = t
	}
	return org, nil
}

// Viewer mirrors useProfile, with roles filtered to orgID like useCanProvideInput.
func (s *Service) Viewer(ctx context.Context, orgID string) (Viewer, error) {
	var out struct {
		User struct {
			Email            string   `json:"email"`
			TeamsIdentifiers []string `json:"teamsIdentifiers"`
			Roles            []struct {
				Name  string `json:"name"`
				OrgID string `json:"orgId"`
			} `json:"roles"`
		} `json:"user"`
	}
	if err := s.client.Do(ctx, http.MethodGet, "/profile", nil, &out); err != nil {
		return Viewer{}, err
	}
	v := Viewer{Email: out.User.Email, Teams: out.User.TeamsIdentifiers}
	for _, r := range out.User.Roles {
		if r.OrgID == orgID {
			v.Roles = append(v.Roles, r.Name)
		}
	}
	return v, nil
}

func (s *Service) Lines(ctx context.Context) (Lines, error) {
	entities, _, err := s.search(ctx, LineBlueprint, searchRequest{
		Query:   Query{Combinator: "and", Rules: []Node{}},
		Include: []string{"$identifier", "$title"},
	})
	if err != nil {
		return nil, err
	}
	lines := make(Lines, len(entities))
	for _, e := range entities {
		lines[e.Identifier] = e.Title
	}
	return lines, nil
}

func (s *Service) Stages(ctx context.Context) (Stages, error) {
	entities, _, err := s.search(ctx, StageBlueprint, searchRequest{
		Query:   Query{Combinator: "and", Rules: []Node{}},
		Include: []string{"$identifier", "$title", "max_tries"},
	})
	if err != nil {
		return nil, err
	}
	stages := make(Stages, len(entities))
	for _, e := range entities {
		var props struct {
			MaxTries float64 `json:"max_tries"`
		}
		if err := decodeFields(e.Properties, &props); err != nil {
			return nil, fmt.Errorf("stage %s properties: %w", e.Identifier, err)
		}
		info := StageInfo{Title: e.Title, MaxTries: DefaultMaxTries}
		if props.MaxTries > 0 {
			info.MaxTries = int(props.MaxTries)
		}
		stages[e.Identifier] = info
	}
	return stages, nil
}

func workItemPath(identifier string, suffix string) string {
	return "/factory/work-items/" + url.PathEscape(identifier) + suffix
}

func (s *Service) Detail(ctx context.Context, identifier string) (*Detail, error) {
	var d Detail
	if err := s.client.Do(ctx, http.MethodGet, workItemPath(identifier, ""), nil, &d); err != nil {
		return nil, err
	}
	return &d, nil
}

type retryBody struct {
	DoItMyself bool `json:"do_it_myself"`
}

type takeOverBody struct {
	Guidance string `json:"guidance,omitempty"`
}

func (s *Service) Retry(ctx context.Context, identifier string) error {
	return s.client.Do(ctx, http.MethodPost, workItemPath(identifier, "/retry"), retryBody{}, nil)
}

func (s *Service) Cancel(ctx context.Context, identifier string) error {
	return s.client.Do(ctx, http.MethodPost, workItemPath(identifier, "/cancel"), struct{}{}, nil)
}

func (s *Service) TakeOver(ctx context.Context, identifier, guidance string) error {
	return s.client.Do(ctx, http.MethodPost, workItemPath(identifier, "/take-over"), takeOverBody{Guidance: guidance}, nil)
}

const notesField = "notes"

// ignored is true when the checkpoint was already answered.
func (s *Service) Decide(ctx context.Context, identifier string, input PendingInput, button string, fields map[string]string) (ignored bool, err error) {
	var resp struct {
		Ignored bool `json:"ignored"`
	}
	body := NewDecisionBody(input, button, fields)
	if err := s.client.Do(ctx, http.MethodPost, workItemPath(identifier, "/decision"), body, &resp); err != nil {
		return false, decisionError(err)
	}
	return resp.Ignored, nil
}

type DecisionBody struct {
	Button     string            `json:"button"`
	StageRun   string            `json:"stage_run"`
	Checkpoint string            `json:"checkpoint"`
	Notes      string            `json:"notes,omitempty"`
	Fields     map[string]string `json:"fields,omitempty"`
}

// NewDecisionBody mirrors buildWorkItemDecisionBody.
func NewDecisionBody(input PendingInput, button string, fields map[string]string) DecisionBody {
	body := DecisionBody{Button: button, StageRun: input.StageRun, Checkpoint: input.Checkpoint}
	for name, value := range fields {
		if prop, ok := input.Schema.Properties[name]; ok && prop.ReadOnly {
			continue
		}
		if value == "" {
			continue
		}
		if name == notesField {
			body.Notes = value
			continue
		}
		if body.Fields == nil {
			body.Fields = map[string]string{}
		}
		body.Fields[name] = value
	}
	return body
}

// DecisionError carries the frontend's sentence-style copy, which ST1005 rejects in plain errors.
type DecisionError struct {
	Message string
	Err     error
}

func (e *DecisionError) Error() string {
	if e.Err == nil {
		return e.Message
	}
	return fmt.Sprintf("%s (%v)", e.Message, e.Err)
}

func (e *DecisionError) Unwrap() error { return e.Err }

// decisionError mirrors getDecisionErrorMessage in the frontend.
func decisionError(err error) error {
	const defaultMessage = "Something went wrong while sending the answer. Please try again."
	var apiErr *port.APIError
	if !errors.As(err, &apiErr) {
		return &DecisionError{Message: defaultMessage, Err: err}
	}
	switch {
	case apiErr.Code == "form_not_ready":
		return &DecisionError{Message: "The form for this checkpoint isn't open yet. Try again in a few seconds."}
	case apiErr.Status == http.StatusForbidden:
		return &DecisionError{Message: "You don't have permission to answer this checkpoint."}
	case apiErr.Message != "":
		return &DecisionError{Message: apiErr.Message}
	}
	return &DecisionError{Message: defaultMessage, Err: err}
}
