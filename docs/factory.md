# Factory dashboard (experimental)

`port factory dashboard` is a terminal UI for Port's Software Factory.

> **Warning:** This is an experimental feature. It may change or be removed in any release.

```bash
port factory dashboard        # or: dash
port factory dashboard --web  # open Port Factory in the browser instead
```

| Flag | Does |
| --- | --- |
| `--org` | Use this organization instead of the default one |
| `--user` | Show another user's work, by user identifier (usually their email). It uses their identifier and teams instead of your login |
| `--theme` | Choose a [theme](#themes) |
| `--web` | Open Port Factory in the browser, on the organization you're logged in to with `port auth login`. Without a login, for example with client credentials only, it opens whichever organization the browser is signed in to. Can't be combined with `--user` or `--theme` |

It uses the CLI's credentials. Log in with `port auth login`: "My work" is resolved from the signed-in user, so client credentials work only if they act as a user, or together with `--user`.

## Dashboards

There are two dashboards, the same views as in the web app's Factory section. Press `d` to switch between them. Each keeps its own tab, selection, and filter.

### My work

The header shows it with your first name, such as "Dana's work".

| Tab | Shows |
| --- | --- |
| **Waiting for me** | Items waiting on you or your teams that are *awaiting input* or *failed* |
| **My active work** | Items waiting on you or your teams, assigned to you, or requested by you that are *queued*, *awaiting input*, *running*, or *failed* |
| **My past work** | Items assigned to or requested by you that are *done* or *cancelled* |

### Factory work

| Tab | Shows |
| --- | --- |
| **Active work** | Every item that is *queued*, *awaiting input*, *running*, or *failed* |
| **Past work** | Every item that is *done* or *cancelled* |

`enter` opens a work item. Like the web page, it has a stage rail, a panel for the selected stage (progress, tries, pull requests, artifacts, checkpoints), and the work item details. Narrow terminals stack these.

Both dashboards group rows by factory line, like the web pages, with the newest update first in each line. A tab loads at most 1,000 items, and past that the newest ones can be missing. The open tab refreshes every 30 seconds, and again when you switch to it. An open work item refreshes every 10 seconds until it closes.

### Keys

| Where | Key | Does |
| --- | --- | --- |
| List | `↑↓` `j k`, `ctrl+d ctrl+u` (half page), `g G` | Move |
| | `tab` `shift+tab`, `←→` `h l`, `1`–`3` | Switch tab |
| | `d` / `D` | Next / previous dashboard |
| | `/`, then `enter` | Filter by title or identifier |
| | `esc` | Clear the filter |
| | `enter` | Open the work item |
| | `q` | Quit |
| List & item | `i` | Provide input (approve, reject, answer questions), when you, your team, or your role can answer |
| | `r` | Retry a failed item (asks first) |
| | `t` | Take over a running or failed stage, with optional guidance. If the stage is already yours, it says so instead |
| | `c` | Cancel the item (asks first) |
| | `o` / `s` | Open in Port / open the source (Jira, GitHub, and so on) |
| | `R` | Refresh |
| Item | `↑↓` `j k`, `ctrl+d ctrl+u` | Scroll |
| | `←→` `h l` | Pick a stage in the stage rail |
| | `e` | Open the stage's agent session |
| | `p` / `P` | Open the pull request on its git provider / its page in Port, when the work item has one. With several, click a link in the stage panel |
| | `esc`, `q` | Back |
| Input form | `tab` `shift+tab` | Move between fields and buttons |
| | `←→` | Pick an option or a button |
| | `enter` | Press a button, or start a new line in a text field |
| | `ctrl+d ctrl+u` | Scroll, even while typing in a field |
| | `esc` | Close the form without answering |
| Anywhere | `ctrl+c` | Quit |

## Themes

Two themes are built in. `port` (the default) uses Port's own colors, with a light and a dark variant picked from your terminal. `classic` has solid chips.

Choose one with `--theme classic`, or in `factory.toml` next to the CLI's config file (`~/.port/factory.toml` by default). The file can also define your own themes. Each one starts from `port` or `classic` and overrides any color:

```toml
theme = "dracula"

[themes.dracula]
base = "port"            # or "classic"
background = "#282a36"   # your terminal background, used to tint chips
accent = "#bd93f9"       # titles, keys, the active tab
muted = "#6272a4"        # secondary text
faint = "#44475a"        # stages not reached yet
border = "#44475a"
link = "#8be9fd"
button = "#f8f8f2"       # primary buttons, and button_text on them
button_text = "#282a36"
danger = "#ff5555"       # danger buttons
queued = "#6272a4"
running = "#8be9fd"
awaiting_input = "#f1fa8c"
failed = "#ff5555"
done = "#50fa7b"
cancelled = "#6272a4"
rejected = "#ffb86c"     # rejected, changes requested
taken_over = "#bd93f9"
live = "#8be9fd"         # the running stage in the stage rail
pr_open = "#8be9fd"      # open pull requests
pr_merged = "#bd93f9"    # merged pull requests
```

Colors are `#rrggbb`, `#rgb`, or an ANSI color number (`"0"` to `"255"`) to follow your terminal's palette. `background` must be a hex color. A misspelled setting, or a bad color in the theme you use, stops the program with an error.
