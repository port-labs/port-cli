package compare

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/port-labs/port-cli/internal/api"
)

func TestDetectInputType(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		wantType string
	}{
		{"org name", "production", "org"},
		{"tar.gz file", "/path/to/export.tar.gz", "file"},
		{"json file", "./backup.json", "file"},
		{"relative tar", "backup.tar.gz", "file"},
		{"relative path with dir", "../export.tar.gz", "file"},
		{"absolute path json", "/tmp/data.json", "file"},
		{"org name with dash", "my-org", "org"},
		{"org name with underscore", "my_org", "org"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := detectInputType(tt.input)
			if got != tt.wantType {
				t.Errorf("detectInputType(%q) = %q, want %q", tt.input, got, tt.wantType)
			}
		})
	}
}

func TestCollectOrgData_FetchesTeamsAndUsersWithoutEntities(t *testing.T) {
	var mu sync.Mutex
	var entityRequests []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/auth/access_token":
			json.NewEncoder(w).Encode(map[string]interface{}{"ok": true, "accessToken": "tok", "expiresIn": 3600})
		case r.URL.Path == "/blueprints":
			json.NewEncoder(w).Encode(map[string]interface{}{"ok": true, "blueprints": []map[string]interface{}{{"identifier": "service"}}})
		case strings.HasPrefix(r.URL.Path, "/blueprints/service/entities"):
			mu.Lock()
			entityRequests = append(entityRequests, r.URL.Path)
			mu.Unlock()
			json.NewEncoder(w).Encode(map[string]interface{}{"ok": true, "entities": []interface{}{}, "count": 0})
		case r.URL.Path == "/teams":
			json.NewEncoder(w).Encode(map[string]interface{}{"ok": true, "teams": []map[string]interface{}{{"name": "Backend"}}})
		case r.URL.Path == "/users":
			json.NewEncoder(w).Encode(map[string]interface{}{"ok": true, "users": []map[string]interface{}{{"email": "a@example.com"}}})
		default:
			json.NewEncoder(w).Encode(map[string]interface{}{"ok": true})
		}
	}))
	defer server.Close()

	client := api.NewClient(api.ClientOpts{ClientID: "id", ClientSecret: "secret", APIURL: server.URL})
	data, err := collectOrgData(context.Background(), client, nil)
	if err != nil {
		t.Fatalf("collectOrgData error: %v", err)
	}
	if len(data.Teams) != 1 || len(data.Users) != 1 {
		t.Errorf("expected 1 team and 1 user, got %d teams and %d users", len(data.Teams), len(data.Users))
	}
	if len(entityRequests) != 0 {
		t.Errorf("blueprint entities must not be fetched unless included, requested %v", entityRequests)
	}
}
