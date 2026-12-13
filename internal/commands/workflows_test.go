package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
)

type recordedRequest struct {
	method      string
	path        string
	escapedPath string
	query       url.Values
	contentType string
	body        []byte
}

// newWorkflowTestServer answers /auth/access_token and replies to every other request with status and body,
// recording those requests. Like the workflow-service, it rejects a POST, PUT, PATCH or DELETE whose body is
// empty but whose content type is JSON.
func newWorkflowTestServer(t *testing.T, status int, body string) (*httptest.Server, *[]recordedRequest) {
	t.Helper()
	var requests []recordedRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/auth/access_token" {
			json.NewEncoder(w).Encode(map[string]any{"ok": true, "accessToken": "tok", "expiresIn": 3600})
			return
		}
		reqBody, err := io.ReadAll(r.Body)
		if err != nil {
			t.Errorf("read request body: %v", err)
		}
		contentType := r.Header.Get("Content-Type")
		requests = append(requests, recordedRequest{method: r.Method, path: r.URL.Path, escapedPath: r.URL.EscapedPath(), query: r.URL.Query(), contentType: contentType, body: reqBody})
		if r.Method != http.MethodGet && len(reqBody) == 0 && strings.HasPrefix(contentType, "application/json") {
			w.WriteHeader(http.StatusBadRequest)
			io.WriteString(w, `{"statusCode":400,"code":"FST_ERR_CTP_EMPTY_JSON_BODY","error":"Bad Request","message":"Body cannot be empty when content-type is set to 'application/json'"}`)
			return
		}
		w.WriteHeader(status)
		io.WriteString(w, body)
	}))
	t.Cleanup(server.Close)
	return server, &requests
}

// newPagedWorkflowRunsTestServer answers /auth/access_token and replies to every other request with the body
// pages holds for the request's "next" query value ("" for the first page), recording those requests.
func newPagedWorkflowRunsTestServer(t *testing.T, pages map[string]string) (*httptest.Server, *[]recordedRequest) {
	t.Helper()
	var requests []recordedRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/auth/access_token" {
			json.NewEncoder(w).Encode(map[string]any{"ok": true, "accessToken": "tok", "expiresIn": 3600})
			return
		}
		requests = append(requests, recordedRequest{method: r.Method, path: r.URL.Path, escapedPath: r.URL.EscapedPath(), query: r.URL.Query()})
		body, ok := pages[r.URL.Query().Get("next")]
		if !ok {
			w.WriteHeader(http.StatusUnprocessableEntity)
			io.WriteString(w, `{"ok":false,"error":"invalid_request","message":"unknown next token"}`)
			return
		}
		io.WriteString(w, body)
	}))
	t.Cleanup(server.Close)
	return server, &requests
}

// runAPICommand executes "port api <args>" against server and returns what the command printed to stdout.
func runAPICommand(t *testing.T, server *httptest.Server, args ...string) (string, error) {
	t.Helper()
	out, _, err := runAPICommandWithIO(t, server, strings.NewReader(""), args...)
	return out, err
}

// runAPICommandWithIO executes "port api <args>" against server with stdin and returns what the command
// printed to stdout and to stderr.
func runAPICommandWithIO(t *testing.T, server *httptest.Server, stdin io.Reader, args ...string) (string, string, error) {
	t.Helper()
	return runAPICommandWithContext(t, context.Background(), server, stdin, args...)
}

// runAPICommandWithContext is runAPICommandWithIO run with a base context, such as one carrying a fake watch
// clock or one the test cancels.
func runAPICommandWithContext(t *testing.T, baseCtx context.Context, server *httptest.Server, stdin io.Reader, args ...string) (string, string, error) {
	t.Helper()

	var stderr bytes.Buffer
	rootCmd := &cobra.Command{Use: "port", SilenceUsage: true, SilenceErrors: true}
	// main.go registers the global --yes on the root, not RegisterAPI.
	var yes bool
	rootCmd.PersistentFlags().BoolVarP(&yes, "yes", "y", false, "Skip confirmation prompts")
	RegisterAPI(rootCmd)
	rootCmd.SetIn(stdin)
	rootCmd.SetOut(io.Discard)
	rootCmd.SetErr(&stderr)
	rootCmd.SetArgs(append([]string{"api"}, args...))

	ctx := WithGlobalFlags(baseCtx, GlobalFlags{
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
	return string(out), stderr.String(), runErr
}

const (
	workflowListBody = `{"ok":true,"workflows":[{"identifier":"wf_one","title":"One"},{"identifier":"wf_two","title":"Two"}]}`
	workflowBody     = `{"ok":true,"workflow":{"identifier":"my_workflow","title":"My workflow","nodes":[{"identifier":"my_node"}]}}`
	workflowNodeBody = `{"ok":true,"node":{"identifier":"my_node","title":"My node","config":{"type":"SELF_SERVE_TRIGGER"}}}`
	triggerListBody  = `{"ok":true,"triggers":[{"identifier":"trigger","config":{"type":"SELF_SERVE_TRIGGER"},"workflowIdentifier":"wf_one","workflowTitle":"One","workflowIcon":"Rocket","workflowDescription":"Deploys","workflowCategory":"Ops"}]}`
	triggerListJSON  = `[{"identifier":"trigger","config":{"type":"SELF_SERVE_TRIGGER"},"workflowIdentifier":"wf_one","workflowTitle":"One","workflowIcon":"Rocket","workflowDescription":"Deploys","workflowCategory":"Ops"}]`
	runListBody      = `{"ok":true,"workflowRuns":[{"identifier":"wfr_two","status":"COMPLETED","result":"FAILED"},{"identifier":"wfr_one","status":"IN_PROGRESS"}]}`
	runListJSON      = `[{"identifier":"wfr_two","status":"COMPLETED","result":"FAILED"},{"identifier":"wfr_one","status":"IN_PROGRESS"}]`
	runBody          = `{"ok":true,"workflowRun":{"identifier":"wfr_x","status":"COMPLETED","result":"SUCCESS","nodeRuns":[{"identifier":"wfnr_a"}]}}`
	runLogsBody      = `{"logs":[{"nodeRunIdentifier":"wfnr_a","logs":[{"level":"INFO","message":"started","createdAt":"2026-12-01T00:00:00.123Z","updatedAt":"2026-12-01T00:00:00.123Z"}]}]}`
	runLogsJSON      = `[{"nodeRunIdentifier":"wfnr_a","logs":[{"level":"INFO","message":"started","createdAt":"2026-12-01T00:00:00.123Z","updatedAt":"2026-12-01T00:00:00.123Z"}]}]`
	nodeRunLogsBody  = `{"logs":[{"level":"INFO","message":"started","createdAt":"2026-12-01T00:00:00.123Z","updatedAt":"2026-12-01T00:00:00.123Z"},{"level":"ERROR","message":"failed","createdAt":"2026-12-01T00:00:01Z","updatedAt":"2026-12-01T00:00:01Z"}]}`
	nodeRunLogsJSON  = `[{"level":"INFO","message":"started","createdAt":"2026-12-01T00:00:00.123Z","updatedAt":"2026-12-01T00:00:00.123Z"},{"level":"ERROR","message":"failed","createdAt":"2026-12-01T00:00:01Z","updatedAt":"2026-12-01T00:00:01Z"}]`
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
			name:      "runs list",
			args:      []string{"workflows", "runs", "list"},
			response:  runListBody,
			wantPath:  "/workflows/runs",
			wantQuery: url.Values{"limit": {"50"}},
			wantJSON:  runListJSON,
		},
		{
			name:      "runs list empty",
			args:      []string{"workflows", "runs", "list"},
			response:  `{"ok":true,"workflowRuns":[]}`,
			wantPath:  "/workflows/runs",
			wantQuery: url.Values{"limit": {"50"}},
			wantJSON:  `[]`,
		},
		{
			name:      "runs get",
			args:      []string{"workflows", "runs", "get", "wfr_x"},
			response:  runBody,
			wantPath:  "/workflows/runs/wfr_x",
			wantQuery: url.Values{},
			wantJSON:  `{"identifier":"wfr_x","status":"COMPLETED","result":"SUCCESS","nodeRuns":[{"identifier":"wfnr_a"}]}`,
		},
		{
			name:      "runs logs",
			args:      []string{"workflows", "runs", "logs", "wfr_x"},
			response:  runLogsBody,
			wantPath:  "/workflows/runs/wfr_x/logs",
			wantQuery: url.Values{},
			wantJSON:  runLogsJSON,
		},
		{
			name:      "runs logs empty",
			args:      []string{"workflows", "runs", "logs", "wfr_x"},
			response:  `{"logs":[]}`,
			wantPath:  "/workflows/runs/wfr_x/logs",
			wantQuery: url.Values{},
			wantJSON:  `[]`,
		},
		{
			name:      "runs nodes logs",
			args:      []string{"workflows", "runs", "nodes", "logs", "wfnr_a"},
			response:  nodeRunLogsBody,
			wantPath:  "/workflows/nodes/runs/wfnr_a/logs",
			wantQuery: url.Values{},
			wantJSON:  nodeRunLogsJSON,
		},
		{
			name:      "runs nodes logs empty",
			args:      []string{"workflows", "runs", "nodes", "logs", "wfnr_a"},
			response:  `{"logs":[]}`,
			wantPath:  "/workflows/nodes/runs/wfnr_a/logs",
			wantQuery: url.Values{},
			wantJSON:  `[]`,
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

const triggeredRunBody = `{"ok":true,"workflowRun":{"identifier":"wfr_new","status":"IN_PROGRESS","nodeRuns":[]}}`

// writeInputsFile writes content to a file in a temporary directory and returns its path.
func writeInputsFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "inputs.json")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write inputs file: %v", err)
	}
	return path
}

