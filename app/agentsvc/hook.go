package agentsvc

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"mimir/agents"
	"mimir/appdir"
)

// Claude Code approval hook (see agents/hooks.go). This file has the two
// halves that live in the app: the "--agent-hook" mode the hook command runs
// in, and the settings.json install/remove/status the UI calls.

const agentHookFlag = "--agent-hook"

// hookStdinLimit bounds a hook payload: PostToolUse carries the whole tool
// response, which can run to megabytes before it is compacted.
const hookStdinLimit = 2 * 1024 * 1024

// RunHookMode handles "mimir --agent-hook": it reads one hook payload
// from stdin, compacts and redacts it (agents.CompactHookEvent) and drops it
// into the events directory. It never prints and never fails loudly: stdout
// or a non-zero exit would feed back into Claude Code's decision for
// PreToolUse, and Mimir only observes. Returns false when the flag is
// absent.
func RunHookMode(args []string, stdin io.Reader) bool {
	found := false
	for _, a := range args {
		if a == agentHookFlag {
			found = true
			break
		}
	}
	if !found {
		return false
	}
	raw, err := io.ReadAll(io.LimitReader(stdin, hookStdinLimit))
	if err != nil {
		return true
	}
	data, err := agents.CompactHookEvent(raw)
	if err != nil {
		return true
	}
	if _, err := agents.ParseHookEvent(data); err != nil {
		return true
	}
	dir, err := localHookEventsDir()
	if err != nil {
		return true
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return true
	}
	// The parent is the agent that ran the hook; the watcher uses it to
	// assign the prompt to the right pane.
	name := agents.HookEventFileName(time.Now().UnixNano(), os.Getpid(), os.Getppid())
	_ = os.WriteFile(filepath.Join(dir, name), data, 0600)
	return true
}

// agentPrompt is a permission prompt the watcher currently holds for a pane.
type agentPrompt struct {
	event agents.HookEvent
	at    time.Time
}

// markPromptAnswered remembers which prompt (by its arrival time) the user
// answered from Mimir, so the watcher stops re-offering it until the
// session file moves on.
func (a *Service) markPromptAnswered(terminalID int, at time.Time) {
	a.agentMu.Lock()
	defer a.agentMu.Unlock()
	if a.agentAnswered == nil {
		a.agentAnswered = make(map[int]time.Time)
	}
	a.agentAnswered[terminalID] = at
}

func (a *Service) promptAnswered(terminalID int, at time.Time) bool {
	a.agentMu.Lock()
	defer a.agentMu.Unlock()
	t, ok := a.agentAnswered[terminalID]
	return ok && t.Equal(at)
}

func (a *Service) setAgentPrompt(terminalID int, ev *agents.HookEvent, at time.Time) {
	a.agentMu.Lock()
	defer a.agentMu.Unlock()
	if ev == nil {
		delete(a.agentPrompts, terminalID)
		return
	}
	if a.agentPrompts == nil {
		a.agentPrompts = make(map[int]agentPrompt)
	}
	a.agentPrompts[terminalID] = agentPrompt{event: *ev, at: at}
}

// Keys Claude Code's permission dialog understands: option 1 is "Yes",
// Escape is "No" (the tool call is cancelled and control returns to the
// user). Option 2 ("don't ask again") is deliberately not offered.
const (
	agentPermissionAllowKeys = "1"
	agentPermissionDenyKeys  = "\x1b"
)

// AnswerAgentPermission answers the permission prompt the hook reported for
// a pane by typing the corresponding key into that pane. It refuses when no
// permission prompt is pending (nothing is ever typed blindly), and it is
// written to the activity log. The user still decides; Mimir only saves the
// focus change.
func (a *Service) AnswerAgentPermission(terminalID int, allow bool) error {
	a.agentMu.Lock()
	p, ok := a.agentPrompts[terminalID]
	if ok {
		delete(a.agentPrompts, terminalID) // one answer per prompt
	}
	a.agentMu.Unlock()
	if !ok || p.event.NotificationType != "permission_prompt" {
		return fmt.Errorf("no permission prompt pending for this terminal")
	}
	a.markPromptAnswered(terminalID, p.at)
	if time.Since(p.at) > agentHookMaxAge {
		return fmt.Errorf("the permission prompt is too old to answer from here")
	}
	keys := agentPermissionDenyKeys
	verb := "denied"
	if allow {
		keys = agentPermissionAllowKeys
		verb = "allowed"
	}
	if err := a.terminals.WriteToTerminal(terminalID, keys); err != nil {
		return err
	}
	logAgentEvent("agent_permission_answered", fmt.Sprintf("terminal %d: %s (%s)", terminalID, verb, p.event.Message))
	return nil
}

