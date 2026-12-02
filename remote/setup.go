package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/felitrejos/magi/remote/internal/sh"
	"github.com/felitrejos/magi/remote/internal/store"
)

var minGit = [3]int{2, 31, 0}

var projectFolders = []string{"~/Developer", "~/developer", "~/Projects", "~/projects", "~/code", "~/src", "~/dev"}

const findClaudeScript = `for c in "$HOME/.local/bin/claude" "$(command -v claude 2>/dev/null)" /opt/homebrew/bin/claude /usr/local/bin/claude; do if [ -x "$c" ]; then printf '%s' "$c" | sed "s|^$HOME/|~/|"; break; fi; done`

type setupInput struct {
	Host            string   `json:"host,omitempty" jsonschema:"the name the user calls that machine by, for example homelab; it's how they'll say \"hand this off to my homelab\", and its label in the user's Rex hosts. Leave out to set up only this machine, such as installing the menu bar app on this Mac"`
	SSH             string   `json:"ssh,omitempty" jsonschema:"for a machine that isn't one of the user's Rex hosts yet: the ssh destination magi installs Rex over, such as user@homelab or user@homelab:2222; defaults to host. A Rex host is reached at its ssh:// endpoint instead"`
	Roots           []string `json:"roots,omitempty" jsonschema:"folders projects live in on that machine, each starting with / or ~/; new projects go in the first. Leave out to keep what the config has, or to use the usual folders that exist there, such as ~/developer or ~/projects"`
	LocalRoots      []string `json:"local_roots,omitempty" jsonschema:"folders projects live in on this machine. Leave out to keep what the config has, or to use the usual folders that exist here"`
	ForwardSSHAgent *bool    `json:"forward_ssh_agent,omitempty" jsonschema:"true to forward this machine's SSH agent to the tasks and moved sessions magi starts on that machine, so git and ssh there can use this machine's keys; anyone using that account there can use the agent meanwhile. Only when the user asked for it. Leave out to keep what the config has"`
}

