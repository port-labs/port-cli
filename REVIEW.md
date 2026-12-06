# Review rules

Apply these to changed lines only. Don't report what CI already fails on (linters, formatting, build errors,
failing tests).

## Severity

- **Blocker**: don't merge until it's fixed. Security, and anything likely to happen that would hurt users.
- **Should fix**: fix it in this PR. Operational excellence and spec compliance.
- **Nit**: fix it now or in a follow-up. Coding standards, smells and docs.

A rule overrides a smell.

## Coding standards

### Types and validation

- **Untyped data where a type fits.** Use a real type instead of `interface{}`/`any`, `map[string]any` or an
  unchecked type assertion when the shape is known. Use the comma-ok form for type assertions.
- **Untrusted input not validated.** User input, flags, API responses and config files must be validated and the
  failure case handled, not assumed to be well-formed.

### Naming

- **Mysterious Name.** A new name that doesn't reveal intent. Use the terms Port's docs and API use for
  resources (blueprint, entity, action, scorecard, …).

### Comments

- **New code comment.** Only a one-line note on a non-obvious _why_ that would otherwise be lost.
- **Deleted comment that is still true.** Keep existing comments unless they're wrong.

### Smells

- **Duplicated Code**: same logic in more than one place → extract and share.
- **Feature Envy**: method uses another type's data more than its own → move it there.
- **Data Clumps**: same fields travel together → bundle into one type.
- **Primitive Obsession**: primitive stands in for a domain concept → give it a type.
- **Repeated Switches**: same branching on the same value in several places → one shared map or interface.
- **Shotgun Surgery**: one change needs scattered edits → co-locate what changes together.
- **Divergent Change**: one package changes for unrelated reasons → split it.
- **Speculative Generality**: abstraction for needs nobody has → inline it.
- **Reinvented Wheel**: hand-rolled code or a new dependency for what the stdlib or an existing dependency does → use it.
- **Message Chains**: caller navigates a long chain of fields or calls → hide the walk behind one method.
- **Middle Man**: unit mostly delegates → call the target directly.

## Operational excellence

### Data and performance

- **Unbounded data loaded at once.** Data with no limit on size or count (all entities of a blueprint, a long
  list of runs or audit logs) must be paginated or streamed, not loaded in full. Flag an unpaginated API call
  or an unbounded goroutine fan-out.
- **Many single requests instead of a bulk request.** An API call per item inside a loop, when a bulk
  endpoint exists.

### Compatibility

- **Breaking CLI change with no stated impact.** Renaming or removing a command, flag, output field or exit
  code, or changing a default, must be called out in the PR description and `CHANGELOG.md`.
- **Output that scripts parse.** Machine-readable output (JSON, exit codes) stays stable; human messages and
  errors go to stderr.

### Security

- **Secret exposed.** A token, client secret or auth header in a log, error, debug output or stored file with
  loose permissions. Print an id or a fingerprint instead.
- **Credentials sent to the wrong host.** Tokens go only to the configured Port API URL; re-check redirects.
- **Untrusted value in a command or path.** Parameterize it or validate it; no shell interpolation of user
  input, no path traversal.

### Smells

- **Race Condition**: concurrent read-then-write on shared state (including token or config files) → atomic
  write, lock, or serialize.
- **Error Handling**: error swallowed, wrapped without context, leaks internals, or leaves partial state →
  return it wrapped (`%w`) with context, and clean up.
- **Resource leak**: unclosed response body, file or goroutine without a way to stop → `defer` the close, pass a
  `context.Context`.
- **Redundant Queries**: same data fetched more than once → fetch once and reuse it.

## Tests

- **Changed behavior without a test.** New or changed logic has a test that asserts the claimed behavior,
  including the failure path.

## Spec compliance

Quote the spec line, or the PR description's claim, for each finding.

- **Symptom Fix**: the diff raises a limit, timeout or retry count without evidence of what fails, or misses the cause.
- **Unreachable Claim**: the PR description claims an outcome the changed code can't produce.
- **Unverifiable Claim**: the PR description makes no checkable claim, or the tests don't assert it.

With a spec only (a Port task or an issue):

- **Missing Requirements**: spec asks for something that isn't in the diff.
- **Partial Requirements**: spec asks for something only partially implemented.
- **Scope Creep**: diff implements something the spec didn't ask for.
- **Incorrect Implementation**: spec asks for something implemented incorrectly.

## Docs

Only when the diff changes user-facing behavior or a docs file (`README.md`, `docs/`, `CHANGELOG.md`).

- **Fact copied.** A fact written in two places → keep one and link to it.
- **Contradiction.** The change disagrees with the code or other docs: a command or flag that doesn't exist, a
  path that moved → fix the wrong source.
- **Missing docs.** A new or changed command or flag isn't reflected in the docs or `CHANGELOG.md`.
