package watch

import (
	"path/filepath"
	"strconv"
	"strings"

	"github.com/sethdeckard/atria/libatria/agent"
	"github.com/sethdeckard/atria/libatria/terminal"
)

// DefaultScreenLines is how many screen lines Identify and the Watcher read
// when their options leave it unset. Codex pads its screen with blank lines
// and its prompt can sit twenty lines from the bottom, so fewer misses it.
const DefaultScreenLines = 40

// SkipReason says why Identify could not identify a session.
type SkipReason int

// Skip reasons.
const (
	SkipNone                  SkipReason = iota
	SkipUnknownTitleNoDir                // gated mode: title names no agent and no directory was found, so no screen read was spent
	SkipScreenReadFailed                 // the screen read that would have identified the agent failed; see Identity.Err
	SkipUnknownTitleAndScreen            // neither the title nor the screen names an agent
	SkipOutsideWatchDirs                 // gated mode: the directory found is not under any watch directory
	SkipShellOnly                        // the TTY runs only shells (and login), so no agent process confirms the session
	SkipNoAgentProcess                   // the TTY runs no agent process, and no client that could host one elsewhere
)

// String returns a human-readable reason for debug logging.
func (r SkipReason) String() string {
	switch r {
	case SkipUnknownTitleNoDir:
		return "unknown title and empty dir"
	case SkipScreenReadFailed:
		return "screen read failed"
	case SkipUnknownTitleAndScreen:
		return "unknown title and screen"
	case SkipOutsideWatchDirs:
		return "outside watch dirs"
	case SkipShellOnly:
		return "only a shell on the tty"
	case SkipNoAgentProcess:
		return "no agent process on the tty"
	default:
		return ""
	}
}

// IdentifyOptions configures Identify.
type IdentifyOptions struct {
	// WatchDirs, when non-empty, gates discovery: only sessions whose
	// directory is under one of them qualify. Empty means no gate.
	WatchDirs []string
	// ProjectDirs seeds the title-to-directory name match in
	// terminal.DiscoverCWD (gated mode only).
	ProjectDirs []string
	// ScreenLines is how many lines to read when the title gives nothing;
	// zero means DefaultScreenLines.
	ScreenLines int
}

// Identity is what Identify learned about a session.
type Identity struct {
	Type    agent.Type       // "" when no agent was identified
	Dir     string           // working directory, "" when not resolved
	Process terminal.Process // the agent process, zero when not resolved
	Gated   bool             // WatchDirs were given, so Dir had to validate against them
	Skip    SkipReason
	Err     error // set with SkipScreenReadFailed

	// Screen is the capture Identify read when the title gave nothing, and
	// Observed reports that such a read happened. A caller that starts
	// tracking the session should feed Screen to its first Observe rather
	// than start blind: the read may have consumed a pending bell, and it
	// saves a second read.
	Screen   string
	Observed bool
}

// OK reports whether the session can be tracked: an agent was identified,
// and in gated mode a directory under the watch list was found too.
func (id Identity) OK() bool {
	return id.Type != "" && (id.Dir != "" || !id.Gated)
}

