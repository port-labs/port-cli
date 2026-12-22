package factory

import (
	"context"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/port-labs/port-cli/internal/modules/factory/port"
)

type staticTokens struct{}

func (staticTokens) Token(context.Context) (string, error) { return "t", nil }
func (staticTokens) Invalidate()                           {}

func newTestService(t *testing.T, handler http.HandlerFunc) *Service {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	client, err := port.NewClient(srv.URL, staticTokens{})
	if err != nil {
		t.Fatal(err)
	}
	return NewService(client)
}

func TestRespondersIncludesMirrorsIsPendingInputResponder(t *testing.T) {
	r := &Responders{Users: []string{"Ann@X.io"}, Teams: []string{"platform"}, Roles: []string{"Admin"}}
	for _, tc := range []struct {
		viewer Viewer
		want   bool
	}{
		{Viewer{Email: "ann@x.io"}, true}, // emails match case-insensitively
		{Viewer{Email: "bob@x.io", Teams: []string{"platform"}}, true},
		{Viewer{Email: "bob@x.io", Roles: []string{"Admin"}}, true},
		{Viewer{Email: "bob@x.io", Teams: []string{"other"}, Roles: []string{"Member"}}, false},
		{Viewer{}, false},
	} {
		if got := r.Includes(tc.viewer); got != tc.want {
			t.Errorf("Includes(%+v) = %v, want %v", tc.viewer, got, tc.want)
		}
	}
}

func TestViewerCanAnswer(t *testing.T) {
	in := &PendingInput{Responders: &Responders{Users: []string{"ann@x.io"}}}
	ann, bob := &Viewer{Email: "ann@x.io"}, &Viewer{Email: "bob@x.io"}
	var unknown *Viewer
	if !ann.CanAnswer(in) || bob.CanAnswer(in) {
		t.Error("only responders can answer")
	}
	if ann.CanAnswer(nil) {
		t.Error("there's nothing to answer without an input")
	}
	if !unknown.CanAnswer(in) || !bob.CanAnswer(&PendingInput{}) {
		t.Error("without a profile or responders, the server decides")
	}
}

func TestIsHeldByMirrorsIsHeldByUser(t *testing.T) {
	open := &StageRun{State: RunRunning, Executor: ExecutorHuman, WorkedBy: "ann@x.io"}
	if !open.IsHeldBy("ann@x.io") || open.IsHeldBy("bob@x.io") || open.IsHeldBy("") {
		t.Error("an open human try is held by whoever works it")
	}
	closed := *open
	closed.State = RunClosed
	agent := *open
	agent.Executor = ExecutorClaude
	var none *StageRun
	if closed.IsHeldBy("ann@x.io") || agent.IsHeldBy("ann@x.io") || none.IsHeldBy("ann@x.io") {
		t.Error("closed, agent and missing tries aren't held")
	}
}

func TestViewerKeepsRolesInTheOrganization(t *testing.T) {
	svc := newTestService(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/profile" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"user":{"email":"ann@x.io","teamsIdentifiers":["platform"],
			"roles":[{"name":"Admin","orgId":"org_a"},{"name":"Member","orgId":"org_b"}]}}`))
	})
	v, err := svc.Viewer(context.Background(), "org_a")
	if err != nil {
		t.Fatal(err)
	}
	want := Viewer{Email: "ann@x.io", Teams: []string{"platform"}, Roles: []string{"Admin"}}
	if !reflect.DeepEqual(v, want) {
		t.Errorf("Viewer = %+v, want %+v", v, want)
	}
}

func TestLines(t *testing.T) {
	svc := newTestService(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/blueprints/_factory_line/entities/search" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"entities":[{"identifier":"ui","title":"UI changes"}]}`))
	})
	lines, err := svc.Lines(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if lines.Title("ui") != "UI changes" || lines.Title("gone") != "gone" {
		t.Errorf("lines = %v", lines)
	}
}