func setupMachine(in setupInput) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	local, err := sh.NewLocal(ctx)
	if err != nil {
		return "", err
	}
	if in.Host == "" {
		var b strings.Builder
		setUpHere(&b, local)
		return b.String(), nil
	}
	path, err := configPath()
	if err != nil {
		return "", err
	}
	cfg, _, err := loadConfig()
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if err := checkHost(in.Host); err != nil {
		return "", err
	}
	hosts, err := sh.Rex{Machine: local}.Hosts()
	if err != nil {
		return fmt.Sprintf("Rex isn't answering on this machine (%v). magi's machines are the user's Rex hosts, so only the user can fix this: install Rex here, or start it. Then call setup_machine again.\n", err), nil
	}
	_, known := rexHost(hosts, in.Host)
	h := cfg.Hosts[in.Host]
	if h.SSH = cmp.Or(in.SSH, in.Host); known {
		if h.SSH, err = sshTarget(hosts, in.Host); err != nil {
			return err.Error() + ". Then call setup_machine again.\n", nil
		}
	}
	remote, err := newRemote(ctx, h)
	if err != nil {
		return sshFailed(h.SSH, err), nil
	}
	for _, m := range []struct {
		name string
		sh.Machine
	}{{"This machine", local}, {in.Host, remote}} {
		out, err := sh.Run(m, `case $(uname -r) in *[Mm]icrosoft*) uname -r ;; esac`)
		if err != nil {
			return "", err
		}
		if kernel := strings.TrimSpace(string(out)); kernel != "" {
			return fmt.Sprintf("%s runs in WSL (kernel %s), which magi doesn't support. Set magi up between macOS and Linux machines instead.\n", m.name, kernel), nil
		}
	}
	found, err := sh.Run(remote, findClaudeScript)
	if err != nil {
		return "", err
	}
	if h.Claude = cmp.Or(string(found), h.Claude); h.Claude == "" {
		return fmt.Sprintf("Claude Code isn't installed on %s. Only the user can install it and log in there. Then call setup_machine again.\n", in.Host), nil
	}
	if len(in.Roots) > 0 {
		h.Roots = in.Roots
	}
	if in.ForwardSSHAgent != nil {
		h.ForwardAgent = *in.ForwardSSHAgent
	}
	if len(h.Roots) == 0 {
		if h.Roots = existing(remote, projectFolders); len(h.Roots) == 0 {
			return fmt.Sprintf("None of the usual project folders exist on %s. Ask the user where projects live there, then call setup_machine again with roots.\n", in.Host), nil
		}
	}
	if len(in.LocalRoots) > 0 {
		cfg.LocalRoots = in.LocalRoots
	}
	if len(cfg.LocalRoots) == 0 {
		if cfg.LocalRoots = existing(local, projectFolders); len(cfg.LocalRoots) == 0 {
			return "None of the usual project folders exist on this machine. Ask the user where projects live here, then call setup_machine again with local_roots.\n", nil
		}
	}
	if cfg.Hosts == nil {
		cfg.Hosts = map[string]Host{}
	}
	if _, ok := cfg.Hosts[in.Host]; !ok {
		cfg.Order = append(cfg.Order, in.Host)
	}
	cfg.Hosts[in.Host] = h
	h = cfg.host(in.Host)
	if err := h.validate(in.Host); err != nil {
		return "", err
	}
	var b strings.Builder
	if err := installRex(local, remote, in.Host, h.SSH, known, &b); err != nil {
		return fmt.Sprintf("rex server install ssh://%s failed: %v\nIt installs and updates Rex only on Linux. Elsewhere only the user can install Rex, with API revision %d or newer, and add the machine with rex hosts add %s ssh://%s. Then call setup_machine again.\n", h.SSH, err, minRexAPI, in.Host, h.SSH), nil
	}
	if h.ForwardAgent {
		if err := agentSupported(local, in.Host); errors.As(err, new(rexTooOldForAgent)) {
			return b.String() + err.Error() + ". Update that Rex, or call setup_machine again with forward_ssh_agent false.\n", nil
		}
	}
	if err := writeConfig(path, cfg); err != nil {
		return "", err
	}
	fmt.Fprintf(&b, "Saved %s to %s.\n", in.Host, path)
	if h.ForwardAgent {
		fmt.Fprintf(&b, "Tasks and moved sessions on %s get this machine's SSH agent.\n%s", in.Host, agentKeys(local, in.Host))
	}
	plugin, note, pluginErr := installPlugin(remote, sh.ExpandHome(h.Claude, remote.Home()))
	fmt.Fprint(&b, note)
	setUpClaude(&b, remote, in.Host)
	setUpHere(&b, local)
	if err := doctor(local, in.Host, h, plugin, pluginErr, &b); err != nil {
		fmt.Fprintf(&b, "\n%v, so the round trip didn't run. Fix what failed above, then call setup_machine again.\n", err)
		return b.String(), nil
	}
	if err := tryRoundTrip(in.Host, h, &b); err != nil {
		fmt.Fprintf(&b, "\nThe round trip to %s failed: %v\n", in.Host, err)
	}
	return b.String(), nil
}

const minRexAPI = 24

func installRex(local, remote sh.Machine, label, dest string, known bool, out io.Writer) error {
	if known {
		if status, err := rexStatus(remote); err == nil && status.API >= minRexAPI {
			return nil
		}
	}
	if err := (sh.Rex{Machine: local}).Install(dest, label); err != nil {
		return err
	}
	if known {
		fmt.Fprintf(out, "Updated Rex on %s with rex server install.\n", label)
	} else {
		fmt.Fprintf(out, "Installed Rex on %s in ~/.local/bin, started at boot and kept running when the user logs out, and added it to the user's Rex hosts as %s.\n", label, label)
	}
	return nil
}

func setUpClaude(b *strings.Builder, m sh.Machine, where string) {
	if err := (sh.Rex{Machine: m}).SetUpClaude(); err != nil {
		failLine(b, "Rex's skill and hook for Claude Code weren't set up on "+where, err.Error())
		return
	}
	fmt.Fprintf(b, "Set up Rex's skill and hook for Claude Code on %s, so its Claude sessions resume after Rex restarts.\n", where)
}

