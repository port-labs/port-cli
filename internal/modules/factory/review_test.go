package factory

import (
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/port-labs/port-cli/internal/modules/factory/port"
)

func TestDecisionErrorMirrorsGetDecisionErrorMessage(t *testing.T) {
	network := errors.New("dial tcp: refused")
	for _, tc := range []struct {
		err  error
		want string
	}{
		{&port.APIError{Status: http.StatusConflict, Code: "form_not_ready"}, "The form for this checkpoint isn't open yet. Try again in a few seconds."},
		{&port.APIError{Status: http.StatusForbidden}, "You don't have permission to answer this checkpoint."},
		{&port.APIError{Status: http.StatusBadRequest, Message: "fields.reason is required"}, "fields.reason is required"},
		{&port.APIError{Status: http.StatusInternalServerError}, "Something went wrong while sending the answer. Please try again. (port api 500)"},
		{network, "Something went wrong while sending the answer. Please try again. (dial tcp: refused)"},
	} {
		if got := decisionError(tc.err).Error(); got != tc.want {
			t.Errorf("decisionError(%v) = %q, want %q", tc.err, got, tc.want)
		}
	}
	if !errors.Is(decisionError(network), network) {
		t.Error("the cause is kept")
	}
}

func TestInputSchemaKeepsJSONPropertyOrder(t *testing.T) {
	var s InputSchema
	if err := json.Unmarshal([]byte(`{"properties":{"zeta":{},"alpha":{},"mid":{}},"order":["mid"]}`), &s); err != nil {
		t.Fatal(err)
	}
	if got, want := s.FieldOrder(), []string{"mid", "zeta", "alpha"}; !reflect.DeepEqual(got, want) {
		t.Errorf("FieldOrder = %v, want %v", got, want)
	}
	if err := json.Unmarshal([]byte(`{"properties":["not an object"]}`), &s); err == nil {
		t.Error("want an error for non-object properties")
	}
}

func TestExpectedArtifactsKeepSchemaOrder(t *testing.T) {
	var stage DetailStage
	raw := `{"checkpoints":[{"type":"schema","schema":{"properties":{"pr_url":{"format":"url"},"design":{"type":"object"}}}}]}`
	if err := json.Unmarshal([]byte(raw), &stage); err != nil {
		t.Fatal(err)
	}
	got := expectedArtifacts(&stage)
	want := []ExpectedArtifact{{Key: "pr_url", Title: "Pr url", Type: "url"}, {Key: "design", Title: "Design", Type: "json"}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("expectedArtifacts = %+v, want %+v", got, want)
	}
}

func TestStageWithoutEntityHasNoMaxTries(t *testing.T) {
	d := &Detail{
		WorkItem:   DetailWorkItem{Line: "l", Stage: "code", State: StateFailed},
		StageOrder: []string{"code"},
		StageRuns:  []StageRun{run("wi-1", "code", 3, RunClosed, OutcomeFailed, "2026-01-01T00:00:00Z")},
	}
	rs := d.RunStages(Stages{})
	if rs[0].MaxTries != 0 || rs[0].OutOfTries {
		t.Errorf("like buildLineStages, an unknown stage has no max tries and isn't out of tries: %+v", rs[0])
	}
	rs = d.RunStages(Stages{"l.code": {Title: "Code", MaxTries: 3}})
	if !rs[0].OutOfTries {
		t.Errorf("a known stage at its max tries is out of tries: %+v", rs[0])
	}
}

func TestDisplayHelpers(t *testing.T) {
	var none *Responders
	if none.All() != nil {
		t.Error("nil responders list no one")
	}
	r := &Responders{Users: []string{"u"}, Teams: []string{"t"}, Roles: []string{"r"}}
	if got := strings.Join(r.All(), ","); got != "u,t,r" {
		t.Errorf("All = %q", got)
	}
	if (InputButton{Identifier: "approve"}).DisplayLabel() != "approve" || (InputButton{Identifier: "a", Label: "Approve"}).DisplayLabel() != "Approve" {
		t.Error("DisplayLabel")
	}
	if (PendingInput{}).DisplayTitle() != "Waiting for input" {
		t.Error("DisplayTitle")
	}
}

func TestDecodedPropertiesAreCleaned(t *testing.T) {
	e := entity{Identifier: "wi", Properties: json.RawMessage(`{"state":"running","progress":"50%\u001b[2J"}`)}
	item, err := e.toWorkItem()
	if err != nil {
		t.Fatal(err)
	}
	if item.Progress != "50%[2J" {
		t.Errorf("progress = %q", item.Progress)
	}
	if got := jsonText(json.RawMessage(`"a\u001bb"`)); got != "ab" {
		t.Errorf("jsonText = %q", got)
	}
}
