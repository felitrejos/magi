package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/felitrejos/magi/remote/internal/harness"
	"github.com/felitrejos/magi/remote/internal/harness/claude"
	"github.com/felitrejos/magi/remote/internal/semver"
	"github.com/felitrejos/magi/remote/internal/sh"
	"github.com/felitrejos/magi/remote/internal/store"
)

var minGit = semver.Version{2, 31, 0}

var projectFolders = []string{"~/Developer", "~/developer", "~/Projects", "~/projects", "~/code", "~/src", "~/dev"}

type setupInput struct {
	Host            string   `json:"host,omitempty" jsonschema:"the name the user calls that machine by, for example homelab; it's how they'll say \"hand this off to my homelab\", and its label in the user's Rex hosts. Leave out to set up only this machine, such as installing the menu bar app on this Mac"`
	SSH             string   `json:"ssh,omitempty" jsonschema:"for a machine that isn't one of the user's Rex hosts yet: the ssh destination magi installs Rex over, such as user@homelab or user@homelab:2222; defaults to host. A Rex host is reached at its ssh:// endpoint instead"`
	Roots           []string `json:"roots,omitempty" jsonschema:"folders projects live in on that machine, each starting with / or ~/; new projects go in the first. Leave out to keep what the config has, or to use the usual folders that exist there, such as ~/developer or ~/projects"`
	LocalRoots      []string `json:"local_roots,omitempty" jsonschema:"folders projects live in on this machine. Leave out to keep what the config has, or to use the usual folders that exist here"`
	ForwardSSHAgent *bool    `json:"forward_ssh_agent,omitempty" jsonschema:"true to forward this machine's SSH agent to the tasks and moved sessions magi starts on that machine, so git and ssh there can use this machine's keys; anyone using that account there can use the agent meanwhile. Only when the user asked for it. Leave out to keep what the config has"`
}

