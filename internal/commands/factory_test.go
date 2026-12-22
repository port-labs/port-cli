package commands

import (
	"bytes"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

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
	root.PersistentPreRun = func(cmd *cobra.Command, _ []string) {
		cmd.SetContext(WithGlobalFlags(cmd.Context(), GlobalFlags{ConfigFile: configPath}))
	}
	root.SetOut(&bytes.Buffer{})
	root.SetErr(&stderr)
	RegisterFactory(root)
	root.SetArgs(append([]string{"factory"}, args...))
	run.err = root.Execute()
	run.stderr = stderr.String()
	return run
}

func TestFactoryDashboardNeedsTheExperimentalFlag(t *testing.T) {
	for _, args := range [][]string{
		{"dashboard"},
		{"dash", "--web"},
		{"--experimental-factory=false", "dashboard", "--web"},
	} {
		run := runFactory(t, nil, args...)
		if !errors.Is(run.err, errFactoryIsExperimental) {
			t.Errorf("%v: err = %v, want the experimental error", args, run.err)
		}
		if len(run.opened) != 0 {
			t.Errorf("%v: opened %v without the flag", args, run.opened)
		}
	}
}

func TestFactoryDashboardWebOpensTheOrgsFactory(t *testing.T) {
	const acme = "https://app.us.getport.io/org_1234567890abcdef/factory"
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"--experimental-factory", "dashboard", "--web"}, acme},
		{[]string{"--experimental-factory", "dash", "--web"}, acme},
		{[]string{"dash", "--web", "--experimental-factory"}, acme},
		{[]string{"--experimental-factory", "dash", "--web", "--org", "nologin"}, "https://app.getport.io/factory"},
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
	if run := runFactory(t, noBrowser, "--experimental-factory", "dash", "--web"); !errors.Is(run.err, noBrowser) {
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
			run := runFactory(t, nil, append([]string{"--experimental-factory"}, tt.args...)...)
			if run.err == nil || !strings.Contains(run.err.Error(), tt.want) {
				t.Errorf("err = %v, want it to contain %q", run.err, tt.want)
			}
			if len(run.opened) != 0 {
				t.Errorf("opened %v", run.opened)
			}
		})
	}
}
