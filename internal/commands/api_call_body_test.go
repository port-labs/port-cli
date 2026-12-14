package commands

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

func TestReadRequestBody_ReadsReader(t *testing.T) {
	got, err := readRequestBody(strings.NewReader(`{"from":"stdin"}`))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != `{"from":"stdin"}` {
		t.Errorf("expected reader body, got %q", got)
	}
}

func TestReadRequestBodyFile_ReadsFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "body.json")
	if err := os.WriteFile(path, []byte(`{"from":"file"}`), 0o600); err != nil {
		t.Fatalf("write body file: %v", err)
	}

	got, err := readRequestBodyFile(path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != `{"from":"file"}` {
		t.Errorf("expected file body, got %q", got)
	}
}

func TestReadRequestBodyFile_MissingFileFails(t *testing.T) {
	path := filepath.Join(t.TempDir(), "missing.json")

	_, err := readRequestBodyFile(path)
	if err == nil {
		t.Fatal("expected an error for a missing file")
	}
	if !strings.Contains(err.Error(), path) {
		t.Errorf("expected error to name the file, got %v", err)
	}
}

func TestReadRequestBodyFile_EmptyPathFails(t *testing.T) {
	if _, err := readRequestBodyFile(""); err == nil {
		t.Fatal("expected an error for an empty path")
	}
}

// runAPICall executes `port api call` with args against server, reading stdin from stdin.
func runAPICall(t *testing.T, server *httptest.Server, stdin io.Reader, args ...string) error {
	t.Helper()

	rootCmd := &cobra.Command{Use: "port", SilenceUsage: true, SilenceErrors: true}
	RegisterAPI(rootCmd)
	rootCmd.SetIn(stdin)
	rootCmd.SetOut(io.Discard)
	rootCmd.SetErr(io.Discard)
	rootCmd.SetArgs(append([]string{"api", "call"}, args...))

	ctx := WithGlobalFlags(context.Background(), GlobalFlags{
		ConfigFile:   filepath.Join(t.TempDir(), "config.yaml"),
		ClientID:     "id",
		ClientSecret: "secret",
		APIURL:       server.URL,
	})
	return rootCmd.ExecuteContext(ctx)
}

func newAPICallTestServer(t *testing.T, endpoint string, gotMethod *string, gotBody *map[string]any) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/auth/access_token" {
			json.NewEncoder(w).Encode(map[string]any{"ok": true, "accessToken": "tok", "expiresIn": 3600})
			return
		}
		if r.URL.Path == endpoint {
			*gotMethod = r.Method
			if err := json.NewDecoder(r.Body).Decode(gotBody); err != nil {
				t.Errorf("decode request body: %v", err)
			}
			json.NewEncoder(w).Encode(map[string]any{"ok": true})
			return
		}
		http.NotFound(w, r)
	}))
}

