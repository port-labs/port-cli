# Port CLI API Commands Reference

This document shows all available API commands and how to use them.

## Quick Reference

### Blueprints
```bash
port api blueprints list                    # List all
port api blueprints get <id>                # Get one
port api blueprints create --data <file>    # Create
port api blueprints update <id> --data <file>  # Update
port api blueprints delete <id>             # Delete
```

### Entities
```bash
port api entities list [--blueprint <id>]   # List (optionally filtered)
port api entities get <blueprint> <entity>  # Get one
port api entities create <blueprint> --data <file>  # Create
port api entities update <blueprint> <entity> --data <file>  # Update
port api entities delete <blueprint> <entity>  # Delete
```

### Workflows
```bash
port api workflows list [--include-deleted]      # List all
port api workflows get <id>                      # Get one
port api workflows create --data <file>|-        # Create one from a JSON definition
port api workflows update <id> --data <file>|-   # Replace one's definition (a new version)
port api workflows delete <id> [--force]         # Delete one, after a confirmation
port api workflows nodes get <id> <node-id>      # Get one node of a workflow
port api workflows triggers list [--blueprint <id> --entity <id>] [--include-non-executable]  # List self-service triggers
port api workflows runs list [filters] [--limit <n>]  # List runs, newest first
port api workflows runs get <run-id>             # Get one run
port api workflows runs watch <run-id> [--timeout <duration>] [--interval <duration>]  # Follow a run until it completes
port api workflows runs logs <run-id>            # Get a run's logs, by node run
port api workflows runs trigger <id> [--trigger-node <node-id>] [--inputs <file>|-] [--watch [--timeout <duration>] [--interval <duration>]]  # Start a run
port api workflows runs cancel <run-id> [--force]  # Cancel a run
port api workflows runs nodes responders <node-run-id>  # List who may answer an input node run
port api workflows runs nodes respond <node-run-id> --button <button-id> [--inputs <file>|-]  # Answer an input node run
port api workflows runs update <run-id> (--summary <markdown> | --summary-file <file>|- | --clear)  # Set or clear a run's summary
port api workflows runs nodes update <node-run-id> --data <file>|-  # Update a node run (status, result, output, ...)
port api workflows runs nodes logs <node-run-id>  # Get a node run's logs
port api workflows runs nodes write-logs <node-run-id> (--message <text> [--level <level>] | --data <file>|-)  # Write logs to a node run
```

### Common Flags
- `--org <name>` - Organization name
- `--format json|yaml` - Output format
- `--data <file>` - Input JSON file
- `--force` - Skip confirmations

---

## Command Structure

```
port api <resource> <action> [arguments] [flags]
```

## Available Commands

### Workflows

The workflow commands print the resource itself (an array for `list`, `triggers list`, `runs list` and `runs logs`, an object for `get`, `nodes get` and `runs get`, the created or updated workflow for `create` and `update`, the created run for `runs trigger`), not the API response envelope, so `port api workflows list | jq '.[].identifier'` works without a `.workflows` prefix. `runs nodes responders` prints the responders object (`users`, `roles`, `teams`), and `runs nodes logs` the node run's log entries as an array. `delete`, `runs cancel`, `runs nodes respond`, `runs update`, `runs nodes update` and `runs nodes write-logs` print nothing on stdout and a confirmation on stderr. `runs watch` and `runs trigger --watch` print the completed run on stdout and their progress on stderr.

#### List all workflows
```bash
port api workflows list [--include-deleted] [--org <org-name>] [--format json|yaml]
```

`--include-deleted` also lists deleted workflows.

**Example:**
```bash
port api workflows list
port api workflows list --include-deleted
port api workflows list --format yaml
port api workflows list --org production
```

#### Get a specific workflow
```bash
port api workflows get <workflow-id> [--org <org-name>] [--format json|yaml]
```

**Example:**
```bash
port api workflows get my_workflow
port api workflows get my_workflow --format yaml
```

#### Get a specific workflow node
```bash
port api workflows nodes get <workflow-id> <node-id> [--org <org-name>] [--format json|yaml]
```