func TestWorkflowRunsTriggerAndCancel_SendRequest(t *testing.T) {
	inputsFile := writeInputsFile(t, `{"env":"prod","n":2}`)

	tests := []struct {
		name       string
		args       []string
		stdin      string
		response   string
		wantPath   string
		wantQuery  url.Values
		wantBody   string
		wantJSON   string
		wantStderr string
	}{
		{
			name:      "trigger with inputs from a file",
			args:      []string{"workflows", "runs", "trigger", "wf_a", "--inputs", inputsFile},
			response:  triggeredRunBody,
			wantPath:  "/workflows/wf_a/runs",
			wantQuery: url.Values{},
			wantBody:  `{"inputs":{"env":"prod","n":2}}`,
			wantJSON:  `{"identifier":"wfr_new","status":"IN_PROGRESS","nodeRuns":[]}`,
		},
		{
			name:      "trigger from a trigger node",
			args:      []string{"workflows", "runs", "trigger", "wf_a", "--trigger-node", "t1"},
			response:  triggeredRunBody,
			wantPath:  "/workflows/wf_a/runs",
			wantQuery: url.Values{"trigger_node": {"t1"}},
			wantBody:  `{"inputs":{}}`,
			wantJSON:  `{"identifier":"wfr_new","status":"IN_PROGRESS","nodeRuns":[]}`,
		},
		{
			name:      "trigger without inputs sends empty inputs",
			args:      []string{"workflows", "runs", "trigger", "wf_a"},
			response:  triggeredRunBody,
			wantPath:  "/workflows/wf_a/runs",
			wantQuery: url.Values{},
			wantBody:  `{"inputs":{}}`,
			wantJSON:  `{"identifier":"wfr_new","status":"IN_PROGRESS","nodeRuns":[]}`,
		},
		{
			name:      "trigger with inputs from stdin",
			args:      []string{"workflows", "runs", "trigger", "wf_a", "--inputs", "-"},
			stdin:     `{"from":"stdin"}`,
			response:  triggeredRunBody,
			wantPath:  "/workflows/wf_a/runs",
			wantQuery: url.Values{},
			wantBody:  `{"inputs":{"from":"stdin"}}`,
			wantJSON:  `{"identifier":"wfr_new","status":"IN_PROGRESS","nodeRuns":[]}`,
		},
		{
			name:       "cancel",
			args:       []string{"workflows", "runs", "cancel", "wfr_x"},
			response:   `{"ok":true}`,
			wantPath:   "/workflows/runs/wfr_x/cancel",
			wantQuery:  url.Values{},
			wantStderr: "wfr_x",
		},
		{
			name:       "cancel with force",
			args:       []string{"workflows", "runs", "cancel", "wfr_x", "--force"},
			response:   `{"ok":true}`,
			wantPath:   "/workflows/runs/wfr_x/cancel",
			wantQuery:  url.Values{"force": {"true"}},
			wantStderr: "wfr_x",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server, requests := newWorkflowTestServer(t, http.StatusCreated, tt.response)

			out, stderr, err := runAPICommandWithIO(t, server, strings.NewReader(tt.stdin), tt.args...)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if len(*requests) != 1 {
				t.Fatalf("expected 1 API request, got %d", len(*requests))
			}
			got := (*requests)[0]
			if got.method != http.MethodPost {
				t.Errorf("expected POST, got %q", got.method)
			}
			if got.path != tt.wantPath {
				t.Errorf("expected path %q, got %q", tt.wantPath, got.path)
			}
			if !reflect.DeepEqual(got.query, tt.wantQuery) {
				t.Errorf("expected query %v, got %v", tt.wantQuery, got.query)
			}
			if tt.wantBody == "" {
				if len(got.body) != 0 {
					t.Errorf("expected no request body, got %s", got.body)
				}
				if got.contentType != "" {
					t.Errorf("expected no Content-Type without a body, got %q", got.contentType)
				}
			} else {
				assertJSONEqual(t, "request body", string(got.body), tt.wantBody)
			}
			if tt.wantJSON == "" {
				if out != "" {
					t.Errorf("expected nothing on stdout, got %q", out)
				}
			} else {
				assertJSONEqual(t, "stdout", out, tt.wantJSON)
			}
			if !strings.Contains(stderr, tt.wantStderr) {
				t.Errorf("expected stderr to contain %q, got %q", tt.wantStderr, stderr)
			}
		})
	}
}

const (
	respondersBody = `{"ok":true,"evaluatedResponders":{"users":["jane@example.com"],"roles":["Admin"],"teams":[{"identifier":"platform","title":"Platform"}]}}`
	respondersJSON = `{"users":["jane@example.com"],"roles":["Admin"],"teams":[{"identifier":"platform","title":"Platform"}]}`
)

func TestWorkflowRunNodesResponders_SendRequestAndPrintUnwrappedResponders(t *testing.T) {
	server, requests := newWorkflowTestServer(t, http.StatusOK, respondersBody)

	out, err := runAPICommand(t, server, "workflows", "runs", "nodes", "responders", "wfnr_a")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(*requests) != 1 {
		t.Fatalf("expected 1 API request, got %d", len(*requests))
	}
	if got := (*requests)[0]; got.method != http.MethodGet || got.path != "/workflows/nodes/runs/wfnr_a/responders" {
		t.Errorf("expected GET /workflows/nodes/runs/wfnr_a/responders, got %s %s", got.method, got.path)
	}
	assertJSONEqual(t, "stdout", out, respondersJSON)
}

func TestWorkflowRunNodesRespond_SendsTheAnswer(t *testing.T) {
	inputsFile := writeInputsFile(t, `{"reason":"ok"}`)

	tests := []struct {
		name     string
		args     []string
		stdin    string
		wantBody string
	}{
		{"with inputs from a file", []string{"--button", "approve", "--inputs", inputsFile}, "", `{"buttonIdentifier":"approve","inputs":{"reason":"ok"}}`},
		{"without inputs sends empty inputs", []string{"--button", "approve"}, "", `{"buttonIdentifier":"approve","inputs":{}}`},
		{"with inputs from stdin", []string{"--button", "reject", "--inputs", "-"}, `{"from":"stdin"}`, `{"buttonIdentifier":"reject","inputs":{"from":"stdin"}}`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server, requests := newWorkflowTestServer(t, http.StatusOK, `{"ok":true}`)

			args := append([]string{"workflows", "runs", "nodes", "respond", "wfnr_a"}, tt.args...)
			out, stderr, err := runAPICommandWithIO(t, server, strings.NewReader(tt.stdin), args...)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if len(*requests) != 1 {
				t.Fatalf("expected 1 API request, got %d", len(*requests))
			}
			got := (*requests)[0]
			if got.method != http.MethodPost || got.path != "/workflows/nodes/runs/wfnr_a/responses" {
				t.Errorf("expected POST /workflows/nodes/runs/wfnr_a/responses, got %s %s", got.method, got.path)
			}
			assertJSONEqual(t, "request body", string(got.body), tt.wantBody)
			if out != "" {
				t.Errorf("expected nothing on stdout, got %q", out)
			}
			assertLineCount(t, stderr, 1, "wfnr_a", tt.args[1])
		})
	}
}

const (
	workflowDefinition = `{"identifier":"my_wf","title":"My workflow","allowAnyoneToViewRuns":true,"nodes":[{"identifier":"trigger","config":{"type":"SELF_SERVE_TRIGGER"},"variables":{},"verbose":false}],"connections":[],"catalogEntity":{"team":["platform"],"properties":{"tier":"gold"}}}`
	savedWorkflowJSON  = `{"identifier":"my_wf","title":"My workflow","uid":"wf_uid","workflowVersionIdentifier":"wfv_2","nodes":[]}`
	savedWorkflowBody  = `{"ok":true,"workflow":` + savedWorkflowJSON + `}`
)

func TestWorkflowsCreate_SendsTheFileObjectUnchangedAndPrintsTheWorkflow(t *testing.T) {
	definitionFile := writeInputsFile(t, workflowDefinition)

	tests := []struct {
		name  string
		args  []string
		stdin string
	}{
		{"from a file", []string{"--data", definitionFile}, ""},
		{"from stdin", []string{"--data", "-"}, workflowDefinition},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server, requests := newWorkflowTestServer(t, http.StatusCreated, savedWorkflowBody)

			args := append([]string{"workflows", "create"}, tt.args...)
			out, stderr, err := runAPICommandWithIO(t, server, strings.NewReader(tt.stdin), args...)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if len(*requests) != 1 {
				t.Fatalf("expected 1 API request, got %d", len(*requests))
			}
			got := (*requests)[0]
			if got.method != http.MethodPost || got.path != "/workflows" {
				t.Errorf("expected POST /workflows, got %s %s", got.method, got.path)
			}
			assertJSONEqual(t, "request body", string(got.body), workflowDefinition)
			assertJSONEqual(t, "stdout", out, savedWorkflowJSON)
			assertLineCount(t, stderr, 1, "Created", "my_wf")
		})
	}
}

func TestWorkflowsCreate_YAMLFormat(t *testing.T) {
	server, _ := newWorkflowTestServer(t, http.StatusCreated, savedWorkflowBody)

	out, err := runAPICommand(t, server, "workflows", "create", "--data", writeInputsFile(t, workflowDefinition), "--format", "yaml")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var got any
	if err := yaml.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("stdout is not YAML: %v\n%s", err, out)
	}
	var want any
	if err := json.Unmarshal([]byte(savedWorkflowJSON), &want); err != nil {
		t.Fatalf("bad expected JSON in test: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("expected the created workflow as YAML, got:\n%s", out)
	}
}

func TestWorkflowsUpdate_SendsTheFileObjectAndPrintsTheWorkflow(t *testing.T) {
	withoutIdentifier := `{"title":"My workflow","nodes":[],"connections":[]}`
	withIdentifier := `{"identifier":"my_wf","title":"My workflow","nodes":[],"connections":[]}`
	// What "workflows get" prints, read-only fields included.
	getAnswer := `{"identifier":"my_wf","title":"My workflow","nodes":[],"connections":[],"uid":"wf_uid","orgId":"org_1","workflowVersionIdentifier":"wfv_1","createdAt":"2026-12-01T00:00:00.000Z","createdBy":"u@x.io","updatedAt":"2026-12-02T00:00:00.000Z","updatedBy":"u@x.io"}`

	tests := []struct {
		name     string
		args     []string
		stdin    string
		wantBody string
	}{
		{"with the identifier", []string{"--data", writeInputsFile(t, withIdentifier)}, "", withIdentifier},
		{"without an identifier", []string{"--data", writeInputsFile(t, withoutIdentifier)}, "", withIdentifier},
		{"a workflows get answer", []string{"--data", writeInputsFile(t, getAnswer)}, "", getAnswer},
		{"from stdin", []string{"--data", "-"}, withIdentifier, withIdentifier},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server, requests := newWorkflowTestServer(t, http.StatusOK, savedWorkflowBody)

			args := append([]string{"workflows", "update", "my_wf"}, tt.args...)
			out, stderr, err := runAPICommandWithIO(t, server, strings.NewReader(tt.stdin), args...)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if len(*requests) != 1 {
				t.Fatalf("expected 1 API request, got %d", len(*requests))
			}
			got := (*requests)[0]
			if got.method != http.MethodPut || got.path != "/workflows/my_wf" {
				t.Errorf("expected PUT /workflows/my_wf, got %s %s", got.method, got.path)
			}
			assertJSONEqual(t, "request body", string(got.body), tt.wantBody)
			assertJSONEqual(t, "stdout", out, savedWorkflowJSON)
			assertLineCount(t, stderr, 1, "Updated", "my_wf")
		})
	}
}

