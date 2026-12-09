package commands

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

type recordedRequest struct {
	method      string
	path        string
	escapedPath string
	query       url.Values
}

// newWorkflowTestServer answers /auth/access_token and replies to every other request with status and body,
// recording those requests.
func newWorkflowTestServer(t *testing.T, status int, body string) (*httptest.Server, *[]recordedRequest) {
	t.Helper()
	var requests []recordedRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/auth/access_token" {
			json.NewEncoder(w).Encode(map[string]any{"ok": true, "accessToken": "tok", "expiresIn": 3600})
			return
		}
		requests = append(requests, recordedRequest{method: r.Method, path: r.URL.Path, escapedPath: r.URL.EscapedPath(), query: r.URL.Query()})
		w.WriteHeader(status)
		io.WriteString(w, body)
	}))
	t.Cleanup(server.Close)
	return server, &requests
}

// runAPICommand executes "port api <args>" against server and returns what the command printed to stdout.
func runAPICommand(t *testing.T, server *httptest.Server, args ...string) (string, error) {
	t.Helper()

	rootCmd := &cobra.Command{Use: "port", SilenceUsage: true, SilenceErrors: true}
	RegisterAPI(rootCmd)
	rootCmd.SetOut(io.Discard)
	rootCmd.SetErr(io.Discard)
	rootCmd.SetArgs(append([]string{"api"}, args...))

	ctx := WithGlobalFlags(context.Background(), GlobalFlags{
		ConfigFile:   filepath.Join(t.TempDir(), "config.yaml"),
		ClientID:     "id",
		ClientSecret: "secret",
		APIURL:       server.URL,
	})

	orig := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatalf("create stdout pipe: %v", err)
	}
	os.Stdout = w
	runErr := rootCmd.ExecuteContext(ctx)
	w.Close()
	os.Stdout = orig
	out, err := io.ReadAll(r)
	if err != nil {
		t.Fatalf("read stdout: %v", err)
	}
	return string(out), runErr
}

const (
	workflowListBody = `{"ok":true,"workflows":[{"identifier":"wf_one","title":"One"},{"identifier":"wf_two","title":"Two"}]}`
	workflowBody     = `{"ok":true,"workflow":{"identifier":"my_workflow","title":"My workflow","nodes":[{"identifier":"my_node"}]}}`
	workflowNodeBody = `{"ok":true,"node":{"identifier":"my_node","title":"My node","config":{"type":"SELF_SERVE_TRIGGER"}}}`
	triggerListBody  = `{"ok":true,"triggers":[{"identifier":"trigger","config":{"type":"SELF_SERVE_TRIGGER"},"workflowIdentifier":"wf_one","workflowTitle":"One","workflowIcon":"Rocket","workflowDescription":"Deploys","workflowCategory":"Ops"}]}`
	triggerListJSON  = `[{"identifier":"trigger","config":{"type":"SELF_SERVE_TRIGGER"},"workflowIdentifier":"wf_one","workflowTitle":"One","workflowIcon":"Rocket","workflowDescription":"Deploys","workflowCategory":"Ops"}]`
)

