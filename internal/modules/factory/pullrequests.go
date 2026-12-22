package factory

import (
	"context"
	"fmt"
	"strings"
)

const PullRequestBlueprint = "_pull_request"

type RelatedTo struct {
	Operator  string `json:"operator"`
	Blueprint string `json:"blueprint"`
	Value     string `json:"value"`
}

func (RelatedTo) queryNode() {}

// PullRequestStatus mirrors PullRequestNormalizedStatusSchema.
type PullRequestStatus string

const (
	PullRequestOpen    PullRequestStatus = "open"
	PullRequestMerged  PullRequestStatus = "merged"
	PullRequestClosed  PullRequestStatus = "closed"
	PullRequestUnknown PullRequestStatus = "unknown"
)

// Label mirrors upperFirst(normalized_status).
func (s PullRequestStatus) Label() string {
	if s == "" {
		return ""
	}
	return strings.ToUpper(string(s[:1])) + string(s[1:])
}

// PullRequest mirrors PullRequestEntitySchema.
type PullRequest struct {
	Identifier   string
	Title        string
	URL          string
	PageURL      string // the pull request's page in Port
	Number       *int
	Repository   string
	SourceBranch string
	TargetBranch string
	Author       string
	Provider     string
	Status       PullRequestStatus
	ReviewStatus string
	ChecksStatus string
}

// DisplayTitle mirrors the card's `pullRequest.title ?? url`.
func (p PullRequest) DisplayTitle() string {
	if p.Title != "" {
		return p.Title
	}
	return p.URL
}

// Origin mirrors WorkItemStagePullRequestCard's origin line.
func (p PullRequest) Origin() string {
	var parts []string
	if p.Repository != "" {
		parts = append(parts, p.Repository)
	}
	if p.SourceBranch != "" && p.TargetBranch != "" {
		parts = append(parts, p.SourceBranch+" → "+p.TargetBranch)
	}
	if p.Author != "" {
		parts = append(parts, "by "+p.Author)
	}
	return strings.Join(parts, " • ")
}

// ProviderLabel mirrors getGitProviderLabel, which defaults a missing provider to GitHub.
func (p PullRequest) ProviderLabel() string {
	provider := p.Provider
	if provider == "" {
		provider = "github"
	}
	switch provider {
	case "github":
		return "GitHub"
	case "gitlab":
		return "GitLab"
	case "azure_devops":
		return "Azure DevOps"
	case "bitbucket_cloud":
		return "Bitbucket"
	case "bitbucket_data_center":
		return "Bitbucket Data Center"
	}
	return provider
}

// LabelOption is one entry of a "label" property's labelConfig, with Anchor icon and Port enum color names.
type LabelOption struct {
	Label string
	Icon  string
	Color string
}

// The web app reads these from the live blueprint; the TUI copies them from pullRequestBlueprint.

// ReviewStatusLabels mirrors the _pull_request review_status labelConfig.
var ReviewStatusLabels = map[string]LabelOption{
	"changes_requested": {"Changes requested", "Alert", "orange"},
	"approved":          {"Approved", "Check", "green"},
	"review_required":   {"Review required", "Waiting", "yellow"},
	"none":              {"None", "Minus", "lightGray"},
	"unknown":           {"Unknown", "Info", "darkGray"},
}

// ChecksStatusLabels mirrors the _pull_request checks_status labelConfig.
var ChecksStatusLabels = map[string]LabelOption{
	"success": {"Success", "Check", "green"},
	"failure": {"Failure", "Declined", "red"},
	"pending": {"Pending", "InProgress", "yellow"},
	"none":    {"None", "Minus", "lightGray"},
	"unknown": {"Unknown", "Info", "darkGray"},
}

// LabelFor mirrors getLabelPropertyOption: an unconfigured value shows as itself.
func LabelFor(config map[string]LabelOption, value string) LabelOption {
	if o, ok := config[value]; ok {
		return o
	}
	return LabelOption{Label: value}
}

var pullRequestFields = []string{
	"$identifier", "$title",
	"url", "number", "repository", "source_branch", "target_branch", "author", "provider",
	"normalized_status", "review_status", "checks_status",
}

// PullRequests mirrors useWorkItemPullRequests.
func (s *Service) PullRequests(ctx context.Context, workItem string) ([]PullRequest, error) {
	entities, _, err := s.search(ctx, PullRequestBlueprint, searchRequest{
		Query: both(
			Rule{Property: "$blueprint", Operator: "=", Value: Text(PullRequestBlueprint)},
			RelatedTo{Operator: "relatedTo", Blueprint: WorkItemBlueprint, Value: workItem},
		),
		Include: pullRequestFields,
	})
	if err != nil {
		return nil, err
	}
	prs := make([]PullRequest, 0, len(entities))
	for _, e := range entities {
		pr, ok, err := e.toPullRequest()
		if err != nil {
			return nil, err
		}
		if ok {
			pr.PageURL = s.entityURL(PullRequestBlueprint, pr.Identifier)
			prs = append(prs, pr)
		}
	}
	return prs, nil
}

// toPullRequest mirrors parsePullRequest, which drops entities without a URL.
func (e entity) toPullRequest() (pr PullRequest, ok bool, err error) {
	var props struct {
		URL              string   `json:"url"`
		Number           *float64 `json:"number"`
		Repository       string   `json:"repository"`
		SourceBranch     string   `json:"source_branch"`
		TargetBranch     string   `json:"target_branch"`
		Author           string   `json:"author"`
		Provider         string   `json:"provider"`
		NormalizedStatus string   `json:"normalized_status"`
		ReviewStatus     string   `json:"review_status"`
		ChecksStatus     string   `json:"checks_status"`
	}
	if err := decodeFields(e.Properties, &props); err != nil {
		return PullRequest{}, false, fmt.Errorf("pull request %s properties: %w", e.Identifier, err)
	}
	if props.URL == "" {
		return PullRequest{}, false, nil
	}
	pr = PullRequest{
		Identifier:   e.Identifier,
		Title:        e.Title,
		URL:          props.URL,
		Repository:   props.Repository,
		SourceBranch: props.SourceBranch,
		TargetBranch: props.TargetBranch,
		Author:       props.Author,
		Provider:     props.Provider,
		Status:       PullRequestUnknown,
		ReviewStatus: props.ReviewStatus,
		ChecksStatus: props.ChecksStatus,
	}
	switch s := PullRequestStatus(props.NormalizedStatus); s {
	case PullRequestOpen, PullRequestMerged, PullRequestClosed:
		pr.Status = s
	}
	if props.Number != nil {
		n := int(*props.Number)
		pr.Number = &n
	}
	return pr, true, nil
}