**Example:**
```bash
port api workflows nodes get my_workflow my_node
port api workflows nodes get my_workflow my_node --format yaml
```

#### Create a workflow
```bash
port api workflows create --data <file>|- [--org <org-name>] [--format json|yaml]
```

Creates a workflow from the JSON object in `--data` and prints the created workflow (with its `uid` and `workflowVersionIdentifier`), and a confirmation on stderr. `--data` takes a file path, or `-` for stdin (no `@` prefix, unlike `port api call`), and is sent unchanged: `identifier`, `title`, `icon`, `description`, `category`, `allowAnyoneToViewRuns`, `nodes`, `connections`, and an optional `catalogEntity` with the `team` and `properties` of the workflow's catalog entity. The API checks the workflow: 422 when it doesn't fit, 409 when the identifier is taken. A missing or empty `--data`, or one that isn't a JSON object, is rejected before any request.

The request is retried on a network error or a 429/5xx answer. A retry whose first answer was lost can get a 409 although the workflow was created: check with `port api workflows get <workflow-id>`.

**Example:**
```bash
port api workflows create --data my_workflow.json
jq '.title = "Deploy"' template.json | port api workflows create --data -
port api workflows create --data my_workflow.json --org production
```

#### Update a workflow
```bash
port api workflows update <workflow-id> --data <file>|- [--org <org-name>] [--format json|yaml]
```

Replaces the workflow's definition with the JSON object in `--data` and prints the updated workflow, and a confirmation on stderr. Each update saves a new version (a new `workflowVersionIdentifier`); an unchanged definition saves none. `--data` takes a file path or `-`, as for `create`, and is sent unchanged, so the output of `port api workflows get` can be edited and sent back as it is: the API ignores its read-only fields (`uid`, `orgId`, `workflowVersionIdentifier`, `createdAt`, `createdBy`, `updatedAt`, `updatedBy`).

