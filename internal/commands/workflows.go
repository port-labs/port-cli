package commands

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/port-labs/port-cli/internal/api"
	"github.com/port-labs/port-cli/internal/config"
	"github.com/spf13/cobra"
)

// newWorkflowClient builds an API client for the organization selected by --org.
func newWorkflowClient(cmd *cobra.Command, org string) (*api.Client, error) {
	flags := GetGlobalFlags(cmd.Context())
	configManager := config.NewConfigManager(flags.ConfigFile)

	cfg, err := configManager.LoadWithOverrides(flags.ClientID, flags.ClientSecret, flags.APIURL, org)
	if err != nil {
		return nil, fmt.Errorf("failed to load configuration: %w", err)
	}

	useOrg := cfg.GetOrgOrDefault(org)
	orgConfig, err := cfg.GetOrgConfig(useOrg)
	if err != nil {
		return nil, err
	}
	token, err := getOrRefreshCommandToken(cmd, configManager, useOrg)
	if err != nil {
		return nil, err
	}
	return api.NewClient(api.ClientOpts{
		Token:        token,
		ClientID:     orgConfig.ClientID,
		ClientSecret: orgConfig.ClientSecret,
		APIURL:       orgConfig.APIURL,
		Timeout:      0,
	}), nil
}

// registerWorkflowsGroup registers the workflows command group.
func registerWorkflowsGroup() *cobra.Command {
	workflowsCmd := &cobra.Command{
		Use:   "workflows",
		Short: "Workflow operations",
	}

	nodesCmd := &cobra.Command{
		Use:   "nodes",
		Short: "Workflow node operations",
	}
	nodesCmd.AddCommand(registerWorkflowNodeGet())

	triggersCmd := &cobra.Command{
		Use:   "triggers",
		Short: "Workflow trigger operations",
	}
	triggersCmd.AddCommand(registerWorkflowTriggerList())

	runsCmd := &cobra.Command{
		Use:   "runs",
		Short: "Workflow run operations",
	}
	runsCmd.AddCommand(registerWorkflowRunList())
	runsCmd.AddCommand(registerWorkflowRunGet())
	runsCmd.AddCommand(registerWorkflowRunLogs())

	workflowsCmd.AddCommand(registerWorkflowList())
	workflowsCmd.AddCommand(registerWorkflowGet())
	workflowsCmd.AddCommand(nodesCmd)
	workflowsCmd.AddCommand(triggersCmd)
	workflowsCmd.AddCommand(runsCmd)

	return workflowsCmd
}

// registerWorkflowList registers the workflow list command.
func registerWorkflowList() *cobra.Command {
	var org, format string
	var includeDeleted bool

	cmd := &cobra.Command{
		Use:   "list",
		Short: "List all workflows",
		Example: ` # list all workflows
port api workflows list

# include deleted workflows
port api workflows list --include-deleted

# print as YAML
port api workflows list --format yaml

# list the workflows of another organization
port api workflows list --org my-org`,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := newWorkflowClient(cmd, org)
			if err != nil {
				return err
			}
			defer client.Close()

			result, err := client.GetWorkflows(cmd.Context(), includeDeleted)
			if err != nil {
				return fmt.Errorf("failed to list workflows: %w", err)
			}

			return formatOutput(result, format)
		},
	}

	cmd.Flags().BoolVar(&includeDeleted, "include-deleted", false, "Include deleted workflows")
	cmd.Flags().StringVar(&org, "org", "", "Organization name (uses default if not specified)")
	cmd.Flags().StringVarP(&format, "format", "f", "json", "Output format: json, yaml")

	return cmd
}

// registerWorkflowGet registers the workflow get command.
func registerWorkflowGet() *cobra.Command {
	var org, format string

	cmd := &cobra.Command{
		Use:   "get <workflow-id>",
		Short: "Get a specific workflow",
		Args:  cobra.ExactArgs(1),
		Example: ` # get a workflow
port api workflows get my_workflow

# print as YAML
port api workflows get my_workflow --format yaml

# get a workflow of another organization
port api workflows get my_workflow --org my-org`,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := newWorkflowClient(cmd, org)
			if err != nil {
				return err
			}
			defer client.Close()

			result, err := client.GetWorkflow(cmd.Context(), args[0])
			if err != nil {
				return fmt.Errorf("failed to get workflow: %w", err)
			}

			return formatOutput(result, format)
		},
	}

	cmd.Flags().StringVar(&org, "org", "", "Organization name (uses default if not specified)")
	cmd.Flags().StringVarP(&format, "format", "f", "json", "Output format: json, yaml")

	return cmd
}

