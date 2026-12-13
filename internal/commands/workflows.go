package commands

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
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
	runsCmd.AddCommand(registerWorkflowRunWatch())
	runsCmd.AddCommand(registerWorkflowRunLogs())
	runsCmd.AddCommand(registerWorkflowRunTrigger())
	runsCmd.AddCommand(registerWorkflowRunCancel())
	runsCmd.AddCommand(registerWorkflowRunUpdate())

	nodeRunsCmd := &cobra.Command{
		Use:   "nodes",
		Short: "Workflow node run operations",
	}
	nodeRunsCmd.AddCommand(registerWorkflowNodeRunResponders())
	nodeRunsCmd.AddCommand(registerWorkflowNodeRunRespond())
	nodeRunsCmd.AddCommand(registerWorkflowNodeRunUpdate())
	nodeRunsCmd.AddCommand(registerWorkflowNodeRunLogs())
	nodeRunsCmd.AddCommand(registerWorkflowNodeRunWriteLogs())
	runsCmd.AddCommand(nodeRunsCmd)

	workflowsCmd.AddCommand(registerWorkflowList())
	workflowsCmd.AddCommand(registerWorkflowGet())
	workflowsCmd.AddCommand(registerWorkflowCreate())
	workflowsCmd.AddCommand(registerWorkflowUpdate())
	workflowsCmd.AddCommand(registerWorkflowDelete())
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

// workflowRetryNote tells in the help of the workflow write commands that their request is retried.
const workflowRetryNote = `The request is retried on a network error or a 429/5xx answer.`

// readWorkflowDefinition reads the --data JSON object, a workflow definition, from the file at path, or from
// stdin when path is "-".
func readWorkflowDefinition(cmd *cobra.Command, path string) (api.Workflow, error) {
	if path == "" {
		return nil, fmt.Errorf("invalid value for --data: it must not be empty")
	}
	return readJSONFlagFile[map[string]any](cmd, "data", path)
}

// registerWorkflowCreate registers the workflow create command.
func registerWorkflowCreate() *cobra.Command {
	var org, format, dataPath string

	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a workflow from a JSON definition",
		Long: `Create a workflow from the JSON object --data holds, print the created workflow and a confirmation on stderr.

--data takes the path of a JSON file (no @ prefix), or - to read it from stdin, and must hold a JSON object.
It is sent unchanged: the workflow's identifier, title, icon, description, category, allowAnyoneToViewRuns, nodes and
connections, and an optional catalogEntity with the team and properties of the workflow's catalog entity.
The API checks the workflow and answers 422 when it doesn't fit, and 409 when the identifier is taken.
` + workflowRetryNote + ` A retry whose first answer was lost can get a 409 although the workflow
was created: check with "port api workflows get".`,
		Args: cobra.NoArgs,
		Example: ` # create a workflow from a file
port api workflows create --data my_workflow.json

# create a workflow built in a pipe
jq '.title = "Deploy"' template.json | port api workflows create --data -

# print as YAML
port api workflows create --data my_workflow.json --format yaml

# create a workflow in another organization
port api workflows create --data my_workflow.json --org my-org`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateStringEnum("--format", format, outputFormats); err != nil {
				return err
			}
			definition, err := readWorkflowDefinition(cmd, dataPath)
			if err != nil {
				return err
			}

			client, err := newWorkflowClient(cmd, org)
			if err != nil {
				return err
			}
			defer client.Close()

			result, err := client.CreateWorkflow(cmd.Context(), definition)
			if err != nil {
				return fmt.Errorf("failed to create workflow: %w", err)
			}

			if err := formatOutput(result, format); err != nil {
				return err
			}
			cmd.PrintErrf("✓ Created workflow '%s'\n", result.Identifier())
			return nil
		},
	}

	cmd.Flags().StringVar(&dataPath, "data", "", "Path of a JSON file holding the workflow (an object), or - to read it from stdin")
	cmd.MarkFlagRequired("data")
	cmd.Flags().StringVar(&org, "org", "", "Organization name (uses default if not specified)")
	cmd.Flags().StringVarP(&format, "format", "f", "json", "Output format: json, yaml")

	return cmd
}