func setUpHere(b *strings.Builder, local *sh.Local) {
	setUpClaude(b, local, "this machine")
	if err := installWatch(b); err != nil {
		failLine(b, "magi watch couldn't start here", err.Error())
	}
	if err := setUpApp(b); err != nil {
		failLine(b, "magi's menu bar app wasn't installed", err.Error())
	}
}

func existing(m sh.Machine, candidates []string) []string {
	var found, dirs []string
	for _, c := range candidates {
		dir := strings.TrimPrefix(c, "~/")
		if _, err := sh.Run(m, `d=$HOME/$1; shift; [ -d "$d" ] || exit 1; for f; do [ "$d" -ef "$HOME/$f" ] && exit 1; done; exit 0`, append([]string{dir}, dirs...)...); err == nil {
			found = append(found, c)
			dirs = append(dirs, dir)
		}
	}
	return found
}

type magiPlugin struct {
	ID          string `json:"id"`
	Version     string `json:"version"`
	Enabled     bool   `json:"enabled"`
	InstallPath string `json:"installPath"`
}

func findPlugin(m sh.Machine, claude string) (magiPlugin, error) {
	var plugins []magiPlugin
	if err := runJSON(m, &plugins, `"$1" plugin list --json`, claude); err != nil {
		return magiPlugin{}, err
	}
	for _, p := range plugins {
		if strings.HasPrefix(p.ID, "magi@") {
			return p, nil
		}
	}
	return magiPlugin{}, nil
}

func runJSON(m sh.Machine, into any, script string, args ...string) error {
	out, err := sh.Run(m, script, args...)
	if err != nil {
		return err
	}
	return json.Unmarshal(out, into)
}

func installPlugin(m sh.Machine, claude string) (magiPlugin, string, error) {
	p, err := findPlugin(m, claude)
	if err != nil {
		return p, "", err
	}
	script, did := `"$1" plugin update "$2"`, "Updated"
	switch {
	case p.ID == "":
		var markets []struct{ Name string }
		if err := runJSON(m, &markets, `"$1" plugin marketplace list --json`, claude); err != nil {
			return p, "", err
		}
		script, did = `"$1" plugin install magi@magi`, "Installed"
		if !slices.ContainsFunc(markets, func(market struct{ Name string }) bool { return market.Name == "magi" }) {
			script = `"$1" plugin marketplace add felitrejos/magi && ` + script
		}
	case !p.Enabled:
		script, did = `"$1" plugin enable "$2"`, "Turned on"
	case olderThanThis(p.Version):
		script = `"$1" plugin marketplace update "${2#*@}" && ` + script
	default:
		return p, "", nil
	}
	if _, err := sh.Run(m, script, claude, p.ID); err != nil {
		return p, "", err
	}
	p, err = findPlugin(m, claude)
	return p, fmt.Sprintf("%s the magi plugin on %s.\n", did, m.Name()), err
}

func olderThanThis(installed string) bool {
	there, ok := parseVersion(installed)
	here, ours := parseVersion(version)
	return ok && ours && compareVersions(there, here) < 0
}

func sshFailed(dest string, err error) string {
	msg := err.Error()
	switch {
	case strings.Contains(msg, "Host key verification failed"):
		return fmt.Sprintf("ssh %s failed: %s\nThis machine doesn't know %s's host key yet. Only the user can check and accept it, by running ssh %s once in a terminal here. Then call setup_machine again.\n", dest, msg, dest, dest)
	case strings.Contains(msg, "Permission denied"):
		return fmt.Sprintf("ssh %s failed: %s\nmagi needs ssh to log in there without a password prompt. Only the user can set that up, with an SSH key. Then call setup_machine again.\n", dest, msg)
	}
	return fmt.Sprintf("ssh %s failed: %s\nCheck that %s is on and reachable from here, then call setup_machine again.\n", dest, msg, dest)
}

type checks struct {
	out    io.Writer
	failed int
}

func (c *checks) pass(what string) {
	fmt.Fprintf(c.out, "  ✓ %s\n", what)
}

func (c *checks) fail(what, fix string) {
	c.failed++
	failLine(c.out, what, fix)
}

