package watch

import (
	"errors"
	"strings"
	"testing"

	"github.com/sethdeckard/atria/libatria/agent"
	"github.com/sethdeckard/atria/libatria/terminal"
)

const codexScreen = "\n\n› Write tests for @filename\n\n  gpt-5.3-codex default · 73% left · ~/projects/foo\n"

func TestIdentifyGatedKnownTitleNoScreenRead(t *testing.T) {
	b := newFake()
	b.setVar("s1", "path", "/home/me/projects/app")
	id := Identify(b, terminal.Session{ID: "s1", Name: "✳ Editing main.go"}, IdentifyOptions{WatchDirs: []string{"/home/me/projects"}})
	if !id.OK() || id.Type != agent.Claude || id.Dir != "/home/me/projects/app" || !id.Gated || id.Skip != SkipNone {
		t.Fatalf("identity = %+v", id)
	}
	if len(b.reads) != 0 {
		t.Fatalf("a known title must not spend a screen read, got %v", b.reads)
	}
}

func TestIdentifyGatedUnknownTitleNoDirSkipsWithoutRead(t *testing.T) {
	b := newFake()
	id := Identify(b, terminal.Session{ID: "s1", Name: "zsh"}, IdentifyOptions{WatchDirs: []string{"/home/me/projects"}})
	if id.OK() || id.Skip != SkipUnknownTitleNoDir || id.Skip.String() != "unknown title and empty dir" {
		t.Fatalf("identity = %+v", id)
	}
	if len(b.reads) != 0 {
		t.Fatalf("no read expected, got %v", b.reads)
	}
}

func TestIdentifyGatedInfersFromScreen(t *testing.T) {
	b := newFake()
	b.setVar("s1", "path", "/home/me/projects/app")
	b.setScreen("s1", codexScreen)
	id := Identify(b, terminal.Session{ID: "s1", Name: "app"}, IdentifyOptions{WatchDirs: []string{"/home/me/projects"}})
	if !id.OK() || id.Type != agent.Codex || id.Dir != "/home/me/projects/app" {
		t.Fatalf("identity = %+v", id)
	}

	b.readErr["s1"] = errors.New("boom")
	id = Identify(b, terminal.Session{ID: "s1", Name: "app"}, IdentifyOptions{WatchDirs: []string{"/home/me/projects"}})
	if id.OK() || id.Skip != SkipScreenReadFailed || id.Err == nil {
		t.Fatalf("read failure = %+v", id)
	}

	delete(b.readErr, "s1")
	b.setScreen("s1", "just a shell\n$ ")
	id = Identify(b, terminal.Session{ID: "s1", Name: "app"}, IdentifyOptions{WatchDirs: []string{"/home/me/projects"}})
	if id.OK() || id.Skip != SkipUnknownTitleAndScreen {
		t.Fatalf("unknown screen = %+v", id)
	}
}

func TestIdentifyGatedRejectsNameMatchOutsideWatchDirs(t *testing.T) {
	// GetVar gives nothing; DiscoverCWD's last strategy matches the title
	// against ProjectDirs and returns a project outside the watch list.
	b := newFake()
	id := Identify(b, terminal.Session{ID: "s1", Name: "✳ Editing myapp"}, IdentifyOptions{
		WatchDirs:   []string{"/home/me/projects"},
		ProjectDirs: []string{"/elsewhere/myapp"},
	})
	if id.OK() || id.Skip != SkipOutsideWatchDirs || id.Dir != "" {
		t.Fatalf("outside project must be skipped: %+v", id)
	}
	if id.Type != agent.Claude {
		t.Fatalf("the title's type is still reported for logging, got %q", id.Type)
	}
	// The same project inside the watch list is accepted.
	id = Identify(b, terminal.Session{ID: "s1", Name: "✳ Editing myapp"}, IdentifyOptions{
		WatchDirs:   []string{"/home/me/projects"},
		ProjectDirs: []string{"/home/me/projects/myapp"},
	})
	if !id.OK() || id.Dir != "/home/me/projects/myapp" {
		t.Fatalf("inside project = %+v", id)
	}
}

func TestIdentifyGatedKnownTitleNoDirIsNotASkip(t *testing.T) {
	b := newFake()
	id := Identify(b, terminal.Session{ID: "s1", Name: "claude"}, IdentifyOptions{WatchDirs: []string{"/home/me/projects"}})
	if id.OK() || id.Skip != SkipNone || id.Type != agent.Claude || id.Dir != "" {
		t.Fatalf("known title, no dir: %+v", id)
	}
}

