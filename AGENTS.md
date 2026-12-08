# Atria - Agent Conventions

> Internal development conventions. See README.md for user documentation.

## Project Overview

Atria is a Go TUI tool for managing multiple AI coding agents (Claude Code, Codex, OpenCode) running in terminal tabs/panes. Built with Bubble Tea (bubbletea, lipgloss, bubbles).

## Code Style

- Idiomatic Go: follow Effective Go patterns, standard naming conventions
- Format all code with `gofmt` / `goimports`
- Error handling: return errors, don't panic. Wrap errors with context using `fmt.Errorf("context: %w", err)`
- No `log.Fatal` outside `main.go`, in `internal/` or `libatria/`. Only `main.go` may exit the process

## Commit Messages

- Subject: max 50 chars, capitalized, imperative mood (e.g. "Add feature" not "Added feature")
- Blank line between subject and body
- Body: wrapped at 72 chars, describe what and why, not how

## Project Structure

```
main.go                          # Entry point
internal/
  config/config.go               # TOML config parsing
  model/types.go                 # App types (Project, AgentSession)
  model/store.go                 # In-memory store + JSON persistence
  tui/app.go                     # Root Bubble Tea model
  tui/messages.go                # tea.Msg types
  tui/commands.go                # tea.Cmd factories
  tui/keys.go                    # Key bindings
  tui/styles.go                  # Lip Gloss styles
  tui/settings.go                # Settings screen (config editor)
  tui/projectlist.go             # Agent list view (agents dashboard)
  tui/chatview.go                # Chat/send view
  tui/termview.go                # Embedded terminal view (PTY backend)
  tui/paths.go                   # Path display utilities (contractHome)
  tui/gitinfo.go                 # Git worktree detection
libatria/                        # Public library; see docs/libatria/README.md and API.md
  stack.go                       # Open, Stack: probe integrations, pick the primary, toggle at runtime
  registry.go                    # Names, Source, Prefix, Rank, EnvMatches
  agent/agent.go                 # Type, Status, Types, constants
  agent/detect.go                # Agent detection from session title
  agent/classify.go              # Status classification from screen text
  agent/patterns.go              # Per-agent regex registry
  agent/installed.go             # Which agent binaries are on PATH
  agent/process.go               # FindProcess: the agent process on a TTY
  agent/launch.go                # ShellQuote, LaunchCommand, Launch
  agent/send.go                  # SendPrompt (two-step send, Copilot per-rune path)
  terminal/backend.go            # Backend interface and named optional interfaces
  terminal/keys.go               # Named keys, SendKey
  terminal/errors.go             # ErrUnavailable, timeouts
  terminal/process.go            # ProcessesOnTTY, ProcessCWD
  terminal/composite.go          # Composite backend (primary + integrations)
  terminal/cache.go              # Cached session list with TTL
  terminal/cwd.go                # CWD discovery strategies (shared)
  terminal/tty.go                # TTY lookup by PID
  terminal/screentrim.go         # Screen tail trimming
  terminal/kitty/client.go       # Kitty backend (kitten @ CLI via socket)
  terminal/wezterm/client.go     # WezTerm backend (wezterm cli)
  terminal/deviceterm/client.go  # DeviceTerm backend (deviceterm CLI, Automation tab)
  terminal/iterm/proto/api.proto # iTerm2 protobuf spec (trimmed)
  terminal/iterm/proto/api.pb.go # Generated protobuf Go code
  terminal/iterm/conn.go         # iTerm2 WebSocket connection manager
  terminal/iterm/client.go       # iTerm2 backend (native protobuf API)
  terminal/tmux/client.go        # tmux backend
  terminal/pty/client.go         # PTY backend (built-in multiplexer)
  terminal/pty/session.go        # PTY session (process + vt10x emulator)
  watch/tracker.go               # Tracker: per-session status state machine
  watch/identify.go              # Identify: is this session an agent, in which directory
  watch/watcher.go               # Watcher: goroutine poller emitting events
  watch/event.go                 # Event, Snapshot, event and removal kinds
```

