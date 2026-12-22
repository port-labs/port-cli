package commands

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/port-labs/port-cli/internal/api"
	"github.com/port-labs/port-cli/internal/auth"
	"github.com/port-labs/port-cli/internal/config"
	"github.com/spf13/cobra"
)

type factoryRun struct {
	opened []string
	stderr string
	err    error
}

// runFactory runs the factory command group without a terminal, against a config with a US org "acme" that has a
// login and an EU org "nologin" that has none.
func runFactory(t *testing.T, openErr error, args ...string) factoryRun {
	t.Helper()
	for _, name := range []string{"PORT_CLIENT_ID", "PORT_CLIENT_SECRET", "PORT_API_URL", "PORT_DEFAULT_ORG"} {
		t.Setenv(name, "")
	}
	t.Setenv("PORT_NO_ENV_FILE", "1")

	configPath := filepath.Join(t.TempDir(), "config.yaml")
	manager := config.NewConfigManager(configPath)
	if err := manager.Write(&config.Config{DefaultOrg: "acme", Organizations: map[string]config.OrganizationConfig{
		"acme":    {APIURL: "https://api.us.getport.io/v1"},
		"nologin": {},
	}}); err != nil {
		t.Fatalf("write config: %v", err)
	}
	token := &auth.Token{Token: "tok", Claims: auth.Claims{OrgId: "org_1234567890abcdef", Expiry: time.Now().Add(time.Hour)}}
	if err := manager.StoreToken("acme", token); err != nil {
		t.Fatalf("store token: %v", err)
	}

	var run factoryRun
	originalOpen, originalTerminal := openInBrowser, hasFactoryTerminal
	t.Cleanup(func() { openInBrowser, hasFactoryTerminal = originalOpen, originalTerminal })
	openInBrowser = func(url string) error {
		run.opened = append(run.opened, url)
		return openErr
	}
	hasFactoryTerminal = func() bool { return false }

	var stderr bytes.Buffer
	root := &cobra.Command{Use: "port", SilenceUsage: true, SilenceErrors: true}
	quiet := root.PersistentFlags().Bool("quiet", false, "")
	root.PersistentPreRun = func(cmd *cobra.Command, _ []string) {
		cmd.SetContext(WithGlobalFlags(cmd.Context(), GlobalFlags{ConfigFile: configPath, Quiet: *quiet}))
	}
	root.SetOut(&bytes.Buffer{})
	root.SetErr(&stderr)
	RegisterFactory(root)
	root.SetArgs(append([]string{"factory"}, args...))
	run.err = root.Execute()
	run.stderr = stderr.String()
	return run
}

func TestFactoryDashboardWebWarnsThatItIsExperimental(t *testing.T) {
	run := runFactory(t, nil, "dash", "--web")
	if run.err != nil || !strings.HasPrefix(run.stderr, "Warning: This is an experimental feature\n") {
		t.Errorf("err = %v, stderr = %q, want the warning first", run.err, run.stderr)
	}

	run = runFactory(t, nil, "dash", "--web", "--quiet")
	if run.err != nil || len(run.opened) != 1 {
		t.Errorf("--quiet: err = %v, opened %v, want one URL", run.err, run.opened)
	}
	if run.stderr != "" {
		t.Errorf("--quiet: stderr = %q, want nothing", run.stderr)
	}
}

func TestFactoryDashboardWebOpensTheOrgsFactory(t *testing.T) {
	const acme = "https://app.us.getport.io/org_1234567890abcdef/factory"
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"dashboard", "--web"}, acme},
		{[]string{"dash", "--web"}, acme},
		{[]string{"dash", "--web", "--org", "nologin"}, "https://app.port.io/factory"},
	} {
		run := runFactory(t, nil, tt.args...)
		if run.err != nil {
			t.Fatalf("%v: %v", tt.args, run.err)
		}
		if len(run.opened) != 1 || run.opened[0] != tt.want {
			t.Errorf("%v: opened %v, want %s", tt.args, run.opened, tt.want)
		}
		if !strings.Contains(run.stderr, tt.want) {
			t.Errorf("%v: stderr %q doesn't name the URL", tt.args, run.stderr)
		}
	}
}

func TestFactoryDashboardWebReportsABrowserFailure(t *testing.T) {
	noBrowser := errors.New("no browser")
	if run := runFactory(t, noBrowser, "dash", "--web"); !errors.Is(run.err, noBrowser) {
		t.Errorf("err = %v, want the browser error", run.err)
	}
}

func TestFactoryDashboardRejectsBadUsage(t *testing.T) {
	for name, tt := range map[string]struct {
		args []string
		want string
	}{
		"web with user":  {[]string{"dash", "--web", "--user", "a@b.io"}, "[web user]"},
		"web with theme": {[]string{"dash", "--web", "--theme", "classic"}, "[web theme]"},
		"unknown org":    {[]string{"dash", "--web", "--org", "nope"}, "'nope' not found"},
		"extra argument": {[]string{"dash", "extra"}, "extra"},
		"no terminal":    {[]string{"dash"}, "needs a terminal"},
	} {
		t.Run(name, func(t *testing.T) {
			run := runFactory(t, nil, tt.args...)
			if run.err == nil || !strings.Contains(run.err.Error(), tt.want) {
				t.Errorf("err = %v, want it to contain %q", run.err, tt.want)
			}
			if len(run.opened) != 0 {
				t.Errorf("opened %v", run.opened)
			}
		})
	}
}