// localHookEventsDir is where the local hook command writes payloads.
func localHookEventsDir() (string, error) {
	cache, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(cache, "mimir", agents.HookEventsDirName), nil
}

// hookEventsDir returns the events directory for an agent filesystem: the
// local cache dir for this host, ~/.cache/mimir on WSL and SSH hosts (which
// is what the shell one-liner from agents.RemoteHookCommand writes to).
func hookEventsDir(source string, fs agents.FS, home string) string {
	switch source {
	case "ssh", "wsl":
		return fs.Join(home, ".cache", "mimir", agents.HookEventsDirName)
	default:
		dir, err := localHookEventsDir()
		if err != nil {
			return ""
		}
		return dir
	}
}

// hookFS adds the write access needed to edit settings.json.
type hookFS interface {
	agents.FS
	WriteFile(file string, data []byte) error
}

type claudeHookStatus struct {
	Installed bool `json:"installed"`
	// Outdated: installed, but not the wanted entry set (an older install,
	// or tool events present/missing against the timeline setting);
	// installing again refreshes it.
	Outdated bool `json:"outdated"`
	// ToolEvents: the PreToolUse/PostToolUse entries are installed;
	// ToolEventsWanted: the timeline setting asks for them.
	ToolEvents       bool   `json:"toolEvents"`
	ToolEventsWanted bool   `json:"toolEventsWanted"`
	Host             string `json:"host"` // local | wsl | ssh
	SettingsPath     string `json:"settingsPath"`
	Command          string `json:"command,omitempty"`
	Error            string `json:"error,omitempty"`
}

// hookTarget resolves where the hook lives for a terminal. terminalID <= 0
// means this machine (the settings view); otherwise the host the terminal's
// agent runs on.
func (a *Service) hookTarget(terminalID int) (source string, fs hookFS, home string, cleanup func(), err error) {
	source = "local"
	if terminalID > 0 {
		if st, ok := a.rememberedAgent(terminalID); ok && st.source != "" {
			source = st.source
		} else if a.terminals != nil && a.terminals.GetSSHClient(terminalID) != nil {
			source = "ssh"
		}
	}
	return a.hookTargetSource(terminalID, source)
}

// hookTargetSource resolves the hook location for a known host: "local",
// "wsl" (the default distro, reached over \\wsl$ from Windows) or "ssh"
// (needs the terminal's SSH client).
func (a *Service) hookTargetSource(terminalID int, source string) (string, hookFS, string, func(), error) {
	if source == "ssh" && terminalID <= 0 {
		return source, nil, "", func() {}, fmt.Errorf("SSH hosts get the hook from the agent panel of a connected terminal")
	}
	rfs, home, cleanup, err := a.agentFS(terminalID, source)
	if err != nil {
		return source, nil, "", func() {}, err
	}
	w, ok := rfs.(hookFS)
	if !ok {
		cleanup()
		return source, nil, "", func() {}, fmt.Errorf("host does not support editing settings")
	}
	return source, w, home, cleanup, nil
}

func claudeSettingsPath(fs agents.FS, home string) string {
	return fs.Join(home, ".claude", "settings.json")
}

// hookCommandFor is the command written into settings.json: Mimir itself on
// this machine, a shell one-liner on WSL/SSH hosts (no Mimir binary there).
func hookCommandFor(source string) (command string, args []string, err error) {
	if source == "local" {
		exe, err := os.Executable()
		if err != nil {
			return "", nil, err
		}
		if resolved, err := filepath.EvalSymlinks(exe); err == nil {
			exe = resolved
		}
		cmd, args := agents.LocalHookCommand(exe)
		return cmd, args, nil
	}
	return agents.RemoteHookCommand(), nil, nil
}