func setupMachine(in setupInput, from harness.Client) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	local, err := sh.NewLocal(ctx)
	if err != nil {
		return "", err
	}
	if in.Host == "" {
		var b strings.Builder
		if !setUpHere(&b, local) {
			b.WriteString("\nA setup step failed. Fix what failed above, then call setup_machine again.\n")
		}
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
	for name, p := range h.programFields() {
		if *p, err = findProgram(remote, name, *p); err != nil {
			return "", err
		}
	}
	if !h.hasAgent() {
		return fmt.Sprintf("None of the agents magi works with (%s) is installed on %s. Only the user can install one there and log in. Then call setup_machine again.\n", agentList[harness.Agent](harness.Agent.Product, "or"), in.Host), nil
	}
	if remote, err = newRemote(ctx, h); err != nil {
		return sshFailed(h.SSH, err), nil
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
		if note := keptAgentNote(from, in.Host); note != "" {
			fmt.Fprintf(&b, "Not for work %s sends, though: %s.\n", from.Product(), note)
		}
	}
	setUp := installClients(&b, remote, in.Host)
	setUp = setUpRex(&b, remote, in.Host) && setUp
	setUp = setUpHere(&b, local) && setUp
	unmoved, err := doctor(local, in.Host, h, &b)
	if err == nil && !setUp {
		err = errors.New("a setup step failed")
	}
	if err != nil {
		fmt.Fprintf(&b, "\n%v. Fix what failed above, then call setup_machine again.\n", err)
		return b.String(), nil
	}
	if slices.ContainsFunc(agentsOn[harness.Mover](local), func(a harness.Mover) bool {
		return remote.Program(a.Name()) != "" && !unmoved[a.Name()]
	}) {
		fmt.Fprintf(&b, "\nNo check failed, so magi is ready to move sessions between this machine and %s.\n", in.Host)
	} else {
		fmt.Fprintf(&b, "\nNo check failed, so magi is ready to send work to %s.\n", in.Host)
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

func findProgram(m sh.Machine, name, known string) (string, error) {
	found, err := sh.Run(m, `c=$(`+sh.FindProgram()+`)
if [ -z "$c" ] && [ -n "$2" ]; then
  p=$2
  case $p in "~/"*) p=$HOME/${p#"~/"} ;; esac
  if [ -x "$p" ]; then c=$2; fi
fi
printf '%s' "$c"`, name, known)
	return string(found), err
}

func installClients(b *strings.Builder, m sh.Machine, where string) bool {
	ok := true
	for _, c := range agentsOn[harness.Client](m) {
		note, err := c.Install(m, version)
		if err != nil {
			failLine(b, "magi wasn't set up in "+c.Product()+" on "+where, err.Error())
			ok = false
			continue
		}
		fmt.Fprint(b, note)
	}
	return ok
}

func rexAgents(m sh.Machine) ([]harness.Mover, error) {
	known, err := sh.Rex{Machine: m}.Agents()
	return slices.DeleteFunc(agentsOn[harness.Mover](m), func(h harness.Mover) bool { return !slices.Contains(known, h.Name()) }), err
}

func setUpRex(b *strings.Builder, m sh.Machine, where string) bool {
	agents, err := rexAgents(m)
	if err != nil {
		failLine(b, "magi couldn't ask Rex on "+where+" which agents it knows", err.Error())
		return false
	}
	var set []string
	ok := true
	for _, h := range agents {
		if err := (sh.Rex{Machine: m}).SetUpSkill(h.Name()); err != nil {
			failLine(b, "Rex's skill and hook for "+h.Product()+" weren't set up on "+where, err.Error())
			ok = false
			continue
		}
		set = append(set, h.Product())
	}
	if len(set) > 0 {
		fmt.Fprintf(b, "Set up Rex's skill and hook for %s on %s, so their sessions resume after Rex restarts.\n", strings.Join(set, " and "), where)
	}
	for _, h := range agentsOn[harness.Agent](m) {
		if h.Traits().AsksToTrustHooks && slices.Contains(set, h.Product()) {
			fmt.Fprintf(b, "%s on %s asks to trust Rex's hook before it first runs it, and again if Rex changes it; magi never trusts it for you.\n", h.Product(), where)
		}
	}
	return ok
}

func setUpHere(b *strings.Builder, local *sh.Local) bool {
	ok := setUpRex(b, local, "this machine")
	if err := installWatch(b); err != nil {
		failLine(b, "magi watch couldn't start here", err.Error())
		ok = false
	}
	if err := setUpApp(b); err != nil {
		failLine(b, "magi's menu bar app wasn't installed", err.Error())
		ok = false
	}
	return ok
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
	out     io.Writer
	failed  int
	unmoved map[string]bool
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

func (c *checks) tested(r testedRange, h harness.Agent, where, version string) {
	err := r.refuse(h.Product(), where, version)
	switch {
	case err == nil:
		c.pass(h.Product() + " " + version + " on " + where + " is a version magi was tested with")
	case h.Traits().UntestedFailsSetup:
		c.fail(err.Error(), "magi refuses to move sessions with it until then")
	default:
		note := "magi still shows its sessions"
		if _, ok := h.(harness.Delegator); ok {
			note += " and delegates to it"
		}
		if _, ok := h.(harness.Mover); ok {
			note += ", but doesn't move them until then"
			c.unmoved[h.Name()] = true
		}
		c.warn(h.Product()+" "+version+" on "+where+" isn't a version magi was tested with", note)
	}
}

func (c *checks) gitVersion(where, text string, err error) {
	if err != nil {
		c.fail("git isn't installed on "+where, "install git 2.31 or newer there")
		return
	}
	words := append(strings.Fields(text), "", "", "")
	v, ok := semver.Parse(words[2])
	switch {
	case !ok:
		c.warn("git's version on "+where+" is unreadable: "+strings.TrimSpace(text), "magi needs git 2.31 or newer.")
	case semver.Compare(v, minGit) < 0:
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
		var rec sh.KeptTab
		if err := store.ReadJSON(path, &rec); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		opened, err := rex.Keep(&rec, "magi", "claude login", l.m.Home(), []string{l.m.Program(claude.H.Name()), "auth", "login", "--claudeai"}, true, func() error {
			return store.WriteJSON(path, rec)
		})
		if err != nil {
			return err
		}
		verb := "already open"
		if opened {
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
		var rec sh.KeptTab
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

func (c *checks) clients(m sh.Machine, where string) {
	for _, h := range agentsOn[harness.Client](m) {
		ctx, cancel := context.WithTimeout(context.Background(), checkTimeout)
		runs, err := h.Check(m.With(ctx))
		cancel()
		if err != nil {
			c.fail("magi isn't set up in "+h.Product()+" on "+where, err.Error())
			continue
		}
		c.pass(h.Product() + " on " + where + " runs " + runs)
	}
}

func doctor(local sh.Machine, name string, h Host, out io.Writer) (unmoved map[string]bool, err error) {
	c := &checks{out: out, unmoved: map[string]bool{}}
	fmt.Fprintf(out, "\nThis machine (%s)\n", local.Name())
	versions, err := loadTested()
	if !c.check(err, "read which agent versions magi was tested with", "check ~/.magi/tested.json") {
		return nil, errors.New("fix the tested versions first")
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
		c.clients(remote, name)
		c.rex(remote, name, "call setup_machine again, which installs or updates Rex there with rex server install ssh://"+h.SSH)
	}
	if c.failed > 0 {
		return c.unmoved, fmt.Errorf("%d check(s) failed", c.failed)
	}
	return c.unmoved, nil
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
		c.warn("magi can't check that Rex on "+where+" resumes sessions after it restarts", fmt.Sprintf("that needs Rex API revision %d or newer there", resumeRevision))
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), checkTimeout)
	agents, err := rexAgents(m.With(ctx))
	cancel()
	if err != nil {
		c.warn("couldn't ask Rex on "+where+" which agents it knows", err.Error())
		return
	}
	for _, h := range agents {
		ctx, cancel := context.WithTimeout(context.Background(), checkTimeout)
		rule, err := sh.Rex{Machine: m.With(ctx)}.Resumes(h.Name())
		cancel()
		switch {
		case err != nil:
			c.warn("couldn't read Rex's resume rules on "+where, err.Error())
			return
		case !rule:
			c.warn("Rex on "+where+" has no resume rule for "+h.Product()+" in force", "so a "+h.Product()+" session there doesn't come back after Rex restarts; rex config check there lists the rules not in force last, each with the line of init.lua that left it out")
		default:
			c.pass("Rex's resume rule for " + h.Product() + " is in force on " + where)
		}
	}
}

func (c *checks) servers(r testedRange, h harness.Mover, m sh.Machine, where string) {
	servers, err := h.ServerVersions(m)
	if err != nil {
		c.warn("reading the version of "+h.Product()+"'s background server on "+where+" failed", fmt.Sprintf("magi doesn't move its sessions until it can (%v)", err))
		c.unmoved[h.Name()] = true
	}
	for _, server := range servers {
		if r.refuse(h.Product(), where, server) != nil {
			c.warn(h.Product()+"'s background server "+server+" on "+where+" isn't a version magi was tested with", "magi doesn't move its sessions until it runs one that is")
			c.unmoved[h.Name()] = true
		}
	}
}

func (c *checks) agent(r testedRange, m sh.Machine, where string, h harness.Agent, login *loginTab) {
	ctx, cancel := context.WithTimeout(context.Background(), checkTimeout)
	defer cancel()
	program := m.Program(h.Name())
	v, err := harness.Version(h, m.With(ctx))
	switch {
	case h.Traits().UntestedFailsSetup && !c.check(err, h.Name()+" at "+program+" on "+where, "call setup_machine again so it finds "+h.Name()+" there"):
		return
	case err != nil:
		c.warn(h.Name()+" at "+program+" on "+where+" didn't say its version", fmt.Sprintf("magi still shows its sessions and delegates to it, but doesn't move them (%v)", err))
		c.unmoved[h.Name()] = true
	default:
		c.tested(r, h, where, v)
	}
	if mover, ok := h.(harness.Mover); ok && !c.unmoved[h.Name()] {
		c.servers(r, mover, m.With(ctx), where)
	}
	if h == claude.H {
		status, err := c.run(m, `"$1" auth status`, program)
		c.login(where, string(status), err, login)
	} else if args := h.Traits().LoginCheck; args != "" {
		if _, err := c.run(m, `"$1" `+args, program); err != nil {
			c.warn(h.Product()+" on "+where+" isn't logged in ("+err.Error()+")", "a task delegated to "+h.Product()+" there fails until the user runs "+h.Name()+" login there")
		}
	}
}

func doctorMachine(c *checks, versions testedVersions, m sh.Machine, name string, roots []string, login *loginTab) {
	gitOut, gitErr := c.run(m, "git --version")
	c.gitVersion(name, string(gitOut), gitErr)
	_, err := c.run(m, "command -v tar >/dev/null")
	c.check(err, "tar on "+name, "install tar there")
	agents := agentsOn[harness.Agent](m)
	if len(agents) == 0 {
		c.fail("none of the agents magi works with ("+agentList[harness.Agent](harness.Agent.Product, "or")+") is installed on "+name, "only the user can install one there and log in; then call setup_machine again")
	}
	for _, h := range agents {
		c.agent(versions[h.Name()], m, name, h, login)
	}
	for _, root := range roots {
		_, err := c.run(m, `[ -d "$1" ]`, sh.ExpandHome(root, m.Home()))
		c.check(err, "folder "+root+" exists on "+name, "create it there, or call setup_machine with folders that exist")
	}
}
