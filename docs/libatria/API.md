# libatria API

Status: implemented. The code under `libatria/` is the source of truth; this document is the reference for the public surface, and [README.md](README.md) is the guide.

libatria is the importable part of atria: terminal discovery, agent detection, status classification, and a watcher that follows agent sessions over time. It lives in the atria module at `github.com/sethdeckard/atria/libatria` and shares atria's version. It's built for programs like atria itself and for daemons that drive Claude and Codex sessions remotely.

## Packages

| Import path | Package | Role |
|---|---|---|
| `github.com/sethdeckard/atria/libatria` | `libatria` | Build a backend stack from integration names; enable, disable, and reprobe at runtime |
| `github.com/sethdeckard/atria/libatria/terminal` | `terminal` | The `Backend` interface, `Session`, composite and cached backends, process and cwd lookup, named keys |
| `github.com/sethdeckard/atria/libatria/terminal/{iterm,tmux,kitty,wezterm,deviceterm,pty}` | one per terminal | A `Client` per terminal application |
| `github.com/sethdeckard/atria/libatria/agent` | `agent` | Agent vocabulary (`Type`, `Status`), detection from titles and screens, classification, launch and send helpers |
| `github.com/sethdeckard/atria/libatria/watch` | `watch` | Per-session state machine (`Tracker`), discovery policy (`Identify`), goroutine poller (`Watcher`) |

Dependencies point one way. `terminal` imports nothing else in the library. `agent` imports `terminal`. `terminal/tmux` imports `agent` for title detection, which is fine because `terminal` itself never imports `agent`. `watch` imports both, and the root package imports everything. Nothing under `libatria/` imports `internal/tui`, `internal/config`, bubbletea, or lipgloss.

If you only want terminals and don't care about agents, import `terminal` and the clients you need. The `pty` client pulls in creack/pty and vt10x; `iterm` pulls in gorilla/websocket and protobuf. The other four clients are stdlib plus `charmbracelet/x/ansi`.

## Quick Start

Open a stack, list sessions, read a screen, send input, then watch:

```go
stack, err := libatria.Open(libatria.Options{
    Integrations: []string{libatria.Tmux, libatria.WezTerm},
    ProgramName:  "agent-dashboard",
})
if err != nil {
    return err
}
defer stack.Close()

b := stack.Backend()
sessions, err := b.ListSessions()
if err != nil {
    return err
}

var target terminal.Session
var targetType agent.Type
for _, s := range sessions {
    t := agent.Detect(s.Name)
    if t == "" {
        continue
    }
    screen, _ := b.ReadScreen(s.ID, 40)
    status, line := agent.ClassifyScreen(screen, t)
    fmt.Println(s.ID, t, status, line)
    if target.ID == "" {
        target, targetType = s, t
    }
}
if target.ID == "" {
    return errors.New("no agent sessions found")
}

_ = agent.SendPrompt(b, target.ID, "run the tests", targetType)
_ = terminal.SendKey(b, target.ID, terminal.KeyEscape)

w := watch.New(b, watch.Options{WatchDirs: []string{"/Users/me/projects"}})
go w.Run(ctx)
for ev := range w.Events() {
    needsInput := (ev.Kind == watch.StatusChanged && ev.To == agent.StatusNeedsInput) ||
        (ev.Kind == watch.StatusKnown && !ev.Session.Preexisting && ev.Session.Status == agent.StatusNeedsInput) ||
        ev.Kind == watch.AttentionChanged
    if needsInput {
        notify(ev.Session.ID, ev.MatchLine)
    }
}
```

## Package terminal

### Core

These move from `internal/terminal`; only `NewCachedBackend` changes, taking its TTL as a `time.Duration`:

```go
type Session struct {
    ID     string // backend-specific; a composite prefixes integration sessions ("tmux:%3", "pty:pty-1") and leaves the primary's unprefixed
    Name   string // live title
    TTY    string // controlling terminal device, "" when unknown
    Job    string // the pane's foreground program when the terminal reports one (iTerm2, tmux, kitty, DeviceTerm)
    Source string // "pty", "iterm", "tmux", "kitty", "wezterm", "deviceterm"; set by the composite
    Window Place  // the window holding the pane; zero when the backend can't say
    Tab    Place  // the tab within that window, shared by its split panes; zero when the backend can't say
    Frame  Frame  // the pane's position and size within its tab; zero when the backend can't say
    Cwd    string // the pane's working directory as the terminal reports it; "" when it can't say
}

type Frame struct {
    Left, Top, Width, Height int // within the pane's tab, in the terminal's own units
}

type Place struct {
    ID    string // stable while it exists, unique among its Source's windows (or tabs)
    Title string // as the terminal reports it; may be empty
    Index int    // 0-based position among its siblings, in listing order
}

type Backend interface {
    Available() error
    ListSessions() ([]Session, error)
    NewSession() (string, error)
    SendText(sessionID, text string) error
    RunCommand(sessionID, cmd string) error
    FocusSession(sessionID string) error
    ReadScreen(sessionID string, lines int) (string, error)
    ReadScrollback(sessionID string, lines int, styled bool) (string, error)
    GetVar(sessionID, varName string) (string, error)
    MonitorOutput(sessionID, logPath, patterns string) (int, error)
}

type StyledReader interface {
    ReadScreenStyled(sessionID string, lines int) (string, error)
}

type Integration struct {
    Prefix  string
    Source  string
    Backend Backend
}

func NewCompositeBackend(primary Backend, primarySource string, integrations []Integration) *CompositeBackend
func NewCachedBackend(inner Backend, ttl time.Duration) *CachedBackend

func TTYForPID(pid int) string
func DiscoverCWD(b Backend, sess Session, watchDirs, projectDirs []string) string
func TrimScreenTail(text string, n int) string
func ReadLastLine(path string) string
func ReadTail(path string, n int) string
func HasBell(text string) bool
```

`GetVar` supports `"path"` everywhere and `"pid"` on pty, tmux, and kitty. `MonitorOutput` returns an error from every backend today; it stays on the interface so a consumer that wants log-based monitoring has a place to implement it. `NewCachedBackend` takes a `time.Duration` instead of the current int seconds.

`ReadScreen` and `ReadScreenStyled` read the visible screen on every backend, tmux included, and never reach into history. When `lines` is positive and the screen has more, they keep up to that many lines, ending at the last nonblank one; otherwise they return the whole screen.

`ReadScrollback` returns up to `lines` lines ending at the bottom of the screen, reaching back into the session's history. tmux and iTerm2 read their history; DeviceTerm, kitty, WezTerm, and PTY return the visible screen, as `ReadScreen` does. Set `styled` for the SGR escapes `ReadScreenStyled` keeps, and as with it, use the styled text for display only. A `lines` of 0 or less returns the visible screen, so history needs an explicit count.