// registerWorkflowUpdate registers the workflow update command.
func registerWorkflowUpdate() *cobra.Command {
	var org, format, dataPath string

	cmd := &cobra.Command{
		Use:   "update <workflow-id>",
		Short: "Replace the definition of a workflow",
		Long: `Replace the definition of a workflow with the JSON object --data holds, print the updated workflow and a
confirmation on stderr. Each update saves a new version of the workflow; an unchanged definition saves none.

--data takes the path of a JSON file, or - to read it from stdin, and must hold a JSON object. It is sent
unchanged, so the output of "port api workflows get" can be edited and sent back as it is: the API ignores its
read-only fields (uid, orgId, workflowVersionIdentifier, createdAt, createdBy, updatedAt, updatedBy).
Without an "identifier", the object is sent with the workflow-id argument as its identifier; an "identifier"
other than the argument is rejected before any request.
The API checks the workflow and answers 422 when it doesn't fit, and 404 when the workflow doesn't exist.
` + workflowRetryNote,
		Args: cobra.ExactArgs(1),
		Example: ` # edit a workflow: save it, change the file, send it back
port api workflows get my_workflow > my_workflow.json
port api workflows update my_workflow --data my_workflow.json

# change a workflow's title in a pipe
port api workflows get my_workflow | jq '.title = "Deploy"' | port api workflows update my_workflow --data -

# print as YAML
port api workflows update my_workflow --data my_workflow.json --format yaml

# update a workflow of another organization
port api workflows update my_workflow --data my_workflow.json --org my-org`,
		RunE: func(cmd *cobra.Command, args []string) error {
			workflowID := args[0]
			if err := validateStringEnum("--format", format, outputFormats); err != nil {
				return err
			}
			definition, err := readWorkflowDefinition(cmd, dataPath)
			if err != nil {
				return err
			}
			// The API updates the workflow the path names and ignores the body's identifier, so a different one
			// would silently change another workflow than the file describes.
			if identifier, ok := definition["identifier"]; !ok {
				definition["identifier"] = workflowID
			} else if identifier != workflowID {
				shown, _ := json.Marshal(identifier)
				return fmt.Errorf("invalid value for --data: its identifier %s doesn't match the workflow %s", shown, workflowID)
			}

			client, err := newWorkflowClient(cmd, org)
			if err != nil {
				return err
			}
			defer client.Close()

			result, err := client.UpdateWorkflow(cmd.Context(), workflowID, definition)
			if err != nil {
				return fmt.Errorf("failed to update workflow: %w", err)
			}

			if err := formatOutput(result, format); err != nil {
				return err
			}
			cmd.PrintErrf("✓ Updated workflow '%s'\n", workflowID)
			return nil
		},
	}

	cmd.Flags().StringVar(&dataPath, "data", "", "Path of a JSON file holding the workflow (an object), or - to read it from stdin")
	cmd.MarkFlagRequired("data")
	cmd.Flags().StringVar(&org, "org", "", "Organization name (uses default if not specified)")
	cmd.Flags().StringVarP(&format, "format", "f", "json", "Output format: json, yaml")

	return cmd
}