## Commands

- **Build:** `go build ./...`
- **Test:** `go test ./...`
- **Lint:** `golangci-lint run ./...`
- **Format:** `goimports -w .`

## Testing

- Use `_test.go` files in the same package
- Table-driven tests for logic (detection, classification, parsing)
- Use `t.TempDir()` for filesystem tests
- Mock the `terminal.Backend` interface for tests that need terminal operations

## Architecture Rules

- All terminal backend calls must happen in `tea.Cmd` functions (never in Update/View)
- TUI Model owns all state; terminal/project packages are stateless
- Use `tea.Batch` for parallel commands, sequential when dependencies exist
- Monitor processes are OS-level (spawned via os/exec), not goroutines
- Enabled integrations whose probes pass contribute sessions regardless of environment match. Environment matching decides primary selection and Active status. DeviceTerm remains primary or absent.
- Nothing under `libatria/` imports `internal/`, bubbletea, or lipgloss, and `terminal` never imports `agent` (`agent` imports `terminal`; `terminal/tmux` imports `agent`; `watch` imports both; the root imports all). Check with `go list -deps ./libatria/... | grep -E 'atria/internal|bubbletea|lipgloss'`, which must print nothing.
- Backend assembly and integration toggling go through `libatria.Open` and `Stack.Enable`/`Disable`. The TUI never constructs a terminal client or mutates the composite.
- Status and discovery rules live in `libatria/watch` (`Tracker`, `Identify`). TUI handlers adapt their results; they don't reimplement them.

## Key Patterns

- Two-step send for raw-mode TUI agents: `SendText(text)`, 50ms sleep, `SendText("\r")`
- Session list cached with 5s TTL, invalidated after mutations
- Agent detection: `✳` prefix or "claude" -> Claude; "opencode" -> OpenCode; "codex" -> Codex; "maki" -> Maki. Maki sets no terminal title, so `watch.Identify` falls back to its type from the agent process on the TTY when the screen names no agent
- Config uses TOML at `~/.config/atria/config.toml`
- Multiple agents per directory: sessions keyed by SessionID, not ProjectDir
- Bell notification: write `\a` to `/dev/tty` (not stderr) to work through Bubble Tea
- Settings screen: `I` key opens settings; integrations toggled immediately with probe, config persisted to TOML

## Integrations

### iTerm2 (`integrations = ["iterm2"]`)

Uses iTerm2's native protobuf-over-WebSocket API via Unix socket. No external dependencies.

**Requirements:**
- iTerm2 with Python API enabled (Settings > General > Magic > Enable Python API)

**Authentication:**
- Inside iTerm2 (`TERM_PROGRAM == "iTerm.app"`): auth credentials (`ITERM2_COOKIE`) are pre-set by iTerm2 for child processes. If missing, AppleScript requests them interactively — safe because this runs before the TUI alt screen at startup.
- Outside iTerm2 (Terminal, tmux, Kitty): passive discovery only (`noPrompt` mode). Connects without credentials; works when iTerm2 has automation auth disabled. No AppleScript dialogs are triggered. To disable auth: create `~/.config/iterm2/disable-automation-auth`.
- Settings toggle (during TUI): always `noPrompt` — no system dialogs over alt screen. Config is saved so auth happens on next restart if needed.
- Library callers (`libatria.Options.ITermPromptAnywhere`): every iTerm2 client the stack builds may prompt, in `Open`, `Enable`, and `Reprobe`, from any terminal or none. It's meant for a background process with no screen of its own. Atria doesn't set it.
- A declined or timed-out AppleScript request turns prompting off for every iTerm2 client of the stack, reconnects included, until `Stack.Reauthorize`. Atria never calls it, so restarting atria is how to try again.

**Design decision:** AppleScript auth is intentionally suppressed outside iTerm2 and during TUI operation. Cross-terminal discovery without valid credentials requires disabling iTerm2's automation auth. The alternative (prompting from any terminal) causes unexpected macOS Automation dialogs at startup. This is atria's choice, not a limit of the library: `ITermPromptAnywhere` exposes the alternative as an opt-in for callers without a TUI.

