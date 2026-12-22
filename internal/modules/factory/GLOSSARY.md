# Software Factory Work Tracking

The vocabulary of Port's Software Factory as the terminal UI shows it: work items moving through the stages of a factory line, with human checkpoints along the way. The terms mirror the Port web app's Factory pages.

## Glossary

### Work

**Assignee**:
The user a work item is assigned to. Together with the requester, it decides whose work item appears under "My work".

**Dashboard**:
One of the two collections of work item lists: My work, which holds the viewer's items, and Factory work, which holds every item in the organization. Each dashboard is a set of presets.

**Factory line**:
An ordered sequence of stages that a work item travels through from start to finish. Work items are grouped by their line in the lists.

_Avoid_: Pipeline, workflow (except as the executor type "custom workflow")

**Outcome**:
How a closed stage run ended, such as success, rejected, changes requested, needs info, or taken over. All but success and taken over count as failures.

**Preset**:
A named, fixed query over work items, shown as a tab on a dashboard, such as "Waiting for me" or "Past work".

**Requester**:
The user who asked for a work item. Together with the assignee, it decides whose work item appears under "My work".

**Work item**:
A unit of work moving through a factory line, usually created from an external source such as a Jira issue or GitHub issue. At any moment it sits at one stage and in one state.

_Avoid_: Task, ticket

**Work item state**:
Where a work item is in its lifecycle: queued, running, awaiting input, failed, done, or cancelled. It is distinct from stage status, which describes one stage in the stage rail.

_Avoid_: Status

### Stages and execution

**Artifact**:
A named output a stage run produces, such as a markdown document, a URL, or structured data.

**Executor**:
What does the work of a stage: a human, a custom workflow, or a managed agent such as Claude, Devin, Factory AI, or Foundry.

**Human intervention**:
A recorded instance of a person stepping in to steer or finish a stage run's work. A run counts as taken over once it has one.

**Max tries**:
The number of tries a stage allows before it runs out. Stages with a configured stage entity default to three, and stages without one have no limit.

**Out of tries**:
The condition where the current stage's latest try failed and its try number has reached the stage's max tries, so no further try remains.

**Stage**:
One position in a factory line, worked by a single executor and guarded by checkpoints. Its identifier is qualified by its line.

_Avoid_: Step, phase

**Stage rail**:
The row of a line's stages in the work item screen, showing each stage's status and which one is selected.

**Stage run**:
One attempt, a try, at executing a stage for a work item. It is running, awaiting input, or closed, and once closed it has an outcome.

**Stage status**:
How one stage appears in the stage rail, such as not started, running, success, or skipped. It is derived from the work item's state and its stage runs, and is distinct from work item state. The web app spells "canceled" here and "cancelled" for work item state, and the TUI follows it.

**Take over**:
A human taking a running or failed work item's current stage away from its executor, optionally leaving guidance. While the run is still open it is called "taken over", which is distinct from the closed outcome of the same name.

_Avoid_: Claim

**Try**:
The numbered attempt of a stage run, counted against max tries. Answering a needs-info question re-runs the same try, and "retry" is reserved for the user action on a failed work item.

### Checkpoints and human input

**Checkpoint**:
A condition a stage must satisfy before it completes. It is one of three types: human input, entity condition, or schema.

_Avoid_: Check, gate

**Checkpoint result**:
Where a checkpoint stands within a stage run, such as pending, approved, answered, rejected, or not reached. Passed and approved both count as passed.

**Entity condition**:
A checkpoint type that passes when a Port entity meets a stated condition, showing progress while it is pending.

**Pending input**:
A human-input checkpoint that is currently waiting for a response, together with its form and its responders.

**Responder**:
A user, team, or role allowed to answer a pending input. A viewer can answer when they match any responder.

_Avoid_: Approver, reviewer

**Schema checkpoint**:
A checkpoint type whose schema defines the artifacts the stage is expected to produce.

**Waiting on**:
The users and teams a work item is currently waiting for a response from.

_Avoid_: Blocked on