func TestWorkflowsDelete_DeletesWithoutConfirmationWhenForcedOrYes(t *testing.T) {
	for _, flag := range []string{"--force", "-f", "--yes"} {
		t.Run(flag, func(t *testing.T) {
			server, requests := newWorkflowTestServer(t, http.StatusOK, savedWorkflowBody)

			out, stderr, err := runAPICommandWithIO(t, server, strings.NewReader(""), "workflows", "delete", "my_wf", flag)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if len(*requests) != 1 {
				t.Fatalf("expected 1 API request, got %d", len(*requests))
			}
			got := (*requests)[0]
			if got.method != http.MethodDelete || got.path != "/workflows/my_wf" {
				t.Errorf("expected DELETE /workflows/my_wf, got %s %s", got.method, got.path)
			}
			if len(got.body) != 0 || got.contentType != "" {
				t.Errorf("expected no body and no Content-Type, got body %q with Content-Type %q", got.body, got.contentType)
			}
			if out != "" {
				t.Errorf("expected nothing on stdout, got %q", out)
			}
			assertLineCount(t, stderr, 1, "Deleted", "my_wf")
		})
	}
}

func TestWorkflowsDelete_FailsWithoutConfirmationWhenStdinIsNotATerminal(t *testing.T) {
	server, requests := newWorkflowTestServer(t, http.StatusOK, savedWorkflowBody)

	out, err := runAPICommand(t, server, "workflows", "delete", "my_wf")
	if !errors.Is(err, ErrNonInteractiveRequired) {
		t.Fatalf("expected ErrNonInteractiveRequired, got %v", err)
	}
	if len(*requests) != 0 {
		t.Errorf("expected no API request, got %d", len(*requests))
	}
	if out != "" {
		t.Errorf("expected nothing on stdout, got %q", out)
	}
}

func TestWorkflowRunsUpdate_SendsTheSummary(t *testing.T) {
	summaryFile := writeInputsFile(t, "## Report\n\nAll good")

	tests := []struct {
		name       string
		args       []string
		stdin      string
		wantBody   string
		wantStderr string
	}{
		{"with a summary", []string{"--summary", "## Done"}, "", `{"summary":"## Done"}`, "Updated"},
		{"with a summary file", []string{"--summary-file", summaryFile}, "", `{"summary":"## Report\n\nAll good"}`, "Updated"},
		{"with a summary from stdin", []string{"--summary-file", "-"}, "# From stdin", `{"summary":"# From stdin"}`, "Updated"},
		{"clear", []string{"--clear"}, "", `{"summary":null}`, "Cleared"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server, requests := newWorkflowTestServer(t, http.StatusOK, `{"ok":true}`)

			args := append([]string{"workflows", "runs", "update", "wfr_a"}, tt.args...)
			out, stderr, err := runAPICommandWithIO(t, server, strings.NewReader(tt.stdin), args...)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if len(*requests) != 1 {
				t.Fatalf("expected 1 API request, got %d", len(*requests))
			}
			got := (*requests)[0]
			if got.method != http.MethodPatch || got.path != "/workflows/runs/wfr_a" {
				t.Errorf("expected PATCH /workflows/runs/wfr_a, got %s %s", got.method, got.path)
			}
			assertJSONEqual(t, "request body", string(got.body), tt.wantBody)
			if out != "" {
				t.Errorf("expected nothing on stdout, got %q", out)
			}
			assertLineCount(t, stderr, 1, tt.wantStderr, "wfr_a")
		})
	}
}

func TestWorkflowRunNodesUpdate_SendsTheFileObjectUnchanged(t *testing.T) {
	update := `{"status":"COMPLETED","result":"SUCCESS","output":{"url":"https://example.com","n":2},"links":["https://ci.example.com/1"],"statusLabel":"Deployed","customField":true}`
	updateFile := writeInputsFile(t, update)

	tests := []struct {
		name  string
		args  []string
		stdin string
	}{
		{"from a file", []string{"--data", updateFile}, ""},
		{"from stdin", []string{"--data", "-"}, update},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server, requests := newWorkflowTestServer(t, http.StatusOK, `{"ok":true}`)

			args := append([]string{"workflows", "runs", "nodes", "update", "wfnr_a"}, tt.args...)
			out, stderr, err := runAPICommandWithIO(t, server, strings.NewReader(tt.stdin), args...)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if len(*requests) != 1 {
				t.Fatalf("expected 1 API request, got %d", len(*requests))
			}
			got := (*requests)[0]
			if got.method != http.MethodPatch || got.path != "/workflows/nodes/runs/wfnr_a" {
				t.Errorf("expected PATCH /workflows/nodes/runs/wfnr_a, got %s %s", got.method, got.path)
			}
			assertJSONEqual(t, "request body", string(got.body), update)
			if out != "" {
				t.Errorf("expected nothing on stdout, got %q", out)
			}
			assertLineCount(t, stderr, 1, "Updated", "wfnr_a")
		})
	}
}

func TestWorkflowRunNodesWriteLogs_SendsTheLogEntries(t *testing.T) {
	entries := `[{"level":"INFO","message":"Deploying"},{"level":"WARN","message":"Slow rollout"}]`
	entriesFile := writeInputsFile(t, entries)

	tests := []struct {
		name       string
		args       []string
		stdin      string
		wantBody   string
		wantStderr string
	}{
		{"one message at INFO by default", []string{"--message", "hi"}, "", `{"logs":[{"level":"INFO","message":"hi"}]}`, "1 log entry"},
		{"one message at a level", []string{"--message", "boom", "--level", "ERROR"}, "", `{"logs":[{"level":"ERROR","message":"boom"}]}`, "1 log entry"},
		{"entries from a file", []string{"--data", entriesFile}, "", `{"logs":` + entries + `}`, "2 log entries"},
		{"entries from stdin", []string{"--data", "-"}, entries, `{"logs":` + entries + `}`, "2 log entries"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server, requests := newWorkflowTestServer(t, http.StatusOK, `{"ok":true}`)

			args := append([]string{"workflows", "runs", "nodes", "write-logs", "wfnr_a"}, tt.args...)
			out, stderr, err := runAPICommandWithIO(t, server, strings.NewReader(tt.stdin), args...)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if len(*requests) != 1 {
				t.Fatalf("expected 1 API request, got %d", len(*requests))
			}
			got := (*requests)[0]
			if got.method != http.MethodPost || got.path != "/workflows/nodes/runs/wfnr_a/logs" {
				t.Errorf("expected POST /workflows/nodes/runs/wfnr_a/logs, got %s %s", got.method, got.path)
			}
			assertJSONEqual(t, "request body", string(got.body), tt.wantBody)
			if out != "" {
				t.Errorf("expected nothing on stdout, got %q", out)
			}
			assertLineCount(t, stderr, 1, tt.wantStderr, "wfnr_a")
		})
	}
}

func TestWorkflowRunsUpdate_RetriesARetryableStatus(t *testing.T) {
	var patches atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/auth/access_token" {
			json.NewEncoder(w).Encode(map[string]any{"ok": true, "accessToken": "tok", "expiresIn": 3600})
			return
		}
		if r.Method != http.MethodPatch {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
			return
		}
		if patches.Add(1) == 1 {
			w.WriteHeader(http.StatusServiceUnavailable)
			io.WriteString(w, `{"ok":false,"error":"unavailable","message":"Service unavailable"}`)
			return
		}
		io.WriteString(w, `{"ok":true}`)
	}))
	t.Cleanup(server.Close)

	out, stderr, err := runAPICommandWithIO(t, server, strings.NewReader(""), "workflows", "runs", "update", "wfr_a", "--summary", "Done")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := patches.Load(); got != 2 {
		t.Errorf("expected 2 PATCH requests, got %d", got)
	}
	if out != "" {
		t.Errorf("expected nothing on stdout, got %q", out)
	}
	assertLineCount(t, stderr, 1, "Updated", "wfr_a")
}

func TestWorkflowsAuthoringCommands_RetryARetryableStatus(t *testing.T) {
	tests := []struct {
		name       string
		args       []string
		wantMethod string
		wantStderr string
	}{
		{"create", []string{"workflows", "create", "--data", writeInputsFile(t, workflowDefinition)}, http.MethodPost, "Created"},
		{"update", []string{"workflows", "update", "my_wf", "--data", writeInputsFile(t, workflowDefinition)}, http.MethodPut, "Updated"},
		{"delete", []string{"workflows", "delete", "my_wf", "--force"}, http.MethodDelete, "Deleted"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/auth/access_token" {
					json.NewEncoder(w).Encode(map[string]any{"ok": true, "accessToken": "tok", "expiresIn": 3600})
					return
				}
				if r.Method != tt.wantMethod {
					t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
					return
				}
				if calls.Add(1) == 1 {
					w.WriteHeader(http.StatusServiceUnavailable)
					io.WriteString(w, `{"ok":false,"error":"unavailable","message":"Service unavailable"}`)
					return
				}
				io.WriteString(w, savedWorkflowBody)
			}))
			t.Cleanup(server.Close)

			_, stderr, err := runAPICommandWithIO(t, server, strings.NewReader(""), tt.args...)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got := calls.Load(); got != 2 {
				t.Errorf("expected 2 %s requests, got %d", tt.wantMethod, got)
			}
			assertLineCount(t, stderr, 1, tt.wantStderr, "my_wf")
		})
	}
}