// registerWorkflowDelete registers the workflow delete command.
func registerWorkflowDelete() *cobra.Command {
	var org string
	var force bool

	cmd := &cobra.Command{
		Use:   "delete <workflow-id>",
		Short: "Delete a workflow",
		Long: `Delete a workflow, permanently, after a confirmation, and print a confirmation on stderr.

--force, or the global --yes, skips the confirmation. Without them the command fails before any request when
stdin isn't a terminal, as in CI.
` + workflowRetryNote + ` A retry whose first answer was lost can get a 404 although the workflow
was deleted: check with "port api workflows get".`,
		Args: cobra.ExactArgs(1),
		Example: ` # delete a workflow, after a confirmation
port api workflows delete my_workflow

# delete a workflow without a confirmation, as in CI
port api workflows delete my_workflow --force

# delete a workflow of another organization
port api workflows delete my_workflow --org my-org`,
		RunE: func(cmd *cobra.Command, args []string) error {
			workflowID := args[0]
			if !ShouldSkipConfirm(cmd, force) {
				confirmed, err := confirmPrompt(
					fmt.Sprintf("Delete workflow %q?", workflowID),
					"This permanently deletes the workflow.",
				)
				if err != nil {
					return err
				}
				if !confirmed {
					cmd.Println("Operation cancelled")
					return nil
				}
			}

			client, err := newWorkflowClient(cmd, org)
			if err != nil {
				return err
			}
			defer client.Close()

			if err := client.DeleteWorkflow(cmd.Context(), workflowID); err != nil {
				return fmt.Errorf("failed to delete workflow: %w", err)
			}

			cmd.PrintErrf("✓ Deleted workflow '%s'\n", workflowID)
			return nil
		},
	}

	cmd.Flags().BoolVarP(&force, "force", "f", false, "Delete without a confirmation")
	cmd.Flags().StringVar(&org, "org", "", "Organization name (uses default if not specified)")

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

const (
	workflowRunStatusCompleted       = "COMPLETED"
	workflowRunStatusWaitingForInput = "WAITING_FOR_INPUT"
	workflowRunResultSuccess         = "SUCCESS"
	workflowRunResultFailed          = "FAILED"
	workflowRunResultCancelled       = "CANCELLED"
)

var (
	workflowRunStatuses = []string{workflowRunStatusCompleted, "IN_PROGRESS", "CANCELLING", workflowRunStatusWaitingForInput}
	workflowRunResults  = []string{workflowRunResultSuccess, workflowRunResultFailed, workflowRunResultCancelled}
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

// workflowRunWatchExitCodes documents the exit codes of a watch in the help of the commands that watch a run.
const workflowRunWatchExitCodes = `  0    the run completed with SUCCESS
  1    a CLI or API error, including a completed run with no result
  2    the run completed with FAILED (the run is printed on stdout)
  3    the run completed with CANCELLED (the run is printed on stdout)
  4    --timeout elapsed (the run isn't printed)
  130  interrupted with Ctrl-C (the run isn't printed)

With --json-errors, the error is also printed as a JSON document on stdout, after the run when there is one.`

// workflowRunWatchOptions holds how a watch polls a workflow run and prints it; org is kept for the resume line.
type workflowRunWatchOptions struct {
	interval time.Duration
	timeout  time.Duration
	format   string
	org      string
}

// validate rejects a non-positive --interval, a negative --timeout and an unknown --format.
func (opts workflowRunWatchOptions) validate() error {
	if opts.interval <= 0 {
		return fmt.Errorf("invalid value for --interval: %s. It must be positive", opts.interval)
	}
	if opts.timeout < 0 {
		return fmt.Errorf("invalid value for --timeout: %s. It must not be negative", opts.timeout)
	}
	return validateStringEnum("--format", opts.format, outputFormats)
}

// addWorkflowRunWatchFlags adds --timeout and --interval to cmd.
func addWorkflowRunWatchFlags(cmd *cobra.Command, opts *workflowRunWatchOptions) {
	cmd.Flags().DurationVar(&opts.timeout, "timeout", 0, "Stop watching after this long, e.g. 30m; 0 waits until the run completes")
	cmd.Flags().DurationVar(&opts.interval, "interval", 3*time.Second, "Time between two polls of the run, e.g. 10s")
}

// registerWorkflowRunWatch registers the workflow runs watch command.
func registerWorkflowRunWatch() *cobra.Command {
	var opts workflowRunWatchOptions

	cmd := &cobra.Command{
		Use:   "watch <run-id>",
		Short: "Follow a workflow run until it completes",
		Long: `Follow a workflow run until it completes, then print the completed run.

While it waits, the command prints its progress on stderr, each line once: every change of the run's status,
every node run as it completes with its result, and every node run waiting for input with the
"port api workflows runs nodes respond" command that answers it. It keeps waiting while a node run waits for input.

The run is polled every --interval (default 3s) until it completes or --timeout elapses (default: no timeout).
Neither a timeout nor Ctrl-C cancels the run: both print the command that resumes the watch on stderr.

Exit codes:
` + workflowRunWatchExitCodes,
		Args: cobra.ExactArgs(1),
		Example: ` # follow a workflow run until it completes
port api workflows runs watch wfr_0123456789abcdef

# give up after 30 minutes (exit code 4), leaving the run running
port api workflows runs watch wfr_0123456789abcdef --timeout 30m

# poll every 10 seconds
port api workflows runs watch wfr_0123456789abcdef --interval 10s

# print only the run's result
port api workflows runs watch wfr_0123456789abcdef | jq -r .result

# follow a workflow run of another organization
port api workflows runs watch wfr_0123456789abcdef --org my-org`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := opts.validate(); err != nil {
				return err
			}

			client, err := newWorkflowClient(cmd, opts.org)
			if err != nil {
				return err
			}
			defer client.Close()

			return watchWorkflowRun(cmd, client, args[0], opts)
		},
	}

	addWorkflowRunWatchFlags(cmd, &opts)
	cmd.Flags().StringVar(&opts.org, "org", "", "Organization name (uses default if not specified)")
	cmd.Flags().StringVarP(&opts.format, "format", "f", "json", "Output format: json, yaml")

	return cmd
}

// watchWorkflowRun polls the run until it completes, printing its progress on stderr and the completed run on
// stdout.
func watchWorkflowRun(cmd *cobra.Command, client *api.Client, runID string, opts workflowRunWatchOptions) error {
	ctx := cmd.Context()
	clock := getWatchClock(ctx)
	var deadline time.Time
	if opts.timeout > 0 {
		deadline = clock.now().Add(opts.timeout)
	}
	lastStatus := ""
	printedCompleted := map[string]bool{}
	printedWaiting := map[string]bool{}
	for {
		run, err := client.GetWorkflowRun(ctx, runID)
		if err != nil {
			if ctx.Err() != nil {
				return stopWatchingWorkflowRun(cmd, runID, opts.org)
			}
			return fmt.Errorf("failed to watch workflow run: %w", err)
		}
		status := run.Status()
		if status == "" {
			return fmt.Errorf("failed to watch workflow run: the API answer for workflow run %s has no status", runID)
		}
		if status != lastStatus {
			cmd.PrintErrf("Workflow run %s: %s\n", runID, status)
			lastStatus = status
		}
		nodeRuns := run.NodeRuns()
		for _, nodeRun := range nodeRuns {
			if nodeRun.Status == workflowRunStatusCompleted && !printedCompleted[nodeRun.Identifier] {
				cmd.PrintErrf("Node run %s (node %s) completed: %s\n", nodeRun.Identifier, nodeRun.NodeIdentifier, nodeRun.Result)
				printedCompleted[nodeRun.Identifier] = true
			}
		}
		for _, nodeRun := range nodeRuns {
			if nodeRun.Status == workflowRunStatusWaitingForInput && !printedWaiting[nodeRun.Identifier] {
				cmd.PrintErrf("Node run %s (node %s) is waiting for input. Answer it with: port api workflows runs nodes respond %s --button <button-id>\n",
					nodeRun.Identifier, nodeRun.NodeIdentifier, nodeRun.Identifier)
				printedWaiting[nodeRun.Identifier] = true
			}
		}
		if status == workflowRunStatusCompleted {
			return printCompletedWorkflowRun(run, runID, opts.format)
		}
		wait := opts.interval
		if !deadline.IsZero() {
			left := deadline.Sub(clock.now())
			if left <= 0 {
				printWorkflowRunResumeLine(cmd, runID, opts.org)
				return &ExitError{Code: exitCodeWatchTimeout, Message: fmt.Sprintf("timed out after %s waiting for workflow run %s", opts.timeout, runID)}
			}
			wait = min(wait, left)
		}
		if err := clock.sleep(ctx, wait); err != nil {
			if ctx.Err() != nil {
				return stopWatchingWorkflowRun(cmd, runID, opts.org)
			}
			return fmt.Errorf("failed to watch workflow run: %w", err)
		}
	}
}

// printWorkflowRunResumeLine tells on stderr that the run keeps running and how to watch it again.
func printWorkflowRunResumeLine(cmd *cobra.Command, runID, org string) {
	resume := "port api workflows runs watch " + runID
	if org != "" {
		resume += " --org " + org
	}
	cmd.PrintErrf("Workflow run %s keeps running. Resume with: %s\n", runID, resume)
}

// stopWatchingWorkflowRun ends a watch the user interrupted, with the shell's exit code for an interrupt.
func stopWatchingWorkflowRun(cmd *cobra.Command, runID, org string) error {
	printWorkflowRunResumeLine(cmd, runID, org)
	return &ExitError{Code: exitCodeInterrupted, Message: fmt.Sprintf("stopped watching workflow run %s", runID)}
}

// workflowRunResultExitCodes holds the exit code of each run result other than SUCCESS.
var workflowRunResultExitCodes = map[string]int{
	workflowRunResultFailed:    exitCodeRunFailed,
	workflowRunResultCancelled: exitCodeRunCancelled,
}

// printCompletedWorkflowRun prints a completed run on stdout and returns an *ExitError for a FAILED or CANCELLED
// result; a run without a known result prints nothing and fails.
func printCompletedWorkflowRun(run api.WorkflowRun, runID, format string) error {
	result := run.Result()
	code, failed := workflowRunResultExitCodes[result]
	if result != workflowRunResultSuccess && !failed {
		return fmt.Errorf("failed to watch workflow run: workflow run %s is %s with an unknown result %q", runID, workflowRunStatusCompleted, result)
	}
	if err := formatOutput(run, format); err != nil {
		return err
	}
	if failed {
		return &ExitError{Code: code, Message: fmt.Sprintf("workflow run %s completed with result %s", runID, result)}
	}
	return nil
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

// registerWorkflowRunTrigger registers the workflow runs trigger command.
func registerWorkflowRunTrigger() *cobra.Command {
	var triggerNode, inputsPath string
	var watch bool
	var opts workflowRunWatchOptions

	cmd := &cobra.Command{
		Use:   "trigger <workflow-id>",
		Short: "Start a workflow run",
		Long: `Start a workflow run and print the created run.

--inputs reads the run's inputs from a JSON file, or from stdin with -, and must hold a JSON object;
without it the run gets empty inputs ({}).
--trigger-node picks the self-service trigger of a workflow that has several; its node identifiers
are the ones "port api workflows triggers list" prints.
The request is sent once and never retried, so it can't start a duplicate run.

--watch then follows the created run as "port api workflows runs watch" does: it prints the run's identifier
and its progress on stderr, and only the completed run on stdout. --timeout and --interval need --watch.

Exit codes with --watch:
` + workflowRunWatchExitCodes,
		Args: cobra.ExactArgs(1),
		Example: ` # start a run of a workflow whose trigger takes no inputs
port api workflows runs trigger my_workflow

# start a run with inputs from a file
port api workflows runs trigger my_workflow --inputs inputs.json

# start a run with inputs built in a pipe
jq -n '{env: "prod"}' | port api workflows runs trigger my_workflow --inputs -

# start a run from one trigger of a workflow that has several
port api workflows runs trigger my_workflow --trigger-node my_trigger

# start a run and wait until it completes, for at most 30 minutes
port api workflows runs trigger my_workflow --watch --timeout 30m

# print as YAML
port api workflows runs trigger my_workflow --format yaml

# start a run in another organization
port api workflows runs trigger my_workflow --org my-org`,
		RunE: func(cmd *cobra.Command, args []string) error {
			for _, flag := range []struct{ name, value string }{{"trigger-node", triggerNode}, {"inputs", inputsPath}} {
				if cmd.Flags().Changed(flag.name) && flag.value == "" {
					return fmt.Errorf("invalid value for --%s: it must not be empty", flag.name)
				}
			}
			if watch {
				if err := opts.validate(); err != nil {
					return err
				}
			} else if cmd.Flags().Changed("timeout") || cmd.Flags().Changed("interval") {
				return fmt.Errorf("--timeout and --interval require --watch")
			}
			inputs, err := readWorkflowRunInputs(cmd, inputsPath)
			if err != nil {
				return err
			}

			client, err := newWorkflowClient(cmd, opts.org)
			if err != nil {
				return err
			}
			defer client.Close()

			result, err := client.TriggerWorkflowRun(cmd.Context(), args[0], triggerNode, inputs)
			if err != nil {
				return fmt.Errorf("failed to trigger workflow run: %w", err)
			}
			if !watch {
				return formatOutput(result, opts.format)
			}

			runID := result.Identifier()
			if runID == "" {
				return fmt.Errorf("failed to watch workflow run: the created run has no %q field", "identifier")
			}
			cmd.PrintErrf("Started workflow run %s\n", runID)
			return watchWorkflowRun(cmd, client, runID, opts)
		},
	}

	cmd.Flags().StringVar(&triggerNode, "trigger-node", "", "Trigger node to start the run from, for a workflow with several self-service triggers")
	cmd.Flags().StringVar(&inputsPath, "inputs", "", "Path of a JSON file holding the run's inputs (an object), or - to read them from stdin")
	cmd.Flags().BoolVar(&watch, "watch", false, "Follow the created run until it completes and print it then, instead of the created run")
	addWorkflowRunWatchFlags(cmd, &opts)
	cmd.Flags().StringVar(&opts.org, "org", "", "Organization name (uses default if not specified)")
	cmd.Flags().StringVarP(&opts.format, "format", "f", "json", "Output format: json, yaml")

	return cmd
}

// readWorkflowRunInputs reads the --inputs JSON object from the file at path, or from stdin when path is "-";
// no path means no inputs.
func readWorkflowRunInputs(cmd *cobra.Command, path string) (map[string]any, error) {
	if path == "" {
		return map[string]any{}, nil
	}
	return readJSONFlagFile[map[string]any](cmd, "inputs", path)
}

// readFlagFile reads the file at path, or stdin when path is "-", for the flag named flagName.
func readFlagFile(cmd *cobra.Command, flagName, path string) ([]byte, error) {
	var data []byte
	var err error
	source := path
	if path == "-" {
		source = "stdin"
		data, err = io.ReadAll(cmd.InOrStdin())
	} else {
		data, err = os.ReadFile(path)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to read --%s from %s: %w", flagName, source, err)
	}
	return data, nil
}

// readJSONFlagFile reads the JSON object or array that the file at path, or stdin when path is "-", holds for
// the flag named flagName.
func readJSONFlagFile[T map[string]any | []any](cmd *cobra.Command, flagName, path string) (T, error) {
	var zero T
	kind := "object"
	if _, isArray := any(zero).([]any); isArray {
		kind = "array"
	}
	data, err := readFlagFile(cmd, flagName, path)
	if err != nil {
		return zero, err
	}
	var decoded any
	if err := json.Unmarshal(data, &decoded); err != nil {
		return zero, fmt.Errorf("invalid value for --%s: it must hold a JSON %s: %w", flagName, kind, err)
	}
	// JSON null decodes to nil, which isn't a T either.
	value, ok := decoded.(T)
	if !ok {
		return zero, fmt.Errorf("invalid value for --%s: it must hold a JSON %s", flagName, kind)
	}
	return value, nil
}

// registerWorkflowRunCancel registers the workflow runs cancel command.
func registerWorkflowRunCancel() *cobra.Command {
	var org string
	var force bool

	cmd := &cobra.Command{
		Use:   "cancel <run-id>",
		Short: "Cancel a workflow run",
		Long: `Cancel a workflow run and print a confirmation on stderr.

Without --force the run is cancelling until its running nodes finish; --force fails them at once.`,
		Args: cobra.ExactArgs(1),
		Example: ` # cancel a workflow run
port api workflows runs cancel wfr_0123456789abcdef

# cancel a workflow run and fail its running nodes at once
port api workflows runs cancel wfr_0123456789abcdef --force

# cancel a workflow run of another organization
port api workflows runs cancel wfr_0123456789abcdef --org my-org`,
		RunE: func(cmd *cobra.Command, args []string) error {
			client, err := newWorkflowClient(cmd, org)
			if err != nil {
				return err
			}
			defer client.Close()

			if err := client.CancelWorkflowRun(cmd.Context(), args[0], force); err != nil {
				return fmt.Errorf("failed to cancel workflow run: %w", err)
			}

			cmd.PrintErrf("✓ Cancellation requested for workflow run '%s'\n", args[0])
			return nil
		},
	}

	cmd.Flags().BoolVar(&force, "force", false, "Fail the run's running nodes at once instead of waiting for them")
	cmd.Flags().StringVar(&org, "org", "", "Organization name (uses default if not specified)")

	return cmd
}

// registerWorkflowRunUpdate registers the workflow runs update command.
func registerWorkflowRunUpdate() *cobra.Command {
	var org, summary, summaryPath string
	var clearSummary bool

	cmd := &cobra.Command{
		Use:   "update <run-id>",
		Short: "Set or clear the markdown summary of a workflow run",
		Long: `Set the markdown summary of a workflow run, or clear it, and print a confirmation on stderr.

The run identifier is the wfr_ identifier of the run, for example the one a webhook node sends its executor.
Exactly one of --summary, --summary-file and --clear is required. --summary-file reads the summary from a file,
or from stdin with -. An empty summary is rejected: use --clear to remove one. The API takes up to 10,000
characters, after trimming whitespace.
Each update replaces the summary, so the request is retried on a network error or a 429/5xx answer.`,
		Args: cobra.ExactArgs(1),
		Example: ` # set the summary of a workflow run
port api workflows runs update wfr_0123456789abcdef --summary "## Deployed to production"

# set the summary from a markdown file
port api workflows runs update wfr_0123456789abcdef --summary-file report.md

# set the summary built in a pipe
./build-report.sh | port api workflows runs update "$RUN_ID" --summary-file -

# clear the summary
port api workflows runs update wfr_0123456789abcdef --clear

# update a workflow run of another organization
port api workflows runs update wfr_0123456789abcdef --summary "Done" --org my-org`,
		RunE: func(cmd *cobra.Command, args []string) error {
			var newSummary *string
			var summaryFlag string
			switch {
			case cmd.Flags().Changed("clear"):
				if !clearSummary {
					return fmt.Errorf("invalid value for --clear: it must be true; use --summary or --summary-file to set the summary")
				}
			case cmd.Flags().Changed("summary-file"):
				if summaryPath == "" {
					return fmt.Errorf("invalid value for --summary-file: it must not be empty")
				}
				data, err := readFlagFile(cmd, "summary-file", summaryPath)
				if err != nil {
					return err
				}
				fileSummary := string(data)
				newSummary, summaryFlag = &fileSummary, "--summary-file"
			default:
				newSummary, summaryFlag = &summary, "--summary"
			}
			// The API trims the summary and clears it when nothing is left, so a blank one would silently clear it.
			if newSummary != nil && strings.TrimSpace(*newSummary) == "" {
				return fmt.Errorf("invalid value for %s: the summary must not be empty; use --clear to remove the summary", summaryFlag)
			}

			client, err := newWorkflowClient(cmd, org)
			if err != nil {
				return err
			}
			defer client.Close()

			if err := client.UpdateWorkflowRun(cmd.Context(), args[0], newSummary); err != nil {
				return fmt.Errorf("failed to update workflow run: %w", err)
			}

			if newSummary == nil {
				cmd.PrintErrf("✓ Cleared the summary of workflow run '%s'\n", args[0])
			} else {
				cmd.PrintErrf("✓ Updated the summary of workflow run '%s'\n", args[0])
			}
			return nil
		},
	}

	cmd.Flags().StringVar(&summary, "summary", "", "Markdown summary of the run")
	cmd.Flags().StringVar(&summaryPath, "summary-file", "", "Path of a file holding the markdown summary, or - to read it from stdin")
	cmd.Flags().BoolVar(&clearSummary, "clear", false, "Remove the run's summary")
	cmd.MarkFlagsOneRequired("summary", "summary-file", "clear")
	cmd.MarkFlagsMutuallyExclusive("summary", "summary-file", "clear")
	cmd.Flags().StringVar(&org, "org", "", "Organization name (uses default if not specified)")

	return cmd
}

// registerWorkflowNodeRunResponders registers the workflow runs nodes responders command.
func registerWorkflowNodeRunResponders() *cobra.Command {
	var org, format string

	cmd := &cobra.Command{
		Use:   "responders <node-run-id>",
		Short: "List who may answer an input node run",
		Long: `List the users, roles and teams that may answer an input node run, as an object with "users",
"roles" and "teams".

The node run identifier is the wfnr_ identifier "port api workflows runs watch" prints for a node run waiting
for input, or a "nodeRuns[].identifier" of "port api workflows runs get".
"port api workflows runs nodes respond" answers the node run with one of the input node's buttons: its outlet
identifiers ("config.outlets[].identifier"), which "port api workflows nodes get <workflow-id> <node-id>" prints.`,
		Args: cobra.ExactArgs(1),
		Example: ` # list who may answer an input node run
port api workflows runs nodes responders wfnr_0123456789abcdef

# print as YAML
port api workflows runs nodes responders wfnr_0123456789abcdef --format yaml

# print only the users
port api workflows runs nodes responders wfnr_0123456789abcdef | jq -r '.users[]'

# list who may answer an input node run of another organization
port api workflows runs nodes responders wfnr_0123456789abcdef --org my-org`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateStringEnum("--format", format, outputFormats); err != nil {
				return err
			}

			client, err := newWorkflowClient(cmd, org)
			if err != nil {
				return err
			}
			defer client.Close()

			result, err := client.GetWorkflowNodeRunResponders(cmd.Context(), args[0])
			if err != nil {
				return fmt.Errorf("failed to get input node run responders: %w", err)
			}

			return formatOutput(result, format)
		},
	}

	cmd.Flags().StringVar(&org, "org", "", "Organization name (uses default if not specified)")
	cmd.Flags().StringVarP(&format, "format", "f", "json", "Output format: json, yaml")

	return cmd
}

// registerWorkflowNodeRunRespond registers the workflow runs nodes respond command.
func registerWorkflowNodeRunRespond() *cobra.Command {
	var org, button, inputsPath string

	cmd := &cobra.Command{
		Use:   "respond <node-run-id>",
		Short: "Answer an input node run",
		Long: `Answer an input node run with one of its buttons and print a confirmation on stderr.

The node run identifier is the wfnr_ identifier "port api workflows runs watch" prints for a node run waiting
for input, or a "nodeRuns[].identifier" of "port api workflows runs get".
--button is one of the input node's outlet identifiers ("config.outlets[].identifier"), which
"port api workflows nodes get <workflow-id> <node-id>" prints.
--inputs reads the answer's form inputs from a JSON file, or from stdin with -, and must hold a JSON object;
without it the answer has empty inputs ({}). The API checks them against the input node's form.
"port api workflows runs nodes responders" lists who may answer.
The request is sent once and never retried, so an answer can't be counted twice.`,
		Args: cobra.ExactArgs(1),
		Example: ` # approve an input node run
port api workflows runs nodes respond wfnr_0123456789abcdef --button approve

# reject an input node run
port api workflows runs nodes respond wfnr_0123456789abcdef --button reject

# answer with the inputs of the node's form from a file
port api workflows runs nodes respond wfnr_0123456789abcdef --button approve --inputs inputs.json

# answer with inputs built in a pipe
jq -n '{reason: "looks good"}' | port api workflows runs nodes respond wfnr_0123456789abcdef --button approve --inputs -

# answer an input node run of another organization
port api workflows runs nodes respond wfnr_0123456789abcdef --button approve --org my-org`,
		RunE: func(cmd *cobra.Command, args []string) error {
			for _, flag := range []struct{ name, value string }{{"button", button}, {"inputs", inputsPath}} {
				if cmd.Flags().Changed(flag.name) && flag.value == "" {
					return fmt.Errorf("invalid value for --%s: it must not be empty", flag.name)
				}
			}
			inputs, err := readWorkflowRunInputs(cmd, inputsPath)
			if err != nil {
				return err
			}

			client, err := newWorkflowClient(cmd, org)
			if err != nil {
				return err
			}
			defer client.Close()

			if err := client.RespondToWorkflowNodeRun(cmd.Context(), args[0], button, inputs); err != nil {
				return fmt.Errorf("failed to respond to input node run: %w", err)
			}

			cmd.PrintErrf("✓ Responded '%s' to input node run '%s'\n", button, args[0])
			return nil
		},
	}

	cmd.Flags().StringVar(&button, "button", "", "Button to answer with: one of the input node's outlet identifiers")
	cmd.MarkFlagRequired("button")
	cmd.Flags().StringVar(&inputsPath, "inputs", "", "Path of a JSON file holding the answer's form inputs (an object), or - to read them from stdin")
	cmd.Flags().StringVar(&org, "org", "", "Organization name (uses default if not specified)")

	return cmd
}

// registerWorkflowNodeRunUpdate registers the workflow runs nodes update command.
func registerWorkflowNodeRunUpdate() *cobra.Command {
	var org, dataPath string

	cmd := &cobra.Command{
		Use:   "update <node-run-id>",
		Short: "Update a workflow node run, such as completing it with a result",
		Long: `Update a workflow node run with the JSON object --data holds and print a confirmation on stderr.

The node run identifier is the wfnr_ identifier a webhook node sends its executor, or a "nodeRuns[].identifier"
of "port api workflows runs get".
--data reads the update from a JSON file, or from stdin with -, and must hold a JSON object. It is sent unchanged;
the API takes these fields:
  status               COMPLETED or IN_PROGRESS
  result               SUCCESS or FAILED; a COMPLETED status needs one, an IN_PROGRESS one has none
  output               an object the next nodes of the workflow read
  externalRunId        the identifier of the run in the executor's system
  links                up to 3 URLs
  statusLabel          the node run's status label
  workflowStatusLabel  the workflow run's status label
The API checks the fields and answers 422 when they don't fit, and 409 when the node run is already completed.
The request is retried on a network error or a 429/5xx answer, so a retry of a COMPLETED update whose answer was
lost can get a 409 although the update worked: check with "port api workflows runs get".`,
		Args: cobra.ExactArgs(1),
		Example: ` # complete a node run with a result from a file
port api workflows runs nodes update wfnr_0123456789abcdef --data update.json

# in a webhook node's executor: complete the node run with an output built in a pipe
jq -n --arg url "$DEPLOY_URL" '{status: "COMPLETED", result: "SUCCESS", output: {url: $url}}' \
  | port api workflows runs nodes update "$NODE_RUN_ID" --data -

# fail a node run with a link to the logs
jq -n '{status: "COMPLETED", result: "FAILED", links: ["https://ci.example.com/runs/42"]}' \
  | port api workflows runs nodes update wfnr_0123456789abcdef --data -

# update a node run of another organization
port api workflows runs nodes update wfnr_0123456789abcdef --data update.json --org my-org`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if dataPath == "" {
				return fmt.Errorf("invalid value for --data: it must not be empty")
			}
			update, err := readJSONFlagFile[map[string]any](cmd, "data", dataPath)
			if err != nil {
				return err
			}

			client, err := newWorkflowClient(cmd, org)
			if err != nil {
				return err
			}
			defer client.Close()

			if err := client.UpdateWorkflowNodeRun(cmd.Context(), args[0], update); err != nil {
				return fmt.Errorf("failed to update workflow node run: %w", err)
			}

			cmd.PrintErrf("✓ Updated workflow node run '%s'\n", args[0])
			return nil
		},
	}

	cmd.Flags().StringVar(&dataPath, "data", "", "Path of a JSON file holding the update (an object), or - to read it from stdin")
	cmd.MarkFlagRequired("data")
	cmd.Flags().StringVar(&org, "org", "", "Organization name (uses default if not specified)")

	return cmd
}

