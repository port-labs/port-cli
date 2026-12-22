# Factory dashboard

The terminal UI behind `port factory dashboard` (`internal/commands/factory.go`). It mirrors the web app's Factory
pages. `GLOSSARY.md` defines the domain terms, and `docs/factory.md` is the user guide.

- `.`: work item queries (dashboard presets), detail, and actions. `Client` wraps `internal/api`: it renews the login
  during a long session, sends each request once, refuses redirects, and cleans responses for the terminal
- `theme`: the `port` and `classic` palettes, and custom themes
- `settings`: the `factory.toml` file
- `ui`: bubbletea models for the list, detail, input form, and modals

## The web app is the spec

Behaviour, queries, permission rules and user-facing copy come from Port's web app. Mirroring code carries a comment
naming the frontend function or constant it mirrors: search the frontend for that name to find the spec, and keep the
comment when you change the code. Before adding a dashboard or an action, find the web page or dialog that does it and
copy its queries, rules and copy.

Facts the frontend doesn't make obvious:

- The web app resolves "who am I" from the profile endpoint (email, teams, roles per org), not from the `_user` entity.
  Permission checks such as who can answer an input use the profile, so they work only with a token that acts as a user.
  Without a profile, the TUI lets the server decide.
- The Factory list pages group on the server. Group order isn't in the frontend; the TUI sorts groups by title.
- Entity search is paginated and capped, and the TUI sorts after fetching, so a truncated list isn't the newest items.

These differences from the web app are deliberate; keep them unless the user asks:

- Retry asks for confirmation first, because it changes production work.
- The cancel dialog names the work item.
- Each preset has its own empty-state copy.
- The take-over dialog has no "Copy prompt for my agent".

## Terminal safety

API text is untrusted terminal output: a title can carry escape sequences. `Client.Do` cleans every decoded
response; raw JSON (`json.RawMessage`) escapes that, so clean it where you decode it. Links from work item data open
only when they're http(s).

## Theme

The `port` theme comes from Port's Anchor design tokens and the factory blueprints' state and outcome enum colors. UI
code takes colors from the active `theme.Palette` by role. A new role needs a value in every built-in theme and a key in
`theme.Spec`.

## Verification

- Retry, cancel, take-over, and answering an input change real production work items. Ask the user before doing any of
  them.
- To check rendering, run it in tmux and read the screen. Loading takes a few seconds; wait until the "loading" spinner
  is gone.

  ```bash
  tmux new-session -d -s t -x 120 -y 40 './bin/port factory --experimental-factory dashboard'
  tmux send-keys -t t <keys>
  tmux capture-pane -t t -p
  ```