### tmux (`integrations = ["tmux"]`)

Agent sessions are discovered across all tmux sessions via `list-panes -a`.
Each agent gets its own window; the tmux pane ID (`%0`, `%1`, etc.) serves as
the session ID.

**Config options:**
- `tmux_path` — path to tmux binary (default: found via `$PATH`)
- `tmux_session` — optional launch-session override (default: empty = current
  tmux session when inside tmux, detached `atria` fallback otherwise)

**Requirements:**
- `allow-rename on` (tmux default) for Claude Code's terminal title escape sequences to work as `pane_title`

**Probe:** `Available` runs one `list-sessions`. No server passes; a server that times out or refuses the connection shows tmux as unavailable in Settings, with the reason.

**Focus behavior:**
- `select-window -t <id>` + best-effort `switch-client -t <owning session>`
- Works automatically when Atria runs inside tmux
- When not in tmux, silently no-ops — users can `tmux attach -t atria` when
  using the detached fallback session

**MonitorOutput:** Unsupported (no-op with error). Screen reads every 3s are the primary status mechanism.

### Kitty (`integrations = ["kitty"]`)

Uses the `kitten @` CLI over a Unix socket (`KITTY_LISTEN_ON`) to avoid TTY-based escape sequences that conflict with Bubble Tea's alternate screen.

**Requirements:**
- Kitty terminal with remote control enabled: `allow_remote_control yes` in `kitty.conf`
- Unix socket listener: `listen_on unix:/tmp/kitty-{kitty_pid}` in `kitty.conf`
- `KITTY_LISTEN_ON` environment variable (set automatically by Kitty when `listen_on` is configured)

**Config options:**
- `kitten_path` — path to kitten binary (default: found via `$PATH`)

**Session mapping:** Each Kitty window becomes a session. The window ID serves as the session ID. Window titles are used for session names (agent detection works via title, same as other backends). CWD is read from Kitty's window metadata.

**Focus behavior:**
- `focus-window --match id:<id>` via socket to switch to the agent's Kitty window
- Works when Atria runs inside Kitty

**MonitorOutput:** Unsupported (no-op with error). Screen reads via `get-text --extent screen` are the primary status mechanism.

### WezTerm (`integrations = ["wezterm"]`)

Uses WezTerm's `wezterm cli` over a Unix socket (auto-discovered via `WEZTERM_UNIX_SOCKET`). No external dependencies beyond the `wezterm` binary.

**Requirements:**
- A running WezTerm instance (`wezterm cli` auto-discovers the Unix socket)

**Config options:**
- `wezterm_path` — path to wezterm binary (default: found via `$PATH`)

**CLI commands used:**
- `wezterm cli list --format json` — flat JSON array with `pane_id`, `title`, `cwd`, `tty_name`
- `wezterm cli get-text --pane-id <ID>` — screen content
- `wezterm cli send-text --pane-id <ID> --no-paste` — send text via stdin
- `wezterm cli spawn` — launch new tab (default: in current window)
- `wezterm cli activate-pane --pane-id <ID>` — focus pane

**Session mapping:** Each WezTerm pane becomes a session. The pane ID serves as the session ID. Pane titles are used for session names (agent detection works via title). CWD and TTY are available directly from list output (no `ps` lookup needed, unlike Kitty).

**Focus behavior:**
- `activate-pane --pane-id <id>` to switch to the agent's WezTerm pane
- Works when Atria runs inside WezTerm

**MonitorOutput:** Unsupported (no-op with error). Screen reads via `get-text` are the primary status mechanism.

### DeviceTerm (`integrations = ["deviceterm"]`)

Uses the `deviceterm` CLI, spawned as a direct child process for every call. Atria must run inside a DeviceTerm **Automation tab** (Shell ▸ Open Automation Tab, ⇧⌘T): the daemon authenticates each CLI call by walking its parent chain back to that tab, and only a human-opened Automation tab holds the automation grant that `capture-text`, `send-input`, `focus`, and `tab open` require. Never spawn the CLI detached (`setsid`, a reparented launcher) — it would lose the ancestry and be refused.