func TestWorkflowsWriteCommands_SendOnce(t *testing.T) {
	commands := []struct {
		name        string
		args        []string
		wantContext string
	}{
		{"runs trigger", []string{"workflows", "runs", "trigger", "wf_a"}, "failed to trigger workflow run"},
		{"runs nodes respond", []string{"workflows", "runs", "nodes", "respond", "wfnr_a", "--button", "approve"}, "failed to respond to input node run"},
		{"runs nodes write-logs", []string{"workflows", "runs", "nodes", "write-logs", "wfnr_a", "--message", "hi"}, "failed to write workflow node run logs"},
	}
	answers := []struct {
		name    string
		answer  func(w http.ResponseWriter)
		wantErr string
	}{
		{
			name: "retryable status",
			answer: func(w http.ResponseWriter) {
				w.WriteHeader(http.StatusServiceUnavailable)
				io.WriteString(w, `{"ok":false,"error":"unavailable","message":"Service unavailable"}`)
			},
			wantErr: "Service unavailable",
		},
		{
			name: "network error",
			answer: func(w http.ResponseWriter) {
				conn, _, err := http.NewResponseController(w).Hijack()
				if err != nil {
					t.Errorf("hijack connection: %v", err)
					return
				}
				conn.Close()
			},
			wantErr: "failed to execute request",
		},
	}

	for _, command := range commands {
		for _, tt := range answers {
			t.Run(command.name+" "+tt.name, func(t *testing.T) {
				var posts atomic.Int32
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.URL.Path == "/auth/access_token" {
						json.NewEncoder(w).Encode(map[string]any{"ok": true, "accessToken": "tok", "expiresIn": 3600})
						return
					}
					if r.Method == http.MethodPost {
						posts.Add(1)
					}
					tt.answer(w)
				}))
				t.Cleanup(server.Close)

				out, err := runAPICommand(t, server, command.args...)
				if err == nil {
					t.Fatal("expected an error")
				}
				if !strings.Contains(err.Error(), command.wantContext) || !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("expected error to contain %q and %q, got %v", command.wantContext, tt.wantErr, err)
				}
				// The request is sent once, so the message mustn't suggest it was retried.
				if strings.Contains(err.Error(), "attempts") {
					t.Errorf("expected the error not to count attempts, got %v", err)
				}
				if got := posts.Load(); got != 1 {
					t.Errorf("expected exactly 1 POST, got %d", got)
				}
				if out != "" {
					t.Errorf("expected nothing on stdout, got %q", out)
				}
			})
		}
	}
}

// assertJSONEqual fails the test when got and want don't hold the same JSON value.
func assertJSONEqual(t *testing.T, what, got, want string) {
	t.Helper()
	var gotJSON, wantJSON any
	if err := json.Unmarshal([]byte(got), &gotJSON); err != nil {
		t.Fatalf("%s is not JSON: %v\n%s", what, err, got)
	}
	if err := json.Unmarshal([]byte(want), &wantJSON); err != nil {
		t.Fatalf("bad expected JSON in test: %v", err)
	}
	if !reflect.DeepEqual(gotJSON, wantJSON) {
		t.Errorf("expected %s %s, got %s", what, want, got)
	}
}

