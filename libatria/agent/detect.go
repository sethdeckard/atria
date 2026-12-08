package agent

import (
	"path"
	"regexp"
	"strings"
	"unicode/utf8"
)

// makiNamePattern matches "maki" as a whole word, so a title that merely
// contains it ("making progress") doesn't name the agent.
var makiNamePattern = regexp.MustCompile(`(?i)\bmaki\b`)

// Detect returns the agent type a session title names, or "" when the title
// isn't an agent's. Matching is case-insensitive on the product name, with
// two glyph shortcuts: Claude Code titles start with one of ✳ ✻ ✶ ✽ ✢, or
// with the ◐ ◓ ◑ ◒ spinner while it works, and Copilot titles start with 🤖.
// Maki sets no title of its own, so only a user-set pane title names it.
// A title can stop naming the agent while it still runs (the user or the
// terminal can retitle the pane), so a "" result on a session you already
// track is not evidence the agent exited; see HasScreen for that.
func Detect(name string) Type {
	lower := strings.ToLower(name)

	if hasClaudePrefix(name) || strings.Contains(lower, "claude") {
		return Claude
	}

	if strings.Contains(lower, "opencode") {
		return OpenCode
	}

	if strings.HasPrefix(name, "\U0001F916") || strings.Contains(lower, "copilot") {
		return Copilot
	}

	if strings.Contains(lower, "codex") {
		return Codex
	}

	if makiNamePattern.MatchString(name) {
		return Maki
	}

	return ""
}

// ExtractActivity returns the activity text an agent put in its session title,
// or "" when the title is only a product name. It strips the agent glyph, a
// leading braille spinner frame (Codex shows one while a turn runs), the
// "OC | " and "🤖 " prefixes, and a trailing parenthesized job name. Some
// terminals, iTerm2 among them, append the foreground job to the title, so
// "✳ Editing src/game.go (sourcekit-lsp)" with job "sourcekit-lsp" becomes
// "Editing src/game.go". The suffix is stripped only when it names job (or
// its base name, or a login shell's "-zsh" form) or an agent binary from
// Types; any other trailing parenthetical belongs to the title and is kept.
// job may be "" when the terminal doesn't report one. Activity is
// informational; Claude Code updates its title while idle, so a change here
// says nothing about status.
func ExtractActivity(name, job string) string {
	s := TrimSpinner(name)

	// Strip "OC | " prefix for OpenCode sessions.
	s = strings.TrimPrefix(s, "OC | ")

	// Strip "🤖 " prefix for Copilot sessions.
	s = strings.TrimPrefix(s, "\U0001F916 ")

	if idx := strings.LastIndex(s, "("); idx > 0 && strings.HasSuffix(s, ")") {
		if namesJob(s[idx+1:len(s)-1], job) {
			s = s[:idx]
		}
	}

	s = strings.TrimSpace(s)

	// If the result is just a known product name, return "" so the UI
	// shows "idle" instead of the product name as activity.
	switch strings.ToLower(s) {
	case "claude code", "claude", "codex", "openai codex", "opencode", "github copilot", "copilot", "maki", "the efficient coder", "cd":
		return ""
	}

	return s
}

// namesJob reports whether the suffix matches the session job or a supported
// agent binary.
func namesJob(suffix, job string) bool {
	suffix = strings.TrimPrefix(strings.TrimSpace(suffix), "-")
	if suffix == "" {
		return false
	}
	if job = strings.TrimPrefix(strings.TrimSpace(job), "-"); job != "" {
		if strings.EqualFold(suffix, job) || strings.EqualFold(suffix, path.Base(job)) {
			return true
		}
	}
	for _, t := range Types() {
		if strings.EqualFold(suffix, string(t)) {
			return true
		}
	}
	return false
}

// TrimSpinner strips the leading glyph an agent animates in its title, and
// the spaces after it: Claude Code's glyph (✳ while idle, a spinner glyph
// while it works), then a Codex braille spinner frame. Nothing else in the
// title changes, so two titles that differ only in that frame compare equal
// after it, while any other rename still shows.
func TrimSpinner(title string) string {
	s := title
	if prefix := claudePrefix(s); prefix != "" {
		s = strings.TrimLeft(strings.TrimPrefix(s, prefix), " ")
	}
	return trimSpinnerFrame(s)
}

// trimSpinnerFrame strips one leading braille character (U+2800–U+28FF) and
// the spaces after it. Codex prefixes its title with a braille spinner frame
// while a turn runs and for a few seconds after it ends.
func trimSpinnerFrame(s string) string {
	r, size := utf8.DecodeRuneInString(s)
	if r < 0x2800 || r > 0x28FF {
		return s
	}
	return strings.TrimLeft(s[size:], " ")
}

func hasClaudePrefix(name string) bool {
	return claudePrefix(name) != ""
}

func claudePrefix(name string) string {
	for _, prefix := range []string{"\u2733", "✻", "✶", "✽", "✢", "◐", "◓", "◑", "◒"} {
		if strings.HasPrefix(name, prefix) {
			return prefix
		}
	}
	return ""
}