func TestIdentifyUngatedAdmitsWithoutDir(t *testing.T) {
	b := newFake()
	id := Identify(b, terminal.Session{ID: "s1", Name: "claude"}, IdentifyOptions{})
	if !id.OK() || id.Gated || id.Type != agent.Claude || id.Dir != "" {
		t.Fatalf("ungated known title = %+v", id)
	}
	// With a path var, Dir is filled without any gate.
	b.setVar("s1", "path", "/anywhere/at/all")
	id = Identify(b, terminal.Session{ID: "s1", Name: "claude"}, IdentifyOptions{})
	if !id.OK() || id.Dir != "/anywhere/at/all" {
		t.Fatalf("ungated with path = %+v", id)
	}
}

func TestIdentifyUngatedAlwaysReadsScreenForUnknownTitle(t *testing.T) {
	b := newFake()
	b.setScreen("s1", codexScreen)
	id := Identify(b, terminal.Session{ID: "s1", Name: "zsh"}, IdentifyOptions{})
	if !id.OK() || id.Type != agent.Codex {
		t.Fatalf("ungated inference = %+v", id)
	}
	if len(b.reads) != 1 {
		t.Fatalf("expected one screen read, got %v", b.reads)
	}
	b.setScreen("s1", "plain shell\n$ ")
	if id := Identify(b, terminal.Session{ID: "s1", Name: "zsh"}, IdentifyOptions{}); id.OK() || id.Skip != SkipUnknownTitleAndScreen {
		t.Fatalf("ungated unknown = %+v", id)
	}
}

// makiIdleScreen is Maki idling after a turn that left no reply row: a bare
// prompt that reads as Claude's too, so only the process can name the agent.
const makiIdleScreen = "you> summarize\n● bash> ls (1 line)\n❯ \n [BUILD]  /tmp/proj:master  7.1k/1.0m (0%)"

func TestIdentifyUngatedFallsBackToProcessType(t *testing.T) {
	b := newFake()
	b.setScreen("s1", makiIdleScreen)
	stubLookup(t, processLookup{
		Procs: procs("-zsh", "maki"),
		Proc:  terminal.Process{PID: 101, Argv: []string{"maki"}},
		Type:  agent.Maki,
		Seen:  true,
	})
	id := Identify(b, terminal.Session{ID: "s1", Name: "zsh"}, IdentifyOptions{})
	if !id.OK() || id.Type != agent.Maki || id.Process.PID != 101 || id.Skip != SkipNone {
		t.Fatalf("ungated process-type fallback = %+v", id)
	}
}

func TestIdentifyGatedFallsBackToProcessType(t *testing.T) {
	b := newFake()
	b.setVar("s1", "path", "/home/me/projects/app")
	b.setScreen("s1", makiIdleScreen)
	stubLookup(t, processLookup{
		Procs: procs("-zsh", "maki"),
		Proc:  terminal.Process{PID: 101, Argv: []string{"maki"}, Cwd: "/home/me/projects/app"},
		Type:  agent.Maki,
		Seen:  true,
	})
	id := Identify(b, terminal.Session{ID: "s1", Name: "zsh"}, IdentifyOptions{WatchDirs: []string{"/home/me/projects"}})
	if !id.OK() || id.Type != agent.Maki || id.Dir != "/home/me/projects/app" || !id.Gated {
		t.Fatalf("gated process-type fallback = %+v", id)
	}
}

func TestIdentifyScreenBeatsProcessType(t *testing.T) {
	b := newFake()
	b.setScreen("s1", codexScreen)
	stubLookup(t, processLookup{
		Procs: procs("-zsh", "maki"),
		Proc:  terminal.Process{PID: 101, Argv: []string{"maki"}},
		Type:  agent.Maki,
		Seen:  true,
	})
	id := Identify(b, terminal.Session{ID: "s1", Name: "zsh"}, IdentifyOptions{})
	if !id.OK() || id.Type != agent.Codex {
		t.Fatalf("screen over process = %+v", id)
	}
}

func TestResolveProcessWithoutTTYOrPidIsZero(t *testing.T) {
	b := newFake()
	p, typ := ResolveProcess(b, terminal.Session{ID: "s1"})
	if p.PID != 0 || typ != "" {
		t.Fatalf("expected zero process, got %+v %q", p, typ)
	}
	b.setVar("s1", "pid", "not-a-number")
	if p, _ := ResolveProcess(b, terminal.Session{ID: "s1"}); p.PID != 0 {
		t.Fatalf("bad pid must give zero process, got %+v", p)
	}
}

func TestSkipReasonStrings(t *testing.T) {
	want := map[SkipReason]string{
		SkipNone:                  "",
		SkipUnknownTitleNoDir:     "unknown title and empty dir",
		SkipScreenReadFailed:      "screen read failed",
		SkipUnknownTitleAndScreen: "unknown title and screen",
		SkipOutsideWatchDirs:      "outside watch dirs",
		SkipShellOnly:             "only a shell on the tty",
	}
	for r, s := range want {
		if r.String() != s {
			t.Errorf("%d.String() = %q, want %q", r, r.String(), s)
		}
	}
}