// Identify decides whether sess is an agent session and in which directory.
//
// With watch directories it resolves the directory with terminal.DiscoverCWD
// and rejects one outside the list (DiscoverCWD's title-to-project fallback
// can return a project anywhere), then reads the agent from the title, and
// only when the title gives nothing and a directory was found spends a screen
// read on agent.InferFromScreen. When the agent process is found, its own cwd
// is the authority: in scope it becomes Dir, out of scope the session is
// skipped, whatever the shell's directory says. A known title with no
// directory isn't skipped for the missing directory, unless the process
// check rules it out first; OK is false and the caller decides.
//
// With no watch directories nothing is gated: the directory comes from the
// agent process's cwd when ResolveProcess finds one, else from
// GetVar("path"), and may be empty; an unknown title gets a screen read
// unless the process lookup rules out an agent under the rules below. The
// Watcher caches rejected sessions to reduce repeated identification; see
// Options.RecheckInterval for retry behavior.
//
// In both modes, a title or screen that names an agent only makes the
// session a candidate; an agent process on its TTY confirms it. When the
// process lookup saw the TTY and found no agent process there, the session
// is skipped whatever its title or screen says, before any screen read:
// SkipShellOnly when only shells and login run on it, SkipNoAgentProcess
// otherwise. A tab can keep an agent's title and scrollback after the agent
// exits, as iTerm2's restored tabs do. A lookup that couldn't see the TTY,
// or that saw a client hosting programs elsewhere (ssh, mosh, et, tmux,
// screen, zellij, docker, podman, kubectl, nerdctl) or an interpreter
// running a script FindProcess doesn't recognize, can't confirm the agent,
// so the title decides, the screen when the title names none, and the
// process's own type when neither does.
//
// The process lookup is best-effort; when it resolves a cwd, that cwd can
// exclude the session from the watch directories.
func Identify(b terminal.Backend, sess terminal.Session, opts IdentifyOptions) Identity {
	lines := opts.ScreenLines
	if lines <= 0 {
		lines = DefaultScreenLines
	}
	id := Identity{Gated: len(opts.WatchDirs) > 0}

	if id.Gated {
		dir := terminal.DiscoverCWD(b, sess, opts.WatchDirs, opts.ProjectDirs)
		if dir != "" && !terminal.UnderAnyDir(dir, opts.WatchDirs) {
			id.Skip = SkipOutsideWatchDirs
			id.Type = agent.Detect(sess.Name)
			return id
		}
		id.Dir = dir
		id.Type = agent.Detect(sess.Name)
		var l processLookup
		looked := false
		if id.Type == "" {
			if dir == "" {
				id.Skip = SkipUnknownTitleNoDir
				return id
			}
			l, looked = resolveProcess(b, sess), true
			if skip := l.noAgentSkip(); skip != SkipNone {
				id.Skip = skip
				return id
			}
			inferFromScreen(b, sess, lines, l.Type, &id)
		}
		if id.Type != "" {
			if !looked {
				l = resolveProcess(b, sess)
			}
			if skip := l.noAgentSkip(); skip != SkipNone {
				id.Type, id.Skip = "", skip
				return id
			}
			id.Process = l.Proc
			if cwd := id.Process.Cwd; cwd != "" {
				if !terminal.UnderAnyDir(cwd, opts.WatchDirs) {
					id.Dir = ""
					id.Skip = SkipOutsideWatchDirs
					return id
				}
				id.Dir = cwd
			}
		}
		return id
	}

	l := resolveProcess(b, sess)
	if skip := l.noAgentSkip(); skip != SkipNone {
		id.Skip = skip
		return id
	}
	id.Process = l.Proc
	id.Dir = l.Proc.Cwd
	if id.Dir == "" {
		if v, err := b.GetVar(sess.ID, "path"); err == nil {
			id.Dir = strings.TrimSpace(v)
		}
	}
	id.Type = agent.Detect(sess.Name)
	if id.Type == "" {
		inferFromScreen(b, sess, lines, l.Type, &id)
	}
	return id
}

// inferFromScreen spends a screen read and takes the agent type from the
// screen. processType is the type the TTY's process lookup named, used when
// the screen names none: some agents (Maki) set no title and idle on screens
// their inference rules can't tell apart from another agent's, while the
// agent binary running on the TTY says exactly which one it is. It is set
// only when the lookup saw the TTY and found a known agent binary there.
func inferFromScreen(b terminal.Backend, sess terminal.Session, lines int, processType agent.Type, id *Identity) {
	content, err := b.ReadScreen(sess.ID, lines)
	if err != nil {
		id.Skip = SkipScreenReadFailed
		id.Err = err
		return
	}
	id.Screen = content
	id.Observed = true
	id.Type = agent.InferFromScreen(content)
	if id.Type == "" {
		id.Type = processType
	}
	if id.Type == "" {
		id.Skip = SkipUnknownTitleAndScreen
	}
}