func TestWorkflowsCommands_SurfaceAPIErrors(t *testing.T) {
	notFound := `{"ok":false,"error":"not_found","message":"Workflow with identifier \"x\" was not found"}`
	forbidden := `{"ok":false,"error":"forbidden","message":"You do not have permission to read workflows"}`
	runNotFound := `{"ok":false,"error":"not_found","message":"Workflow run with identifier \"x\" was not found"}`
	ambiguousTrigger := `{"ok":false,"error":"ambiguous_trigger_node","message":"This workflow has multiple trigger nodes. Specify the trigger node to execute using the \"trigger_node\" query parameter."}`
	alreadyCompleted := `{"ok":false,"error":"workflow_run_already_completed","message":"Workflow run wfr_x is already completed"}`
	nodeRunNotFound := `{"ok":false,"error":"not_found","message":"Workflow node run with identifier \"wfnr_x\" was not found"}`
	unknownButton := `{"ok":false,"error":"invalid_request","message":"Button \"approve\" is not one of the input node's outlets"}`
	notResponder := `{"ok":false,"error":"forbidden","message":"You are not a responder of this input node run"}`
	notWaiting := `{"ok":false,"error":"conflict","message":"Workflow node run wfnr_x is not waiting for input"}`
	respond := []string{"workflows", "runs", "nodes", "respond", "wfnr_x", "--button", "approve"}
	nodeRunCompleted := `{"ok":false,"error":"conflict","message":"Workflow node run wfnr_x is already completed"}`
	invalidNodeRunUpdate := `{"ok":false,"error":"invalid_request","message":"result is required when status is COMPLETED"}`
	invalidLogLevel := `{"ok":false,"error":"invalid_request","message":"logs[0].level must be one of DEBUG, INFO, WARN, ERROR"}`
	nodeUpdate := []string{"workflows", "runs", "nodes", "update", "wfnr_x", "--data", writeInputsFile(t, `{"status":"COMPLETED"}`)}
	writeLogs := []string{"workflows", "runs", "nodes", "write-logs", "wfnr_x", "--data", writeInputsFile(t, `[{"level":"TRACE","message":"hi"}]`)}
	create := []string{"workflows", "create", "--data", writeInputsFile(t, workflowDefinition)}
	update := []string{"workflows", "update", "x", "--data", writeInputsFile(t, `{"title":"X"}`)}
	workflowExists := `{"ok":false,"error":"conflict","message":"A workflow with identifier \"my_wf\" already exists"}`
	invalidWorkflow := `{"ok":false,"error":"invalid_request","message":"connections[0].targetIdentifier must be a node of the workflow"}`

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
		{"runs list forbidden", []string{"workflows", "runs", "list"}, http.StatusForbidden, forbidden, "failed to list workflow runs", "You do not have permission to read workflows"},
		{"runs get not found", []string{"workflows", "runs", "get", "x"}, http.StatusNotFound, runNotFound, "failed to get workflow run", `Workflow run with identifier \"x\" was not found`},
		{"runs logs not found", []string{"workflows", "runs", "logs", "x"}, http.StatusNotFound, runNotFound, "failed to get workflow run logs", `Workflow run with identifier \"x\" was not found`},
		{"runs trigger several trigger nodes", []string{"workflows", "runs", "trigger", "x"}, http.StatusUnprocessableEntity, ambiguousTrigger, "failed to trigger workflow run", "This workflow has multiple trigger nodes"},
		{"runs cancel already completed", []string{"workflows", "runs", "cancel", "wfr_x"}, http.StatusConflict, alreadyCompleted, "failed to cancel workflow run", "Workflow run wfr_x is already completed"},
		{"runs nodes responders not found", []string{"workflows", "runs", "nodes", "responders", "wfnr_x"}, http.StatusNotFound, nodeRunNotFound, "failed to get input node run responders", `Workflow node run with identifier \"wfnr_x\" was not found`},
		{"runs nodes respond button not an outlet", respond, http.StatusBadRequest, unknownButton, "failed to respond to input node run", `Button \"approve\" is not one of the input node's outlets`},
		{"runs nodes respond not a responder", respond, http.StatusForbidden, notResponder, "failed to respond to input node run", "You are not a responder of this input node run"},
		{"runs nodes respond no longer waiting", respond, http.StatusConflict, notWaiting, "failed to respond to input node run", "Workflow node run wfnr_x is not waiting for input"},
		{"runs update not found", []string{"workflows", "runs", "update", "x", "--summary", "Done"}, http.StatusNotFound, runNotFound, "failed to update workflow run", `Workflow run with identifier \"x\" was not found`},
		{"runs nodes update already completed", nodeUpdate, http.StatusConflict, nodeRunCompleted, "failed to update workflow node run", "Workflow node run wfnr_x is already completed"},
		{"runs nodes update invalid", nodeUpdate, http.StatusUnprocessableEntity, invalidNodeRunUpdate, "failed to update workflow node run", "result is required when status is COMPLETED"},
		{"runs nodes logs not found", []string{"workflows", "runs", "nodes", "logs", "wfnr_x"}, http.StatusNotFound, nodeRunNotFound, "failed to get workflow node run logs", `Workflow node run with identifier \"wfnr_x\" was not found`},
		{"runs nodes write-logs already completed", writeLogs, http.StatusConflict, nodeRunCompleted, "failed to write workflow node run logs", "Workflow node run wfnr_x is already completed"},
		{"runs nodes write-logs invalid", writeLogs, http.StatusUnprocessableEntity, invalidLogLevel, "failed to write workflow node run logs", "logs[0].level must be one of DEBUG, INFO, WARN, ERROR"},
		{"create identifier taken", create, http.StatusConflict, workflowExists, "failed to create workflow", `A workflow with identifier \"my_wf\" already exists`},
		{"create invalid", create, http.StatusUnprocessableEntity, invalidWorkflow, "failed to create workflow", "connections[0].targetIdentifier must be a node of the workflow"},
		{"update not found", update, http.StatusNotFound, notFound, "failed to update workflow", `Workflow with identifier \"x\" was not found`},
		{"update invalid", update, http.StatusUnprocessableEntity, invalidWorkflow, "failed to update workflow", "connections[0].targetIdentifier must be a node of the workflow"},
		{"delete not found", []string{"workflows", "delete", "x", "--force"}, http.StatusNotFound, notFound, "failed to delete workflow", `Workflow with identifier \"x\" was not found`},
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

func TestWorkflowsCommands_FailOnMissingEnvelopeField(t *testing.T) {
	tests := []struct {
		name        string
		args        []string
		wantContext string
		wantField   string
	}{
		{"triggers list", []string{"workflows", "triggers", "list"}, "failed to list workflow triggers", `"triggers"`},
		{"get", []string{"workflows", "get", "x"}, "failed to get workflow", `"workflow"`},
		{"nodes get", []string{"workflows", "nodes", "get", "x", "y"}, "failed to get workflow node", `"node"`},
		{"runs list", []string{"workflows", "runs", "list"}, "failed to list workflow runs", `"workflowRuns"`},
		{"runs get", []string{"workflows", "runs", "get", "x"}, "failed to get workflow run", `"workflowRun"`},
		{"runs logs", []string{"workflows", "runs", "logs", "x"}, "failed to get workflow run logs", `"logs"`},
		{"runs trigger", []string{"workflows", "runs", "trigger", "x"}, "failed to trigger workflow run", `"workflowRun"`},
		{"runs nodes responders", []string{"workflows", "runs", "nodes", "responders", "x"}, "failed to get input node run responders", `"evaluatedResponders"`},
		{"runs nodes logs", []string{"workflows", "runs", "nodes", "logs", "x"}, "failed to get workflow node run logs", `"logs"`},
		{"create", []string{"workflows", "create", "--data", writeInputsFile(t, workflowDefinition)}, "failed to create workflow", `"workflow"`},
		{"update", []string{"workflows", "update", "x", "--data", writeInputsFile(t, `{"title":"X"}`)}, "failed to update workflow", `"workflow"`},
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

func TestWorkflowRunNodesResponders_YAMLFormat(t *testing.T) {
	server, _ := newWorkflowTestServer(t, http.StatusOK, respondersBody)

	out, err := runAPICommand(t, server, "workflows", "runs", "nodes", "responders", "wfnr_a", "--format", "yaml")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var got any
	if err := yaml.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("stdout is not YAML: %v\n%s", err, out)
	}
	var want any
	if err := json.Unmarshal([]byte(respondersJSON), &want); err != nil {
		t.Fatalf("bad expected JSON in test: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("expected the unwrapped responders as YAML, got:\n%s", out)
	}
}

func TestWorkflowRunNodesLogs_YAMLFormat(t *testing.T) {
	server, _ := newWorkflowTestServer(t, http.StatusOK, nodeRunLogsBody)

	out, err := runAPICommand(t, server, "workflows", "runs", "nodes", "logs", "wfnr_a", "--format", "yaml")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var got any
	if err := yaml.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("stdout is not YAML: %v\n%s", err, out)
	}
	var want any
	if err := json.Unmarshal([]byte(nodeRunLogsJSON), &want); err != nil {
		t.Fatalf("bad expected JSON in test: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("expected the logs array as YAML, got:\n%s", out)
	}
}

func TestWorkflowsCommands_EscapeIdentifiersInPath(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		response string
		wantPath string
	}{
		{"get", []string{"workflows", "get", "a b/c"}, workflowBody, "/workflows/a%20b%2Fc"},
		{"runs get", []string{"workflows", "runs", "get", "a b/c"}, runBody, "/workflows/runs/a%20b%2Fc"},
		{"runs watch", []string{"workflows", "runs", "watch", "a b/c"}, runBody, "/workflows/runs/a%20b%2Fc"},
		{"runs logs", []string{"workflows", "runs", "logs", "a b/c"}, runLogsBody, "/workflows/runs/a%20b%2Fc/logs"},
		{"runs trigger", []string{"workflows", "runs", "trigger", "a b/c"}, triggeredRunBody, "/workflows/a%20b%2Fc/runs"},
		{"runs cancel", []string{"workflows", "runs", "cancel", "a b/c"}, `{"ok":true}`, "/workflows/runs/a%20b%2Fc/cancel"},
		{"runs nodes responders", []string{"workflows", "runs", "nodes", "responders", "a b/c"}, respondersBody, "/workflows/nodes/runs/a%20b%2Fc/responders"},
		{"runs nodes respond", []string{"workflows", "runs", "nodes", "respond", "a b/c", "--button", "approve"}, `{"ok":true}`, "/workflows/nodes/runs/a%20b%2Fc/responses"},
		{"runs update", []string{"workflows", "runs", "update", "a b/c", "--clear"}, `{"ok":true}`, "/workflows/runs/a%20b%2Fc"},
		{"runs nodes update", []string{"workflows", "runs", "nodes", "update", "a b/c", "--data", writeInputsFile(t, `{"status":"IN_PROGRESS"}`)}, `{"ok":true}`, "/workflows/nodes/runs/a%20b%2Fc"},
		{"runs nodes logs", []string{"workflows", "runs", "nodes", "logs", "a b/c"}, nodeRunLogsBody, "/workflows/nodes/runs/a%20b%2Fc/logs"},
		{"runs nodes write-logs", []string{"workflows", "runs", "nodes", "write-logs", "a b/c", "--message", "hi"}, `{"ok":true}`, "/workflows/nodes/runs/a%20b%2Fc/logs"},
		{"update", []string{"workflows", "update", "a b/c", "--data", writeInputsFile(t, `{"title":"X"}`)}, savedWorkflowBody, "/workflows/a%20b%2Fc"},
		{"delete", []string{"workflows", "delete", "a b/c", "--force"}, savedWorkflowBody, "/workflows/a%20b%2Fc"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server, requests := newWorkflowTestServer(t, http.StatusOK, tt.response)

			if _, err := runAPICommand(t, server, tt.args...); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if len(*requests) != 1 {
				t.Fatalf("expected 1 API request, got %d", len(*requests))
			}
			if got := (*requests)[0].escapedPath; got != tt.wantPath {
				t.Errorf("expected escaped path %q, got %q", tt.wantPath, got)
			}
		})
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
		{"runs list with an argument", []string{"workflows", "runs", "list", "extra-arg"}},
		{"runs get without id", []string{"workflows", "runs", "get"}},
		{"runs get with two ids", []string{"workflows", "runs", "get", "a", "b"}},
		{"runs logs without id", []string{"workflows", "runs", "logs"}},
		{"runs logs with two ids", []string{"workflows", "runs", "logs", "a", "b"}},
		{"runs trigger without id", []string{"workflows", "runs", "trigger"}},
		{"runs trigger with two ids", []string{"workflows", "runs", "trigger", "a", "b"}},
		{"runs cancel without id", []string{"workflows", "runs", "cancel"}},
		{"runs cancel with two ids", []string{"workflows", "runs", "cancel", "a", "b"}},
		{"runs watch without id", []string{"workflows", "runs", "watch"}},
		{"runs watch with two ids", []string{"workflows", "runs", "watch", "a", "b"}},
		{"runs nodes responders without id", []string{"workflows", "runs", "nodes", "responders"}},
		{"runs nodes responders with two ids", []string{"workflows", "runs", "nodes", "responders", "a", "b"}},
		{"runs nodes respond without id", []string{"workflows", "runs", "nodes", "respond", "--button", "approve"}},
		{"runs nodes respond with two ids", []string{"workflows", "runs", "nodes", "respond", "a", "b", "--button", "approve"}},
		{"runs update without id", []string{"workflows", "runs", "update", "--clear"}},
		{"runs update with two ids", []string{"workflows", "runs", "update", "a", "b", "--clear"}},
		{"runs nodes update without id", []string{"workflows", "runs", "nodes", "update", "--data", "-"}},
		{"runs nodes update with two ids", []string{"workflows", "runs", "nodes", "update", "a", "b", "--data", "-"}},
		{"runs nodes logs without id", []string{"workflows", "runs", "nodes", "logs"}},
		{"runs nodes logs with two ids", []string{"workflows", "runs", "nodes", "logs", "a", "b"}},
		{"runs nodes write-logs without id", []string{"workflows", "runs", "nodes", "write-logs", "--message", "hi"}},
		{"runs nodes write-logs with two ids", []string{"workflows", "runs", "nodes", "write-logs", "a", "b", "--message", "hi"}},
		{"create with an argument", []string{"workflows", "create", "a", "--data", "-"}},
		{"update without id", []string{"workflows", "update", "--data", "-"}},
		{"update with two ids", []string{"workflows", "update", "a", "b", "--data", "-"}},
		{"delete without id", []string{"workflows", "delete", "--force"}},
		{"delete with two ids", []string{"workflows", "delete", "a", "b", "--force"}},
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

func TestWorkflowRunsList_SendFiltersAsQuery(t *testing.T) {
	tests := []struct {
		name      string
		args      []string
		wantQuery url.Values
	}{
		{
			name: "every filter, array filters as repeated keys",
			args: []string{
				"--workflow", "a", "--workflow", "b", "--status", "WAITING_FOR_INPUT,IN_PROGRESS", "--result", "FAILED",
				"--source", "API", "--created-by", "u@x.io", "--created-after", "2026-12-01T00:00:00Z",
				"--created-before", "2026-12-09T00:00:00Z", "--exclude-node-runs",
			},
			wantQuery: url.Values{
				"workflowIdentifiers": {"a", "b"},
				"statuses":            {"WAITING_FOR_INPUT", "IN_PROGRESS"},
				"results":             {"FAILED"},
				"sources":             {"API"},
				"createdBy":           {"u@x.io"},
				"createdAfter":        {"2026-12-01T00:00:00Z"},
				"createdBefore":       {"2026-12-09T00:00:00Z"},
				"excludeNodeRuns":     {"true"},
				"limit":               {"50"},
			},
		},
		{
			name:      "comma-separated results",
			args:      []string{"--result", "FAILED,CANCELLED"},
			wantQuery: url.Values{"results": {"FAILED", "CANCELLED"}, "limit": {"50"}},
		},
		{
			name:      "date-time with an offset is sent in UTC",
			args:      []string{"--created-after", "2026-12-01T02:00:00+02:00"},
			wantQuery: url.Values{"createdAfter": {"2026-12-01T00:00:00Z"}, "limit": {"50"}},
		},
		{
			name:      "fractional seconds are kept",
			args:      []string{"--created-after", "2026-12-01T00:00:00.123456Z"},
			wantQuery: url.Values{"createdAfter": {"2026-12-01T00:00:00.123456Z"}, "limit": {"50"}},
		},
		{
			name:      "date-time with an offset and fractional seconds is sent in UTC",
			args:      []string{"--created-before", "2026-12-01T02:00:00.5+02:00"},
			wantQuery: url.Values{"createdBefore": {"2026-12-01T00:00:00.5Z"}, "limit": {"50"}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server, requests := newWorkflowTestServer(t, http.StatusOK, runListBody)

			if _, err := runAPICommand(t, server, append([]string{"workflows", "runs", "list"}, tt.args...)...); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if len(*requests) != 1 {
				t.Fatalf("expected 1 API request, got %d", len(*requests))
			}
			if got := (*requests)[0].query; !reflect.DeepEqual(got, tt.wantQuery) {
				t.Errorf("expected query %v, got %v", tt.wantQuery, got)
			}
		})
	}
}

func TestWorkflowsCommands_RejectInvalidFlagsBeforeAnyRequest(t *testing.T) {
	trigger := []string{"workflows", "runs", "trigger", "wf_a"}
	triggerWithInputs := func(content string) []string {
		return append(slices.Clone(trigger), "--inputs", writeInputsFile(t, content))
	}
	respond := []string{"workflows", "runs", "nodes", "respond", "wfnr_a", "--button"}
	respondWithInputs := func(content string) []string {
		return append(slices.Clone(respond), "approve", "--inputs", writeInputsFile(t, content))
	}

	runUpdate := []string{"workflows", "runs", "update", "wfr_a"}
	nodeUpdate := []string{"workflows", "runs", "nodes", "update", "wfnr_a"}
	nodeUpdateWithData := func(content string) []string {
		return append(slices.Clone(nodeUpdate), "--data", writeInputsFile(t, content))
	}
	writeLogs := []string{"workflows", "runs", "nodes", "write-logs", "wfnr_a"}
	writeLogsWithData := func(content string) []string {
		return append(slices.Clone(writeLogs), "--data", writeInputsFile(t, content))
	}
	create := []string{"workflows", "create"}
	createWithData := func(content string) []string {
		return append(slices.Clone(create), "--data", writeInputsFile(t, content))
	}
	update := []string{"workflows", "update", "my_wf"}
	updateWithData := func(content string) []string {
		return append(slices.Clone(update), "--data", writeInputsFile(t, content))
	}
	// --data takes a path, not port api call's @<path>.
	createWithAtPath := append(slices.Clone(create), "--data", "@"+writeInputsFile(t, workflowDefinition))

	tests := []struct {
		name    string
		args    []string
		wantErr []string
	}{
		{"runs list result as status", []string{"workflows", "runs", "list", "--status", "FAILED"}, []string{"--status", "FAILED", "COMPLETED, IN_PROGRESS, CANCELLING, WAITING_FOR_INPUT"}},
		{"runs list cached result", []string{"workflows", "runs", "list", "--result", "CACHED"}, []string{"--result", "CACHED", "SUCCESS, FAILED, CANCELLED"}},
		{"runs list unknown source", []string{"workflows", "runs", "list", "--source", "API,CLI"}, []string{"--source", "CLI", "UI, API, EVENT, TEST, MCP, WORKFLOW"}},
		{"runs list date-only created-after", []string{"workflows", "runs", "list", "--created-after", "2026-12-01"}, []string{"--created-after", "2026-12-01"}},
		{"runs list created-before not a date", []string{"workflows", "runs", "list", "--created-before", "yesterday"}, []string{"--created-before", "yesterday"}},
		{"runs list zero limit", []string{"workflows", "runs", "list", "--limit", "0"}, []string{"--limit"}},
		{"runs list negative limit", []string{"workflows", "runs", "list", "--limit", "-1"}, []string{"--limit"}},
		{"runs list empty workflow entry", []string{"workflows", "runs", "list", "--workflow", "a,,b"}, []string{"--workflow", "must not be empty"}},
		{"runs list empty status", []string{"workflows", "runs", "list", "--status", ""}, []string{"--status", "must not be empty"}},
		{"runs list trailing empty source", []string{"workflows", "runs", "list", "--source", "API,"}, []string{"--source", "must not be empty"}},
		{"runs list empty created-by", []string{"workflows", "runs", "list", "--created-by", ""}, []string{"--created-by", "must not be empty"}},
		{"triggers list empty blueprint", []string{"workflows", "triggers", "list", "--blueprint", "", "--entity", "api"}, []string{"--blueprint"}},
		{"triggers list empty entity", []string{"workflows", "triggers", "list", "--blueprint", "svc", "--entity", ""}, []string{"--entity"}},
		{"runs trigger inputs array", triggerWithInputs(`[1]`), []string{"--inputs", "JSON object"}},
		{"runs trigger inputs string", triggerWithInputs(`"x"`), []string{"--inputs", "JSON object"}},
		{"runs trigger inputs null", triggerWithInputs(`null`), []string{"--inputs", "JSON object"}},
		{"runs trigger inputs invalid JSON", triggerWithInputs(`{bad`), []string{"--inputs", "JSON object"}},
		{"runs trigger inputs two objects", triggerWithInputs(`{"a":1}{"b":2}`), []string{"--inputs", "JSON object"}},
		{"runs trigger inputs missing file", append(slices.Clone(trigger), "--inputs", filepath.Join(t.TempDir(), "missing.json")), []string{"--inputs", "missing.json"}},
		{"runs trigger empty inputs", append(slices.Clone(trigger), "--inputs", ""), []string{"--inputs", "must not be empty"}},
		{"runs trigger empty trigger node", append(slices.Clone(trigger), "--trigger-node", ""), []string{"--trigger-node", "must not be empty"}},
		{"runs watch zero interval", []string{"workflows", "runs", "watch", "wfr_x", "--interval", "0"}, []string{"--interval", "must be positive"}},
		{"runs watch negative interval", []string{"workflows", "runs", "watch", "wfr_x", "--interval", "-1s"}, []string{"--interval", "must be positive"}},
		{"runs watch negative timeout", []string{"workflows", "runs", "watch", "wfr_x", "--timeout", "-1s"}, []string{"--timeout", "must not be negative"}},
		{"runs watch timeout not a duration", []string{"workflows", "runs", "watch", "wfr_x", "--timeout", "x"}, []string{"--timeout", "x"}},
		{"runs watch unknown format", []string{"workflows", "runs", "watch", "wfr_x", "--format", "xml"}, []string{"--format", "xml"}},
		{"runs trigger timeout without watch", append(slices.Clone(trigger), "--timeout", "1m"), []string{"--timeout", "--watch"}},
		{"runs trigger interval without watch", append(slices.Clone(trigger), "--interval", "1s"), []string{"--interval", "--watch"}},
		{"runs trigger watch with zero interval", append(slices.Clone(trigger), "--watch", "--interval", "0"), []string{"--interval", "must be positive"}},
		{"runs trigger watch with unknown format", append(slices.Clone(trigger), "--watch", "--format", "xml"), []string{"--format", "xml"}},
		{"runs nodes respond without button", []string{"workflows", "runs", "nodes", "respond", "wfnr_a"}, []string{"button"}},
		{"runs nodes respond empty button", append(slices.Clone(respond), ""), []string{"--button", "must not be empty"}},
		{"runs nodes respond inputs array", respondWithInputs(`[1]`), []string{"--inputs", "JSON object"}},
		{"runs nodes respond inputs null", respondWithInputs(`null`), []string{"--inputs", "JSON object"}},
		{"runs nodes respond empty inputs", append(slices.Clone(respond), "approve", "--inputs", ""), []string{"--inputs", "must not be empty"}},
		{"runs nodes responders unknown format", []string{"workflows", "runs", "nodes", "responders", "wfnr_a", "--format", "xml"}, []string{"--format", "xml"}},
		{"runs update without a summary flag", runUpdate, []string{"summary", "summary-file", "clear"}},
		{"runs update summary and clear", append(slices.Clone(runUpdate), "--summary", "x", "--clear"), []string{"summary", "clear"}},
		{"runs update summary and summary file", append(slices.Clone(runUpdate), "--summary", "x", "--summary-file", "-"), []string{"summary", "summary-file"}},
		{"runs update empty summary", append(slices.Clone(runUpdate), "--summary", ""), []string{"--summary", "must not be empty", "--clear"}},
		{"runs update blank summary", append(slices.Clone(runUpdate), "--summary", "  "), []string{"--summary", "must not be empty"}},
		{"runs update empty summary file", append(slices.Clone(runUpdate), "--summary-file", writeInputsFile(t, "\n")), []string{"--summary-file", "must not be empty"}},
		{"runs update empty summary file path", append(slices.Clone(runUpdate), "--summary-file", ""), []string{"--summary-file", "must not be empty"}},
		{"runs update summary file missing", append(slices.Clone(runUpdate), "--summary-file", filepath.Join(t.TempDir(), "missing.md")), []string{"--summary-file", "missing.md"}},
		{"runs update clear false", append(slices.Clone(runUpdate), "--clear=false"), []string{"--clear"}},
		{"runs nodes update without data", nodeUpdate, []string{"data"}},
		{"runs nodes update empty data", append(slices.Clone(nodeUpdate), "--data", ""), []string{"--data", "must not be empty"}},
		{"runs nodes update data array", nodeUpdateWithData(`[1]`), []string{"--data", "JSON object"}},
		{"runs nodes update data string", nodeUpdateWithData(`"x"`), []string{"--data", "JSON object"}},
		{"runs nodes update data null", nodeUpdateWithData(`null`), []string{"--data", "JSON object"}},
		{"runs nodes write-logs without message or data", writeLogs, []string{"message", "data"}},
		{"runs nodes write-logs message and data", append(slices.Clone(writeLogs), "--message", "hi", "--data", "-"), []string{"message", "data"}},
		{"runs nodes write-logs level with data", append(slices.Clone(writeLogs), "--level", "ERROR", "--data", "-"), []string{"level", "data"}},
		{"runs nodes write-logs lower-case level", append(slices.Clone(writeLogs), "--message", "hi", "--level", "info"), []string{"--level", "info", "DEBUG, INFO, WARN, ERROR"}},
		{"runs nodes write-logs empty message", append(slices.Clone(writeLogs), "--message", ""), []string{"--message", "must not be empty"}},
		{"runs nodes write-logs empty data", append(slices.Clone(writeLogs), "--data", ""), []string{"--data", "must not be empty"}},
		{"runs nodes write-logs data object", writeLogsWithData(`{}`), []string{"--data", "JSON array"}},
		{"runs nodes write-logs data null", writeLogsWithData(`null`), []string{"--data", "JSON array"}},
		{"runs nodes write-logs data empty array", writeLogsWithData(`[]`), []string{"--data", "at least one log entry"}},
		{"runs nodes logs unknown format", []string{"workflows", "runs", "nodes", "logs", "wfnr_a", "--format", "xml"}, []string{"--format", "xml"}},
		{"create without data", create, []string{"data"}},
		{"create empty data", append(slices.Clone(create), "--data", ""), []string{"--data", "must not be empty"}},
		{"create data array", createWithData(`[1]`), []string{"--data", "JSON object"}},
		{"create data string", createWithData(`"x"`), []string{"--data", "JSON object"}},
		{"create data null", createWithData(`null`), []string{"--data", "JSON object"}},
		{"create data with @", createWithAtPath, []string{"--data", "@"}},
		{"create unknown format", append(createWithData(workflowDefinition), "--format", "xml"), []string{"--format", "xml"}},
		{"update without data", update, []string{"data"}},
		{"update empty data", append(slices.Clone(update), "--data", ""), []string{"--data", "must not be empty"}},
		{"update data array", updateWithData(`[1]`), []string{"--data", "JSON object"}},
		{"update data string", updateWithData(`"x"`), []string{"--data", "JSON object"}},
		{"update data null", updateWithData(`null`), []string{"--data", "JSON object"}},
		{"update unknown format", append(updateWithData(workflowDefinition), "--format", "xml"), []string{"--format", "xml"}},
		{"update identifier of another workflow", updateWithData(`{"identifier":"other_wf"}`), []string{"--data", "other_wf", "my_wf"}},
		{"update identifier a number", updateWithData(`{"identifier":1}`), []string{"--data", "1", "my_wf"}},
		{"update identifier null", updateWithData(`{"identifier":null}`), []string{"--data", "null", "my_wf"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server, requests := newWorkflowTestServer(t, http.StatusOK, runListBody)

			_, err := runAPICommand(t, server, tt.args...)
			if err == nil {
				t.Fatal("expected an error")
			}
			for _, want := range tt.wantErr {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("expected error to contain %q, got %v", want, err)
				}
			}
			if len(*requests) != 0 {
				t.Errorf("expected no API request, got %d", len(*requests))
			}
		})
	}
}

func TestWorkflowRunsList_NamesInvalidFlagsInFixedOrder(t *testing.T) {
	server, requests := newWorkflowTestServer(t, http.StatusOK, runListBody)

	// Repeated because a random order would name another flag on some runs.
	for i := 0; i < 20; i++ {
		_, err := runAPICommand(t, server, "workflows", "runs", "list", "--status", "BAD", "--result", "BAD", "--source", "BAD")
		if err == nil {
			t.Fatal("expected an error")
		}
		if !strings.Contains(err.Error(), "--status") || strings.Contains(err.Error(), "--result") || strings.Contains(err.Error(), "--source") {
			t.Fatalf("run %d: expected the error to name only --status, got %v", i, err)
		}
	}
	if len(*requests) != 0 {
		t.Errorf("expected no API request, got %d", len(*requests))
	}
}

func TestWorkflowRunsList_StopsAtEmptyPageWithNext(t *testing.T) {
	server, requests := newPagedWorkflowRunsTestServer(t, map[string]string{
		"": `{"ok":true,"workflowRuns":[],"next":"p2"}`,
	})

	out, err := runAPICommand(t, server, "workflows", "runs", "list")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(*requests) != 1 {
		t.Fatalf("expected 1 API request, got %d", len(*requests))
	}
	if strings.TrimSpace(out) != "[]" {
		t.Errorf("expected stdout [], got %q", out)
	}
}

func TestWorkflowRunsList_FollowsNextUntilLimit(t *testing.T) {
	pages := map[string]string{
		"":   `{"ok":true,"workflowRuns":[{"identifier":"r1"},{"identifier":"r2"}],"next":"p2"}`,
		"p2": `{"ok":true,"workflowRuns":[{"identifier":"r3"},{"identifier":"r4"}],"next":"p3"}`,
		"p3": `{"ok":true,"workflowRuns":[{"identifier":"r5"}]}`,
	}

	tests := []struct {
		name        string
		args        []string
		wantQueries []url.Values
		wantJSON    string
	}{
		{
			name: "stops once it has the limit",
			args: []string{"--result", "FAILED", "--limit", "3"},
			wantQueries: []url.Values{
				{"results": {"FAILED"}, "limit": {"3"}},
				{"results": {"FAILED"}, "limit": {"1"}, "next": {"p2"}},
			},
			wantJSON: `[{"identifier":"r1"},{"identifier":"r2"},{"identifier":"r3"}]`,
		},
		{
			name: "stops at the page without next",
			args: []string{"--limit", "10"},
			wantQueries: []url.Values{
				{"limit": {"10"}},
				{"limit": {"8"}, "next": {"p2"}},
				{"limit": {"6"}, "next": {"p3"}},
			},
			wantJSON: `[{"identifier":"r1"},{"identifier":"r2"},{"identifier":"r3"},{"identifier":"r4"},{"identifier":"r5"}]`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server, requests := newPagedWorkflowRunsTestServer(t, pages)

			out, err := runAPICommand(t, server, append([]string{"workflows", "runs", "list"}, tt.args...)...)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if len(*requests) != len(tt.wantQueries) {
				t.Fatalf("expected %d API requests, got %d", len(tt.wantQueries), len(*requests))
			}
			for i, want := range tt.wantQueries {
				got := (*requests)[i]
				if got.method != http.MethodGet || got.path != "/workflows/runs" {
					t.Errorf("request %d: expected GET /workflows/runs, got %s %s", i, got.method, got.path)
				}
				if !reflect.DeepEqual(got.query, want) {
					t.Errorf("request %d: expected query %v, got %v", i, want, got.query)
				}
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

func TestWorkflowRunsList_CapsPageSizeAtAPIMaximum(t *testing.T) {
	server, requests := newWorkflowTestServer(t, http.StatusOK, runListBody)

	if _, err := runAPICommand(t, server, "workflows", "runs", "list", "--limit", "1500"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(*requests) != 1 {
		t.Fatalf("expected 1 API request, got %d", len(*requests))
	}
	if got := (*requests)[0].query.Get("limit"); got != "1000" {
		t.Errorf("expected limit=1000, got %q", got)
	}
}

// newScriptedWorkflowRunTestServer answers /auth/access_token, POST /workflows/{id}/runs with triggeredRunBody,
// and each GET /workflows/runs/{id} with the next run of runs (repeating the last one), recording every other
// request.
func newScriptedWorkflowRunTestServer(t *testing.T, runs ...string) (*httptest.Server, *[]recordedRequest) {
	t.Helper()
	var requests []recordedRequest
	gets := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/auth/access_token" {
			json.NewEncoder(w).Encode(map[string]any{"ok": true, "accessToken": "tok", "expiresIn": 3600})
			return
		}
		requests = append(requests, recordedRequest{method: r.Method, path: r.URL.Path, escapedPath: r.URL.EscapedPath(), query: r.URL.Query()})
		switch {
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/runs"):
			w.WriteHeader(http.StatusCreated)
			io.WriteString(w, triggeredRunBody)
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/workflows/runs/"):
			run := runs[min(gets, len(runs)-1)]
			gets++
			io.WriteString(w, `{"ok":true,"workflowRun":`+run+`}`)
		default:
			w.WriteHeader(http.StatusNotFound)
			io.WriteString(w, `{"ok":false,"error":"not_found","message":"unexpected request"}`)
		}
	}))
	t.Cleanup(server.Close)
	return server, &requests
}

// fakeWatchClock is a watch clock whose time moves only when the watch sleeps; it records every sleep and
// runs onSleep, when set, with the number of sleeps so far.
type fakeWatchClock struct {
	now     time.Time
	sleeps  []time.Duration
	onSleep func(n int)
}

func (c *fakeWatchClock) context(ctx context.Context) context.Context {
	return withWatchClock(ctx, watchClock{
		now: func() time.Time { return c.now },
		sleep: func(ctx context.Context, d time.Duration) error {
			c.sleeps = append(c.sleeps, d)
			c.now = c.now.Add(d)
			if c.onSleep != nil {
				c.onSleep(len(c.sleeps))
			}
			return ctx.Err()
		},
	})
}

// runWatchCommand runs "port api <args>" against server with a fake watch clock.
func runWatchCommand(t *testing.T, server *httptest.Server, clock *fakeWatchClock, args ...string) (string, string, error) {
	t.Helper()
	return runAPICommandWithContext(t, clock.context(context.Background()), server, strings.NewReader(""), args...)
}

// exitCode returns the code the CLI exits with for err: the code of an *ExitError, else 1.
func exitCode(err error) int {
	var exitErr *ExitError
	if errors.As(err, &exitErr) {
		return exitErr.Code
	}
	return 1
}

// assertLineCount fails the test unless exactly want lines of stderr contain every part.
func assertLineCount(t *testing.T, stderr string, want int, parts ...string) {
	t.Helper()
	got := 0
	for _, line := range strings.Split(stderr, "\n") {
		matches := true
		for _, part := range parts {
			if !strings.Contains(line, part) {
				matches = false
				break
			}
		}
		if matches {
			got++
		}
	}
	if got != want {
		t.Errorf("expected %d stderr lines containing %q, got %d in:\n%s", want, parts, got, stderr)
	}
}

const (
	watchRunInProgress = `{"identifier":"wfr_x","status":"IN_PROGRESS","nodeRuns":[]}`
	watchRunWaiting    = `{"identifier":"wfr_x","status":"WAITING_FOR_INPUT","nodeRuns":[{"identifier":"wfnr_a","node":{"identifier":"build"},"status":"COMPLETED","result":"SUCCESS"},{"identifier":"wfnr_b","node":{"identifier":"approve"},"status":"WAITING_FOR_INPUT"}]}`
	watchRunSucceeded  = `{"identifier":"wfr_x","status":"COMPLETED","result":"SUCCESS","nodeRuns":[{"identifier":"wfnr_a","node":{"identifier":"build"},"status":"COMPLETED","result":"SUCCESS"},{"identifier":"wfnr_b","node":{"identifier":"approve"},"status":"COMPLETED","result":"SUCCESS"},{"identifier":"wfnr_c","node":{"identifier":"lint"},"status":"COMPLETED","result":"CACHED"}]}`
)

func TestWorkflowRunsWatch_PrintsProgressOnceAndTheCompletedRun(t *testing.T) {
	server, requests := newScriptedWorkflowRunTestServer(t, watchRunInProgress, watchRunWaiting, watchRunWaiting, watchRunSucceeded)
	clock := &fakeWatchClock{}

	out, stderr, err := runWatchCommand(t, server, clock, "workflows", "runs", "watch", "wfr_x")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(*requests) != 4 {
		t.Fatalf("expected 4 API requests, got %d", len(*requests))
	}
	for i, got := range *requests {
		if got.method != http.MethodGet || got.path != "/workflows/runs/wfr_x" {
			t.Errorf("request %d: expected GET /workflows/runs/wfr_x, got %s %s", i, got.method, got.path)
		}
	}
	if want := []time.Duration{3 * time.Second, 3 * time.Second, 3 * time.Second}; !reflect.DeepEqual(clock.sleeps, want) {
		t.Errorf("expected sleeps %v, got %v", want, clock.sleeps)
	}
	assertJSONEqual(t, "stdout", out, watchRunSucceeded)

	assertLineCount(t, stderr, 1, "wfr_x", "IN_PROGRESS")
	assertLineCount(t, stderr, 1, "wfr_x", "WAITING_FOR_INPUT")
	assertLineCount(t, stderr, 1, "wfr_x", "COMPLETED")
	assertLineCount(t, stderr, 1, "wfnr_b", "port api workflows runs nodes respond wfnr_b --button")
	assertLineCount(t, stderr, 1, "wfnr_a", "build", "SUCCESS")
	assertLineCount(t, stderr, 1, "wfnr_b", "approve", "SUCCESS")
	assertLineCount(t, stderr, 1, "wfnr_c", "lint", "CACHED")
}

func TestWorkflowRunsWatch_ExitsWithTheRunResultCode(t *testing.T) {
	failed := `{"identifier":"wfr_x","status":"COMPLETED","result":"FAILED","nodeRuns":[{"identifier":"wfnr_a","node":{"identifier":"build"},"status":"COMPLETED","result":"FAILED"}]}`
	cancelling := `{"identifier":"wfr_x","status":"CANCELLING","nodeRuns":[]}`
	cancelled := `{"identifier":"wfr_x","status":"COMPLETED","result":"CANCELLED","nodeRuns":[]}`

	tests := []struct {
		name       string
		runs       []string
		wantCode   int
		wantStderr [][]string
	}{
		{"failed", []string{watchRunInProgress, failed}, 2, [][]string{{"wfr_x", "IN_PROGRESS"}, {"wfr_x", "COMPLETED"}, {"wfnr_a", "build", "FAILED"}}},
		{"cancelled", []string{watchRunInProgress, cancelling, cancelled}, 3, [][]string{{"wfr_x", "IN_PROGRESS"}, {"wfr_x", "CANCELLING"}, {"wfr_x", "COMPLETED"}}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server, _ := newScriptedWorkflowRunTestServer(t, tt.runs...)

			out, stderr, err := runWatchCommand(t, server, &fakeWatchClock{}, "workflows", "runs", "watch", "wfr_x")
			if err == nil {
				t.Fatal("expected an error")
			}
			if got := exitCode(err); got != tt.wantCode {
				t.Errorf("expected exit code %d, got %d (%v)", tt.wantCode, got, err)
			}
			if !strings.Contains(err.Error(), "wfr_x") {
				t.Errorf("expected the error to name the run, got %v", err)
			}
			assertJSONEqual(t, "stdout", out, tt.runs[len(tt.runs)-1])
			for _, parts := range tt.wantStderr {
				assertLineCount(t, stderr, 1, parts...)
			}
		})
	}
}

func TestWorkflowRunsWatch_FailsWithExitCode1OnAnswersItCantRead(t *testing.T) {
	tests := []struct {
		name    string
		runs    []string
		wantErr string
	}{
		{"completed without result", []string{`{"identifier":"wfr_x","status":"COMPLETED","nodeRuns":[]}`}, "result"},
		{"unknown result", []string{`{"identifier":"wfr_x","status":"COMPLETED","result":"WEIRD","nodeRuns":[]}`}, "WEIRD"},
		{"no status", []string{`{"identifier":"wfr_x","nodeRuns":[]}`}, "status"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server, _ := newScriptedWorkflowRunTestServer(t, tt.runs...)

			out, _, err := runWatchCommand(t, server, &fakeWatchClock{}, "workflows", "runs", "watch", "wfr_x")
			if err == nil {
				t.Fatal("expected an error")
			}
			if got := exitCode(err); got != 1 {
				t.Errorf("expected exit code 1, got %d (%v)", got, err)
			}
			if !strings.Contains(err.Error(), "wfr_x") || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("expected the error to contain %q and %q, got %v", "wfr_x", tt.wantErr, err)
			}
			if out != "" {
				t.Errorf("expected nothing on stdout, got %q", out)
			}
		})
	}
}