func TestIdentifyGatedProcessCwdIsAuthoritative(t *testing.T) {
	b := newFake()
	b.setVar("s1", "path", "/home/me/projects/app") // the shell's directory
	sess := terminal.Session{ID: "s1", Name: "claude"}
	opts := IdentifyOptions{WatchDirs: []string{"/home/me/projects"}}

	// Agent process in another in-scope project: its cwd wins.
	stubResolve(t, func(terminal.Session) terminal.Process {
		return terminal.Process{PID: 9, Argv: []string{"claude"}, Cwd: "/home/me/projects/other"}
	}, func(int) bool { return true })
	id := Identify(b, sess, opts)
	if !id.OK() || id.Dir != "/home/me/projects/other" || id.Process.PID != 9 {
		t.Fatalf("identity = %+v", id)
	}

	// Agent process outside the watch list: skipped even though the shell
	// reports an in-scope directory.
	stubResolve(t, func(terminal.Session) terminal.Process {
		return terminal.Process{PID: 9, Argv: []string{"claude"}, Cwd: "/elsewhere/secret"}
	}, func(int) bool { return true })
	id = Identify(b, sess, opts)
	if id.OK() || id.Skip != SkipOutsideWatchDirs || id.Dir != "" {
		t.Fatalf("out-of-scope process must be skipped: %+v", id)
	}

	// No process cwd known: the shell's directory stands.
	stubResolve(t, func(terminal.Session) terminal.Process { return terminal.Process{} }, func(int) bool { return true })
	if id = Identify(b, sess, opts); !id.OK() || id.Dir != "/home/me/projects/app" {
		t.Fatalf("fallback identity = %+v", id)
	}
}

func procs(argvs ...string) []terminal.Process {
	var out []terminal.Process
	for i, a := range argvs {
		out = append(out, terminal.Process{PID: 100 + i, Argv: strings.Fields(a)})
	}
	return out
}

func TestIdentifyUngatedShellOnlySkipsScreen(t *testing.T) {
	b := newFake()
	b.setScreen("s1", codexScreen) // agent text left on a plain shell's screen
	stubLookup(t, processLookup{Procs: procs("login -pf me", "-zsh"), Seen: true})
	id := Identify(b, terminal.Session{ID: "s1", Name: "..s/go/app (-zsh)", TTY: "ttys018"}, IdentifyOptions{})
	if id.OK() || id.Type != "" || id.Skip != SkipShellOnly || id.Observed {
		t.Fatalf("shell-only identity = %+v", id)
	}
	if len(b.reads) != 0 {
		t.Fatalf("a shell-only tty must not spend a screen read, got %v", b.reads)
	}
}

func TestIdentifyUngatedNonShellKeepsScreenFallback(t *testing.T) {
	b := newFake()
	b.setScreen("s1", codexScreen)
	// The agent runs on the far side of ssh, so the local TTY has no agent
	// process; the screen is all there is to go on.
	stubLookup(t, processLookup{Procs: procs("login -pf me", "-zsh", "ssh devbox"), Seen: true})
	id := Identify(b, terminal.Session{ID: "s1", Name: "devbox", TTY: "ttys018"}, IdentifyOptions{})
	if !id.OK() || id.Type != agent.Codex {
		t.Fatalf("ssh identity = %+v", id)
	}
}

