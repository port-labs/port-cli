package factory

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/port-labs/port-cli/internal/api"
	"github.com/port-labs/port-cli/internal/auth"
	"github.com/port-labs/port-cli/internal/config"
)

const testOrg = "acme"

func storeLogin(t *testing.T, manager *config.ConfigManager, token auth.Token, expiresIn time.Duration) {
	t.Helper()
	token.Claims.Expiry = time.Now().Add(expiresIn)
	if err := manager.StoreToken(testOrg, &token); err != nil {
		t.Fatalf("store token: %v", err)
	}
}

func newTestManager(t *testing.T) *config.ConfigManager {
	t.Helper()
	t.Setenv("PORT_NO_ENV_FILE", "1")
	return config.NewConfigManager(filepath.Join(t.TempDir(), "config.yaml"))
}

// newTestClient is logged in, without client credentials.
func newTestClient(t *testing.T, url string) *Client {
	t.Helper()
	manager := newTestManager(t)
	storeLogin(t, manager, auth.Token{Token: "login"}, time.Hour)
	c, err := NewClient(manager, testOrg, config.OrganizationConfig{APIURL: url})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func get(c *Client) error { return c.Do(context.Background(), http.MethodGet, "/x", nil, nil) }

func post(c *Client) error {
	return c.Do(context.Background(), http.MethodPost, "/x", struct{}{}, nil)
}

func TestClientPicksTheLoginThenClientCredentials(t *testing.T) {
	var sent string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/auth/access_token" {
			_, _ = w.Write([]byte(`{"accessToken":"credentials","expiresIn":3600}`))
			return
		}
		sent = r.Header.Get("Authorization")
	}))
	defer srv.Close()
	withCredentials := config.OrganizationConfig{APIURL: srv.URL, ClientID: "id", ClientSecret: "secret"}
	loginOnly := config.OrganizationConfig{APIURL: srv.URL}

	for name, tt := range map[string]struct {
		expiresIn time.Duration
		org       config.OrganizationConfig
		want      string
	}{
		"the login wins over client credentials":           {time.Hour, withCredentials, "Bearer login"},
		"no login uses client credentials":                 {0, withCredentials, "Bearer credentials"},
		"an expired login uses client credentials":         {-time.Hour, withCredentials, "Bearer credentials"},
		"no login and no client credentials is an error":   {0, loginOnly, ""},
		"an expired login without credentials is an error": {-time.Hour, loginOnly, ""},
	} {
		t.Run(name, func(t *testing.T) {
			sent = ""
			manager := newTestManager(t)
			if tt.expiresIn != 0 {
				storeLogin(t, manager, auth.Token{Token: "login"}, tt.expiresIn)
			}
			c, err := NewClient(manager, testOrg, tt.org)
			if err != nil {
				t.Fatalf("NewClient: %v", err)
			}
			err = get(c)
			if tt.want == "" {
				if err == nil || !strings.Contains(err.Error(), "port auth login") {
					t.Errorf("err = %v, want one naming port auth login", err)
				}
			} else if err != nil {
				t.Errorf("Do: %v", err)
			}
			if sent != tt.want {
				t.Errorf("Authorization = %q, want %q", sent, tt.want)
			}
		})
	}
}

func TestClientRenewsTheLoginDuringASession(t *testing.T) {
	refresh := auth.RefreshAccessToken
	t.Cleanup(func() { auth.RefreshAccessToken = refresh })

	var sent []string
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		sent = append(sent, r.Header.Get("Authorization"))
	}))
	defer srv.Close()
	c := newTestClient(t, srv.URL)
	if err := get(c); err != nil {
		t.Fatal(err)
	}

	storeLogin(t, c.manager, auth.Token{Token: "login", RefreshToken: "r", AuthBaseURL: "https://auth.example.com"}, time.Minute)
	auth.RefreshAccessToken = func(context.Context, string, string) (*auth.Token, error) {
		return &auth.Token{Token: "renewed", Claims: auth.Claims{Expiry: time.Now().Add(time.Hour)}}, nil
	}
	if err := get(c); err != nil {
		t.Fatal(err)
	}
	if len(sent) != 2 || sent[0] != "Bearer login" || sent[1] != "Bearer renewed" {
		t.Errorf("authorization headers = %v", sent)
	}

	storeLogin(t, c.manager, auth.Token{Token: "old", RefreshToken: "r", AuthBaseURL: "https://auth.example.com"}, time.Minute)
	auth.RefreshAccessToken = func(context.Context, string, string) (*auth.Token, error) { return nil, auth.ErrInvalidGrant }
	if err := get(c); !errors.Is(err, auth.ErrInvalidGrant) || len(sent) != 2 {
		t.Errorf("err = %v after %d requests, want invalid_grant and no third request", err, len(sent))
	}
}

func TestDoReturnsAShortErrorAndNeverRepeatsARequest(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		http.Error(w, `{"error":"unavailable","message":"not now"}`, http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	err := post(newTestClient(t, srv.URL))
	var apiErr *api.APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusServiceUnavailable || apiErr.Code != "unavailable" {
		t.Fatalf("got %#v", err)
	}
	if err.Error() != "port api 503: not now" {
		t.Errorf("error = %q", err)
	}
	if hits.Load() != 1 {
		t.Errorf("the request was sent %d times", hits.Load())
	}
}

func TestDoNeverRepeatsARequestAfterADroppedConnection(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		hits.Add(1)
		panic(http.ErrAbortHandler)
	}))
	defer srv.Close()

	if err := post(newTestClient(t, srv.URL)); err == nil {
		t.Error("want the network error")
	}
	if hits.Load() != 1 {
		t.Errorf("the request was sent %d times", hits.Load())
	}
}

func TestClientDoesNotFollowRedirects(t *testing.T) {
	var otherHits atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { otherHits.Add(1) }))
	defer other.Close()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL, http.StatusTemporaryRedirect)
	}))
	defer srv.Close()

	credentials, err := NewClient(newTestManager(t), testOrg, config.OrganizationConfig{APIURL: srv.URL, ClientID: "id", ClientSecret: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]*Client{"login": newTestClient(t, srv.URL), "client credentials": credentials} {
		if err := post(c); err == nil || !strings.Contains(err.Error(), "redirect") {
			t.Errorf("%s: err = %v, want the redirect refused", name, err)
		}
	}
	if otherHits.Load() != 0 {
		t.Error("the redirect target was contacted")
	}
}

func TestNewClientValidatesAPIURL(t *testing.T) {
	for url, ok := range map[string]bool{
		"https://api.getport.io/v1": true,
		"http://localhost:3000/v1":  true,
		"http://127.0.0.1:3000":     true,
		"http://api.getport.io/v1":  false,
		"ftp://api.getport.io":      false,
		"api.getport.io/v1":         false,
		"":                          false,
	} {
		_, err := NewClient(newTestManager(t), testOrg, config.OrganizationConfig{APIURL: url})
		if (err == nil) != ok {
			t.Errorf("NewClient(%q) error = %v, want ok=%v", url, err, ok)
		}
	}
}