When more than `lines` come back, the result ends at the last nonblank line, as screen reads do. On iTerm2 the bottom is the screen's own, even while the user has the view scrolled back. A call costs iTerm2 two requests and tmux one subprocess, so read history when you need it rather than on every poll.

A composite prefixes every integration session's ID with its source and a colon, and leaves the primary's sessions unprefixed. An ID is stable for the life of the session unless the backend changes role (primary to integration or back). `libatria.Stack` reports that as a `RoleChange` so you can rewrite the IDs you hold.

`Window` and `Tab` say where a pane sits, so you can group a listing by terminal, then window, then tab. The zero `Place` means the backend can't say, and `Index` means nothing without an `ID`. Place IDs aren't prefixed; `Source` scopes them.

| Source | Window | Tab |
|---|---|---|
| iterm | window: id, title | tab: id, title |
| tmux | tmux session: id (`$1`), name | tmux window: id (`@3`), name |
| deviceterm | window: id, no title | tab: id, title |
| wezterm | window: id, title | tab: id, its own title or else its active pane's |
| kitty | OS window: id, no title | tab: id, title |
| pty | zero | zero |

Label windows by `Index` and use the title as a hint. iTerm2 and WezTerm report a window's title as whatever its selected tab or active pane shows, so it changes with them; tmux's is the session name.

iTerm2 asks for each window's and tab's title separately, one request apiece per listing, on top of the one request per session it already makes. A failed request leaves that title empty rather than failing the listing.

A tmux window linked into several sessions is listed under each, with its position in that session, and its panes appear once per session under the same pane ID.

`Cwd` comes from the terminal, in the same calls that list the panes: iTerm2's `path` variable, tmux's `pane_current_path`, and the `cwd` that WezTerm, kitty, and DeviceTerm report. It's best-effort. iTerm2 knows a directory only through shell integration or the OSC 7 escape, so a tab without either reports none, and any terminal can lag a `cd` until the shell reports it. PTY sessions leave it empty, because their only source is the process lookup the listing avoids. It's separate from `watch.Snapshot.Dir`, the directory the Watcher resolved for an agent session: its process's cwd when the lookup finds one, otherwise the discovery fallbacks.

`Job` comes from the same listing calls: iTerm2's `jobName` variable, tmux's `pane_current_command`, the first of kitty's `foreground_processes` (its program's base name, without a login shell's leading `-`), and DeviceTerm's `foregroundProcess`, which needs the automation grant. WezTerm's listing has no foreground process, so its panes leave `Job` empty, and so do PTY sessions. It follows whatever runs in the pane, so it changes when a command starts and again when it ends.

`Frame` places a pane within its tab, so you can draw split panes where they really are. Its units are the terminal's own: cells for tmux (from `pane_left`, `pane_top`, `pane_width`, and `pane_height`), WezTerm (`left_col`, `top_row`, and `size`), and iTerm2, and points for DeviceTerm (its `frame`). Compare frames only within one tab, as proportions. kitty's listing gives no position, so its frames stay zero, and so do PTY sessions'. A zero `Frame` (`Width` 0) means unknown.

iTerm2 reports each pane's size but not where it sits, so its frames are laid out from the tab's split tree: side-by-side splits left to right, stacked ones top to bottom, with a one-cell divider between them. A tab with any pane whose size is missing gets no frames at all. DeviceTerm reports the frames from when a tab was last on screen, and none for a pane that has never been laid out. A zoomed tmux window gives no frames: tmux reports the zoomed pane as the whole window while the others keep their old frames.

### Optional Interfaces

Optional behaviour is discovered by anonymous type assertions today. These become named types you can assert against:

```go
type Resizer interface{ Resize(cols, rows int) }
type SourceLauncher interface{ NewSessionOn(source string) (string, error) }
type Invalidator interface{ Invalidate() }
type FailureReporter interface{ FailedSources() []string }
type Lister interface{ List() (Listing, error) }
type PrimaryReporter interface{ PrimarySource() string }
type BellSource interface{ ConsumeBell(sessionID string) bool }
// plus io.Closer

type Listing struct {
    Sessions []Session
    Failed   []*SourceError
    Sources  []string
}
func (l Listing) FailedSources() []string

type SourceError struct {
    Source  string
    Primary bool
    Err     error // Unwrap returns it, so errors.Is(err, ErrUnavailable) still holds
}
```

`CompositeBackend` implements all of them. `CachedBackend` forwards all of them. `pty.Client` is a `Resizer`, a `BellSource`, and an `io.Closer`; `iterm.Client` is an `io.Closer`. `Close` currently returns nothing; it becomes `Close() error` so the clients satisfy `io.Closer`.

`FailedSources` names the integrations that failed on the composite's most recent listing whose primary answered. Any caller's listing replaces it, so if more than one part of your program lists, the failures you read can belong to a different listing than the sessions you hold.

`List` returns the sessions and the failures of one listing together. Each failure is a `*SourceError` naming its source, with `Primary` set for the primary. A failed primary doesn't stop the integrations from being listed, and the composite's `List` never returns an error. `CachedBackend` keeps a listing's failures with it, but doesn't cache a listing whose primary failed, so the next call retries.

`Sources` names every source that answered, including one with no sessions, so an empty terminal can be told from an absent one. It's nil from a backend that doesn't report it, such as a `CachedBackend` over a plain backend.

`ConsumeBell` reports whether the session rang its bell since the last time anyone asked, and clears the flag. Only the PTY client has bell state; the other terminals don't include BEL in captured text. The PTY's plain `ReadScreen` already consumes the flag and prepends `"\x07"` to its output, which is how the classifier sees a bell today. Its styled read doesn't touch the flag, because a BEL in display output would ring the viewer's own terminal. `ConsumeBell` exists so a caller that reads only the styled screen can still get the bell; see `StyledScreens` in the `watch` package. The composite and cache route it and return false when the owning backend has no bell state.

### Opening Panes

```go
var ErrUnsupported = errors.New("not supported by this terminal")

type SplitDirection int
const (
    SplitRight SplitDirection = iota // side by side, the new pane on the right
    SplitBelow                       // stacked, the new pane below
)

type PaneOpener interface {
    NewTab(windowID, dir string) (string, error)
    PaneSplitter
}
type PaneSplitter interface {
    SplitPane(sessionID string, d SplitDirection, dir string) (string, error)
}
type SourcePaneOpener interface {
    NewTabOn(source, windowID, dir string) (string, error)
    CanOpenPanes(source string) bool
    PaneSplitter
}
```

`NewTab` opens a shell in a new tab of a listed window (`windowID` is a `Session.Window.ID`), and `SplitPane` splits a listed pane. Both return the new session's ID, as `NewSession` does, and open a shell; to start an agent there, send it a command with `RunCommand`. iTerm2 and tmux are `PaneOpener`s. DeviceTerm, kitty, WezTerm, and PTY aren't.