func failLine(out io.Writer, what, fix string) {
	fmt.Fprintf(out, "  ✗ %s\n      %s\n", what, fix)
}

func (c *checks) warn(what, note string) {
	fmt.Fprintf(c.out, "  ! %s\n      %s\n", what, note)
}

const checkTimeout = 30 * time.Second

func (c *checks) run(m sh.Machine, script string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), checkTimeout)
	defer cancel()
	return sh.Run(m.With(ctx), script, args...)
}

func (c *checks) check(err error, what, fix string) bool {
	if err != nil {
		c.fail(what, fmt.Sprintf("%s (%v)", fix, err))
		return false
	}
	c.pass(what)
	return true
}

func (c *checks) tested(r testedRange, where, text string) {
	version := versionPattern.FindString(text)
	if err := r.refuse(where, version); err != nil {
		c.fail(err.Error(), "magi refuses to move sessions with it until then")
		return
	}
	c.pass("Claude Code " + version + " on " + where + " is a version magi was tested with")
}

func (c *checks) gitVersion(where, text string, err error) {
	if err != nil {
		c.fail("git isn't installed on "+where, "install git 2.31 or newer there")
		return
	}
	words := append(strings.Fields(text), "", "", "")
	v, ok := parseVersion(words[2])
	switch {
	case !ok:
		c.warn("git's version on "+where+" is unreadable: "+strings.TrimSpace(text), "magi needs git 2.31 or newer.")
	case compareVersions(v, minGit) < 0:
		c.fail("git on "+where+" is "+words[2], "magi needs git 2.31 or newer; update it there")
	default:
		c.pass("git " + words[2] + " on " + where)
	}
}

const loginByHand = "only the user can do this: log in to claude.ai there with claude auth login"

type loginTab struct {
	m    sh.Machine
	name string
}

type loginRecord struct {
	Tab      sh.Tab `json:"tab"`
	Instance string `json:"instance"`
}

func (c *checks) login(where, statusJSON string, runErr error, tab *loginTab) {
	var status struct {
		AuthMethod          string `json:"authMethod"`
		APIProvider         string `json:"apiProvider"`
		LoggedIn            bool   `json:"loggedIn"`
		StoredClaudeAiLogin bool   `json:"storedClaudeAiLogin"`
	}
	if err := json.Unmarshal([]byte(statusJSON), &status); err != nil {
		c.fail("couldn't tell whether Claude Code is logged in on "+where, fmt.Sprintf("claude auth status failed there (%v)", cmp.Or(runErr, err)))
		return
	}
	otherProvider := status.APIProvider != "" && status.APIProvider != "firstParty"
	overridden := status.LoggedIn && status.StoredClaudeAiLogin
	if status.AuthMethod != "claude.ai" && !otherProvider && !overridden {
		fix := loginByHand
		if tab != nil {
			fix = tab.open()
		}
		c.fail("Claude Code isn't logged in to claude.ai on "+where, fix)
		return
	}
	if tab != nil {
		if err := tab.close(); err != nil {
			c.warn("closing the Claude login tab on "+where+" failed", err.Error())
		}
	}
	switch {
	case status.AuthMethod == "claude.ai":
		c.pass("logged in to claude.ai on " + where)
	case otherProvider:
		c.fail("Claude Code on "+where+" uses "+status.APIProvider, "Remote Control needs Claude Code's claude.ai login, and only the user can do this: turn off what selects "+status.APIProvider+" there")
	default:
		c.fail("Claude Code on "+where+" uses "+status.AuthMethod+" authentication instead of its claude.ai login", "Remote Control needs that login, and only the user can do this: remove what overrides it there, such as ANTHROPIC_API_KEY or an apiKeyHelper")
	}
}