// registerWorkflowNodeRunLogs registers the workflow runs nodes logs command.
func registerWorkflowNodeRunLogs() *cobra.Command {
	var org, format string

	cmd := &cobra.Command{
		Use:   "logs <node-run-id>",
		Short: "Get the logs of a workflow node run",
		Long: `Print the log entries of a workflow node run as an array, each with level, message, createdAt and updatedAt.

The node run identifier is the wfnr_ identifier a webhook node sends its executor, or a "nodeRuns[].identifier"
of "port api workflows runs get". "port api workflows runs logs" prints the logs of every node run of a run.`,
		Args: cobra.ExactArgs(1),
		Example: ` # get the logs of a workflow node run
port api workflows runs nodes logs wfnr_0123456789abcdef

# print as YAML
port api workflows runs nodes logs wfnr_0123456789abcdef --format yaml

# print only the log messages
port api workflows runs nodes logs wfnr_0123456789abcdef | jq -r '.[].message'

# get the logs of a node run of another organization
port api workflows runs nodes logs wfnr_0123456789abcdef --org my-org`,
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := validateStringEnum("--format", format, outputFormats); err != nil {
				return err
			}

			client, err := newWorkflowClient(cmd, org)
			if err != nil {
				return err
			}
			defer client.Close()

			result, err := client.GetWorkflowNodeRunLogs(cmd.Context(), args[0])
			if err != nil {
				return fmt.Errorf("failed to get workflow node run logs: %w", err)
			}

			return formatOutput(result, format)
		},
	}

	cmd.Flags().StringVar(&org, "org", "", "Organization name (uses default if not specified)")
	cmd.Flags().StringVarP(&format, "format", "f", "json", "Output format: json, yaml")

	return cmd
}