func TestWorkflowsReadCommands_SendRequestAndPrintUnwrappedJSON(t *testing.T) {
	tests := []struct {
		name      string
		args      []string
		response  string
		wantPath  string
		wantQuery url.Values
		wantJSON  string
	}{
		{
			name:      "list",
			args:      []string{"workflows", "list"},
			response:  workflowListBody,
			wantPath:  "/workflows",
			wantQuery: url.Values{},
			wantJSON:  `[{"identifier":"wf_one","title":"One"},{"identifier":"wf_two","title":"Two"}]`,
		},
		{
			name:      "list include deleted",
			args:      []string{"workflows", "list", "--include-deleted"},
			response:  workflowListBody,
			wantPath:  "/workflows",
			wantQuery: url.Values{"isDeleted": {"true"}},
			wantJSON:  `[{"identifier":"wf_one","title":"One"},{"identifier":"wf_two","title":"Two"}]`,
		},
		{
			name:      "list empty",
			args:      []string{"workflows", "list"},
			response:  `{"ok":true,"workflows":[]}`,
			wantPath:  "/workflows",
			wantQuery: url.Values{},
			wantJSON:  `[]`,
		},
		{
			name:      "get",
			args:      []string{"workflows", "get", "my_workflow"},
			response:  workflowBody,
			wantPath:  "/workflows/my_workflow",
			wantQuery: url.Values{},
			wantJSON:  `{"identifier":"my_workflow","title":"My workflow","nodes":[{"identifier":"my_node"}]}`,
		},
		{
			name:      "nodes get",
			args:      []string{"workflows", "nodes", "get", "my_workflow", "my_node"},
			response:  workflowNodeBody,
			wantPath:  "/workflows/my_workflow/nodes/my_node",
			wantQuery: url.Values{},
			wantJSON:  `{"identifier":"my_node","title":"My node","config":{"type":"SELF_SERVE_TRIGGER"}}`,
		},
		{
			name:      "triggers list",
			args:      []string{"workflows", "triggers", "list"},
			response:  triggerListBody,
			wantPath:  "/workflows/self-service-triggers",
			wantQuery: url.Values{},
			wantJSON:  triggerListJSON,
		},
		{
			name:      "triggers list for an entity",
			args:      []string{"workflows", "triggers", "list", "--blueprint", "svc", "--entity", "api"},
			response:  triggerListBody,
			wantPath:  "/workflows/self-service-triggers",
			wantQuery: url.Values{"blueprintIdentifier": {"svc"}, "entityIdentifier": {"api"}},
			wantJSON:  triggerListJSON,
		},
		{
			name:      "triggers list include non-executable",
			args:      []string{"workflows", "triggers", "list", "--include-non-executable"},
			response:  `{"ok":true,"triggers":[{"identifier":"trigger","workflowIdentifier":"wf_one","permitted":false}]}`,
			wantPath:  "/workflows/self-service-triggers",
			wantQuery: url.Values{"includeNonExecutable": {"true"}},
			wantJSON:  `[{"identifier":"trigger","workflowIdentifier":"wf_one","permitted":false}]`,
		},
		{
			name:      "triggers list empty",
			args:      []string{"workflows", "triggers", "list"},
			response:  `{"ok":true,"triggers":[]}`,
			wantPath:  "/workflows/self-service-triggers",
			wantQuery: url.Values{},
			wantJSON:  `[]`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server, requests := newWorkflowTestServer(t, http.StatusOK, tt.response)

			out, err := runAPICommand(t, server, tt.args...)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if len(*requests) != 1 {
				t.Fatalf("expected 1 API request, got %d", len(*requests))
			}
			got := (*requests)[0]
			if got.method != http.MethodGet {
				t.Errorf("expected GET, got %q", got.method)
			}
			if got.path != tt.wantPath {
				t.Errorf("expected path %q, got %q", tt.wantPath, got.path)
			}
			if !reflect.DeepEqual(got.query, tt.wantQuery) {
				t.Errorf("expected query %v, got %v", tt.wantQuery, got.query)
			}

			var gotJSON, wantJSON any
			if err := json.Unmarshal([]byte(out), &gotJSON); err != nil {
				t.Fatalf("stdout is not JSON: %v\n%s", err, out)
			}
			if err := json.Unmarshal([]byte(tt.wantJSON), &wantJSON); err != nil {
				t.Fatalf("bad expected JSON in test: %v", err)
			}
			if !reflect.DeepEqual(gotJSON, wantJSON) {
				t.Errorf("expected stdout %s, got %s", tt.wantJSON, out)
			}
		})
	}
}

func TestWorkflowsReadCommands_SurfaceAPIErrors(t *testing.T) {
	notFound := `{"ok":false,"error":"not_found","message":"Workflow with identifier \"x\" was not found"}`
	forbidden := `{"ok":false,"error":"forbidden","message":"You do not have permission to read workflows"}`

	tests := []struct {
		name        string
		args        []string
		status      int
		response    string
		wantContext string
		wantMessage string
	}{
		{"list forbidden", []string{"workflows", "list"}, http.StatusForbidden, forbidden, "failed to list workflows", "You do not have permission to read workflows"},
		{"get not found", []string{"workflows", "get", "x"}, http.StatusNotFound, notFound, "failed to get workflow", `Workflow with identifier \"x\" was not found`},
		{"get forbidden", []string{"workflows", "get", "x"}, http.StatusForbidden, forbidden, "failed to get workflow", "You do not have permission to read workflows"},
		{"triggers list forbidden", []string{"workflows", "triggers", "list"}, http.StatusForbidden, forbidden, "failed to list workflow triggers", "You do not have permission to read workflows"},
		{"nodes get not found", []string{"workflows", "nodes", "get", "x", "y"}, http.StatusNotFound, notFound, "failed to get workflow node", `Workflow with identifier \"x\" was not found`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server, _ := newWorkflowTestServer(t, tt.status, tt.response)

			out, err := runAPICommand(t, server, tt.args...)
			if err == nil {
				t.Fatal("expected an error")
			}
			if !strings.Contains(err.Error(), tt.wantContext) {
				t.Errorf("expected error to contain %q, got %v", tt.wantContext, err)
			}
			if !strings.Contains(err.Error(), tt.wantMessage) {
				t.Errorf("expected error to contain API message %q, got %v", tt.wantMessage, err)
			}
			if out != "" {
				t.Errorf("expected nothing on stdout, got %q", out)
			}
		})
	}
}