func (l *loginTab) open() string {
	var fix string
	err := l.hold(func(path string, rex sh.Rex) error {
		var rec loginRecord
		if err := store.ReadJSON(path, &rec); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		verb := "already open"
		alive, err := rex.Alive(rec.Tab, rec.Instance)
		if err != nil {
			return err
		}
		if !alive {
			if err := rex.Discard(rec.Tab); err != nil {
				return err
			}
			if err := rex.StartRecorded("magi", "claude login", l.m.Home(), []string{l.m.Claude(), "auth", "login", "--claudeai"}, true, func(tab sh.Tab, instance string) error {
				rec = loginRecord{Tab: tab, Instance: instance}
				return store.WriteJSON(path, rec)
			}); err != nil {
				return err
			}
			verb = "that just opened"
		}
		where := rex.Where("magi")
		if shown, err := rex.Show(rec.Tab); err != nil {
			where += fmt.Sprintf(" (%v)", err)
		} else if len(shown) == 0 {
			where += ", which no Rex app showed"
		}
		fix = "finish the Claude login in the Rex tab " + verb + " " + where + ", then call setup_machine again"
		return nil
	})
	if err != nil {
		return fmt.Sprintf("%s (checking or opening the Rex tab for it on %s failed: %v)", loginByHand, l.name, err)
	}
	return fix
}

func (l *loginTab) close() error {
	return l.hold(func(path string, rex sh.Rex) error {
		var rec loginRecord
		if err := store.ReadJSON(path, &rec); err != nil {
			return ignoreMissing(err)
		}
		if err := rex.Discard(rec.Tab); err != nil {
			return err
		}
		return os.Remove(path)
	})
}

func (l *loginTab) hold(fn func(path string, rex sh.Rex) error) error {
	path, err := store.Dir(filepath.Join("logins", l.name+".json"))
	if err != nil {
		return err
	}
	return store.Hold(l.m.Context(), "logins.lock", func() error {
		ctx, cancel := context.WithTimeout(context.Background(), checkTimeout)
		defer cancel()
		return fn(path, sh.Rex{Machine: l.m.With(ctx)})
	})
}

func (c *checks) plugin(m sh.Machine, where string, p magiPlugin, err error) {
	switch {
	case err != nil:
		c.fail("installing or updating the magi plugin on "+where+" failed", err.Error())
	case p.ID == "":
		c.fail("the magi plugin isn't installed on "+where, "call setup_machine again to install it")
	default:
		v, err := c.run(m, `"$1/bin/magi" version`, p.InstallPath)
		c.check(err, "the magi plugin on "+where+" runs "+strings.TrimSpace(string(v)), "it couldn't fetch magi's binary there")
	}
}

func doctor(local sh.Machine, name string, h Host, plugin magiPlugin, pluginErr error, out io.Writer) error {
	c := &checks{out: out}
	fmt.Fprintf(out, "\nThis machine (%s)\n", local.Name())
	versions, err := loadTested()
	if !c.check(err, "read which Claude Code versions magi was tested with", "check ~/.magi/tested.json") {
		return errors.New("fix the tested versions first")
	}
	doctorMachine(c, versions, local, "this machine", h.LocalRoots, nil)
	c.rex(local, "this machine", "only the user can do this: install or update the Rex app here, or rerun the Rex installer, and start it")
	if watchRunning() {
		c.pass("magi watch runs here, so sessions on other machines can be handed back")
	} else {
		c.warn("magi watch isn't running here", "other machines can't hand sessions back here until it does; its service log says why")
	}
	fmt.Fprintf(out, "\n%s\n", name)
	b, _ := h.budget()
	fmt.Fprintf(out, "  · budget for tasks: %s\n", b)
	if reason := b.noRoom(time.Now(), nil, true); reason != "" {
		fmt.Fprintf(out, "  · no new tasks now: %s\n", reason)
	}
	if remote, err := newRemote(context.Background(), h); c.check(err, "ssh "+h.SSH+" works without a password prompt", "only the user can do this: set up key-based SSH to "+h.SSH) {
		doctorMachine(c, versions, remote, name, h.Roots, &loginTab{m: remote, name: name})
		c.plugin(remote, name, plugin, pluginErr)
		c.rex(remote, name, "call setup_machine again, which installs or updates Rex there with rex server install ssh://"+h.SSH)
	}
	if c.failed > 0 {
		return fmt.Errorf("%d check(s) failed", c.failed)
	}
	return nil
}

