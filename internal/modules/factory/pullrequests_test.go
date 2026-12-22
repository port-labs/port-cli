package factory

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestPullRequestsMirrorsUseWorkItemPullRequests(t *testing.T) {
	var gotPath string
	var gotBody map[string]any
	svc := newTestService(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		body, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(body, &gotBody); err != nil {
			t.Error(err)
		}
		_, _ = io.WriteString(w, `{"ok": true, "entities": [
			{"identifier": "github:1", "title": "Fix \u001b[31mit", "properties": {
				"url": "https://github.com/acme/webapp/pull/487", "number": 487, "repository": "acme/webapp",
				"source_branch": "fix", "target_branch": "main", "author": "bot", "provider": "gitlab",
				"normalized_status": "merged", "review_status": "approved", "checks_status": "success"}},
			{"identifier": "github:2", "properties": {"url": "https://github.com/acme/webapp/pull/9", "normalized_status": "weird"}},
			{"identifier": "github:3", "properties": {"number": 3}}
		]}`)
	})

	prs, err := svc.PullRequests(context.Background(), "wi 1")
	if err != nil {
		t.Fatal(err)
	}
	if gotPath != "/blueprints/_pull_request/entities/search" {
		t.Errorf("path = %s", gotPath)
	}
	wantQuery := `{"combinator": "and", "rules": [
		{"property": "$blueprint", "operator": "=", "value": "_pull_request"},
		{"operator": "relatedTo", "blueprint": "_factory_work_item", "value": "wi 1"}
	]}`
	var want any
	if err := json.Unmarshal([]byte(wantQuery), &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(gotBody["query"], want) {
		t.Errorf("query = %v", gotBody["query"])
	}

	if len(prs) != 2 {
		t.Fatalf("want the 2 pull requests with a URL, got %d", len(prs))
	}
	first := prs[0]
	if first.Title != "Fix [31mit" {
		t.Errorf("title not cleaned: %q", first.Title)
	}
	if first.Number == nil || *first.Number != 487 || first.Status != PullRequestMerged || first.ProviderLabel() != "GitLab" {
		t.Errorf("first = %+v", first)
	}
	if !strings.HasSuffix(first.PageURL, "/_pull_requestEntity?identifier=github%3A1") {
		t.Errorf("page URL = %s", first.PageURL)
	}
	if got := first.Origin(); got != "acme/webapp • fix → main • by bot" {
		t.Errorf("origin = %q", got)
	}
	second := prs[1]
	if second.Status != PullRequestUnknown || second.DisplayTitle() != second.URL || second.ProviderLabel() != "GitHub" || second.Origin() != "" {
		t.Errorf("second = %+v", second)
	}
}

func TestPullRequestLabels(t *testing.T) {
	if PullRequestOpen.Label() != "Open" || PullRequestUnknown.Label() != "Unknown" {
		t.Error("status labels")
	}
	if got := PullRequestStatus("état").Label(); got != "État" {
		t.Errorf("label = %q", got)
	}
	if got := LabelFor(ReviewStatusLabels, "review_required"); got.Label != "Review required" || got.Color != "yellow" {
		t.Errorf("review_required = %+v", got)
	}
	if got := LabelFor(ChecksStatusLabels, "skipped"); got != (LabelOption{Label: "skipped"}) {
		t.Errorf("unconfigured value = %+v", got)
	}
}
