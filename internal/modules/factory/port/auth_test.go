package port

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/port-labs/port-cli/internal/auth"
	"github.com/port-labs/port-cli/internal/config"
)

const testOrg = "acme"

// newLogin stores a login expiring in expiresIn, or none when it's zero.
func newLogin(t *testing.T, expiresIn time.Duration) *config.ConfigManager {
	t.Helper()
	t.Setenv("PORT_NO_ENV_FILE", "1")
	manager := config.NewConfigManager(filepath.Join(t.TempDir(), "config.yaml"))
	if expiresIn != 0 {
		token := &auth.Token{Token: "login-token", Claims: auth.Claims{Expiry: time.Now().Add(expiresIn)}}
		if err := manager.StoreToken(testOrg, token); err != nil {
			t.Fatalf("store token: %v", err)
		}
	}
	return manager
}

func newCredentialsServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/auth/access_token" {
			t.Errorf("unexpected request to %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(`{"accessToken":"credentials-token"}`))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestTokenSourcePicksTheLoginThenClientCredentials(t *testing.T) {
	srv := newCredentialsServer(t)
	withCredentials := config.OrganizationConfig{APIURL: srv.URL, ClientID: "id", ClientSecret: "secret"}
	loginOnly := config.OrganizationConfig{APIURL: srv.URL}

	for name, tt := range map[string]struct {
		expiresIn time.Duration
		org       config.OrganizationConfig
		want      string
	}{
		"the login wins over client credentials":           {time.Hour, withCredentials, "login-token"},
		"no login uses client credentials":                 {0, withCredentials, "credentials-token"},
		"an expired login uses client credentials":         {-time.Hour, withCredentials, "credentials-token"},
		"a login close to expiry works until it's over":    {time.Minute, loginOnly, "login-token"},
		"no login and no client credentials is an error":   {0, loginOnly, ""},
		"an expired login without credentials is an error": {-time.Hour, loginOnly, ""},
	} {
		t.Run(name, func(t *testing.T) {
			tokens, err := NewTokenSource(newLogin(t, tt.expiresIn), testOrg, tt.org)
			if err != nil {
				t.Fatalf("NewTokenSource: %v", err)
			}
			got, err := tokens.Token(context.Background())
			if tt.want == "" {
				if err == nil || !strings.Contains(err.Error(), "port auth login") {
					t.Fatalf("token = %q, err = %v, want an error naming port auth login", got, err)
				}
				return
			}
			if err != nil || got != tt.want {
				t.Errorf("token = %q, err = %v, want %q", got, err, tt.want)
			}
		})
	}
}

func TestTokenSourceKeepsRejectedRefreshAsAnError(t *testing.T) {
	refresh := auth.RefreshAccessToken
	t.Cleanup(func() { auth.RefreshAccessToken = refresh })
	auth.RefreshAccessToken = func(context.Context, string, string) (*auth.Token, error) { return nil, auth.ErrInvalidGrant }

	manager := newLogin(t, 0)
	expired := &auth.Token{Token: "old", Claims: auth.Claims{Expiry: time.Now().Add(-time.Hour)}, RefreshToken: "r", AuthBaseURL: "https://auth.example.com"}
	if err := manager.StoreToken(testOrg, expired); err != nil {
		t.Fatalf("store token: %v", err)
	}
	srv := newCredentialsServer(t)
	tokens, err := NewTokenSource(manager, testOrg, config.OrganizationConfig{APIURL: srv.URL, ClientID: "id", ClientSecret: "secret"})
	if err != nil {
		t.Fatalf("NewTokenSource: %v", err)
	}
	if got, err := tokens.Token(context.Background()); err == nil {
		t.Errorf("token = %q, want the invalid_grant error, like the other commands", got)
	}
}

func TestNewTokenSourceValidatesAPIURLBeforeSendingTheSecret(t *testing.T) {
	org := config.OrganizationConfig{APIURL: "http://api.getport.io/v1", ClientID: "id", ClientSecret: "secret"}
	if _, err := NewTokenSource(newLogin(t, 0), testOrg, org); err == nil {
		t.Error("client credentials would go over plain http")
	}
}