func TestFactoryClientPicksTheLoginThenClientCredentials(t *testing.T) {
	t.Setenv("PORT_NO_ENV_FILE", "1")
	refresh := auth.RefreshAccessToken
	t.Cleanup(func() { auth.RefreshAccessToken = refresh })

	var sent string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/auth/access_token" {
			_, _ = w.Write([]byte(`{"accessToken":"credentials","expiresIn":3600}`))
			return
		}
		sent = r.Header.Get("Authorization")
	}))
	defer srv.Close()
	withCredentials := &config.OrganizationConfig{APIURL: srv.URL, ClientID: "id", ClientSecret: "secret"}
	loginOnly := &config.OrganizationConfig{APIURL: srv.URL}

	for name, tt := range map[string]struct {
		expiresIn   time.Duration
		refreshable bool
		refreshErr  error
		org         *config.OrganizationConfig
		want        string
		wantErr     string
	}{
		"the login wins over client credentials":   {expiresIn: time.Hour, org: withCredentials, want: "Bearer login"},
		"an expiring login is renewed":             {expiresIn: time.Minute, refreshable: true, org: loginOnly, want: "Bearer renewed"},
		"no login uses client credentials":         {org: withCredentials, want: "Bearer credentials"},
		"an expired login uses client credentials": {expiresIn: -time.Hour, org: withCredentials, want: "Bearer credentials"},
		"no login and no client credentials":       {org: loginOnly, wantErr: "port auth login"},
		"an expired login without credentials":     {expiresIn: -time.Hour, org: loginOnly, wantErr: "port auth login"},
		"a rejected login never falls back":        {expiresIn: time.Minute, refreshable: true, refreshErr: auth.ErrInvalidGrant, org: withCredentials, wantErr: "invalid_grant"},
	} {
		t.Run(name, func(t *testing.T) {
			sent = ""
			manager := config.NewConfigManager(filepath.Join(t.TempDir(), "config.yaml"))
			if tt.expiresIn != 0 {
				token := &auth.Token{Token: "login", Claims: auth.Claims{Expiry: time.Now().Add(tt.expiresIn)}}
				if tt.refreshable {
					token.RefreshToken, token.AuthBaseURL = "r", "https://auth.example.com"
				}
				if err := manager.StoreToken("acme", token); err != nil {
					t.Fatalf("store token: %v", err)
				}
			}
			auth.RefreshAccessToken = func(context.Context, string, string) (*auth.Token, error) {
				if tt.refreshErr != nil {
					return nil, tt.refreshErr
				}
				return &auth.Token{Token: "renewed", Claims: auth.Claims{Expiry: time.Now().Add(time.Hour)}}, nil
			}

			client, err := newFactoryClient(context.Background(), manager, "acme", tt.org)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("err = %v, want it to contain %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("newFactoryClient: %v", err)
			}
			if err := client.RequestOnce(context.Background(), api.RequestParams{Method: "GET", Endpoint: "/x"}, nil); err != nil {
				t.Fatalf("request: %v", err)
			}
			if sent != tt.want {
				t.Errorf("Authorization = %q, want %q", sent, tt.want)
			}
		})
	}
}

func TestFactoryClientKeepsTheLoginsIdentity(t *testing.T) {
	t.Setenv("PORT_NO_ENV_FILE", "1")
	refresh := auth.RefreshAccessToken
	t.Cleanup(func() { auth.RefreshAccessToken = refresh })
	calls := 0
	auth.RefreshAccessToken = func(context.Context, string, string) (*auth.Token, error) {
		if calls++; calls > 1 {
			return nil, errors.New("auth0 is down")
		}
		// Already due for renewal, so the first request renews it again.
		return &auth.Token{Token: "login", RefreshToken: "r", AuthBaseURL: "https://auth.example.com", Claims: auth.Claims{Expiry: time.Now().Add(time.Minute)}}, nil
	}
	requests := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		requests++
		_, _ = w.Write([]byte(`{"accessToken":"credentials","expiresIn":3600}`))
	}))
	defer srv.Close()

	manager := config.NewConfigManager(filepath.Join(t.TempDir(), "config.yaml"))
	expiring := &auth.Token{Token: "old", RefreshToken: "r", AuthBaseURL: "https://auth.example.com", Claims: auth.Claims{Expiry: time.Now().Add(time.Minute)}}
	if err := manager.StoreToken("acme", expiring); err != nil {
		t.Fatal(err)
	}
	client, err := newFactoryClient(context.Background(), manager, "acme", &config.OrganizationConfig{APIURL: srv.URL, ClientID: "id", ClientSecret: "secret"})
	if err != nil {
		t.Fatal(err)
	}
	err = client.RequestOnce(context.Background(), api.RequestParams{Method: "GET", Endpoint: "/x"}, nil)
	if err == nil || !strings.Contains(err.Error(), "auth0 is down") || requests != 0 {
		t.Errorf("err = %v after %d requests, want the renewal error and nothing sent", err, requests)
	}
}

func TestFactoryDashboardWebOnlyOpensHTTP(t *testing.T) {
	var cmd cobra.Command
	cmd.SetContext(WithGlobalFlags(context.Background(), GlobalFlags{Quiet: true}))
	original := openInBrowser
	t.Cleanup(func() { openInBrowser = original })
	openInBrowser = func(url string) error { t.Errorf("opened %s", url); return nil }
	manager := config.NewConfigManager(filepath.Join(t.TempDir(), "config.yaml"))
	if err := openFactoryInBrowser(&cmd, manager, "acme", "file:///tmp/x"); err == nil {
		t.Error("want an error for a file URL")
	}
}