Through a composite or cache, call `NewTabOn` with the window's `Source`, because a window ID doesn't name its terminal, and `SplitPane` with the session ID you hold. The new ID carries its terminal's prefix, and the cache drops its listing so the next one shows the pane. Ask `CanOpenPanes(source)` before offering either action. A terminal that can't do them returns `ErrUnsupported`, but on one that can, the call itself opens a pane, so the error is no way to probe.

`dir` is the new shell's working directory. Leave it empty and a new tab gets the terminal's default, and a split gets the split pane's own directory: tmux's `pane_current_path`, or iTerm2's `path` variable when it knows one (shell integration or OSC 7), otherwise the profile's setting. To land a split in a given project, pass its directory; a pane's `Cwd` is best-effort and can be empty or lag a `cd`. Neither call checks that `dir` exists, and tmux opens the shell in your home directory when it doesn't, without an error.

Neither call brings a window or the terminal forward. tmux opens with `-d`, so attached clients stay on the window and pane they show. iTerm2 opens a new tab in the background, unselected. An iTerm2 split makes the new pane active, so `SplitPane` then tries to select the original again. A keystroke typed in that moment can land in the new pane, and if the reselect fails, the split still succeeds and the new pane stays active.

### Named Keys

```go
type Key string

const (
    KeyEnter     Key = "enter"
    KeyEscape    Key = "escape"
    KeyTab       Key = "tab"
    KeyBackTab   Key = "backtab"
    KeyBackspace Key = "backspace"
    KeyUp        Key = "up"
    KeyDown      Key = "down"
    KeyLeft      Key = "left"
    KeyRight     Key = "right"
    KeyCtrlC     Key = "ctrl-c"
    KeyCtrlD     Key = "ctrl-d"
    KeySpace     Key = "space"
)

func ParseKey(s string) (Key, error)
func (k Key) Sequence() string

type KeySender interface{ SendKey(sessionID string, key Key) error }

func SendKey(b Backend, sessionID string, key Key) error
```

`ParseKey` accepts a name from the list or exactly one printable rune, so `"1"` is a valid key for answering a numbered prompt. `Sequence` returns the bytes a terminal would send for that key (`"\r"`, `"\x1b"`, `"\x1b[A"`, `"\x03"`, and so on; a rune returns itself).

`SendKey` uses the backend's `KeySender` when it has one and otherwise sends `Sequence()` through `SendText`. Every backend except tmux delivers `SendText` bytes verbatim (a PTY write, iTerm2's `SendTextRequest`, `wezterm cli send-text --no-paste` over stdin, `deviceterm pane send-input --raw`, `kitten @ send-text`), so the raw sequence is enough there. tmux sends text with `send-keys -l`, which isn't reliable for control bytes, so `tmux.Client` implements `KeySender` and maps names to tmux key names (`Enter`, `Escape`, `Tab`, `BTab`, `BSpace`, `Up`, `Down`, `Left`, `Right`, `C-c`, `C-d`). Printable runes still go through `-l`. Composite and cached backends implement `KeySender` by routing to the owner.

### Process Identity

```go
type Process struct {
    PID  int
    PPID int
    Argv []string
    Cwd  string
}

func ProcessesOnTTY(tty string) ([]Process, error)
func ProcessCWD(pid int) (string, error)
func PIDsByTTY() (map[string]string, error)
```

`ProcessesOnTTY` runs `ps -t <tty>` and fills `Cwd` the way `DiscoverCWD`'s TTY strategy does today (`lsof -a -d cwd`), adding `/proc/<pid>/cwd` on Linux, which the PTY client already uses for its own child. `Cwd` is best-effort and may be empty. `terminal` doesn't know which of those processes is the agent; `agent.FindProcess` does that. `DiscoverCWD` is rebuilt on these two functions with no change in result.

`Argv` is split on whitespace from `ps`'s args column, so an argument containing a space comes back in pieces. The executable's path is rejoined: a second `ps` read gives its comm (the path on macOS, the name on Linux), and the leading fields that end in that name are joined back, so `/Users/me/Agent Tools/codex` stays one element. Fields that never end in it stay split. If that read fails, `ProcessesOnTTY` returns an error rather than a list with a path it may have split.

`PIDsByTTY` runs `ps` once for the whole machine and returns each terminal's process IDs as a sorted, comma-separated string, keyed by the TTY name without `/dev/` (`ttys003`, `pts/0`). Processes with no terminal are left out. It resolves no cwds, so it's cheap enough to run every pass, and a change in a TTY's list means something started or exited there.

### Terminal Loss

```go
var ErrUnavailable = errors.New("terminal unavailable")
```

Every client wraps connection-level failure so `errors.Is(err, terminal.ErrUnavailable)` holds: the iTerm2 socket failing to dial or closing, tmux failing to reach its server (permission denied, connection refused, a timeout), kitty and WezTerm socket errors, DeviceTerm `transport.*` errors, and any command timeout. When no tmux server is running, `ListSessions` returns an empty list (a server that exited took every session with it, and treating that as an outage would leave phantom rows until it came back); per-session operations against it return `ErrUnavailable`. A composite `ListSessions` reports an integration failure through `FailedSources` and returns an error only when the primary fails, as a `*SourceError` that names it (`primary backend tmux: …`). `List` reports that failure in `Failed` instead and keeps the integrations.

Recovery doesn't need a restart. The iTerm2 client already reconnects on the next call after a drop, and the CLI clients spawn a fresh process per call. `libatria.Stack.Reprobe` covers integrations that failed their initial probe.

### Bounded Calls

The CLI clients (tmux, kitty, wezterm, deviceterm) run each subprocess under a per-call timeout, `CommandTimeout` in their options, default 5 seconds. The iTerm2 round trip gets a read deadline of the same length. A timeout is reported as `ErrUnavailable` and also satisfies `errors.Is(err, context.DeadlineExceeded)`.

`Backend` methods don't take a `context.Context` in v0.x. That's the one change already planned for v1; see Stability.

### Concurrency

Every client, `CompositeBackend`, and `CachedBackend` is safe for concurrent use. Concurrent `ReadScreen` calls on different sessions can run in parallel; the iTerm2 connection serializes its round trips internally, so parallel iTerm2 reads queue rather than fail.

### Client Constructors