**Requirements:**
- DeviceTerm v0.11.0 or later (`pane list --all`, per-pane `terminal.title` and `terminal.tty`, `session show`, `send-input --raw`, lowercase ids). There is no version check: an older CLI has no `session` verb, so the grant check fails with `cli.invalidUsage`, which Atria reports as "requires DeviceTerm 0.11.0 or later".
- Atria running in an Automation tab

**Config options:**
- `deviceterm_path` — path to deviceterm binary (default: found via `$PATH`, then `$DEVICETERM_SHIM_DIR/deviceterm`)

**Activation (`Available()`):**
1. Binary resolves and `DEVICETERM_SESSION` is set (Atria's own session id).
2. `deviceterm session show --json` reports the caller's authority in one daemon-wide round trip: `{id, role, automationGrant}`. The boolean is the authority; `role` is metadata and is not read. Four states, classified by `grantState`:
   - `automationGrant: true` → active;
   - `false` with `id` present → enabled but inactive, "open an Automation tab";
   - `false` with `id` omitted (outside any tab, or ancestry broken as under tmux) → "not recognized as a DeviceTerm session";
   - typed `transport.*` error, nonzero exit → "DeviceTerm unreachable: <code>".

**CLI commands used:**
- `deviceterm session show --json` — grant check, run in `Available()` and at the top of every `ListSessions()`
- `deviceterm pane list --all --json` — flat array of every pane across all visible windows; terminal rows carry `terminal.{sessionId,title,tty,cwd}`
- `deviceterm pane capture-text <pane> --json` — viewport text (`--ansi` for the styled read); no scrollback
- `deviceterm pane send-input --json --raw <pane> -- <text>` — text as written, no C-escape decoding; raw CR submits
- `deviceterm pane focus <pane>` — commits window + tab + pane
- `deviceterm tab open --json` — waits for the session and returns `.pane.id`

**Errors:** JSON verbs emit `{"error":{"code","message","details"}}` on stdout with exit 1. `run()` decodes it into `*CLIError`; branch on `Code`, never on message text. Empty stdout on failure is an untyped error (stderr is used).

**Session mapping:** Each terminal pane is a session; the pane `id` (== `terminal.sessionId`, a lowercase UUID) is the session ID. `terminal.title` is the pane's own live label (OSC title, then user-assigned name, then cwd basename), so two agents split in one tab are typed independently. `terminal.tty` populates `Session.TTY`, so the composite's `SetSelfTTY` filter drops Atria's own pane and TTY dedup works as for any other backend; it is absent only transiently before a shell attaches. Enumeration is two subprocesses per refresh (`session show`, `pane list --all`) behind the session-list cache (`cache_ttl`, 5s by default). A lost grant or any listing failure fails the whole refresh rather than returning a partial list, because Atria drops tracked sessions that go missing. `GetVar("path")` returns the `terminal.cwd` cached by the last successful `ListSessions`, without revalidating the grant; the field itself is grant-gated and best-effort, and an empty value falls through to the `lsof`-by-TTY and name-matching strategies.

**Composite role — primary or absent:** DeviceTerm is registered only as a primary candidate and is **never** appended to the composite `integrations` list (no `deviceterm:` prefix exists at runtime). A granted Automation tab is never inside tmux, Kitty, WezTerm, or iTerm, and outside one DeviceTerm cannot capture, send, or focus, so it would contribute sessions it cannot service. Enabled but not granted, it contributes nothing, because outside an Automation tab it cannot capture, send, or focus. `libatria.Stack.Enable` promotes it to primary (demoting PTY to `pty:`) instead of adding an integration entry; `Disable` selects the highest-ranked remaining backend whose environment matches, falling back to PTY. DeviceTerm rows carry TTY metadata, so a prefixed secondary role would be possible, but secondary discovery is unsupported because no use case needs it.

**Limitations:**
- `terminal.cwd` is best-effort; DeviceTerm omits it when the session's process identity is ambiguous.
- A grant revoked mid-session (GUI connection lost) fails every refresh with the Automation-tab reason. The grant belongs to the tab and only the GUI issues one, so recovery means restarting Atria in a new Automation tab.
- The styled capture leaves rows that are only background color uncolored or dropped (the formatter judges blankness by text). Cosmetic; status uses the plain read.
- tmux nested inside a DeviceTerm tab breaks process ancestry; `session show` returns no `id` and Atria reports the session as unrecognized.

**MonitorOutput:** Unsupported (no-op with error). Screen reads via `pane capture-text` are the primary status mechanism.

### PTY (built-in, always available)

Built-in terminal multiplexer — no external dependencies. Each agent runs in its own pseudo-terminal with a vt10x emulator. Screen reads come directly from the in-memory buffer (sub-millisecond, no subprocesses).

**Config options:**
- `pty_cols` — terminal width (default: 120)
- `pty_rows` — terminal height (default: 40)
- `focus_mode` — `"embedded"` (default); `"terminal"` reserved for future external attachment

**Architecture:** Each session = child process in PTY + vt10x terminal emulator + reader goroutine. The reader feeds raw PTY output to vt10x, intercepts bell characters (`\x07`) for attention detection, and captures OSC title changes for session names.

**Focus behavior:**
- Focus key switches to an embedded terminal view inside Atria
- Full keystroke forwarding (all keys except `Ctrl+\` which returns to project list)
- 100ms refresh rate when viewing terminal (vs 3s for background status detection)

**Bell detection:** Reader goroutine sets `bellPending` flag when `\x07` is seen in raw PTY output. `ReadScreen` prepends `\x07` to output when pending, so `HasBell()` in the monitor works unchanged.

**Session name (title):** vt10x parses OSC 0/1/2 escapes natively. `Title()` is read after each write to update the session name. Claude Code's terminal title updates work automatically.

**Process exit:** Reader goroutine detects EOF on PTY master → marks session as exited. `ListSessions()` filters exited sessions. Existing orphan detection handles cleanup.

**Cleanup:** `Close()` closes each PTY (which unblocks the reader) and sends SIGTERM. SIGKILL follows only if the reader has not finished within 2s, so process termination is not guaranteed.

**MonitorOutput:** Unsupported (no-op with error). Screen reads are the primary mechanism.

### Composite Architecture

PTY is always the base, and iTerm2/tmux/Kitty/WezTerm act as **discovery integrations** that find existing agent sessions. DeviceTerm is the exception: it is either the launch primary or absent, never a discovery integration (see its section).

```
CachedBackend → CompositeBackend
  primary: pty.Client (launch + manage)
  integrations:
    - iterm.Client    (discover + read)
    - tmux.Client     (discover + read)
    - kitty.Client    (discover + read)
    - wezterm.Client  (discover + read)
  deviceterm.Client is never listed here: primary or absent
```

- **Primary** backend handles `NewSession()` (launches). Chosen by `libatria.Open` from environment and available integrations, and re-derived by `Stack.Enable`/`Disable`: DeviceTerm in a granted Automation tab, tmux in tmux, Kitty in Kitty, WezTerm in WezTerm, iTerm in iTerm, PTY otherwise.
- **Integrations** contribute to `ListSessions()` and handle `ReadScreen/SendText/FocusSession/GetVar` for their own sessions.
- **Session ID routing**: integration sessions get prefixed (`iterm:`, `tmux:`, `kitty:`, `wezterm:`, `pty:`). The composite strips prefixes when delegating. When PTY is primary, its sessions are unprefixed (`pty-N`).
- **Deduplication**: sessions sharing the same TTY are deduplicated (primary wins).
- **Focus**: PTY sessions (`Source == "pty"`) open the embedded terminal view. Integration sessions delegate to native focus (iTerm tab switch, tmux select-window, Kitty/WezTerm focus).

**Config:**
```toml
integrations = ["iterm2", "tmux", "kitty", "wezterm", "deviceterm"]  # backends to probe
```

**Launch target selection** (no config needed — derived automatically):
- `$DEVICETERM_SESSION` set + deviceterm available (`session show` reports a grant) → launch via DeviceTerm
- `$TMUX` set + tmux integration available → launch via tmux
- `$KITTY_WINDOW_ID` set + kitty integration available → launch via Kitty
- `$TERM_PROGRAM == "WezTerm"` or `$WEZTERM_UNIX_SOCKET` set + wezterm integration available → launch via WezTerm
- `$TERM_PROGRAM == "iTerm.app"` + iterm2 integration available → launch via iTerm
- Otherwise → launch via PTY

When the primary is non-PTY, PTY is added as an integration (`pty:` prefix) so its sessions remain discoverable. When PTY is promoted back to primary at runtime, that entry is *detached* (`DetachIntegration`), not removed, because `RemoveIntegration` closes the backend and would kill every embedded session.

### Explicit Integrations

Integrations must be explicitly enabled via config or the settings screen (`I` key). No auto-detection — if `integrations` is not set, only the built-in PTY backend is used.

**Integration states:**
- **disabled** — not in config (default)
- **enabled** — in config; binary found but environment doesn't match (e.g. tmux enabled but not running inside tmux)
- **active** — enabled + probe OK + environment matches (e.g. tmux enabled and running inside tmux)

**Settings screen (`I` key):**
- Toggle integrations on/off with immediate effect
- Add/remove watch directories via directory browser
- Edit default agent, PTY dimensions, tmux launch session
- Changes persist to `~/.config/atria/config.toml`
- Config is saved before runtime mutations — save failure leaves runtime unchanged
- CompositeBackend mutations are thread-safe (`sync.RWMutex`)

## Status Detection

Status is determined by reading the bottom 25 lines of each agent's terminal session (via `GetBufferRequest`, `tmux capture-pane`, or vt10x `String()`) every 3 seconds. Each line is classified independently, and the highest-priority match wins (needs_input > error > working > idle).

### Per-Agent Pattern Architecture

Patterns are organized per-agent via the `Patterns` struct and `registry` map in `libatria/agent/patterns.go`; classification lives in `libatria/agent/classify.go`. Each agent type has its own `NeedsInput`, `Working`, `WorkingExclude`, and `Idle` regex slices. Shared patterns (bell, `Error:`, completed, shell prompt) apply as fallbacks for all agents. This isolates agents so one agent's patterns cannot false-positive on another's screen output. Classification order: shared bell → agent needs_input → shared error → agent working (with exclusions) → shared idle → agent idle.

### Bottom-Region Anchoring

Active statuses (working, needs_input, error) are only trusted in the **bottom 8 lines**, measured from the last non-blank line. This prevents false positives from conversation history in scrollback that may contain quoted prompt text or working indicators. Idle/completed patterns match anywhere since they're low-priority and harmless.

### Per-Agent Patterns

The patterns live in `libatria/agent/patterns.go`, each with a comment naming the screen it matches, and `libatria/agent/classify_test.go` has sample lines. This section covers what the patterns alone don't show.

**Claude Code**
- Permission dialogs have ~10 blank lines of padding below them; the non-blank anchor handles this.
- Plan-mode approval is matched on its question, and on its last option (`Tell Claude what to change`, earlier `Type here to tell Claude what to change`, or `No, keep planning`) for when the question wraps and leaves "proceed?" alone on a row.
- A `⏵⏵ … esc to interrupt` status bar counts as working while a background shell task runs. It doesn't when the line also shows a `(running)` task, because that bar stays up while Claude is idle.

**Codex**
- Codex pads the bottom of its screen with many blank lines; 25-line reads are needed to capture content.
- The folder-trust screen puts its options on `›` lines, which match the idle prompt. Its question and its footer are both needs_input patterns, and the footer still matches when a narrow pane wraps the question out of the bottom 8 lines.
- Codex titles its tab `<thread name> | <directory>`, with a braille spinner frame in front while a turn runs.

**OpenCode**
- Session names follow `OC | <description> (opencode)`; `ExtractActivity()` strips both prefix and suffix.
- OpenCode is also a Bubble Tea TUI, so two-step send applies.

### Session Name Activity

Session names are checked on each tick via `ListSessions()`. `ExtractActivity()` strips a leading agent glyph (Claude's `✳` or one of its spinner glyphs, or a Codex braille spinner frame such as `⠹`) and a trailing parenthetical that names the foreground job or an agent binary. A title's own parenthetical, as in `✳ Fix parser (phase 2)`, is kept.

Codex puts the spinner frame on its title while a turn runs and for a few seconds after it ends. Stripping it keeps the activity text the same from frame to frame.

Activity text is informational only. It's displayed in all states (including idle) but does **not** change status. Screen reads are the sole authority on status. Claude updates its tab title even while idle, so session name changes are unreliable as a working signal.

### Debug Logging

Run with `--debug` to write screen read diagnostics to `/tmp/atria-debug.log`. Each entry shows: project name, previous status, new status, whether content changed, the matched line, and full screen content.

### Lessons Learned

1. **5 screen lines is not enough.** Codex pads heavily; its prompt can be 20+ lines from the bottom. Use 25 lines.
2. **Anchor from last non-blank line.** Claude's permission dialogs have ~10 blank lines below them. Measuring "bottom 8" from the absolute screen bottom misses the actual prompt entirely.
3. **Conversation history pollutes detection.** With 25 lines, scrollback contains quoted patterns ("Do you want to proceed?", `✶ Doodling…`, etc.). Restricting active-status matching to the bottom region solves this.
4. **Background task bars look like working.** Claude shows `⏵⏵ ... esc to interrupt` for background tasks even when idle. Must exclude `⏵` lines from `esc to interrupt` matching.
5. **Broad patterns cause cascading false positives.** `(?i)Continue` matched "spinner ticks continue indefinitely" in Codex review output. `\?$` matched any question in text. Keep patterns specific to actual prompt UI text.
6. **Session name changes don't indicate status.** Claude updates its tab title even while idle, so session name changes are unreliable as a working signal. Use session names for activity text only; screen reads are the sole authority on status.
7. **Bell character needs `/dev/tty`.** Writing `\a` to stderr doesn't reach the terminal through Bubble Tea's alternate screen. Write directly to `/dev/tty`.
8. **Multiple agents per directory need session-scoped state.** Keying by ProjectDir causes agents to overwrite each other's sessions and share attention highlights. Key everything (store, attention map) by SessionID.
9. **Slice mutation during iteration skips entries.** Removing dead sessions with `RemoveSession` inside `for range store.Sessions` can skip adjacent entries. Collect IDs first, then remove.
10. **Cross-agent pattern isolation prevents false positives.** With shared regexes, one agent's UI text (e.g. Claude's `❯` prompt) can match when reading a different agent's screen. Per-agent pattern registries ensure each agent's patterns only apply to that agent type. Shared patterns (bell, error, completed) are safe fallbacks.
11. **Killed agents leave orphan panes.** When an agent process exits but the iTerm pane survives, the session ID stays live and the entry persists forever. Detect via: (a) consecutive *stable* (unchanged) unmatched screen reads transition status to idle (3 reads / ~9s); changing content resets the counter since it means the agent is still producing output, and (b) session refresh checks if the iTerm session name no longer matches an agent pattern while idle, and removes it. (c) An agent process on the TTY now confirms a session: when discovery (`watch.Identify`, used by atria and the library's Watcher) can list a tab's processes and finds no agent, no hosting client (ssh, tmux, a container), and no interpreter running an unknown script, it doesn't add the tab, whatever its title or scrollback says. The library's Watcher also removes a tracked session once its TTY no longer runs an agent; atria's dashboard still relies on (a) and (b) for that.