func TestAPICall_SendsBodyFromStdin(t *testing.T) {
	const endpoint = "/blueprints/task/entities/task_1"
	var gotMethod string
	var gotBody map[string]any
	server := newAPICallTestServer(t, endpoint, &gotMethod, &gotBody)
	defer server.Close()

	// A body larger than typical per-argument limits, which is what this feature is for.
	spec := strings.Repeat("x", 20000)
	stdin := strings.NewReader(`{"properties":{"spec":"` + spec + `"}}`)

	if err := runAPICall(t, server, stdin, endpoint, "--method", "PATCH", "--data", "-"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if gotMethod != http.MethodPatch {
		t.Errorf("expected PATCH, got %q", gotMethod)
	}
	properties, ok := gotBody["properties"].(map[string]any)
	if !ok {
		t.Fatalf("expected properties object in body, got %v", gotBody)
	}
	if properties["spec"] != spec {
		t.Errorf("expected spec of length %d, got %v", len(spec), len(properties["spec"].(string)))
	}
}

func TestAPICall_SendsBodyFromFileAndDefaultsToPost(t *testing.T) {
	const endpoint = "/actions/my-action/runs"
	var gotMethod string
	var gotBody map[string]any
	server := newAPICallTestServer(t, endpoint, &gotMethod, &gotBody)
	defer server.Close()

	path := filepath.Join(t.TempDir(), "body.json")
	if err := os.WriteFile(path, []byte(`{"properties":{"name":"from-file"}}`), 0o600); err != nil {
		t.Fatalf("write body file: %v", err)
	}

	if err := runAPICall(t, server, strings.NewReader(""), endpoint, "--data", "@"+path); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if gotMethod != http.MethodPost {
		t.Errorf("expected POST, got %q", gotMethod)
	}
	properties, ok := gotBody["properties"].(map[string]any)
	if !ok {
		t.Fatalf("expected properties object in body, got %v", gotBody)
	}
	if properties["name"] != "from-file" {
		t.Errorf("expected name from file, got %v", properties["name"])
	}
}

func TestAPICall_MissingBodyFileFailsBeforeRequest(t *testing.T) {
	const endpoint = "/actions/my-action/runs"
	var gotMethod string
	var gotBody map[string]any
	server := newAPICallTestServer(t, endpoint, &gotMethod, &gotBody)
	defer server.Close()

	path := filepath.Join(t.TempDir(), "missing.json")
	err := runAPICall(t, server, strings.NewReader(""), endpoint, "--data", "@"+path)
	if err == nil {
		t.Fatal("expected an error for a missing body file")
	}
	if gotMethod != "" {
		t.Errorf("expected no request to %s, got %s", endpoint, gotMethod)
	}
}

func TestAPICall_SendsLiteralBodyAndAtDashReadsStdin(t *testing.T) {
	const endpoint = "/actions/my-action/runs"
	cases := []struct {
		name  string
		data  string
		stdin string
		want  string
	}{
		{name: "literal", data: `{"properties":{"name":"literal"}}`, stdin: `{"properties":{"name":"ignored"}}`, want: "literal"},
		{name: "@-", data: "@-", stdin: `{"properties":{"name":"stdin"}}`, want: "stdin"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var gotMethod string
			var gotBody map[string]any
			server := newAPICallTestServer(t, endpoint, &gotMethod, &gotBody)
			defer server.Close()

			if err := runAPICall(t, server, strings.NewReader(tc.stdin), endpoint, "--data", tc.data); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			properties, ok := gotBody["properties"].(map[string]any)
			if !ok {
				t.Fatalf("expected properties object in body, got %v", gotBody)
			}
			if properties["name"] != tc.want {
				t.Errorf("expected name %q, got %v", tc.want, properties["name"])
			}
		})
	}
}

// apiCallRecorder records what a test server received at the endpoint under test.
type apiCallRecorder struct {
	hit         bool
	method      string
	contentType string
	body        []byte
}

func newAPICallRecordingServer(t *testing.T, endpoint string, rec *apiCallRecorder) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/auth/access_token" {
			json.NewEncoder(w).Encode(map[string]any{"ok": true, "accessToken": "tok", "expiresIn": 3600})
			return
		}
		if r.URL.Path == endpoint {
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Errorf("read request body: %v", err)
			}
			rec.hit = true
			rec.method = r.Method
			rec.contentType = r.Header.Get("Content-Type")
			rec.body = body
			json.NewEncoder(w).Encode(map[string]any{"ok": true})
			return
		}
		http.NotFound(w, r)
	}))
}

func TestAPICall_WithoutDataSendsNoBodyAndNoContentType(t *testing.T) {
	const endpoint = "/workflows/runs/wfr_x/cancel"
	for _, method := range []string{http.MethodPost, http.MethodDelete} {
		t.Run(method, func(t *testing.T) {
			var rec apiCallRecorder
			server := newAPICallRecordingServer(t, endpoint, &rec)
			defer server.Close()

			if err := runAPICall(t, server, strings.NewReader(""), endpoint, "--method", method); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !rec.hit {
				t.Fatalf("expected a request to %s", endpoint)
			}
			if rec.method != method {
				t.Errorf("expected %s, got %q", method, rec.method)
			}
			if len(rec.body) != 0 {
				t.Errorf("expected no request payload, got %q", rec.body)
			}
			if rec.contentType != "" {
				t.Errorf("expected no Content-Type, got %q", rec.contentType)
			}
		})
	}
}