// ResolveProcess finds the agent process behind a session: the processes on
// the session's TTY (or, for a backend that owns its child and reports no
// TTY, the TTY of the pid GetVar returns) narrowed by agent.FindProcess. It
// returns the zero Process and "" both when no process matches and when the
// lookup fails, and is exported so a caller that hears about a session from
// a hook can refresh the process on demand.
func ResolveProcess(b terminal.Backend, sess terminal.Session) (terminal.Process, agent.Type) {
	l := lookupProcess(b, sess)
	return l.Proc, l.Type
}

// processLookup is what a process lookup found. Seen reports that the TTY's
// processes were listed, which ResolveProcess's result can't distinguish
// from a failed lookup.
type processLookup struct {
	Proc  terminal.Process // the agent process, zero when none matched
	Type  agent.Type
	Procs []terminal.Process // every process on the TTY, when Seen
	Seen  bool
}

func lookupProcess(b terminal.Backend, sess terminal.Session) processLookup {
	tty := sess.TTY
	if tty == "" {
		v, err := b.GetVar(sess.ID, "pid")
		if err != nil {
			return processLookup{}
		}
		pid, err := strconv.Atoi(strings.TrimSpace(v))
		if err != nil || pid <= 0 {
			return processLookup{}
		}
		tty = terminal.TTYForPID(pid)
		if tty == "" {
			return processLookup{}
		}
	}
	procs, err := terminal.ProcessesOnTTY(tty)
	if err != nil {
		return processLookup{}
	}
	l := processLookup{Procs: procs, Seen: true}
	if p, typ, ok := agent.FindProcess(procs); ok {
		l.Proc, l.Type = p, typ
	}
	return l
}

// hostingClients run programs somewhere other than the TTY they run on: on
// another machine, in a multiplexer's own terminal, or in a container. An
// agent behind one can't be confirmed from this TTY's processes.
var hostingClients = map[string]bool{
	"ssh": true, "mosh": true, "mosh-client": true, "et": true,
	"tmux": true, "screen": true, "zellij": true,
	"docker": true, "podman": true, "kubectl": true, "nerdctl": true,
}

// interpreters run a script whose name may not say what it is: an npm
// install can run as "node /usr/local/lib/…/cli.js". agent.FindProcess
// confirms the ones whose script is named after the agent; any other script
// under one can't be ruled out.
var interpreters = map[string]bool{"node": true, "bun": true, "deno": true}

// noAgent reports whether the lookup saw the TTY, found processes on it, and
// none of them is an agent or could be one: no hosting client, and no
// interpreter running a script FindProcess didn't recognize. An empty list
// proves nothing and reports false.
func (l processLookup) noAgent() bool {
	if !l.Seen || len(l.Procs) == 0 || l.Proc.PID != 0 {
		return false
	}
	for _, p := range l.Procs {
		if len(p.Argv) == 0 {
			continue
		}
		name := strings.TrimPrefix(filepath.Base(p.Argv[0]), "-")
		if hostingClients[name] || interpreters[name] {
			return false
		}
	}
	return true
}

// noAgentSkip is the skip for a lookup where noAgent holds: SkipShellOnly
// when the TTY runs only shells, SkipNoAgentProcess otherwise, and SkipNone
// when noAgent doesn't hold.
func (l processLookup) noAgentSkip() SkipReason {
	switch {
	case !l.noAgent():
		return SkipNone
	case l.shellOnly():
		return SkipShellOnly
	default:
		return SkipNoAgentProcess
	}
}

// shellOnly reports whether the lookup saw the TTY and found nothing on it
// but shells and login. An empty list proves nothing and reports false.
func (l processLookup) shellOnly() bool {
	if !l.Seen || len(l.Procs) == 0 {
		return false
	}
	for _, p := range l.Procs {
		if len(p.Argv) == 0 {
			return false
		}
		name := strings.TrimPrefix(filepath.Base(p.Argv[0]), "-")
		if name != "login" && !isShellJob(name) {
			return false
		}
	}
	return true
}