func TestIdentifyNeedsAnAgentProcess(t *testing.T) {
	banner := "Claude Code v2.0\n❯ \n"
	tests := []struct {
		name     string
		title    string
		lookup   processLookup
		gated    bool
		wantOK   bool
		wantSkip SkipReason
		wantRead bool // a screen read was spent
	}{
		{"agent title, shell only", "✳ Fix parser",
			processLookup{Procs: procs("login", "-zsh"), Seen: true}, false, false, SkipShellOnly, false},
		{"agent title, a non-agent program", "✳ Fix parser",
			processLookup{Procs: procs("-zsh", "bin/inventoryd"), Seen: true}, false, false, SkipNoAgentProcess, false},
		{"banner on screen, a non-agent program", "bin/inventoryd (inventoryd)",
			processLookup{Procs: procs("-zsh", "bin/inventoryd"), Seen: true}, false, false, SkipNoAgentProcess, false},
		{"gated: agent title, a non-agent program", "✳ Fix parser",
			processLookup{Procs: procs("-zsh", "bin/inventoryd"), Seen: true}, true, false, SkipNoAgentProcess, false},
		{"gated: banner on screen, a non-agent program", "bin/inventoryd (inventoryd)",
			processLookup{Procs: procs("-zsh", "bin/inventoryd"), Seen: true}, true, false, SkipNoAgentProcess, false},
		{"agent title, the agent running", "✳ Fix parser",
			processLookup{Procs: procs("-zsh", "claude"), Proc: terminal.Process{PID: 101, Argv: []string{"claude"}}, Type: agent.Claude, Seen: true}, false, true, SkipNone, false},
		{"agent title behind ssh", "✳ Fix parser",
			processLookup{Procs: procs("-zsh", "ssh devbox"), Seen: true}, false, true, SkipNone, false},
		{"agent title behind tmux attach", "✳ Fix parser",
			processLookup{Procs: procs("-zsh", "tmux attach"), Seen: true}, false, true, SkipNone, false},
		{"agent title behind docker exec", "✳ Fix parser",
			processLookup{Procs: procs("-zsh", "docker exec -it dev claude"), Seen: true}, false, true, SkipNone, false},
		{"agent title, node running an unrecognized entry point", "✳ Fix parser",
			processLookup{Procs: procs("-zsh", "node /usr/local/lib/cli.js"), Seen: true}, false, true, SkipNone, false},
		{"agent title, node with a preload before the agent", "✳ Fix parser",
			processLookup{Procs: procs("-zsh", "node --require preload.js /usr/local/bin/claude"), Seen: true}, false, true, SkipNone, false},
		{"gated: agent title behind kubectl exec", "✳ Fix parser",
			processLookup{Procs: procs("-zsh", "kubectl exec -it pod -- claude"), Seen: true}, true, true, SkipNone, false},
		{"agent title, TTY not seen", "✳ Fix parser",
			processLookup{}, false, true, SkipNone, false},
		{"banner on screen, TTY not seen", "bin/inventoryd (inventoryd)",
			processLookup{}, false, true, SkipNone, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := newFake()
			b.setScreen("s1", banner)
			b.setVar("s1", "path", "/home/me/projects/app")
			stubLookup(t, tt.lookup)
			opts := IdentifyOptions{}
			if tt.gated {
				opts.WatchDirs = []string{"/home/me/projects"}
			}
			id := Identify(b, terminal.Session{ID: "s1", Name: tt.title}, opts)
			if id.OK() != tt.wantOK || id.Skip != tt.wantSkip {
				t.Fatalf("Identify = %+v, want OK %v, skip %v", id, tt.wantOK, tt.wantSkip)
			}
			b.mu.Lock()
			read := len(b.reads) > 0
			b.mu.Unlock()
			if read != tt.wantRead {
				t.Errorf("screen read = %v, want %v", read, tt.wantRead)
			}
		})
	}
}

func TestIdentifyGatedShellOnlySkipsScreen(t *testing.T) {
	b := newFake()
	b.setVar("s1", "path", "/home/me/projects/app")
	b.setScreen("s1", codexScreen)
	opts := IdentifyOptions{WatchDirs: []string{"/home/me/projects"}}
	sess := terminal.Session{ID: "s1", Name: "app"}

	stubLookup(t, processLookup{Procs: procs("-zsh"), Seen: true})
	id := Identify(b, sess, opts)
	if id.OK() || id.Skip != SkipShellOnly {
		t.Fatalf("gated shell-only identity = %+v", id)
	}
	if len(b.reads) != 0 {
		t.Fatalf("a shell-only tty must not spend a screen read, got %v", b.reads)
	}

	stubLookup(t, processLookup{Procs: procs("-zsh", "tmux attach"), Seen: true})
	if id = Identify(b, sess, opts); !id.OK() || id.Type != agent.Codex || id.Dir != "/home/me/projects/app" {
		t.Fatalf("gated non-shell identity = %+v", id)
	}
}

func TestProcessLookupShellOnly(t *testing.T) {
	tests := []struct {
		name string
		l    processLookup
		want bool
	}{
		{"login shell", processLookup{Procs: procs("-zsh"), Seen: true}, true},
		{"shell by path", processLookup{Procs: procs("/bin/zsh"), Seen: true}, true},
		{"login and shell", processLookup{Procs: procs("login -pf me", "-zsh"), Seen: true}, true},
		{"nested shells", processLookup{Procs: procs("-zsh", "bash"), Seen: true}, true},
		{"empty list", processLookup{Seen: true}, false},
		{"not seen", processLookup{Procs: procs("-zsh")}, false},
		{"editor in foreground", processLookup{Procs: procs("-zsh", "vim notes.md"), Seen: true}, false},
		{"agent through node", processLookup{Procs: procs("-zsh", "node /usr/local/lib/cli.js"), Seen: true}, false},
		{"empty argv", processLookup{Procs: []terminal.Process{{PID: 1}}, Seen: true}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.l.shellOnly(); got != tt.want {
				t.Errorf("shellOnly() = %v, want %v", got, tt.want)
			}
		})
	}
}
