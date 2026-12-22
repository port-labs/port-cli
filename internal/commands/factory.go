package commands

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/term"
	"github.com/cli/browser"
	"github.com/port-labs/port-cli/internal/api"
	"github.com/port-labs/port-cli/internal/auth"
	"github.com/port-labs/port-cli/internal/config"
	"github.com/port-labs/port-cli/internal/modules/factory"
	"github.com/port-labs/port-cli/internal/modules/factory/settings"
	"github.com/port-labs/port-cli/internal/modules/factory/theme"
	"github.com/port-labs/port-cli/internal/modules/factory/ui"
	"github.com/spf13/cobra"
)

const experimentalWarning = "Warning: This is an experimental feature"

var errDashboardNeedsTTY = errors.New("the factory dashboard needs a terminal: run it in one, or use --web to open it in your browser")

// Replaced in tests.
var (
	openInBrowser      = browser.OpenURL
	hasFactoryTerminal = func() bool { return IsInteractive() && term.IsTerminal(os.Stdout.Fd()) }
)

// RegisterFactory registers the experimental factory command group.
func RegisterFactory(rootCmd *cobra.Command) {
	factoryCmd := &cobra.Command{
		Use:   "factory",
		Short: "Work with Port's Software Factory (experimental)",
		Long: `Work with Port's Software Factory.

` + experimentalWarning + `. It may change or be removed in any release.`,
	}
	factoryCmd.AddCommand(registerFactoryDashboard())
	rootCmd.AddCommand(factoryCmd)
}

type dashboardOptions struct {
	org    string
	asUser string
	theme  string
	web    bool
}

func registerFactoryDashboard() *cobra.Command {
	var opts dashboardOptions

	cmd := &cobra.Command{
		Use:     "dashboard",
		Aliases: []string{"dash"},
		Short:   "Browse and act on factory work items in the terminal",
		Long: `Browse and act on Software Factory work items in the terminal: answer inputs, retry, take over and cancel.

"My work" shows the signed-in user's work items, so log in with port auth login. Client credentials work only
if they act as a user, or together with --user.

` + experimentalWarning + `. It may change or be removed in any release.`,
		Example: `  port factory dashboard
  port factory dash --web`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runFactoryDashboard(cmd, opts)
		},
	}

	cmd.Flags().StringVar(&opts.org, "org", "", "Organization name (uses default if not specified)")
	cmd.Flags().StringVar(&opts.asUser, "user", "", "Show another user's work, by user identifier (usually their email)")
	cmd.Flags().StringVar(&opts.theme, "theme", "", "Color theme: port (default), classic, or one from factory.toml")
	cmd.Flags().BoolVar(&opts.web, "web", false, "Open Port Factory in the browser instead")
	cmd.MarkFlagsMutuallyExclusive("web", "user")
	cmd.MarkFlagsMutuallyExclusive("web", "theme")
	return cmd
}

func runFactoryDashboard(cmd *cobra.Command, opts dashboardOptions) error {
	configManager, useOrg, orgConfig, err := resolveCommandOrg(cmd, opts.org)
	if err != nil {
		return err
	}
	if orgConfig.APIURL == "" {
		orgConfig.APIURL = api.DefaultAPIURL
	}

	if opts.web {
		return openFactoryInBrowser(cmd, configManager, useOrg, orgConfig.APIURL)
	}
	if !hasFactoryTerminal() {
		return errDashboardNeedsTTY
	}

	factorySettings, err := settings.Load(settings.Path(configManager.ConfigPath()))
	if err != nil {
		return err
	}
	if opts.theme != "" {
		factorySettings.Theme = opts.theme
	}
	dark := lipgloss.HasDarkBackground(os.Stdin, os.Stdout)
	palette, err := theme.Resolve(factorySettings.Theme, factorySettings.Themes, dark)
	if err != nil {
		return err
	}

	client, err := newFactoryClient(cmd.Context(), configManager, useOrg, orgConfig)
	if err != nil {
		return err
	}

	programOpts := []tea.ProgramOption{tea.WithContext(cmd.Context())}
	if GetGlobalFlags(cmd.Context()).NoColor {
		programOpts = append(programOpts, tea.WithColorProfile(colorprofile.ASCII))
	}
	// The opener's own output would garble the screen.
	browser.Stdout, browser.Stderr = io.Discard, io.Discard
	model := ui.New(ui.Options{
		Service:  factory.NewService(client, orgConfig.APIURL),
		AsUser:   opts.asUser,
		DarkMode: dark,
		Theme:    palette,
	})
	if _, err := tea.NewProgram(model, programOpts...).Run(); err != nil {
		return fmt.Errorf("factory dashboard: %w", err)
	}
	return nil
}

// newFactoryClient's client keeps renewing the login, since the dashboard can stay open longer than a token lasts.
func newFactoryClient(ctx context.Context, configManager *config.ConfigManager, org string, orgConfig *config.OrganizationConfig) (*api.Client, error) {
	hasCredentials := orgConfig.ClientID != "" && orgConfig.ClientSecret != ""
	// Report a missing login here, not inside the full-screen UI.
	token, err := configManager.GetOrRefreshToken(ctx, org)
	var renewToken func(context.Context) (*auth.Token, error)
	switch {
	case err == nil:
		// Never falls back to the client credentials, which would act as someone else mid-session.
		renewToken = func(ctx context.Context) (*auth.Token, error) {
			renewed, err := configManager.GetOrRefreshToken(ctx, org)
			if err != nil {
				return nil, fmt.Errorf("couldn't renew the login, run `%s` if this continues: %w", config.CmdAuthLogin, err)
			}
			return renewed, nil
		}
	case !config.ShouldIgnoreGetOrRefreshTokenError(err):
		return nil, err
	case !hasCredentials:
		return nil, fmt.Errorf("not logged in to Port, run `%s`: %w", config.CmdAuthLogin, err)
	default:
		token = nil // an expiring login can come back along with the error
	}
	return api.NewClient(api.ClientOpts{
		Token:        token,
		RenewToken:   renewToken,
		ClientID:     orgConfig.ClientID,
		ClientSecret: orgConfig.ClientSecret,
		APIURL:       orgConfig.APIURL,
		Timeout:      30 * time.Second,
	}), nil
}

func openFactoryInBrowser(cmd *cobra.Command, configManager *config.ConfigManager, org, apiURL string) error {
	// The browser may be signed in to another org, so name the CLI's when its login is known.
	orgID := ""
	if token, err := configManager.GetToken(org); err == nil {
		orgID = token.Claims.OrgId
	}
	target, err := factory.WebURL(factory.HomeURL(apiURL, orgID))
	if err != nil {
		return err
	}
	if !GetGlobalFlags(cmd.Context()).Quiet {
		fmt.Fprintln(cmd.ErrOrStderr(), experimentalWarning)
		fmt.Fprintf(cmd.ErrOrStderr(), "Opening %s in your browser\n", target)
	}
	if err := openInBrowser(target); err != nil {
		return fmt.Errorf("failed to open %s: %w", target, err)
	}
	return nil
}