func TestAPICall_WithDataSendsJSONContentType(t *testing.T) {
	const endpoint = "/actions/my-action/runs"
	var rec apiCallRecorder
	server := newAPICallRecordingServer(t, endpoint, &rec)
	defer server.Close()

	if err := runAPICall(t, server, strings.NewReader(""), endpoint, "--data", `{"properties":{}}`); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if rec.contentType != "application/json" {
		t.Errorf("expected Content-Type application/json, got %q", rec.contentType)
	}
}

func TestAPICall_DataNullSendsJSONNull(t *testing.T) {
	const endpoint = "/actions/my-action/runs"
	var rec apiCallRecorder
	server := newAPICallRecordingServer(t, endpoint, &rec)
	defer server.Close()

	if err := runAPICall(t, server, strings.NewReader(""), endpoint, "--data", "null"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got := strings.TrimSpace(string(rec.body)); got != "null" {
		t.Errorf("expected body null, got %q", got)
	}
	if rec.contentType != "application/json" {
		t.Errorf("expected Content-Type application/json, got %q", rec.contentType)
	}
}

func TestAPICall_BodyReading(t *testing.T) {
	const endpoint = "/actions/my-action/runs"
	const blob = "0123456789abcdef"
	largeBlob := strings.Repeat(blob, 65536) // 1 MiB
	largeBodyJSON := `{"properties":{"blob":"` + largeBlob + `"}}`
	largeBodyWant := map[string]any{"properties": map[string]any{"blob": largeBlob}}

	writeFile := func(t *testing.T, content string) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), "body.json")
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatalf("write body file: %v", err)
		}
		return path
	}

	cases := []struct {
		name            string
		data            func(t *testing.T) string
		stdin           string
		wantErrContains string
		wantMethod      string
		wantBody        map[string]any
	}{
		{
			name:       "empty file sends a GET with no payload",
			data:       func(t *testing.T) string { return "@" + writeFile(t, "") },
			wantMethod: http.MethodGet,
		},
		{
			name:            "invalid JSON fails before sending a request",
			data:            func(t *testing.T) string { return "{bad" },
			wantErrContains: "failed encoding body",
		},
		{
			name:            "@ literal that is not a real path fails and names the path",
			data:            func(t *testing.T) string { return "@not-a-file" },
			wantErrContains: "not-a-file",
		},
		{
			name:       "1 MiB body via stdin round-trips intact",
			data:       func(t *testing.T) string { return "-" },
			stdin:      largeBodyJSON,
			wantMethod: http.MethodPost,
			wantBody:   largeBodyWant,
		},
		{
			name:       "1 MiB body via file round-trips intact",
			data:       func(t *testing.T) string { return "@" + writeFile(t, largeBodyJSON) },
			wantMethod: http.MethodPost,
			wantBody:   largeBodyWant,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var rec apiCallRecorder
			server := newAPICallRecordingServer(t, endpoint, &rec)
			defer server.Close()

			err := runAPICall(t, server, strings.NewReader(tc.stdin), endpoint, "--data", tc.data(t))

			if tc.wantErrContains != "" {
				if err == nil {
					t.Fatalf("expected an error containing %q, got none", tc.wantErrContains)
				}
				if !strings.Contains(err.Error(), tc.wantErrContains) {
					t.Errorf("expected error to contain %q, got %v", tc.wantErrContains, err)
				}
				if rec.hit {
					t.Errorf("expected no request to %s, got %s", endpoint, rec.method)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !rec.hit {
				t.Fatalf("expected a request to %s", endpoint)
			}
			if rec.method != tc.wantMethod {
				t.Errorf("expected %s, got %q", tc.wantMethod, rec.method)
			}
			if tc.wantBody == nil {
				if len(rec.body) != 0 {
					t.Errorf("expected no request payload, got %q", rec.body)
				}
				return
			}
			var gotBody map[string]any
			if err := json.Unmarshal(rec.body, &gotBody); err != nil {
				t.Fatalf("decode request body: %v", err)
			}
			if !reflect.DeepEqual(gotBody, tc.wantBody) {
				t.Errorf("request body did not round-trip intact (%d bytes received)", len(rec.body))
			}
		})
	}
}