// hookProgramMissing reports whether one of Mimir's local hooks runs a
// program that does not exist. Only a definite "not found" counts; a path
// that cannot be checked is left alone.
func hookProgramMissing(settings []byte) bool {
	for _, cmd := range agents.LocalHookCommands(settings) {
		if !filepath.IsAbs(cmd) {
			continue
		}
		if _, err := os.Stat(cmd); err != nil && os.IsNotExist(err) {
			return true
		}
	}
	return false
}

func readSettings(fs agents.FS, file string) ([]byte, error) {
	data, err := fs.ReadHead(file, 4*1024*1024)
	if err != nil {
		if os.IsNotExist(err) || strings.Contains(strings.ToLower(err.Error()), "not exist") || strings.Contains(strings.ToLower(err.Error()), "no such file") {
			return nil, nil
		}
		return nil, err
	}
	return data, nil
}

// GetClaudeHookStatusJSON reports whether Mimir's Notification hook is in
// Claude Code's settings on the host of the given terminal (0 = local).
func (a *Service) GetClaudeHookStatusJSON(terminalID int) string {
	source, fs, home, cleanup, err := a.hookTarget(terminalID)
	return a.hookStatusFrom(source, fs, home, cleanup, err)
}

// GetClaudeHookStatusForHostJSON is the settings-view variant: host is
// "local" or "wsl". Claude Code inside WSL reads the distro's own
// ~/.claude/settings.json, so it needs its own hook entry.
func (a *Service) GetClaudeHookStatusForHostJSON(host string) string {
	source, fs, home, cleanup, err := a.hookTargetSource(0, hookHost(host))
	return a.hookStatusFrom(source, fs, home, cleanup, err)
}

// ListClaudeHookHostsJSON lists the hosts the settings view can install the
// hook on: this machine, plus the default WSL distro when one answers.
func (a *Service) ListClaudeHookHostsJSON() string {
	hosts := []string{"local"}
	if runtime.GOOS == "windows" {
		if _, _, err := wslHomeUNC(); err == nil {
			hosts = append(hosts, "wsl")
		}
	}
	b, _ := json.Marshal(hosts)
	return string(b)
}

func hookHost(host string) string {
	if host == "wsl" {
		return "wsl"
	}
	return "local"
}

func (a *Service) hookStatusFrom(source string, fs hookFS, home string, cleanup func(), err error) string {
	status := claudeHookStatus{Host: source}
	if err != nil {
		status.Error = err.Error()
		return marshalHookStatus(status)
	}
	defer cleanup()
	status.SettingsPath = claudeSettingsPath(fs, home)
	data, err := readSettings(fs, status.SettingsPath)
	if err != nil {
		status.Error = err.Error()
		return marshalHookStatus(status)
	}
	status.Installed = agents.HasClaudeHook(data)
	status.ToolEventsWanted = a.hookToolEventsWanted()
	status.ToolEvents = agents.HasToolHooks(data)
	status.Outdated = status.Installed && (!agents.HookUpToDate(data, status.ToolEventsWanted) || (source == "local" && hookProgramMissing(data)))
	if cmd, args, err := hookCommandFor(source); err == nil {
		status.Command = strings.TrimSpace(cmd + " " + strings.Join(args, " "))
	}
	return marshalHookStatus(status)
}