// registerWorkflowNodeGet registers the workflow node get command.
func registerWorkflowNodeGet() *cobra.Command {
	var org, format string

	cmd := &cobra.Command{
		Use:   "get <workflow-id> <node-id>",
		Short: "Get a specific node of a workflow",
		Args:  cobra.ExactArgs(2),
		Example: ` # get a workflow node
port api workflows nodes get my_workflow my_node

# print as YAML
port api workflows nodes get my_workflow my_node --format yaml

# get a workflow node of another organization
port api workflows nodes get my_workflow my_node --org my-org`,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := newWorkflowClient(cmd, org)
			if err != nil {
				return err
			}
			defer client.Close()

			result, err := client.GetWorkflowNode(cmd.Context(), args[0], args[1])
			if err != nil {
				return fmt.Errorf("failed to get workflow node: %w", err)
			}

			return formatOutput(result, format)
		},
	}

	cmd.Flags().StringVar(&org, "org", "", "Organization name (uses default if not specified)")
	cmd.Flags().StringVarP(&format, "format", "f", "json", "Output format: json, yaml")

	return cmd
}

// registerWorkflowTriggerList registers the workflow triggers list command.
func registerWorkflowTriggerList() *cobra.Command {
	var org, format, blueprint, entity string
	var includeNonExecutable bool

	cmd := &cobra.Command{
		Use:   "list",
		Short: "List the self-service workflow triggers you can run",
		Args:  cobra.NoArgs,
		Example: ` # list the self-service triggers you can run
port api workflows triggers list

# list the triggers you can run on one entity
port api workflows triggers list --blueprint service --entity payments

# also list the triggers you can't run, each with "permitted"
port api workflows triggers list --include-non-executable

# print as YAML
port api workflows triggers list --format yaml

# list the triggers of another organization
port api workflows triggers list --org my-org`,
		RunE: func(cmd *cobra.Command, args []string) error {
			for flagName, value := range map[string]string{"blueprint": blueprint, "entity": entity} {
				if cmd.Flags().Changed(flagName) && value == "" {
					return fmt.Errorf("invalid value for --%s: it must not be empty", flagName)
				}
			}

			client, err := newWorkflowClient(cmd, org)
			if err != nil {
				return err
			}
			defer client.Close()

			var entityFilter *api.WorkflowTriggerEntityFilter
			if blueprint != "" {
				entityFilter = &api.WorkflowTriggerEntityFilter{BlueprintIdentifier: blueprint, EntityIdentifier: entity}
			}

			result, err := client.GetWorkflowSelfServiceTriggers(cmd.Context(), entityFilter, includeNonExecutable)
			if err != nil {
				return fmt.Errorf("failed to list workflow triggers: %w", err)
			}

			return formatOutput(result, format)
		},
	}

	cmd.Flags().StringVar(&blueprint, "blueprint", "", "Blueprint of the entity to list triggers for (requires --entity)")
	cmd.Flags().StringVar(&entity, "entity", "", "Entity to list triggers for (requires --blueprint)")
	// The API ignores one of the two identifiers without the other.
	cmd.MarkFlagsRequiredTogether("blueprint", "entity")
	cmd.Flags().BoolVar(&includeNonExecutable, "include-non-executable", false, "Also list the triggers you can't run, each with \"permitted\"")
	cmd.Flags().StringVar(&org, "org", "", "Organization name (uses default if not specified)")
	cmd.Flags().StringVarP(&format, "format", "f", "json", "Output format: json, yaml")

	return cmd
}

// maxWorkflowRunsPerPage is the most runs the API returns in one page.
const maxWorkflowRunsPerPage = 1000

var (
	workflowRunStatuses = []string{"COMPLETED", "IN_PROGRESS", "CANCELLING", "WAITING_FOR_INPUT"}
	workflowRunResults  = []string{"SUCCESS", "FAILED", "CANCELLED"}
	workflowRunSources  = []string{"UI", "API", "EVENT", "TEST", "MCP", "WORKFLOW"}
)

