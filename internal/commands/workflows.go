package commands

import (
	"fmt"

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

	workflowsCmd.AddCommand(registerWorkflowList())
	workflowsCmd.AddCommand(registerWorkflowGet())
	workflowsCmd.AddCommand(nodesCmd)
	workflowsCmd.AddCommand(triggersCmd)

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