func marshalHookStatus(s claudeHookStatus) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// UpgradeOutdatedHooks rewrites an installed but outdated hook set
// on the hosts Mimir can reach without a terminal (local, WSL). An old
// form (Notification only, event files without the agent pid) cannot
// bind sessions to panes and attributes prompts by newest file, which
// shows the wrong session when several run in one directory. The user
// opted into the hook once; keeping it current is part of that. The tool
// events follow the timeline setting both ways: turning it off removes
// them again, so an upgrade never widens collection on its own.
func (a *Service) UpgradeOutdatedHooks() {
	if a == nil {
		return
	}
	wanted := a.hookToolEventsWanted()
	hosts := []string{"local"}
	if runtime.GOOS == "windows" {
		if _, _, err := wslHomeUNC(); err == nil {
			hosts = append(hosts, "wsl")
		}
	}
	for _, host := range hosts {
		source, fs, home, cleanup, err := a.hookTargetSource(0, host)
		if err != nil {
			continue
		}
		data, rerr := readSettings(fs, claudeSettingsPath(fs, home))
		outdated := rerr == nil && agents.HasClaudeHook(data) && !agents.HookUpToDate(data, wanted)
		// A hook that points at a Mimir binary which is gone (moved,
		// deleted, unpacked elsewhere) fails on every event in every
		// Claude Code session. The installed app repairs it; a build with
		// its own MIMIR_HOME must not point the user's Claude Code at
		// itself.
		if rerr == nil && !outdated && source == "local" && !appdir.Custom() && hookProgramMissing(data) {
			outdated = true
			log.Printf("claude hook points at a program that no longer exists; pointing it at this Mimir")
		}
		cleanup()
		if !outdated {
			continue
		}
		if err := a.installClaudeHook(a.hookTargetSource(0, source)); err != nil {
			log.Printf("claude hook on %s is outdated and could not be refreshed: %v", source, err)
			continue
		}
		log.Printf("claude hook on %s refreshed to the current form (tool events: %v)", source, wanted)
		logAgentEvent("claude_hook_upgraded", fmt.Sprintf("%s: tool events %v", source, wanted))
	}
}

// InstallClaudeHook adds Mimir's Notification hook to Claude Code's
// settings.json on the terminal's host (0 = local). Other settings and
// foreign hooks are preserved; the file is rejected, not overwritten, when
// it is not valid JSON.
func (a *Service) InstallClaudeHook(terminalID int) error {
	return a.installClaudeHook(a.hookTarget(terminalID))
}

// InstallClaudeHookOnHost installs on "local" or "wsl" (settings view).
func (a *Service) InstallClaudeHookOnHost(host string) error {
	return a.installClaudeHook(a.hookTargetSource(0, hookHost(host)))
}

func (a *Service) installClaudeHook(source string, fs hookFS, home string, cleanup func(), err error) error {
	if err != nil {
		return err
	}
	defer cleanup()
	file := claudeSettingsPath(fs, home)
	data, err := readSettings(fs, file)
	if err != nil {
		return fmt.Errorf("could not read %s: %w", file, err)
	}
	cmd, args, err := hookCommandFor(source)
	if err != nil {
		return err
	}
	toolEvents := a.hookToolEventsWanted()
	out, err := agents.InstallClaudeHook(data, cmd, args, toolEvents)
	if err != nil {
		return err
	}
	if err := fs.WriteFile(file, append(out, '\n')); err != nil {
		return fmt.Errorf("could not write %s: %w", file, err)
	}
	if source == "local" {
		if dir, err := localHookEventsDir(); err == nil {
			_ = os.MkdirAll(dir, 0700)
		}
	}
	logAgentEvent("claude_hook_installed", fmt.Sprintf("%s: tool events %v", source, toolEvents))
	return nil
}

// RemoveClaudeHook takes Mimir's hook out of settings.json again.
func (a *Service) RemoveClaudeHook(terminalID int) error {
	return a.removeClaudeHook(a.hookTarget(terminalID))
}

// RemoveClaudeHookOnHost removes from "local" or "wsl" (settings view).
func (a *Service) RemoveClaudeHookOnHost(host string) error {
	return a.removeClaudeHook(a.hookTargetSource(0, hookHost(host)))
}

func (a *Service) removeClaudeHook(source string, fs hookFS, home string, cleanup func(), err error) error {
	if err != nil {
		return err
	}
	defer cleanup()
	file := claudeSettingsPath(fs, home)
	data, err := readSettings(fs, file)
	if err != nil {
		return fmt.Errorf("could not read %s: %w", file, err)
	}
	out, removed, err := agents.RemoveClaudeHook(data)
	if err != nil {
		return err
	}
	if !removed {
		return nil
	}
	if err := fs.WriteFile(file, append(out, '\n')); err != nil {
		return fmt.Errorf("could not write %s: %w", file, err)
	}
	logAgentEvent("claude_hook_removed", source)
	return nil
}