// parseDateTimeFlag parses an optional RFC 3339 date-time flag; an empty value is the zero time.
func parseDateTimeFlag(flagName, value string) (time.Time, error) {
	if value == "" {
		return time.Time{}, nil
	}
	parsed, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return time.Time{}, fmt.Errorf("invalid value for %s: %s. Expected an RFC 3339 date-time, e.g. 2026-12-01T00:00:00Z", flagName, value)
	}
	return parsed, nil
}

// registerWorkflowRunList registers the workflow runs list command.
func registerWorkflowRunList() *cobra.Command {
	var org, format, createdBy, createdAfter, createdBefore string
	var workflows, statuses, results, sources []string
	var excludeNodeRuns bool
	var limit int

	cmd := &cobra.Command{
		Use:   "list",
		Short: "List workflow runs, newest first",
		Long: `List workflow runs, newest first.

--workflow, --status, --result and --source take several values, repeated or comma-separated.
--created-after and --created-before take RFC 3339 date-times and are sent in UTC.
--limit (default 50) is reached by following the API's next token across pages.`,
		Args: cobra.NoArgs,
		Example: ` # list the 50 most recent workflow runs
port api workflows runs list

# list the failed runs of one workflow since a date
port api workflows runs list --workflow deploy --result FAILED --created-after 2026-12-01T00:00:00Z

# list the runs waiting for input
port api workflows runs list --status WAITING_FOR_INPUT

# list the 200 most recent runs without their node runs
port api workflows runs list --limit 200 --exclude-node-runs

# print as YAML
port api workflows runs list --format yaml

# list the runs of another organization
port api workflows runs list --org my-org`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if limit <= 0 {
				return fmt.Errorf("invalid value for --limit: %d. It must be a positive number", limit)
			}
			for _, flag := range []struct {
				name   string
				values []string
			}{
				{"workflow", workflows},
				{"status", statuses},
				{"result", results},
				{"source", sources},
			} {
				// "--status ''" parses to no values and "--workflow a,,b" to an empty one.
				if cmd.Flags().Changed(flag.name) && (len(flag.values) == 0 || slices.Contains(flag.values, "")) {
					return fmt.Errorf("invalid value for --%s: it must not be empty", flag.name)
				}
			}
			if cmd.Flags().Changed("created-by") && createdBy == "" {
				return fmt.Errorf("invalid value for --created-by: it must not be empty")
			}
			for _, flag := range []struct {
				name    string
				values  []string
				allowed []string
			}{
				{"--status", statuses, workflowRunStatuses},
				{"--result", results, workflowRunResults},
				{"--source", sources, workflowRunSources},
			} {
				for _, value := range flag.values {
					if err := validateStringEnum(flag.name, value, flag.allowed); err != nil {
						return err
					}
				}
			}
			query := api.WorkflowRunsQuery{
				WorkflowIdentifiers: workflows,
				Statuses:            statuses,
				Results:             results,
				Sources:             sources,
				CreatedBy:           createdBy,
				ExcludeNodeRuns:     excludeNodeRuns,
			}
			var err error
			if query.CreatedAfter, err = parseDateTimeFlag("--created-after", createdAfter); err != nil {
				return err
			}
			if query.CreatedBefore, err = parseDateTimeFlag("--created-before", createdBefore); err != nil {
				return err
			}

			client, err := newWorkflowClient(cmd, org)
			if err != nil {
				return err
			}
			defer client.Close()

			result, err := collectWorkflowRuns(cmd.Context(), client, query, limit)
			if err != nil {
				return fmt.Errorf("failed to list workflow runs: %w", err)
			}

			return formatOutput(result, format)
		},
	}

	cmd.Flags().StringSliceVar(&workflows, "workflow", nil, "Only runs of these workflows (repeatable or comma-separated)")
	cmd.Flags().StringSliceVar(&statuses, "status", nil, "Only runs with these statuses: "+strings.Join(workflowRunStatuses, ", ")+" (repeatable or comma-separated)")
	cmd.Flags().StringSliceVar(&results, "result", nil, "Only runs with these results: "+strings.Join(workflowRunResults, ", ")+" (repeatable or comma-separated)")
	cmd.Flags().StringSliceVar(&sources, "source", nil, "Only runs started from these sources: "+strings.Join(workflowRunSources, ", ")+" (repeatable or comma-separated)")
	cmd.Flags().StringVar(&createdBy, "created-by", "", "Only runs started by this user")
	cmd.Flags().StringVar(&createdAfter, "created-after", "", "Only runs created after this RFC 3339 date-time, e.g. 2026-12-01T00:00:00Z")
	cmd.Flags().StringVar(&createdBefore, "created-before", "", "Only runs created before this RFC 3339 date-time, e.g. 2026-12-09T00:00:00Z")
	cmd.Flags().BoolVar(&excludeNodeRuns, "exclude-node-runs", false, "Leave out the node runs of each run")
	cmd.Flags().IntVar(&limit, "limit", 50, "Maximum number of runs to list")
	cmd.Flags().StringVar(&org, "org", "", "Organization name (uses default if not specified)")
	cmd.Flags().StringVarP(&format, "format", "f", "json", "Output format: json, yaml")

	return cmd
}