func TestWorkflowRunsWatch_SurfacesAPIErrorWithExitCode1(t *testing.T) {
	server, requests := newWorkflowTestServer(t, http.StatusNotFound, `{"ok":false,"error":"not_found","message":"Workflow run with identifier \"wfr_x\" was not found"}`)

	out, _, err := runWatchCommand(t, server, &fakeWatchClock{}, "workflows", "runs", "watch", "wfr_x")
	if err == nil {
		t.Fatal("expected an error")
	}
	if got := exitCode(err); got != 1 {
		t.Errorf("expected exit code 1, got %d (%v)", got, err)
	}
	if !strings.Contains(err.Error(), "failed to watch workflow run") || !strings.Contains(err.Error(), `Workflow run with identifier \"wfr_x\" was not found`) {
		t.Errorf("expected the error to carry the API's message, got %v", err)
	}
	if len(*requests) != 1 {
		t.Errorf("expected 1 API request, got %d", len(*requests))
	}
	if out != "" {
		t.Errorf("expected nothing on stdout, got %q", out)
	}
}

func TestWorkflowRunsWatch_TimeoutExitsWith4AndLeavesTheRunRunning(t *testing.T) {
	server, requests := newScriptedWorkflowRunTestServer(t, watchRunInProgress)
	clock := &fakeWatchClock{}

	out, stderr, err := runWatchCommand(t, server, clock, "workflows", "runs", "watch", "wfr_x", "--timeout", "5s", "--org", "prod")
	if got := exitCode(err); got != 4 {
		t.Fatalf("expected exit code 4, got %d (%v)", got, err)
	}
	if out != "" {
		t.Errorf("expected nothing on stdout, got %q", out)
	}
	if want := []time.Duration{3 * time.Second, 2 * time.Second}; !reflect.DeepEqual(clock.sleeps, want) {
		t.Errorf("expected sleeps %v, got %v", want, clock.sleeps)
	}
	if len(*requests) != 3 {
		t.Errorf("expected 3 API requests, got %d", len(*requests))
	}
	for _, got := range *requests {
		if got.method != http.MethodGet {
			t.Errorf("expected only GET requests, got %s %s", got.method, got.path)
		}
	}
	assertLineCount(t, stderr, 1, "wfr_x", "keeps running", "port api workflows runs watch wfr_x --org prod")
}