```go
iterm.NewClient(iterm.Options{
    SocketPath     string          // "" → ~/Library/Application Support/iTerm2/private/socket
    NoPrompt       bool            // never trigger the AppleScript auth dialog; a 401 returns an error wrapping iterm.ErrAuthRequired
    ClientName     string          // "" → "libatria"; the app name iTerm2 shows and the advisory header
    CommandTimeout time.Duration
    AuthTimeout    time.Duration   // 0 → iterm.DefaultAuthTimeout (2m); total wait for an answer, including time behind another request on a shared gate
    AuthGate       *iterm.AuthGate // nil → a gate of the client's own; share one so a refusal outlives the client
}) *iterm.Client

(*iterm.Client).RearmPrompt()   // allow one more request after a declined or timed-out one
(*iterm.AuthGate).Armed() bool  // the zero value is armed
(*iterm.AuthGate).Rearm()
(*iterm.AuthGate).Err() error   // the failure that turned it off; nil while armed
iterm.ErrAuthRequired           // a 401 with NoPrompt set
iterm.ErrAuthFailed             // a request was declined or timed out, or an earlier one was; no dialog until re-armed
iterm.ErrAuthPending            // AuthTimeout ran out waiting behind another request; the gate is untouched

tmux.NewClient(tmux.Options{
    Path            string // "" → "tmux" on $PATH
    LaunchSession   string // "" → the current session when inside tmux, else FallbackSession
    FallbackSession string // "" → "libatria"; the detached session created when not inside tmux
    CommandTimeout  time.Duration
}) *tmux.Client

kitty.NewClient(kitty.Options{Path string; CommandTimeout time.Duration}) *kitty.Client
wezterm.NewClient(wezterm.Options{Path string; CommandTimeout time.Duration}) *wezterm.Client

deviceterm.NewClient(deviceterm.Options{
    Path           string // "" → "deviceterm" on $PATH, then $DEVICETERM_SHIM_DIR
    ProgramName    string // "" → "this program"; appears in the Automation-tab reason text
    CommandTimeout time.Duration
}) *deviceterm.Client

pty.NewClient(cols, rows int) *pty.Client // unchanged; DefaultCols 120, DefaultRows 40
```

The iTerm2 constructor changes shape: today it is `NewClient(socketPath ...string)` plus a `SetNoPrompt` setter. tmux changes from two positional strings to an options struct. The names atria hardcodes into these clients (`"atria"` in the AppleScript request, the advisory header, the DeviceTerm reason text, and the tmux fallback session) become options, and atria passes `"atria"` so its wire traffic and UI text don't change.

iTerm2 sends a cell nothing has written to as NUL. `iterm.Client` returns each one as a space, in `ReadScreen`, `ReadScreenStyled`, and `ReadScrollback`, so its screen text never contains NUL and a row of unwritten cells trims as blank. The `Backend` interface doesn't promise this for every terminal.

`deviceterm.CLIError{Code, Message}` stays exported. Branch on `Code`, never on `Message`.

## Package agent

```go
type Type string

const (
    Claude   Type = "claude"
    Codex    Type = "codex"
    OpenCode Type = "opencode"
    Copilot  Type = "copilot"
    Maki     Type = "maki"
)

type Status string

const (
    StatusWorking    Status = "working"
    StatusIdle       Status = "idle"
    StatusNeedsInput Status = "needs_input"
    StatusError      Status = "error"
)

func Types() []Type
func Installed() []Type

func Detect(name string) Type
func ExtractActivity(name, job string) string
func TrimSpinner(title string) string
func ClassifyOutput(line string, t Type) Status
func ClassifyScreen(screen string, t Type) (Status, string)
func PromptText(screen string, t Type) string
func HasScreen(screen string, t Type) bool
func InferFromScreen(screen string) Type

type Patterns struct {
    NeedsInput, Working, WorkingExclude, Idle []*regexp.Regexp
}
func PatternsFor(t Type) *Patterns

func ShellQuote(s string) string
func LaunchCommand(dir string, t Type, args ...string) string
func Launch(b terminal.Backend, source, dir, cmd string) (string, error)
func SendPrompt(b terminal.Backend, sessionID, text string, t Type) error
func FindProcess(procs []terminal.Process) (terminal.Process, Type, bool)

const SubmitDelay = 50 * time.Millisecond
const CopilotRuneDelay = 5 * time.Millisecond
const LaunchSettle = 300 * time.Millisecond
```

A `Type`'s string value is the agent's CLI binary name, and `Installed` reports which of them `exec.LookPath` can find.

`Detect` reads a session title and returns `""` when it isn't an agent. `ClassifyScreen` returns the highest-priority status found and the line that matched; `""` means nothing matched, which the `watch` package treats as a signal in its own right. `HasScreen` reports whether the agent's UI is present in the bottom region of a screen. `InferFromScreen` identifies the agent from product text first (when several products match, which one wins is unspecified) and otherwise from agent-specific patterns, returning `""` when the patterns leave more than one agent plausible. The classification rules move from `internal/terminal/monitor.go` and `patterns.go` without behaviour change, including the per-agent pattern registry, bottom-region anchoring, and Claude's todo-footer anchor.

`PromptText` returns the text to show for a needs_input screen: the dialog's question rather than its key hints. Some dialogs are detected by a row below the question, such as Claude's `Esc to cancel` footer or Codex's `Press enter to confirm`. For those it looks upward from that row for the nearest line ending in `?`, with box-drawing borders and cursor glyphs removed, and falls back to the matched line when there isn't one. It returns `""` when the screen isn't needs_input, and `ClassifyScreen` is unaffected.

A question that wrapped onto several rows is joined back together where the rows show the wrap. A row above joins it when the next row's first word wouldn't have fit on it, judged against the widest row on the screen, so a row that stops short before a long path still counts. Joining stops at a blank row, a border, a tab bar, or a numbered option, and above a row that ends a sentence when the row below starts with a capital, so a question that wrapped right after a full stop comes back from the next sentence on.

Both the search and the joining read at most 25 rows above the matched row, the shortest screen atria reads. When the dialog has numbered options, the question must sit above option `1.`, so an option or a description ending in `?` is never taken, and within 8 rows of it, which leaves room for the command Codex shows between its question and its options.

Above the options, a text row that runs straight into the row below it is the dialog's title or subtitle, and the search stops there. So a picker such as Claude's `/model`, which asks no question, reads the matched line rather than a question from the conversation. Codex's command and `Environment:` rows each end at a blank row, so the search passes over them, and so does a row that only wraps into the next. The search also stops at a conversation row, which starts at column 0 with Claude Code's `❯` or `⏺` or Codex's `›` or `•` (an option cursor is followed by its number), and it won't take a question whose first row is one.

A dialog without numbered options, like Claude's folder-trust screen, gets the nearest `?` line within the 25 rows. OpenCode's permission dialog has no `?` line, so it reads whichever of its rows matched: `Permission required`, or `Allow once` when the title is above the bottom eight rows.

`ExtractActivity` returns the activity text in a title, or `""` when the title is only a product name. It strips a leading agent glyph, including the braille spinner frame (U+2800 to U+28FF) that Codex puts on its title while a turn runs, so the text doesn't change from frame to frame.

Some terminals, iTerm2 among them, append the foreground job to the title, so a trailing parenthetical is stripped only when it names `job` or an agent binary. Pass the session's `Job` as `job`, or `""` when the terminal doesn't report one. A title's own parenthetical, as in `✳ Fix parser (phase 2)`, is kept.

