package factory

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/port-labs/port-cli/internal/api"
)

const (
	pageSize = 200
	maxPages = 5
)

type Service struct {
	client *api.Client
	appURL string
}

func NewService(client *api.Client, apiURL string) *Service {
	return &Service{client: client, appURL: appURL(apiURL)}
}

func (s *Service) read(ctx context.Context, method, path string, body, out any) error {
	return received(s.client.RequestInto(ctx, api.RequestParams{Method: method, Endpoint: path, Data: body}, out), out)
}

// act sends a request once, since repeating an action such as a retry isn't safe.
func (s *Service) act(ctx context.Context, path string, body, out any) error {
	return received(s.client.RequestOnce(ctx, api.RequestParams{Method: http.MethodPost, Endpoint: path, Data: body}, out), out)
}

func received(err error, out any) error {
	if err != nil {
		return newRequestError(err)
	}
	cleanStrings(out)
	return nil
}

// appURL guesses: api.port.io -> app.port.io.
func appURL(apiURL string) string {
	return strings.Replace(strings.TrimSuffix(strings.TrimRight(apiURL, "/"), "/v1"), "://api.", "://app.", 1)
}

// Without an orgID, the app opens the org the browser is signed in to.
func HomeURL(apiURL, orgID string) string {
	app := appURL(apiURL)
	if orgID != "" {
		app += "/" + url.PathEscape(orgID)
	}
	return app + "/factory"
}

// WebURL allows only http(s): the opener would otherwise run a local file, app or flag.
func WebURL(target string) (string, error) {
	u, err := url.Parse(target)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", fmt.Errorf("not opening %q: only http and https links open", target)
	}
	return u.String(), nil
}

func (s *Service) WorkItemURL(identifier string) string {
	return s.entityURL(WorkItemBlueprint, identifier)
}

func (s *Service) entityURL(blueprint, identifier string) string {
	return fmt.Sprintf("%s/%sEntity?identifier=%s", s.appURL, blueprint, url.QueryEscape(identifier))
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
		if err := s.read(ctx, http.MethodPost, path, req, &resp); err != nil {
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
	"state", "stage", "factory_line", "line_identifier", "source_url",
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
		Query:   allOf(Rule{Property: "$identifier", Operator: "=", Value: identifier}),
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
	if err := s.read(ctx, http.MethodGet, "/organization", nil, &out); err != nil {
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
	if err := s.read(ctx, http.MethodGet, "/profile", nil, &out); err != nil {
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
	if err := s.read(ctx, http.MethodGet, workItemPath(identifier, ""), nil, &d); err != nil {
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
	return s.act(ctx, workItemPath(identifier, "/retry"), retryBody{}, nil)
}

func (s *Service) Cancel(ctx context.Context, identifier string) error {
	return s.act(ctx, workItemPath(identifier, "/cancel"), struct{}{}, nil)
}

func (s *Service) TakeOver(ctx context.Context, identifier, guidance string) error {
	return s.act(ctx, workItemPath(identifier, "/take-over"), takeOverBody{Guidance: guidance}, nil)
}

const notesField = "notes"

// ignored is true when the checkpoint was already answered.
func (s *Service) Decide(ctx context.Context, identifier string, input PendingInput, button string, fields map[string]string) (ignored bool, err error) {
	var resp struct {
		Ignored bool `json:"ignored"`
	}
	body := NewDecisionBody(input, button, fields)
	if err := s.act(ctx, workItemPath(identifier, "/decision"), body, &resp); err != nil {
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

// requestError is an API client error with a text that's short and safe enough to show in the terminal.
type requestError struct {
	text string
	err  error
}

func newRequestError(err error) error {
	text := err.Error()
	var apiErr *api.APIError
	if errors.As(err, &apiErr) {
		text = fmt.Sprintf("port api %d", apiErr.StatusCode)
		if detail := cmp.Or(apiErr.Message, apiErr.Code); detail != "" {
			text += ": " + detail
		}
	}
	return &requestError{text: cleanText(text), err: err}
}

func (e *requestError) Error() string { return e.text }

func (e *requestError) Unwrap() error { return e.err }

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

func decisionError(err error) error {
	const defaultMessage = "Something went wrong while sending the answer. Please try again."
	var apiErr *api.APIError
	if !errors.As(err, &apiErr) {
		return &DecisionError{Message: defaultMessage, Err: err}
	}
	switch {
	case apiErr.Code == "form_not_ready":
		return &DecisionError{Message: "The form for this checkpoint isn't open yet. Try again in a few seconds."}
	case apiErr.StatusCode == http.StatusForbidden:
		return &DecisionError{Message: "You don't have permission to answer this checkpoint."}
	case apiErr.Message != "":
		return &DecisionError{Message: cleanText(apiErr.Message)}
	}
	return &DecisionError{Message: defaultMessage, Err: err}
}