func TestWorkflowRunsWatch_InterruptExitsWith130AndLeavesTheRunRunning(t *testing.T) {
	server, requests := newScriptedWorkflowRunTestServer(t, watchRunInProgress)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	clock := &fakeWatchClock{onSleep: func(int) { cancel() }}

	out, stderr, err := runAPICommandWithContext(t, clock.context(ctx), server, strings.NewReader(""), "workflows", "runs", "watch", "wfr_x")
	if got := exitCode(err); got != 130 {
		t.Fatalf("expected exit code 130, got %d (%v)", got, err)
	}
	if out != "" {
		t.Errorf("expected nothing on stdout, got %q", out)
	}
	for _, got := range *requests {
		if got.method != http.MethodGet {
			t.Errorf("expected no request but GET, got %s %s", got.method, got.path)
		}
	}
	assertLineCount(t, stderr, 1, "wfr_x", "keeps running", "port api workflows runs watch wfr_x")
}

func TestWorkflowRunsWatch_InterruptDuringAPollExitsWith130(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var requests []recordedRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/auth/access_token" {
			json.NewEncoder(w).Encode(map[string]any{"ok": true, "accessToken": "tok", "expiresIn": 3600})
			return
		}
		requests = append(requests, recordedRequest{method: r.Method, path: r.URL.Path})
		// Ctrl-C lands while the poll is in flight, so the GET fails on the cancelled context.
		cancel()
		<-r.Context().Done()
	}))
	t.Cleanup(server.Close)
	clock := &fakeWatchClock{}

	out, stderr, err := runAPICommandWithContext(t, clock.context(ctx), server, strings.NewReader(""), "workflows", "runs", "watch", "wfr_x")
	if got := exitCode(err); got != 130 {
		t.Fatalf("expected exit code 130, got %d (%v)", got, err)
	}
	if out != "" {
		t.Errorf("expected nothing on stdout, got %q", out)
	}
	if len(clock.sleeps) != 0 {
		t.Errorf("expected the watch to stop before any sleep, got sleeps %v", clock.sleeps)
	}
	for _, got := range requests {
		if got.method != http.MethodGet {
			t.Errorf("expected no request but GET, got %s %s", got.method, got.path)
		}
	}
	assertLineCount(t, stderr, 1, "wfr_x", "keeps running", "port api workflows runs watch wfr_x")
}