`TrimSpinner` strips only the leading glyph an agent animates: Claude Code's glyph (`✳` while idle, a spinner glyph while it works), then a Codex braille frame, and the spaces after it. Compare titles with it when you want to ignore the animation but still see a rename; `ExtractActivity` also drops product names and job suffixes, so `claude` and `codex` both come back `""` from it.

`PatternsFor` returns the registry's own entry; don't modify the struct, its slices, or the regular expressions. There's no way to register a new agent type in this version.

`LaunchCommand("/p", agent.Claude, "--resume", "abc")` returns `cd '/p' && claude '--resume' 'abc'`. `Launch` creates a session on `source` (through `SourceLauncher` when the backend has one and `source` is non-empty, else `NewSession`), focuses it, waits `LaunchSettle`, runs `cd '<dir>' && <cmd>`, and returns the new session ID. It runs `cmd` as given, so quote your own arguments or build the string with `LaunchCommand`. The focus step matters: iTerm2 doesn't populate a background tab's buffer until it has been shown once.

An empty `dir` skips the `cd` in both `LaunchCommand` and `Launch`, so pass the directory to one of them, not both.

`SendPrompt` sends the text, waits `SubmitDelay`, then sends a carriage return as a separate write, because the raw-mode TUIs these agents run drop a trailing newline that arrives in the same write. Copilot gets its own path: newlines are flattened to spaces (its input treats Enter as newline, not submit), and the text goes one rune per write with `CopilotRuneDelay` between them.

