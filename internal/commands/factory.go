package commands

import (
	"errors"
	"fmt"
	"os"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/term"
	"github.com/cli/browser"
	"github.com/port-labs/port-cli/internal/config"
	"github.com/port-labs/port-cli/internal/modules/factory"
	"github.com/port-labs/port-cli/internal/modules/factory/port"
	"github.com/port-labs/port-cli/internal/modules/factory/settings"
	"github.com/port-labs/port-cli/internal/modules/factory/theme"
	"github.com/port-labs/port-cli/internal/modules/factory/ui"
	"github.com/spf13/cobra"
)

const experimentalFactoryFlag = "experimental-factory"

var (
	errFactoryIsExperimental = errors.New("port factory is experimental and may change or be removed: opt in with --" + experimentalFactoryFlag + ", for example `port factory --" + experimentalFactoryFlag + " dashboard`")
	errDashboardNeedsTTY     = errors.New("the factory dashboard needs a terminal: run it in one, or use --web to open it in your browser")
)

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

These commands are experimental and may change or be removed in any release. Opt in with --` + experimentalFactoryFlag + `.`,
	}
	factoryCmd.PersistentFlags().Bool(experimentalFactoryFlag, false, "Opt in to the experimental factory commands")
	factoryCmd.AddCommand(registerFactoryDashboard())
	rootCmd.AddCommand(factoryCmd)
}

// requireExperimentalFactory is a PreRunE, since a PersistentPreRunE would replace the root command's.
func requireExperimentalFactory(cmd *cobra.Command, _ []string) error {
	enabled, err := cmd.Flags().GetBool(experimentalFactoryFlag)
	if err != nil {
		return err
	}
	if !enabled {
		return errFactoryIsExperimental
	}
	return nil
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
if they act as a user, or together with --user.`,
		Example: `  port factory --experimental-factory dashboard
  port factory --experimental-factory dash --web`,
		Args:    cobra.NoArgs,
		PreRunE: requireExperimentalFactory,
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
	flags := GetGlobalFlags(cmd.Context())
	configManager := config.NewConfigManager(flags.ConfigFile)
	cfg, err := configManager.LoadWithOverrides(flags.ClientID, flags.ClientSecret, flags.APIURL, opts.org)
	if err != nil {
		return fmt.Errorf("failed to load configuration: %w", err)
	}
	useOrg := cfg.GetOrgOrDefault(opts.org)
	orgConfig, err := cfg.GetOrgConfig(useOrg)
	if err != nil {
		return err
	}
	if orgConfig.APIURL == "" {
		orgConfig.APIURL = "https://api.getport.io/v1"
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

	tokens, err := port.NewTokenSource(configManager, useOrg, *orgConfig)
	if err != nil {
		return err
	}
	// Report a missing login here, not inside the full-screen UI.
	if _, err := tokens.Token(cmd.Context()); err != nil {
		return err
	}
	client, err := port.NewClient(orgConfig.APIURL, tokens)
	if err != nil {
		return err
	}

	programOpts := []tea.ProgramOption{tea.WithContext(cmd.Context())}
	if flags.NoColor {
		programOpts = append(programOpts, tea.WithColorProfile(colorprofile.ASCII))
	}
	model := ui.New(ui.Options{
		Service:  factory.NewService(client),
		AsUser:   opts.asUser,
		DarkMode: dark,
		Theme:    palette,
	})
	if _, err := tea.NewProgram(model, programOpts...).Run(); err != nil {
		return fmt.Errorf("factory dashboard: %w", err)
	}
	return nil
}

func openFactoryInBrowser(cmd *cobra.Command, configManager *config.ConfigManager, org, apiURL string) error {
	// The browser may be signed in to another org, so name the CLI's when its login is known.
	orgID := ""
	if token, err := configManager.GetToken(org); err == nil {
		orgID = token.Claims.OrgId
	}
	target, err := factory.HomeURL(apiURL, orgID)
	if err != nil {
		return err
	}
	if !GetGlobalFlags(cmd.Context()).Quiet {
		fmt.Fprintf(cmd.ErrOrStderr(), "Opening %s in your browser\n", target)
	}
	if err := openInBrowser(target); err != nil {
		return fmt.Errorf("failed to open %s: %w", target, err)
	}
	return nil
}