func TestWorkflowsReadCommands_FailOnMissingEnvelopeField(t *testing.T) {
	tests := []struct {
		name        string
		args        []string
		wantContext string
		wantField   string
	}{
		{"triggers list", []string{"workflows", "triggers", "list"}, "failed to list workflow triggers", `"triggers"`},
		{"get", []string{"workflows", "get", "x"}, "failed to get workflow", `"workflow"`},
		{"nodes get", []string{"workflows", "nodes", "get", "x", "y"}, "failed to get workflow node", `"node"`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server, _ := newWorkflowTestServer(t, http.StatusOK, `{"ok":true}`)

			out, err := runAPICommand(t, server, tt.args...)
			if err == nil {
				t.Fatal("expected an error")
			}
			if !strings.Contains(err.Error(), tt.wantContext) {
				t.Errorf("expected error to contain %q, got %v", tt.wantContext, err)
			}
			if !strings.Contains(err.Error(), tt.wantField) {
				t.Errorf("expected error to name the field %s, got %v", tt.wantField, err)
			}
			if out != "" {
				t.Errorf("expected nothing on stdout, got %q", out)
			}
		})
	}
}

func TestWorkflowsGet_YAMLFormat(t *testing.T) {
	server, _ := newWorkflowTestServer(t, http.StatusOK, workflowBody)

	out, err := runAPICommand(t, server, "workflows", "get", "my_workflow", "--format", "yaml")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var got map[string]any
	if err := yaml.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("stdout is not YAML: %v\n%s", err, out)
	}
	if got["identifier"] != "my_workflow" || got["title"] != "My workflow" {
		t.Errorf("expected the unwrapped workflow as YAML, got %v", got)
	}
	if _, wrapped := got["workflow"]; wrapped {
		t.Errorf("expected the envelope to be unwrapped, got %v", got)
	}
}

func TestWorkflowsCommands_EscapeIdentifiersInPath(t *testing.T) {
	server, requests := newWorkflowTestServer(t, http.StatusOK, workflowBody)

	if _, err := runAPICommand(t, server, "workflows", "get", "a b/c"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(*requests) != 1 {
		t.Fatalf("expected 1 API request, got %d", len(*requests))
	}
	if got := (*requests)[0].escapedPath; got != "/workflows/a%20b%2Fc" {
		t.Errorf("expected escaped path %q, got %q", "/workflows/a%20b%2Fc", got)
	}
}

func TestWorkflowsCommands_RejectWrongArgumentCount(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{"get without id", []string{"workflows", "get"}},
		{"get with two ids", []string{"workflows", "get", "a", "b"}},
		{"nodes get with one id", []string{"workflows", "nodes", "get", "a"}},
		{"nodes get without ids", []string{"workflows", "nodes", "get"}},
		{"triggers list with an argument", []string{"workflows", "triggers", "list", "a"}},
		{"triggers list blueprint without entity", []string{"workflows", "triggers", "list", "--blueprint", "svc"}},
		{"triggers list entity without blueprint", []string{"workflows", "triggers", "list", "--entity", "api"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server, requests := newWorkflowTestServer(t, http.StatusOK, workflowBody)

			if _, err := runAPICommand(t, server, tt.args...); err == nil {
				t.Fatal("expected an argument error")
			}
			if len(*requests) != 0 {
				t.Errorf("expected no API request, got %d", len(*requests))
			}
		})
	}
}