func TestWorkflowRunsWatch_PollsAtTheGivenInterval(t *testing.T) {
	server, _ := newScriptedWorkflowRunTestServer(t, watchRunInProgress, watchRunSucceeded)
	clock := &fakeWatchClock{}

	if _, _, err := runWatchCommand(t, server, clock, "workflows", "runs", "watch", "wfr_x", "--interval", "10s"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if want := []time.Duration{10 * time.Second}; !reflect.DeepEqual(clock.sleeps, want) {
		t.Errorf("expected sleeps %v, got %v", want, clock.sleeps)
	}
}

func TestWorkflowRunsTriggerWatch_SendsOnceThenWatchesTheCreatedRun(t *testing.T) {
	succeeded := `{"identifier":"wfr_new","status":"COMPLETED","result":"SUCCESS","nodeRuns":[]}`
	server, requests := newScriptedWorkflowRunTestServer(t, `{"identifier":"wfr_new","status":"IN_PROGRESS","nodeRuns":[]}`, succeeded)

	out, stderr, err := runWatchCommand(t, server, &fakeWatchClock{}, "workflows", "runs", "trigger", "wf_a", "--watch")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	want := []string{"POST /workflows/wf_a/runs", "GET /workflows/runs/wfr_new", "GET /workflows/runs/wfr_new"}
	var got []string
	for _, r := range *requests {
		got = append(got, r.method+" "+r.path)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("expected requests %v, got %v", want, got)
	}
	assertLineCount(t, stderr, 1, "Started workflow run wfr_new")
	// assertJSONEqual fails unless stdout is one JSON document, the completed run.
	assertJSONEqual(t, "stdout", out, succeeded)
}

func TestWorkflowRunsTriggerWatch_ExitsWithTheRunResultCode(t *testing.T) {
	failed := `{"identifier":"wfr_new","status":"COMPLETED","result":"FAILED","nodeRuns":[]}`
	server, _ := newScriptedWorkflowRunTestServer(t, failed)

	out, _, err := runWatchCommand(t, server, &fakeWatchClock{}, "workflows", "runs", "trigger", "wf_a", "--watch")
	if got := exitCode(err); got != 2 {
		t.Fatalf("expected exit code 2, got %d (%v)", got, err)
	}
	assertJSONEqual(t, "stdout", out, failed)
}

func TestWorkflowRunsGet_NetworkErrorCountsTheRetries(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/auth/access_token" {
			json.NewEncoder(w).Encode(map[string]any{"ok": true, "accessToken": "tok", "expiresIn": 3600})
			return
		}
		conn, _, err := http.NewResponseController(w).Hijack()
		if err != nil {
			t.Errorf("hijack connection: %v", err)
			return
		}
		conn.Close()
	}))
	t.Cleanup(server.Close)

	_, err := runAPICommand(t, server, "workflows", "runs", "get", "wfr_x")
	if err == nil {
		t.Fatal("expected an error")
	}
	if !strings.Contains(err.Error(), "failed to execute request after 6 attempts") {
		t.Errorf("expected the error to count 6 attempts, got %v", err)
	}
}

func TestWorkflowRunsTriggerWatch_FailsWhenTheCreatedRunHasNoIdentifier(t *testing.T) {
	server, requests := newWorkflowTestServer(t, http.StatusCreated, `{"ok":true,"workflowRun":{"status":"IN_PROGRESS"}}`)

	out, _, err := runWatchCommand(t, server, &fakeWatchClock{}, "workflows", "runs", "trigger", "wf_a", "--watch")
	if got := exitCode(err); err == nil || got != 1 {
		t.Fatalf("expected an error with exit code 1, got %d (%v)", got, err)
	}
	if !strings.Contains(err.Error(), `"identifier"`) {
		t.Errorf("expected the error to name the missing field, got %v", err)
	}
	if len(*requests) != 1 {
		t.Errorf("expected only the trigger request, got %d", len(*requests))
	}
	if out != "" {
		t.Errorf("expected nothing on stdout, got %q", out)
	}
}