// workflowNodeRunLogLevels are the levels the API takes for a node run log entry.
var workflowNodeRunLogLevels = []string{"DEBUG", "INFO", "WARN", "ERROR"}

// registerWorkflowNodeRunWriteLogs registers the workflow runs nodes write-logs command.
func registerWorkflowNodeRunWriteLogs() *cobra.Command {
	var org, message, level, dataPath string

	cmd := &cobra.Command{
		Use:   "write-logs <node-run-id>",
		Short: "Write log entries to a workflow node run",
		Long: `Append log entries to a workflow node run and print a confirmation on stderr.

The node run identifier is the wfnr_ identifier a webhook node sends its executor, or a "nodeRuns[].identifier"
of "port api workflows runs get".
--message writes one entry at --level (default INFO). --data instead reads a JSON array of entries, each with
"level" and "message", from a file, or from stdin with -, and sends them as they are.
The request is sent once and never retried, so a retry can't write the entries twice. After a network error
they may already be written: check with "port api workflows runs nodes logs" before you try again.`,
		Args: cobra.ExactArgs(1),
		Example: ` # in a webhook node's executor: log progress to the node run
port api workflows runs nodes write-logs "$NODE_RUN_ID" --message "Deploying" --level INFO

# log an error
port api workflows runs nodes write-logs wfnr_0123456789abcdef --message "Rollout failed" --level ERROR

# write several entries from a file
port api workflows runs nodes write-logs wfnr_0123456789abcdef --data logs.json

# write entries built in a pipe
jq -n '[{level: "INFO", message: "Built"}, {level: "INFO", message: "Pushed"}]' \
  | port api workflows runs nodes write-logs wfnr_0123456789abcdef --data -

# write logs to a node run of another organization
port api workflows runs nodes write-logs wfnr_0123456789abcdef --message "Done" --org my-org`,
		RunE: func(cmd *cobra.Command, args []string) error {
			var entries []any
			if cmd.Flags().Changed("data") {
				if dataPath == "" {
					return fmt.Errorf("invalid value for --data: it must not be empty")
				}
				var err error
				if entries, err = readJSONFlagFile[[]any](cmd, "data", dataPath); err != nil {
					return err
				}
				if len(entries) == 0 {
					return fmt.Errorf("invalid value for --data: it must hold at least one log entry")
				}
			} else {
				if message == "" {
					return fmt.Errorf("invalid value for --message: it must not be empty")
				}
				if err := validateStringEnum("--level", level, workflowNodeRunLogLevels); err != nil {
					return err
				}
				entries = []any{map[string]any{"level": level, "message": message}}
			}

			client, err := newWorkflowClient(cmd, org)
			if err != nil {
				return err
			}
			defer client.Close()

			if err := client.WriteWorkflowNodeRunLogs(cmd.Context(), args[0], entries); err != nil {
				return fmt.Errorf("failed to write workflow node run logs: %w", err)
			}

			noun := "entries"
			if len(entries) == 1 {
				noun = "entry"
			}
			cmd.PrintErrf("✓ Wrote %d log %s to workflow node run '%s'\n", len(entries), noun, args[0])
			return nil
		},
	}

	cmd.Flags().StringVar(&message, "message", "", "Message of the one log entry to write")
	cmd.Flags().StringVar(&level, "level", "INFO", "Level of the --message entry: "+strings.Join(workflowNodeRunLogLevels, ", "))
	cmd.Flags().StringVar(&dataPath, "data", "", "Path of a JSON file holding the log entries (an array), or - to read them from stdin")
	cmd.MarkFlagsOneRequired("message", "data")
	cmd.MarkFlagsMutuallyExclusive("message", "data")
	cmd.MarkFlagsMutuallyExclusive("level", "data")
	cmd.Flags().StringVar(&org, "org", "", "Organization name (uses default if not specified)")

	return cmd
}