func rexStatus(m sh.Machine) (sh.RexStatus, error) {
	ctx, cancel := context.WithTimeout(context.Background(), checkTimeout)
	defer cancel()
	return sh.Rex{Machine: m.With(ctx)}.Status()
}

func (c *checks) rex(m sh.Machine, where, fix string) {
	status, err := rexStatus(m)
	switch {
	case err != nil:
		c.fail("Rex isn't answering on "+where, fmt.Sprintf("%s (%v)", fix, err))
	case status.API < minRexAPI:
		c.fail(fmt.Sprintf("Rex %s on %s has API revision %d, and magi needs %d or newer", status.Version, where, status.API, minRexAPI), fix)
	default:
		c.pass(fmt.Sprintf("Rex %s on %s answers, with API revision %d", status.Version, where, status.API))
		c.resume(m, where, status.API)
	}
}

const resumeRevision = 31

func (c *checks) resume(m sh.Machine, where string, api int) {
	if api < resumeRevision {
		c.warn("magi can't check that Rex on "+where+" resumes Claude sessions after it restarts", fmt.Sprintf("that needs Rex API revision %d or newer there", resumeRevision))
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), checkTimeout)
	defer cancel()
	rule, err := sh.Rex{Machine: m.With(ctx)}.ResumesClaude()
	switch {
	case err != nil:
		c.warn("couldn't read Rex's resume rules on "+where, err.Error())
	case !rule:
		c.warn("Rex on "+where+" has no resume rule for Claude Code in force", "so a Claude session there doesn't come back after Rex restarts; rex config check there lists the rules not in force last, each with the line of init.lua that left it out")
	default:
		c.pass("Rex's resume rule for Claude Code is in force on " + where)
	}
}

func resumeProblem(local sh.Machine, host string, tab sh.Tab) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), checkTimeout)
	defer cancel()
	rex := sh.Rex{Machine: local.With(ctx)}
	status, err := rex.StatusOf(host)
	if err != nil || status.API < resumeRevision {
		return "", err
	}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(200 * time.Millisecond) {
		records, err := rex.ResumeRecords(host, tab)
		if err != nil {
			return "", err
		}
		if problem := resumeVerdict(records); problem != noRecord || time.Now().After(deadline) {
			return problem, nil
		}
	}
}

const noRecord = "no resume record for it reached Rex there within 5 seconds"

func resumeVerdict(records []sh.ResumeRecord) string {
	i := slices.IndexFunc(records, func(r sh.ResumeRecord) bool { return r.Program == "claude" })
	switch {
	case i < 0:
		return noRecord
	case !records[i].Trusted:
		return "Rex there doesn't trust its command (" + records[i].UntrustedReason + ")"
	case !records[i].Chosen:
		return "Rex there would resume another program in its tab"
	}
	return ""
}

func doctorMachine(c *checks, versions testedRange, m sh.Machine, name string, roots []string, login *loginTab) {
	gitOut, gitErr := c.run(m, "git --version")
	c.gitVersion(name, string(gitOut), gitErr)
	_, err := c.run(m, "command -v tar >/dev/null")
	c.check(err, "tar on "+name, "install tar there")
	if v, err := c.run(m, `"$1" --version`, m.Claude()); c.check(err, "claude at "+m.Claude()+" on "+name, "call setup_machine again so it finds claude there") {
		c.tested(versions, name, string(v))
		status, err := c.run(m, `"$1" auth status`, m.Claude())
		c.login(name, string(status), err, login)
	}
	for _, root := range roots {
		_, err := c.run(m, `[ -d "$1" ]`, sh.ExpandHome(root, m.Home()))
		c.check(err, "folder "+root+" exists on "+name, "create it there, or call setup_machine with folders that exist")
	}
}

var tryWords = []string{"HERON", "OTTER", "BADGER", "KESTREL", "MARMOT", "IBIS"}

type claudeReply struct {
	SessionID string `json:"session_id"`
	Result    string `json:"result"`
	IsError   bool   `json:"is_error"`
}

func claudeEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "CLAUDE_CODE_") || strings.HasPrefix(kv, "CLAUDECODE=") {
			continue
		}
		env = append(env, kv)
	}
	return env
}