The workflow updated is always the one the argument names. A definition without an `identifier` is sent with the argument as its identifier; one whose `identifier` is anything else (another workflow's, a number, `null`) is rejected before any request. The API answers 404 when the workflow doesn't exist and 422 when the definition doesn't fit. The request is retried on a network error or a 429/5xx answer.

**Example:**
```bash
port api workflows get my_workflow > my_workflow.json
# edit my_workflow.json
port api workflows update my_workflow --data my_workflow.json
port api workflows get my_workflow | jq '.title = "Deploy"' | port api workflows update my_workflow --data -
```

#### Delete a workflow
```bash
port api workflows delete <workflow-id> [--force] [--org <org-name>]
```

Deletes the workflow, permanently, after a confirmation, and prints a confirmation on stderr and nothing on stdout. `--force` (`-f`) or the global `--yes` skips the confirmation; without them the command fails with exit code 1 before any request when stdin isn't a terminal, as in CI, instead of exiting 0 without deleting. Declining the confirmation prints `Operation cancelled` and exits 0.

The request is retried on a network error or a 429/5xx answer. A retry whose first answer was lost can get a 404 although the workflow was deleted: check with `port api workflows get <workflow-id>`.

**Example:**
```bash
port api workflows delete my_workflow
port api workflows delete my_workflow --force   # in CI
port api workflows delete my_workflow --org production --yes
```

#### List self-service workflow triggers
```bash
port api workflows triggers list [--blueprint <blueprint-id> --entity <entity-id>] [--include-non-executable] [--org <org-name>] [--format json|yaml]
```

Lists the self-service workflow triggers you can run. Each trigger carries its workflow's `workflowIdentifier`, `workflowTitle`, `workflowIcon`, `workflowDescription` and `workflowCategory`.

`--blueprint` and `--entity` go together and list only the triggers relevant to that entity.

`--include-non-executable` also lists the triggers you can't run; each trigger then has `permitted`.

**Example:**
```bash
port api workflows triggers list
port api workflows triggers list --blueprint service --entity payments
port api workflows triggers list --include-non-executable
port api workflows triggers list --format yaml
```

#### List workflow runs
```bash
port api workflows runs list [--workflow <id>] [--status <status>] [--result <result>] [--source <source>] [--created-by <user>] [--created-after <date-time>] [--created-before <date-time>] [--exclude-node-runs] [--limit <n>] [--org <org-name>] [--format json|yaml]
```

Lists workflow runs, newest first.

- `--workflow`: only the runs of these workflows.
- `--status`: `COMPLETED`, `IN_PROGRESS`, `CANCELLING` or `WAITING_FOR_INPUT`.
- `--result`: `SUCCESS`, `FAILED` or `CANCELLED`.
- `--source`: `UI`, `API`, `EVENT`, `TEST`, `MCP` or `WORKFLOW`.
- `--created-by`: only the runs one user started. An empty value (`--created-by ""`) is rejected before any request.
- `--created-after` / `--created-before`: RFC 3339 date-times, such as `2026-12-01T00:00:00Z`. Fractional seconds are kept (`2026-12-01T00:00:00.123Z`). A date-time with an offset is sent as the same instant in UTC.
- `--exclude-node-runs`: leaves out each run's node runs.
- `--limit`: the most runs to list (default 50). The command follows the API's `next` token across pages until it has that many runs or there are no more.

`--workflow`, `--status`, `--result` and `--source` take several values, repeated (`--result FAILED --result CANCELLED`) or comma-separated (`--result FAILED,CANCELLED`). Invalid or empty values (`--workflow a,,b`, `--status ""`) are rejected before any request.

**Example:**
```bash
port api workflows runs list
port api workflows runs list --workflow deploy --result FAILED --created-after 2026-12-01T00:00:00Z
port api workflows runs list --status WAITING_FOR_INPUT
port api workflows runs list --limit 200 --exclude-node-runs
port api workflows runs list --format yaml
```

#### Get a specific workflow run
```bash
port api workflows runs get <run-id> [--org <org-name>] [--format json|yaml]
```

**Example:**
```bash
port api workflows runs get wfr_0123456789abcdef
port api workflows runs get wfr_0123456789abcdef --format yaml
```

#### Get the logs of a workflow run
```bash
port api workflows runs logs <run-id> [--org <org-name>] [--format json|yaml]
```

Prints an array with one item per node run that logged: its `nodeRunIdentifier` and its `logs`, each with `level`, `message`, `createdAt` and `updatedAt`. A run whose nodes logged nothing prints `[]`.

**Example:**
```bash
port api workflows runs logs wfr_0123456789abcdef
port api workflows runs logs wfr_0123456789abcdef --format yaml
port api workflows runs logs wfr_0123456789abcdef | jq -r '.[].logs[].message'
```

#### Trigger a workflow run
```bash
port api workflows runs trigger <workflow-id> [--trigger-node <node-id>] [--inputs <file>|-] [--watch [--timeout <duration>] [--interval <duration>]] [--org <org-name>] [--format json|yaml]
```

Starts a run of the workflow and prints the created run (its `wfr_` identifier, status `IN_PROGRESS`), which you can follow with `runs watch`, `runs get` or `runs logs`.

- `--inputs`: a JSON file holding the run's inputs, or `-` to read them from stdin. It must hold a JSON object; anything else (an array, a string, `null`, invalid JSON) is rejected before any request. Without `--inputs` the run gets empty inputs (`{}`).
- `--trigger-node`: the self-service trigger node to start the run from, one of the node identifiers `port api workflows triggers list` prints. A workflow with several self-service triggers needs it; without it the API answers 422.

- `--watch`: after the run starts, prints its `wfr_` identifier on stderr and follows it as [`runs watch`](#watch-a-workflow-run) does, with the same `--timeout`, `--interval`, progress and exit codes. Only the completed run is printed on stdout, not the created one. `--timeout` and `--interval` without `--watch` are rejected before any request.

The request is sent once and never retried, even after a network error or a 429/5xx answer, so the command can't start a duplicate run. After such an error the run may still have started: check `port api workflows runs list --workflow <workflow-id>` before you try again. An empty `--inputs` or `--trigger-node` is rejected before any request.

**Example:**
```bash
port api workflows runs trigger my_workflow
port api workflows runs trigger my_workflow --inputs inputs.json
jq -n '{env: "prod"}' | port api workflows runs trigger my_workflow --inputs -
port api workflows runs trigger my_workflow --trigger-node my_trigger
port api workflows runs trigger my_workflow --watch --timeout 30m
port api workflows runs trigger my_workflow --format yaml
```

#### Watch a workflow run
```bash
port api workflows runs watch <run-id> [--timeout <duration>] [--interval <duration>] [--org <org-name>] [--format json|yaml]
```

Polls the run until its status is `COMPLETED`, then prints the completed run on stdout. Use it to follow a run started from the UI, an event or an earlier `runs trigger`.

- `--interval`: the time between two polls, a Go duration such as `10s` (default `3s`). It must be positive.
- `--timeout`: how long to wait, a Go duration such as `30m` (default `0`: no timeout). It must not be negative.

Invalid values, and a `--format` other than `json` or `yaml`, are rejected before any request.

While it waits, the command prints its progress on stderr, each line once:

- every change of the run's status (`IN_PROGRESS`, `WAITING_FOR_INPUT`, `CANCELLING`, `COMPLETED`);
- every node run as it completes, with its node run identifier, its node identifier and its result (`SUCCESS`, `FAILED`, `CANCELLED` or `CACHED`);
- every node run waiting for input, with the command that [answers it](#answer-an-input-node-run): `port api workflows runs nodes respond <node-run-id> --button <button-id>`. The watch keeps waiting until the input is given, from the CLI or the UI.

When `--timeout` elapses, or on Ctrl-C, the command stops watching but doesn't cancel the run: it prints on stderr that the run keeps running and the `port api workflows runs watch <run-id>` command that resumes the watch, and doesn't print the run.

| Exit code | Meaning |
|---|---|
| 0 | the run completed with `SUCCESS` |
| 1 | a CLI or API error, including a `COMPLETED` run with no result |
| 2 | the run completed with `FAILED` (the run is printed on stdout) |
| 3 | the run completed with `CANCELLED` (the run is printed on stdout) |
| 4 | `--timeout` elapsed (the run isn't printed) |
| 130 | interrupted with Ctrl-C (the run isn't printed) |

With `--json-errors`, the error is also printed as a JSON document on stdout, after the run when there is one, as for every command: a timeout or Ctrl-C prints only the error document, and a `FAILED` or `CANCELLED` run is followed by it.

**Example:**
```bash
port api workflows runs watch wfr_0123456789abcdef
port api workflows runs watch wfr_0123456789abcdef --timeout 30m
port api workflows runs watch wfr_0123456789abcdef --interval 10s
port api workflows runs watch wfr_0123456789abcdef | jq -r .result
```

#### Cancel a workflow run
```bash
port api workflows runs cancel <run-id> [--force] [--org <org-name>]
```

Asks the API to cancel the run and prints a confirmation on stderr, nothing on stdout. Without `--force` the run is `CANCELLING` until its running nodes finish; `--force` fails them at once. A run that is already completed or already cancelling fails with the API's 409 message.

**Example:**
```bash
port api workflows runs cancel wfr_0123456789abcdef
port api workflows runs cancel wfr_0123456789abcdef --force
```

#### List the responders of an input node run
```bash
port api workflows runs nodes responders <node-run-id> [--org <org-name>] [--format json|yaml]
```

Prints who may [answer](#answer-an-input-node-run) an input node run: an object with `users` (emails), `roles` (role names) and `teams` (each with `identifier` and `title`). The node run identifier is the `wfnr_` identifier [`runs watch`](#watch-a-workflow-run) prints for a node run waiting for input, or a `nodeRuns[].identifier` of `runs get`. A `--format` other than `json` or `yaml` is rejected before any request.

**Example:**
```bash
port api workflows runs nodes responders wfnr_0123456789abcdef
port api workflows runs nodes responders wfnr_0123456789abcdef --format yaml
port api workflows runs nodes responders wfnr_0123456789abcdef | jq -r '.users[]'
```

#### Answer an input node run
```bash
port api workflows runs nodes respond <node-run-id> --button <button-id> [--inputs <file>|-] [--org <org-name>]
```

Answers an input (approval) node run that waits for input and prints a confirmation on stderr, nothing on stdout. The node run identifier is the one [`runs nodes responders`](#list-the-responders-of-an-input-node-run) takes.

- `--button` (required): one of the input node's outlet identifiers (`config.outlets[].identifier`), which [`port api workflows nodes get <workflow-id> <node-id>`](#get-a-specific-workflow-node) prints. A missing or empty `--button` is rejected before any request.
- `--inputs`: a JSON file holding the inputs of the node's form, or `-` to read them from stdin, checked as `runs trigger --inputs` is. Without `--inputs` the answer has empty inputs (`{}`).

The request is sent once and never retried, even after a network error or a 429/5xx answer, since a retried answer could be counted twice or refused after the first one worked. After such an error check the run with `runs get` before you answer again.

The API refuses an answer with its message:

- 400: the button isn't one of the input node's outlets, or the caller has no email (as some service accounts);
- 403: the caller isn't one of the node run's responders;
- 404: the node run doesn't exist;
- 409: the node run no longer waits for input;
- 422: the inputs don't match the node's form.

**Example:**
```bash
port api workflows runs nodes respond wfnr_0123456789abcdef --button approve
port api workflows runs nodes respond wfnr_0123456789abcdef --button reject
port api workflows runs nodes respond wfnr_0123456789abcdef --button approve --inputs inputs.json
jq -n '{reason: "looks good"}' | port api workflows runs nodes respond wfnr_0123456789abcdef --button approve --inputs -
```

#### Update a workflow run's summary
```bash
port api workflows runs update <run-id> (--summary <markdown> | --summary-file <file>|- | --clear) [--org <org-name>]
```

Replaces the run's markdown summary, or removes it, and prints a confirmation on stderr, nothing on stdout. The run identifier is the `wfr_` identifier of the run, for example the one a webhook node sends its executor.

- `--summary`: the markdown summary.
- `--summary-file`: a file holding the markdown summary, or `-` to read it from stdin, read as [`runs trigger --inputs`](#trigger-a-workflow-run) is but not parsed as JSON.
- `--clear`: removes the summary.

Exactly one of the three is required. An empty or blank summary is rejected before any request, since the API would read it as a clear: use `--clear` to remove the summary. The API takes up to 10,000 characters after trimming whitespace and answers 422 for a longer one; 403 and 404 come with the API's message. Each update replaces the summary, so the request is retried on a network error or a 429/5xx answer.

**Example:**
```bash
port api workflows runs update wfr_0123456789abcdef --summary "## Deployed to production"
port api workflows runs update wfr_0123456789abcdef --summary-file report.md
./build-report.sh | port api workflows runs update "$RUN_ID" --summary-file -
port api workflows runs update wfr_0123456789abcdef --clear
```

#### Update a workflow node run
```bash
port api workflows runs nodes update <node-run-id> --data <file>|- [--org <org-name>]
```

Sends the JSON object `--data` holds to the node run unchanged and prints a confirmation on stderr, nothing on stdout. A webhook node's executor uses it to report back, for example to complete its node run with a result. The node run identifier is the `wfnr_` identifier the webhook node sends its executor, or a `nodeRuns[].identifier` of `runs get`.

- `--data` (required): a JSON file holding the update, or `-` to read it from stdin, checked as [`runs trigger --inputs`](#trigger-a-workflow-run) is: it must hold a JSON object.

The API takes `status` (`COMPLETED` or `IN_PROGRESS`), `result` (`SUCCESS` or `FAILED`; a `COMPLETED` status needs one, an `IN_PROGRESS` one has none), `output` (an object the next nodes read), `externalRunId`, `links` (up to 3 URLs), `statusLabel` and `workflowStatusLabel`. It refuses an update with its message: 404 when the node run doesn't exist, 409 when it is already completed, 422 when the fields don't fit.

The request is retried on a network error or a 429/5xx answer. A retry of a `COMPLETED` update whose answer was lost can get a 409 although the update worked: check the node run with `runs get` before you fail.

**Example:**
```bash
port api workflows runs nodes update wfnr_0123456789abcdef --data update.json
jq -n --arg url "$DEPLOY_URL" '{status: "COMPLETED", result: "SUCCESS", output: {url: $url}}' \
  | port api workflows runs nodes update "$NODE_RUN_ID" --data -
```

#### Get the logs of a workflow node run
```bash
port api workflows runs nodes logs <node-run-id> [--org <org-name>] [--format json|yaml]
```

Prints the node run's log entries as an array, each with `level`, `message`, `createdAt` and `updatedAt`; a node run that logged nothing prints `[]`. [`runs logs`](#get-the-logs-of-a-workflow-run) prints the logs of every node run of a run. A `--format` other than `json` or `yaml` is rejected before any request; a missing node run fails with the API's 404 message.

**Example:**
```bash
port api workflows runs nodes logs wfnr_0123456789abcdef
port api workflows runs nodes logs wfnr_0123456789abcdef --format yaml
port api workflows runs nodes logs wfnr_0123456789abcdef | jq -r '.[].message'
```

#### Write logs to a workflow node run
```bash
port api workflows runs nodes write-logs <node-run-id> (--message <text> [--level DEBUG|INFO|WARN|ERROR] | --data <file>|-) [--org <org-name>]
```

Appends log entries to the node run and prints a confirmation on stderr, nothing on stdout. The node run identifier is the one [`runs nodes update`](#update-a-workflow-node-run) takes.

- `--message`: writes one entry with this message, at `--level` (`DEBUG`, `INFO`, `WARN` or `ERROR`, in upper case; default `INFO`).
- `--data`: a JSON file holding an array of entries, each with `level` and `message`, or `-` to read it from stdin, read as [`runs trigger --inputs`](#trigger-a-workflow-run) is. The entries are sent as they are.

One of `--message` and `--data` is required, they exclude each other, and `--level` goes only with `--message`. An empty `--message`, an unknown `--level`, and a `--data` that isn't a JSON array or holds no entry are rejected before any request. The API refuses the entries with its message: 404 when the node run doesn't exist, 409 when it is already completed, 400 or 422 when an entry doesn't fit.

The request is sent once and never retried, even after a network error or a 429/5xx answer, since a retried write would append the entries twice. After such an error check with `runs nodes logs` before you write again.

**Example:**
```bash
port api workflows runs nodes write-logs "$NODE_RUN_ID" --message "Deploying" --level INFO
port api workflows runs nodes write-logs wfnr_0123456789abcdef --message "Rollout failed" --level ERROR
port api workflows runs nodes write-logs wfnr_0123456789abcdef --data logs.json
jq -n '[{level: "INFO", message: "Built"}, {level: "INFO", message: "Pushed"}]' \
  | port api workflows runs nodes write-logs wfnr_0123456789abcdef --data -
```

### Blueprints

#### List all blueprints
```bash
port api blueprints list [--org <org-name>] [--format json|yaml]
```

**Example:**
```bash
port api blueprints list
port api blueprints list --format yaml
port api blueprints list --org production
```

#### Get a specific blueprint
```bash
port api blueprints get <blueprint-id> [--org <org-name>] [--format json|yaml]
```

**Example:**
```bash
port api blueprints get service
port api blueprints get service --format yaml
```

#### Create a blueprint
```bash
port api blueprints create --data <file.json> [--org <org-name>]
```

**Example:**
```bash
# Create blueprint.json first
cat > blueprint.json << 'EOF'
{
  "identifier": "service",
  "title": "Service",
  "icon": "Service",
  "schema": {
    "properties": {
      "name": {
        "type": "string",
        "title": "Name"
      }
    }
  }
}
EOF

port api blueprints create --data blueprint.json
```

#### Update a blueprint
```bash
port api blueprints update <blueprint-id> --data <file.json> [--org <org-name>]
```

**Example:**
```bash
port api blueprints update service --data updated-blueprint.json
```

#### Delete a blueprint
```bash
port api blueprints delete <blueprint-id> [--org <org-name>] [--force]
```

**Example:**
```bash
port api blueprints delete service
port api blueprints delete service --force  # Skip confirmation
```

### Entities

#### List entities
```bash
port api entities list [--blueprint <blueprint-id>] [--org <org-name>] [--format json|yaml]
```

**Examples:**
```bash
# List all entities across all blueprints
port api entities list

# List entities for a specific blueprint
port api entities list --blueprint service

# List with YAML output
port api entities list --blueprint service --format yaml
```

#### Get a specific entity
```bash
port api entities get <blueprint-id> <entity-id> [--org <org-name>] [--format json|yaml]
```

**Example:**
```bash
port api entities get service my-service-1
port api entities get service my-service-1 --format yaml
```

#### Create an entity
```bash
port api entities create <blueprint-id> --data <file.json> [--org <org-name>]
```

**Example:**
```bash
# Create entity.json
cat > entity.json << 'EOF'
{
  "identifier": "my-service-1",
  "title": "My Service",
  "properties": {
    "name": "My Service"
  }
}
EOF

port api entities create service --data entity.json
```

#### Update an entity
```bash
port api entities update <blueprint-id> <entity-id> --data <file.json> [--org <org-name>]
```

**Example:**
```bash
port api entities update service my-service-1 --data updated-entity.json
```

#### Delete an entity
```bash
port api entities delete <blueprint-id> <entity-id> [--org <org-name>] [--force]
```

**Example:**
```bash
port api entities delete service my-service-1
port api entities delete service my-service-1 --force
```

## Common Flags

All commands support these flags:

- `--org <org-name>` - Specify organization (uses default from config if not specified)
- `--format json|yaml` - Output format (default: json)
- `--data <file>` - Input data file for create/update operations (JSON format)
- `--force` - Skip confirmation prompts (for delete operations)

## Global Flags

These flags work with all commands:

- `--config <path>` - Path to configuration file (default: ~/.port/config.yaml)
- `--client-id <id>` - Override client ID from config
- `--client-secret <secret>` - Override client secret from config
- `--api-url <url>` - Override API URL from config

**Example:**
```bash
port api blueprints list \
  --config /path/to/config.yaml \
  --client-id my-client-id \
  --client-secret my-secret \
  --api-url https://api.getport.io/v1
```

## Configuration

Commands use credentials from (in priority order):
1. CLI flags (`--client-id`, `--client-secret`, `--api-url`)
2. Environment variables (`PORT_CLIENT_ID`, `PORT_CLIENT_SECRET`, `PORT_API_URL`)
3. Configuration file (`~/.port/config.yaml`)

## Examples

### Complete Workflow

```bash
# 1. List all blueprints
port api blueprints list

# 2. Get a specific blueprint
port api blueprints get service

# 3. Create an entity
port api entities create service --data entity.json

# 4. List entities for the blueprint
port api entities list --blueprint service

# 5. Get the entity
port api entities get service my-service-1

# 6. Update the entity
port api entities update service my-service-1 --data updated-entity.json

# 7. Delete the entity
port api entities delete service my-service-1
```

### Working with Multiple Organizations

```bash
# List blueprints in production
port api blueprints list --org production

# Create entity in staging
port api entities create service --data entity.json --org staging

# Get entity from production
port api entities get service my-service-1 --org production
```

### Output Formatting

```bash
# JSON output (default)
port api blueprints list

# YAML output
port api blueprints list --format yaml

# Pipe to jq for filtering
port api blueprints list | jq '.[] | select(.identifier == "service")'

# Save to file
port api blueprints list --format yaml > blueprints.yaml
```

## Error Handling

Commands will show descriptive error messages:

```bash
$ port api blueprints get nonexistent
Error: API request failed: 404 Not Found - {"ok":false,"error":"not_found","message":"Blueprint not found"}
```

## Help

Get help for any command:

```bash
port api --help
port api blueprints --help
port api blueprints list --help
```