// collectWorkflowRuns follows the API's next token until it has limit runs or the last page.
func collectWorkflowRuns(ctx context.Context, client *api.Client, query api.WorkflowRunsQuery, limit int) ([]api.WorkflowRun, error) {
	runs := []api.WorkflowRun{}
	next := ""
	for len(runs) < limit {
		page, err := client.GetWorkflowRuns(ctx, query, min(limit-len(runs), maxWorkflowRunsPerPage), next)
		if err != nil {
			return nil, err
		}
		runs = append(runs, page.Runs...)
		// An empty page with a next token would otherwise loop forever.
		if page.Next == "" || len(page.Runs) == 0 {
			break
		}
		next = page.Next
	}
	if len(runs) > limit {
		runs = runs[:limit]
	}
	return runs, nil
}

// registerWorkflowRunGet registers the workflow runs get command.
func registerWorkflowRunGet() *cobra.Command {
	var org, format string

	cmd := &cobra.Command{
		Use:   "get <run-id>",
		Short: "Get a specific workflow run",
		Args:  cobra.ExactArgs(1),
		Example: ` # get a workflow run
port api workflows runs get wfr_0123456789abcdef

# print as YAML
port api workflows runs get wfr_0123456789abcdef --format yaml

# get a workflow run of another organization
port api workflows runs get wfr_0123456789abcdef --org my-org`,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := newWorkflowClient(cmd, org)
			if err != nil {
				return err
			}
			defer client.Close()

			result, err := client.GetWorkflowRun(cmd.Context(), args[0])
			if err != nil {
				return fmt.Errorf("failed to get workflow run: %w", err)
			}

			return formatOutput(result, format)
		},
	}

	cmd.Flags().StringVar(&org, "org", "", "Organization name (uses default if not specified)")
	cmd.Flags().StringVarP(&format, "format", "f", "json", "Output format: json, yaml")

	return cmd
}

// registerWorkflowRunLogs registers the workflow runs logs command.
func registerWorkflowRunLogs() *cobra.Command {
	var org, format string

	cmd := &cobra.Command{
		Use:   "logs <run-id>",
		Short: "Get the logs of a workflow run, grouped by node run",
		Args:  cobra.ExactArgs(1),
		Example: ` # get the logs of a workflow run
port api workflows runs logs wfr_0123456789abcdef

# print as YAML
port api workflows runs logs wfr_0123456789abcdef --format yaml

# get the logs of a workflow run of another organization
port api workflows runs logs wfr_0123456789abcdef --org my-org

# print only the log messages
port api workflows runs logs wfr_0123456789abcdef | jq -r '.[].logs[].message'`,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := newWorkflowClient(cmd, org)
			if err != nil {
				return err
			}
			defer client.Close()

			result, err := client.GetWorkflowRunLogs(cmd.Context(), args[0])
			if err != nil {
				return fmt.Errorf("failed to get workflow run logs: %w", err)
			}

			return formatOutput(result, format)
		},
	}

	cmd.Flags().StringVar(&org, "org", "", "Organization name (uses default if not specified)")
	cmd.Flags().StringVarP(&format, "format", "f", "json", "Output format: json, yaml")

	return cmd
}