When the text's last whitespace-separated word starts with `$` or `@`, and the text doesn't already end in whitespace, `SendPrompt` adds one space before the carriage return. Codex opens a popup while its composer ends in a `$skill` or `@file` mention, and its Enter inserts the highlighted item rather than submitting, so without the space the prompt sits unsent. The space closes the popup. Every agent but Copilot gets it, because where no popup is open the space ends up harmlessly at the end of the prompt (Claude Code's `@` popup lets Enter through as of 2.1.305). The check looks only at the first character, so "costs $100" gets the space too.

A prompt that ends in a `/command` is sent as it is. In both Codex and Claude Code, Enter on the `/` popup runs the highlighted command, so `/stat` runs `/status`.

`FindProcess` returns the first process whose `argv[0]` basename is a known agent binary. For `node`, `bun`, and `deno` it checks the first argument that isn't a flag instead, which is how an npm install runs (`node /opt/homebrew/bin/claude`).

## Package watch

### Tracker

One `Tracker` per session. Its fields are exported so you can render them and tests can seed them; change them only through `Observe` and `Refresh`.

```go
const StableUnmatchedReads = 3
const BlankReads = 2
const OrphanThreshold = 2

type Tracker struct {
    Type   agent.Type
    Source string

    Status       agent.Status
    Activity     string
    Attention    string
    LastActivity time.Time

    ScreenChecked  bool
    LastScreen     string
    LastRead       time.Time
    UnmatchedReads int
    OrphanTicks    int
}

type Reason int // ReasonNone, ReasonMatched, ReasonMovedOn, ReasonStableUnmatched, ReasonBlank

type Transition struct {
    From, To  agent.Status
    Applied   bool
    Changed   bool
    Matched   agent.Status
    MatchLine string
    Reason    Reason
}

func (t Transition) StatusChanged() bool
func (t Transition) EnteredNeedsInput() bool
func (t Transition) LeftNeedsInput() bool

type RefreshResult struct {
    ActivityChanged bool
    Retyped         bool
    PrevType        agent.Type
    Orphan          bool
}

func (t *Tracker) Observe(screen string, now time.Time) Transition
func (t *Tracker) Refresh(sess terminal.Session, now time.Time) RefreshResult
func PollInterval(s agent.Status, active, idle time.Duration) time.Duration
```

`Observe` takes one screen read and applies the rules atria applies today:

| Matched | Screen changed | Current status | Result |
|---|---|---|---|
| S | yes | any | apply S |
| S | no | S | no-op (stale read); counter reset |
| S | no | not S | apply S |
| none | yes | needs_input | apply working; the agent moved on |
| none | yes | other | no-op; counter reset |
| none | no | working | counter++; apply idle at 3, or at 2 if the screen is all blank |
| none | no | other | counter++; no-op |

When a status is applied, `LastActivity` is stamped, `Attention` becomes `PromptText` of the screen on entering or staying in needs_input, and `Attention` clears on leaving it. `Matched` and `MatchLine` always carry the raw `ClassifyScreen` result, applied or not, so a debug log can show what the classifier saw.

The counter only advances on identical reads. A screen that keeps changing without matching any pattern is an agent producing output the patterns don't know, and it stays working.

`Refresh` takes the session as the backend listed it on a discovery tick. It updates `Activity` from the title (stamping `LastActivity` only when the new activity is non-empty), retypes the tracker when the title names a different agent, and takes `Source` from the session. Then it counts an orphan tick when the session is idle, has been screen-checked at least once, and either the title no longer names an agent and the last screen shows no agent UI, or (iTerm2 only) the foreground job is a shell. `Orphan` is true once `OrphanTicks` reaches `OrphanThreshold`; drop the session when you see it.

`PollInterval` returns `active` for working, needs_input, and error, and `idle` otherwise.

### Identify

```go
type SkipReason int // SkipNone, SkipUnknownTitleNoDir, SkipScreenReadFailed, SkipUnknownTitleAndScreen, SkipOutsideWatchDirs, SkipShellOnly, SkipNoAgentProcess
func (r SkipReason) String() string

type IdentifyOptions struct {
    WatchDirs   []string
    ProjectDirs []string
    ScreenLines int // 0 → 40
}

type Identity struct {
    Type    agent.Type
    Dir     string
    Process terminal.Process
    Gated   bool // WatchDirs were given, so Dir had to validate against them
    Skip    SkipReason
    Err     error
}

func (id Identity) OK() bool // Type != "" && (Dir != "" || !Gated)
func Identify(b terminal.Backend, sess terminal.Session, opts IdentifyOptions) Identity
func ResolveProcess(b terminal.Backend, sess terminal.Session) (terminal.Process, agent.Type)
```

`Identify` runs in one of two modes, decided by whether `WatchDirs` is empty.

With watch directories (atria's mode), it resolves the directory with `DiscoverCWD` and then checks the result against `WatchDirs` itself, skipping with `SkipOutsideWatchDirs` when the path isn't under one of them. That second check matters because `DiscoverCWD`'s last strategy matches project basenames in the title against `ProjectDirs`, and a `ProjectDirs` entry needn't be under any watch directory; without the check, the gate would leak. Then it reads the agent from the title. It checks the session's processes before trusting either, under the agent-process rule below, so a known title can be skipped too, and an unknown title costs a screen read only when the processes don't rule the session out. Otherwise it reads the screen and calls `InferFromScreen`; a read failure sets `SkipScreenReadFailed` and `Err`. An unknown title with no directory is `SkipUnknownTitleNoDir` and costs no screen read. A known title with no directory isn't skipped for the missing directory, unless the process check rules it out first; `OK()` is false and the caller decides.

With no watch directories (a daemon's mode), nothing is gated. `Dir` comes from the agent process's cwd when `ResolveProcess` finds one, else from `GetVar("path")`, and it may be empty. It checks the session's processes first, under the same rule, and an unknown title gets a screen read only when they don't rule the session out; the Watcher remembers sessions it ruled out, so it doesn't pay that on every pass. `OK()` needs only `Type`, so any agent session the backend lists qualifies. `DiscoverCWD` itself is unchanged: with an empty watch list its two path-validating strategies match nothing, and only the title-to-`ProjectDirs` name match can still return a directory. The ungated behaviour is `Identify`'s alone, so atria's discovery doesn't change.

In both modes, a title or screen that names an agent only makes the session a candidate; an agent process on its TTY confirms it. A tab can keep an agent's title and scrollback after the agent exits, as iTerm2's restored tabs do. When the lookup lists the TTY's processes and none is an agent, the session is skipped whatever its title or screen says, with no screen read: `SkipShellOnly` when only shells and `login` run there, `SkipNoAgentProcess` otherwise.

Some processes can host an agent the lookup can't see, so they leave the title and screen to decide: ssh, mosh, et, tmux, screen, zellij, docker, podman, kubectl, and nerdctl clients, and `node`, `bun`, or `deno` running a script `FindProcess` doesn't recognize. A lookup that couldn't list the TTY does the same. A wrapper that isn't on that list but runs the agent on the same TTY, like `nix develop -c claude`, is still confirmed, because the agent shows up there. A non-agent program running under node can still be misidentified from a banner in its scrollback.

`ResolveProcess` finds the agent process for a session: `ProcessesOnTTY` on the session's TTY, or on the TTY of the pid `GetVar("pid")` returns when the backend reports none, then `FindProcess`. It returns the zero `Process` and `""` when nothing matches. `Identify` uses the same lookup, and `ResolveProcess` is exported so a consumer that hears about a session from a hook can refresh the process on demand. The lookup is best-effort. `Identify` uses what it finds in two skip decisions: an agent process whose cwd is outside the watch directories (`SkipOutsideWatchDirs`), and a TTY with no agent process on it (`SkipShellOnly`, `SkipNoAgentProcess`). `ResolveProcess`'s own result can't tell "no agent on the TTY" from "couldn't look".

### Watcher

```go
type Clock interface {
    Now() time.Time
    After(d time.Duration) <-chan time.Time
}

type Options struct {
    DiscoveryInterval time.Duration // 0 → 3s
    ActiveInterval    time.Duration // 0 → 1s
    IdleInterval      time.Duration // 0 → 3s
    ScreenLines       int           // 0 → 40
    WatchDirs         []string
    ProjectDirs       []string
    Filter            func(terminal.Session) bool
    Agents            []agent.Type  // nil → all
    RecheckInterval   time.Duration // 0 → 30s; negative → identify every unknown session every pass
    Parallelism       int           // 0 → 4
    EventBuffer       int           // 0 → 256
    EmitScreenReads   bool
    StyledScreens     bool
    Clock             Clock         // nil → wall clock
    Logf              func(format string, args ...any)
}

type EventKind int    // SessionAdded, SessionRemoved, StatusChanged, ActivityChanged, TypeChanged, ScreenRead, Error, StatusKnown, PanesChanged, AttentionChanged
type RemoveReason int // RemovedGone, RemovedOrphan, RemovedOutOfScope

type Snapshot struct {
    terminal.Session
    Dir          string
    Type         agent.Type
    Process      terminal.Process
    Status       agent.Status
    StatusKnown  bool
    Preexisting  bool
    Activity     string
    Attention    string
    LastActivity time.Time
    LastRead     time.Time
    Screen       string
}

type Event struct {
    Kind             EventKind
    Time             time.Time
    Session          Snapshot
    From, To         agent.Status // StatusChanged
    FromType, ToType agent.Type   // TypeChanged
    MatchLine        string       // StatusChanged, StatusKnown, AttentionChanged
    Reason           RemoveReason // SessionRemoved
    Screen           string       // ScreenRead
    Err              error        // Error
}

func New(b terminal.Backend, opts Options) *Watcher
func (w *Watcher) Run(ctx context.Context) error
func (w *Watcher) Events() <-chan Event
func (w *Watcher) Sessions() []Snapshot
func (w *Watcher) Session(id string) (Snapshot, bool)
func (w *Watcher) Panes() []terminal.Session
```

`Run` blocks until the context is cancelled and closes `Events` on return. Calling it twice returns `ErrAlreadyRunning`. On each discovery tick it lists sessions, refreshes tracked ones, identifies new ones, and removes sessions that are gone or orphaned. On each poll tick it reads the screen of every session whose interval has elapsed, `ActiveInterval` for working, needs_input, and error, `IdleInterval` otherwise. New sessions start as working, matching what atria does, with `Snapshot.StatusKnown` false until the first successful screen read. That read sets it even when it matches no pattern.

A session's first screen read is reported as `StatusKnown`, not as a `StatusChanged` from that placeholder. It comes right after `SessionAdded` when `Identify` read the screen to type the session, and from the first successful poll otherwise. A first read that matches no pattern leaves the status working, and a session removed before any read succeeds gets no `StatusKnown`.

Handle both kinds when you act on a status. A session that's already sitting at a prompt reports needs_input in its `StatusKnown`, never in a `StatusChanged`.

`AttentionChanged` reports a new prompt in a session that stays in needs_input, when one dialog replaces another with no read between them that leaves needs_input. `MatchLine` and `Session.Attention` hold the new prompt. Entering needs_input is still a `StatusChanged` (after the session's `StatusKnown`), so to notify when one prompt replaces another, handle this kind too; code that switches on `EventKind` will see it.

A resize rewraps the question, so prompts are compared with whitespace removed, and two count as the same when one contains the other. A new dialog whose question matches or contains the last one's doesn't fire it, two Bash approvals that both ask "Do you want to proceed?" among them.

`Snapshot.Preexisting` says the session was already there when its terminal was listed, rather than appearing while you watched. Take a preexisting session's `StatusKnown` as its starting state, and a new session's as a change: a new tab whose agent is already asking reports needs_input in a `StatusKnown` with `Preexisting` false.

A source's baseline is its first answer in a `Run`, or its first after being absent, as when `Stack.Disable` then `Enable` takes it out of the listing and puts it back. A terminal that answers late, such as iTerm2 waiting on its credential dialog, gets its baseline then, so there's no moment to wait for.

A failure doesn't move the baseline. A source that fails before answering, including one that was re-enabled and failed its first listing, gets its baseline when it does answer. One that fails after answering gets none when it recovers. Its tracked sessions and the ones still waiting on `Identify` keep their place, and a session it lists for the first time afterwards is new.

A baseline pane that `Identify` rules out, such as a plain shell, loses the mark, so an agent started in it later is new. A failed screen read doesn't, so `Identify` tries again on the next pass. The mark goes if the session leaves the listing while its source isn't failing.

With a backend that doesn't report `Listing.Sources`, the first successful listing is the baseline for every session.

`WatchDirs` is passed to `Identify` and decides its mode: with directories, only sessions under them are added; with none, directory filtering is off and every agent session the backend lists is a candidate. `Filter` runs on every listed session before anything else; `Agents` limits which types are added.

A session `Identify` ruled out isn't identified again until its title, foreground job, TTY, or the processes on its TTY change, or `RecheckInterval` passes. The process lists come from one `ps` run per pass, made only when a candidate has a TTY. A change of directory alone waits for the interval: in gated mode, an agent that moves into a watch directory is checked again on the first discovery pass at least `RecheckInterval` after it was last ruled out.

A tracked session leaves as `RemovedOrphan` when its agent process exits and its TTY runs no agent, under the same rule. Where the process can't be confirmed, the screen-and-title orphan rule in `Tracker.Refresh` still decides.

A session removed as an orphan waits the same way, so a pane whose scrollback still shows an agent's banner isn't added back on the next pass and removed again a few passes later. That holds while process lists can be read: a pass whose `ps` fails identifies it anyway, and a negative `RecheckInterval` turns the wait off. Its TTY's processes are read in the pass that removed it, so an agent that starts there afterwards counts as a change and gets the session identified.

An agent that starts in a plain shell changes the title or the process list, and from then on the session is identified on every pass for about 10 seconds, because a new agent may not have drawn anything recognisable yet. A new session gets the same window. In ungated mode, where `Identify` resolves the agent process, a session whose process is an agent but whose title and screen don't say so yet isn't remembered at all. Neither is a failed screen read.

Events for one session arrive in causal order, with `SessionAdded` first, `StatusKnown` before any `StatusChanged`, and `SessionRemoved` last. Sends block when the buffer is full. Nothing is dropped while `Run` is live, and a slow consumer pauses polling until it catches up. Backpressure was chosen over dropping because a lost needs_input event leaves an agent waiting until someone notices. Every send also selects on the context, so cancelling it unblocks delivery even with a full buffer and a consumer that has stopped reading, and `Run` returns once in-flight backend calls finish. A send racing with cancellation may still succeed, and events already buffered stay readable after `Run` closes the channel. Events are sent outside the Watcher's lock, so `Sessions()`, `Session()`, and `Panes()` never wait on a blocked send.

`ScreenRead` events are off by default because they fire on every poll. `Parallelism` bounds concurrent `ReadScreen` and `Identify` calls; every non-PTY backend spends a subprocess or a socket round trip per read, so unbounded fan-out across many sessions is process pressure you can feel.

`StyledScreens` is for a consumer that displays the screen as well as classifying it. When set and the backend is a `StyledReader`, the Watcher reads once through `ReadScreenStyled`, classifies on the ANSI-stripped text, and carries the styled text in `ScreenRead` events and `Snapshot.Screen`. Without it, or when the backend can't do styled reads, both are plain text. `Tracker.LastScreen` is always plain.

Bell delivery is the same on both paths. The plain path gets the bell inside the text, because the PTY's `ReadScreen` prepends `"\x07"` when one is pending. On the styled path the Watcher asks the backend's `BellSource` after each read and prepends the same byte to the stripped text before classifying, so a needs_input signal from an embedded PTY session is not lost by turning colors on. A backend without bell state answers false and nothing changes.

`Snapshot.Process` is resolved when the session is added and again whenever it might have gone stale: when `Refresh` reports the session was retyped (the user quit one agent and started another in the same pane) and when the recorded PID no longer exists. The stale value is cleared first, so a `Process` with a non-zero `PID` is one the Watcher has seen alive. Call `ResolveProcess` yourself when you can't wait for the next tick.

`Panes` returns every pane from the last successful discovery pass in listing order, agent sessions or not: what the backend listed, after the composite's filters and `Filter`. Use it for a view of all tabs, without listing the terminals again. It's nil before the first pass.

`PanesChanged` says when to read `Panes` again. It's the last event of a discovery pass whose panes differ from the previous pass's: a pane added or removed, or one's title, job, TTY, working directory, window, or tab changed. It carries only `Time`. A tab dragged to another window fires it, and the session's snapshot shows the new `Window` and `Tab`; there's no per-session event for a move.

A title that changes only its agent spinner glyph doesn't count, or every working agent would fire it on every pass. Window titles aren't compared at all, because iTerm2 and WezTerm report the selected tab's title there, so a renamed tmux session shows up with the next change that does fire it. `PanesChanged` fires on a change in a tab's arrangement, never on size alone: swapping panes, switching layouts, or zooming fires it, and resizing the window or dragging a divider doesn't. The one exception comes from two dividers that line up exactly, because then the frames can't say which split came first, and moving one into or out of line fires it once.

Terminal loss: with a `terminal.Lister` backend (the composite and the cache are both), every failed source keeps its sessions, and its panes in `Panes`, while the rest proceed, the primary included. Each gets one `Error` event per pass with a zero `Session`, and `errors.As` into a `*terminal.SourceError` names it.

Other backends fall back to `FailureReporter`, whose failed sources keep their sessions without an event, and a failed `ListSessions` emits one `Error` and leaves every tracked session, and `Panes`, as it was. A failed `ReadScreen` emits `Error` for that session and changes nothing. Check `errors.Is(ev.Err, terminal.ErrUnavailable)` to tell a lost terminal from an ordinary read error. When the terminal comes back, retained sessions resume on the next successful tick, and sessions that really ended are removed as `RemovedGone`.

The Watcher tolerates the backend changing under it. `Stack.Enable`, `Disable`, and `Reprobe` can run while it polls; sessions whose IDs change role are removed and rediscovered under the new ID.

## Package libatria

```go
const (
    ITerm2     = "iterm2"
    Tmux       = "tmux"
    Kitty      = "kitty"
    WezTerm    = "wezterm"
    DeviceTerm = "deviceterm"
    PTY        = "pty"
)

func Names() []string
func Source(name string) string
func Prefix(name string) string
func Rank(source string) int
func EnvMatches(name string, getenv func(string) string) bool

type Options struct {
    Integrations []string

    TmuxPath       string
    TmuxSession    string
    KittenPath     string
    WezTermPath    string
    DeviceTermPath string
    PTYCols        int
    PTYRows        int

    CacheTTL        time.Duration // 0 → 5s
    CommandTimeout  time.Duration // 0 → 5s
    SelfTTY         string        // "" → TTYForPID(os.Getpid())
    NoSelfTTYFilter bool
    ProgramName     string        // "" → each client's default: "libatria" for iTerm2 and tmux, "this program" for DeviceTerm
    AllowITermPrompt bool
    ITermPromptAnywhere bool // every iTerm2 client may prompt, from any terminal or none; supersedes AllowITermPrompt
    Getenv          func(string) string // nil → os.Getenv
}

type Status struct {
    Name      string
    Source    string
    Enabled   bool
    Available bool
    Active    bool
    Launch    bool
    Reason    string
    Err       error // the probe error behind Reason, for errors.Is
}

type RoleChange struct {
    Source     string
    Prefix     string
    ToPrefixed bool
    NewPrimary string
}

func Open(opts Options) (*Stack, error)
func (s *Stack) Backend() terminal.Backend
func (s *Stack) Composite() *terminal.CompositeBackend
func (s *Stack) PTY() *pty.Client
func (s *Stack) PrimarySource() string
func (s *Stack) Statuses() []Status
func (s *Stack) Ignored() []string
func (s *Stack) Configure(opts Options)
func (s *Stack) Enable(name string) (Status, *RoleChange, error)
func (s *Stack) Disable(name string) (*RoleChange, error)
func (s *Stack) Reprobe() ([]Status, *RoleChange)
func (s *Stack) Reauthorize(name string) error
func (s *Stack) Resize(cols, rows int)
func (s *Stack) Close() error
```

`Names` lists the integration names in precedence order, highest first: deviceterm, tmux, kitty, wezterm, iterm2. `Source` maps a name to the composite source label (`"iterm2"` becomes `"iterm"`; the rest are unchanged), `Prefix` appends the colon, and `Rank` orders sources for primary selection with PTY at zero. `EnvMatches` is the environment half of primary selection: whether the process is inside the terminal the name integrates with. `Open` and `Enable` use it, and a settings screen can too.

`Open` always builds a PTY client, probes each named integration with `Available`, and records a `Status` for every known name whether or not you asked for it. The primary is the highest-ranked available integration whose environment matches: `DEVICETERM_SESSION` for DeviceTerm, `TMUX` for tmux, `KITTY_WINDOW_ID` for kitty, `TERM_PROGRAM=WezTerm` or `WEZTERM_UNIX_SOCKET` for WezTerm, `TERM_PROGRAM=iTerm.app` for iTerm2. With no match, PTY is primary. When PTY isn't primary it's added as the `pty:` integration so its sessions stay listed. The error return is reserved; nothing in the current assembly fails, and probe failures are reported through `Statuses`.

DeviceTerm is the exception to the discovery model. It's either the primary or absent, never a discovery integration, because a granted Automation tab is never inside another terminal and outside one the CLI can't capture, send, or focus. `Status.Active` for DeviceTerm is true only when it's the primary.

`Backend()` returns the cached composite and is what you should hold. `Composite()` and `PTY()` exist for callers that need the mutation surface or the embedded terminal.

`Statuses` lists PTY first, then the integrations in `Names` order. `Available` means the probe passed, `Active` means the environment matched too, `Launch` marks the primary, and `Reason` carries the probe error when there is one. `Ignored` returns names in `Options.Integrations` that the library doesn't recognize; it doesn't fail `Open`.

`Enable` probes and adds an integration at runtime, promoting it to primary when it outranks the current one and its environment matches. `Disable` removes one and re-derives the primary from what remains. Both return a `RoleChange` when a backend moved between the primary and integration roles, because its session IDs gain or lose their prefix and anything you hold by ID has to follow. A `RoleChange` comes back whenever the primary changed; `nil` means it didn't. `Source` is empty when no IDs moved, which happens only when the outgoing primary had no integration entry (DeviceTerm is the one backend without one). Both invalidate the session cache behind `Backend()`, so the listing after a role change already carries the new IDs.

`Enable` and `Reprobe` probe without holding the stack's lock, so a slow terminal or an open credential dialog doesn't hold up the stack's other methods, except `Close`. When `Reprobe` retries a live iTerm2 client, calls through `Backend()` that reach that client, Watcher listings included, wait for its connection, and so does `Close`. `AuthTimeout` bounds the credential request, not the whole wait; the handshake around it has no time limit. The result is applied against the state when the probe returns: a `Disable` that landed meanwhile wins and the probed client is closed, a queued `Reprobe` probe it overtook doesn't run at all, and promotion compares against the primary at that point. `Enable` for a name already being probed returns its current status. `Disable` closes the removed client in the background, so it returns even while that client has a credential dialog open.

`Enable` and `Reprobe` build clients that never trigger the iTerm2 AppleScript dialog unless `ITermPromptAnywhere` is set. `AllowITermPrompt` applies only to the client `Open` builds. Either way, one declined or timed-out request turns prompting off for every iTerm2 client of the stack, reconnects included. After that, a client that may prompt fails on a 401 with `iterm.ErrAuthFailed` and shows no dialog until `Reauthorize("iterm2")`; a client with prompting off returns `iterm.ErrAuthRequired` as before. `Enable` doesn't turn it back on, because daemons call it on timers.

`Statuses` reflects probes and the iTerm2 credential gate, not the health of every later call. A live client that starts failing shows up in `Listing.Failed`, not in `Statuses`. Every client's `Available` except PTY's makes a round trip to its terminal, tmux's included (one `list-sessions`; with no server running it passes), so a probe catches a terminal that has stopped answering. iTerm2 is the exception: when a live client's reconnect is declined, its entry turns unavailable with `iterm.ErrAuthFailed`, and `Reprobe` retries that same client after `Reauthorize`.

`Configure` replaces the options later `Enable` and `Reprobe` calls build clients from (binary paths, `TmuxSession`, `ProgramName`, `CommandTimeout`); clients already running are untouched. A settings screen that edits the tmux launch session calls it before re-enabling tmux.

`Reprobe` retries every enabled integration whose last probe failed and adds or promotes the ones that now answer, following the same precedence as `Open`.

`SelfTTY` is the calling process's terminal, and sessions on it are filtered out of listings so a dashboard doesn't discover its own pane. Set `NoSelfTTYFilter` for a daemon that has no terminal of its own or wants to see everything.

All `Stack` methods are safe for concurrent use, including while a `watch.Watcher` polls `stack.Backend()`.

## Stability

libatria ships inside the atria module and takes atria's version. While the module is v0.x, a minor release may change the libatria API, and every breaking change is listed in CHANGELOG.md under that release.

`Backend`, `Session`, `agent.Type`, `agent.Status`, and `watch.Event` are the surfaces most likely to hold still. The `Options` structs will grow fields. One change is already planned for v1: `Backend` methods will take a `context.Context`, and until then `CommandTimeout` bounds each CLI invocation and iTerm2 request-response exchange. The concurrency guarantees above are part of the contract from v0.7.0. A `v1.0.0` tag freezes the API.