func tryRoundTrip(name string, host Host, out io.Writer) (err error) {
	local, err := sh.NewLocal(context.Background())
	if err != nil {
		return err
	}
	project := "magi-try-" + store.NewTaskID()
	dir := filepath.Join(sh.ExpandHome(host.LocalRoots[0], local.Home()), project)
	word := tryWords[rand.IntN(len(tryWords))]
	fmt.Fprintf(out, "\nTrying a round trip to %s with a throwaway session in %s. It takes three short Claude turns on the user's account.\n", name, dir)
	var id string
	defer func() { err = errors.Join(err, tryCleanup(local, host, project, id)) }()
	if _, err := sh.Run(local, tryScript, "setup", dir); err != nil {
		return fmt.Errorf("creating the test project failed: %w", err)
	}
	started, err := tryClaude(dir, "Remember the word "+word+". Reply with just: ok")
	if err != nil {
		return fmt.Errorf("starting a Claude session here failed: %w", err)
	}
	id = started.SessionID
	moved, err := pushHere(Move{HostName: name, Session: remoteSession{ID: id}, Out: io.Discard})
	if err != nil {
		return fmt.Errorf("moving the session to %s failed: %w", name, err)
	}
	switch problem, err := resumeProblem(local, name, moved.Tab); {
	case err != nil:
		fmt.Fprintf(out, "magi couldn't ask Rex on %s whether it would resume the moved session after it restarts: %v.\n", name, err)
	case problem != "":
		fmt.Fprintf(out, "Rex on %s wouldn't resume the moved session after it restarts: %s.\n", name, problem)
	}
	if _, err := pullHere(Move{HostName: name, Session: remoteSession{ID: id}, Out: out, NoTab: true}); err != nil {
		return fmt.Errorf("bringing the session back from %s failed: %w", name, err)
	}
	checked, err := tryClaude(dir, "--resume", id, "What word did I ask you to remember? Reply with just the word.")
	if err != nil {
		return fmt.Errorf("resuming the session here failed: %w", err)
	}
	if !strings.Contains(strings.ToUpper(checked.Result), word) {
		return fmt.Errorf("the session came back but didn't remember %s; it said %q", word, checked.Result)
	}
	if notes, err := os.ReadFile(filepath.Join(dir, "notes.txt")); err != nil || string(notes) != "base\nuncommitted line\n" {
		return fmt.Errorf("the session came back, but its uncommitted change didn't: notes.txt is %q (%v)", notes, err)
	}
	fmt.Fprintf(out, "magi works with %s: the session went there and back with its uncommitted change, and still remembered %s. magi then removes the throwaway project from both machines, and says so if it can't.\n", name, word)
	return nil
}

func tryClaude(dir string, args ...string) (claudeReply, error) {
	cmd := exec.Command("claude", append([]string{"-p", "--model", "haiku", "--output-format", "json"}, args...)...)
	cmd.Dir, cmd.Env = dir, claudeEnv()
	data, err := cmd.Output()
	var reply claudeReply
	if err == nil {
		err = json.Unmarshal(data, &reply)
	}
	if err == nil && (reply.IsError || reply.SessionID == "") {
		err = fmt.Errorf("claude answered %q", reply.Result)
	}
	return reply, err
}

func tryCleanup(local *sh.Local, host Host, project, sessionID string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var errs []error
	if remote, err := newRemote(ctx, host); err != nil {
		errs = append(errs, err)
	} else {
		if sessionID != "" {
			errs = append(errs, closeRecordedTab(remote, sessionID), closeForwards(local, sessionID), unshareAgent(local, sessionID))
		}
		_, err := sh.Run(remote, tryScript, append([]string{"cleanup", project, sessionID}, host.Roots...)...)
		errs = append(errs, err)
	}
	_, err := sh.Run(local, tryScript, append([]string{"cleanup", project, sessionID}, host.LocalRoots...)...)
	if err := errors.Join(append(errs, err)...); err != nil {
		return fmt.Errorf("removing the test project %s failed: %w", project, err)
	}
	return nil
}
