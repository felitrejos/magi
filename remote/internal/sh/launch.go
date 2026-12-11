package sh

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/felitrejos/magi/remote/internal/store"
)

type Tab struct {
	Session        string
	Window         string
	Block          string
	SessionCreated bool
}

func WithLocalBin(command ...string) []string {
	return append([]string{"sh", "-c", `PATH=` + ProgramPath + ` exec "$@"`, "magi"}, command...)
}

type Rex struct {
	Machine Machine
}

var rexScript = `PATH=` + ProgramPath + ` exec rex "$@"`

func on(host string, args ...string) []string {
	return append([]string{"--autostart=false", "-S", host}, args...)
}

func RexOn(host string, args ...string) []string {
	return append([]string{"rex"}, on(host, args...)...)
}

const (
	RexNotFound    = 3
	RexUnreachable = 4
)

func (x Rex) run(args ...string) ([]byte, error) {
	return Run(x.Machine, rexScript, args...)
}

func (x Rex) json(v any, args ...string) error {
	out, err := x.run(args...)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(out, v); err != nil {
		return fmt.Errorf("unexpected rex output %q: %w", out, err)
	}
	return nil
}

func (x Rex) do(v any, autostart bool, op string, args map[string]any) error {
	args["op"] = op
	encoded, err := json.Marshal(args)
	if err != nil {
		return err
	}
	out, err := RunInput(x.Machine, rexScript, []byte(luaScripts[op]), "--autostart="+strconv.FormatBool(autostart), "do", "-", "--args", string(encoded))
	if err != nil || v == nil {
		return err
	}
	if err := json.Unmarshal(out, v); err != nil {
		return fmt.Errorf("unexpected rex output %q: %w", out, err)
	}
	return nil
}

func (x Rex) Start(group, label, dir string, command []string, focus bool) (Tab, error) {
	return x.start(true, group, label, dir, command, focus)
}

func (x Rex) start(autostart bool, group, label, dir string, command []string, focus bool) (Tab, error) {
	var t struct {
		Session, Window, Block string
		Created                bool
	}
	err := store.Hold(x.Machine.Context(), filepath.Join("starts", x.Machine.Name()+".lock"), func() error {
		return x.do(&t, autostart, "start", map[string]any{"group": group, "label": label, "cwd": dir, "command": WithLocalBin(command...), "focus": focus})
	})
	return Tab{Session: t.Session, Window: t.Window, Block: t.Block, SessionCreated: t.Created}, err
}

func (x Rex) Split(session, anchor, dir string, commands [][]string) error {
	wrapped := make([][]string, len(commands))
	for i, c := range commands {
		wrapped[i] = WithLocalBin(c...)
	}
	return x.do(nil, false, "split", map[string]any{"session": session, "anchor": anchor, "cwd": dir, "commands": wrapped})
}

func (x Rex) Show(tab Tab) ([]string, error) {
	var r struct {
		Shown  int
		Errors []string
	}
	if err := x.do(&r, false, "show", tab.args()); err != nil {
		return nil, err
	}
	errs := make([]error, len(r.Errors))
	for i, e := range r.Errors {
		errs[i] = fmt.Errorf("the Rex app connected to %s didn't show it; it needs Remote Control turned on in its settings: %s", x.Machine.Name(), e)
	}
	if r.Shown == 0 {
		return nil, errors.Join(errs...)
	}
	return []string{fmt.Sprintf("Rex on %s (%d connected)", x.Machine.Name(), r.Shown)}, errors.Join(errs...)
}

type KeptTab struct {
	Tab      Tab    `json:"tab"`
	Instance string `json:"instance"`
}

func (x Rex) Keep(r *KeptTab, label string, command []string, focus bool, save func() error) (opened bool, err error) {
	if up, err := x.Alive(*r); err != nil || up {
		return false, err
	}
	if err := x.Discard(r.Tab); err != nil {
		return false, err
	}
	status, err := x.Status()
	if err != nil {
		return false, err
	}
	tab, err := x.start(false, "magi", label, x.Machine.Home(), command, focus)
	if err != nil {
		return false, err
	}
	r.Tab, r.Instance = tab, status.Instance
	if err := save(); err != nil {
		return false, errors.Join(err, x.Discard(tab))
	}
	return true, nil
}

func (t Tab) args() map[string]any {
	return map[string]any{"session": t.Session, "window": t.Window, "block": t.Block, "created": t.SessionCreated}
}

func (x Rex) Discard(tab Tab) error {
	if tab.Window == "" {
		return nil
	}
	return gone(x.do(nil, false, "discard", tab.args()))
}

func (x Rex) Stop(tab Tab) error {
	if tab.Window == "" {
		return nil
	}
	return gone(x.do(nil, false, "stop", tab.args()))
}

func (x Rex) Versions(hosts []string) (map[string]string, error) {
	var versions map[string]string
	err := x.do(&versions, false, "versions", map[string]any{"hosts": hosts})
	return versions, err
}

func (x Rex) CloseBlock(block string) error {
	_, err := x.run("--autostart=false", "block", "close", block)
	return gone(err)
}

func (x Rex) Alive(r KeptTab) (bool, error) {
	if r.Tab.Block == "" {
		return false, nil
	}
	out, err := x.run("--autostart=false", "block", "ls", "-s", r.Tab.Session, "-q", "--short=false")
	if err != nil || !slices.Contains(strings.Fields(string(out)), r.Tab.Block) {
		return false, gone(err)
	}
	status, err := x.Status()
	return status.Instance == r.Instance, gone(err)
}

type resumeRule struct {
	Name string `json:"name"`
}

// Resumes reports whether Rex has a resume rule in force for agent, such as
// "claude" or "codex", so the agent's sessions come back after Rex restarts.
func (x Rex) Resumes(agent string) (bool, error) {
	out, err := x.run("--autostart=false", "config", "check", "--json")
	var r struct {
		Rules []resumeRule `json:"resume_rules"`
	}
	if jsonErr := json.Unmarshal(out, &r); jsonErr != nil {
		return false, cmp.Or(err, jsonErr)
	}
	return slices.ContainsFunc(r.Rules, func(rule resumeRule) bool { return rule.Name == agent }), nil
}

type Ports struct {
	Status string `json:"status"`
	Ports  []struct {
		Port     int    `json:"port"`
		Address  string `json:"address"`
		Protocol string `json:"protocol"`
		PID      int    `json:"pid"`
	} `json:"ports"`
	Processes []struct {
		PID    int    `json:"pid"`
		Argv0  string `json:"argv0"`
		Script string `json:"script"`
	} `json:"processes"`
	Truncated bool `json:"truncated"`
}

func (p Ports) Complete() bool {
	return p.Status == "ok" && !p.Truncated
}

// Listening maps each TCP port in p to the address it listens on, leaving
// out the ports of processes agent says are a coding agent itself.
func (p Ports) Listening(agent func(argv0, script string) bool) map[int]string {
	agents := map[int]bool{}
	for _, process := range p.Processes {
		agents[process.PID] = agent(process.Argv0, process.Script)
	}
	listening := map[int]string{}
	for _, port := range p.Ports {
		if port.Protocol != "tcp" || agents[port.PID] {
			continue
		}
		switch address := port.Address; {
		case address == "" || address == "0.0.0.0" || address == "::" || address == "127.0.0.1" || address == "::1":
			listening[port.Port] = "localhost"
		case listening[port.Port] == "":
			listening[port.Port] = address
		}
	}
	return listening
}

func (x Rex) Blocks(host, session, window string) ([]string, error) {
	var listed struct {
		Blocks []struct {
			ID string `json:"block_id"`
		} `json:"blocks"`
	}
	if err := x.json(&listed, on(host, "block", "ls", "-s", session, "-w", window, "--json")...); err != nil {
		return nil, err
	}
	blocks := make([]string, len(listed.Blocks))
	for i, b := range listed.Blocks {
		blocks[i] = b.ID
	}
	return blocks, nil
}

func (x Rex) Ports(host, session, block string) (Ports, error) {
	var p Ports
	return p, x.json(&p, on(host, "block", "call", "-s", session, "-b", block, "ports")...)
}

func (x Rex) Events(args ...string) *exec.Cmd {
	return x.Machine.Command(rexScript, append([]string{"--autostart=false", "events"}, args...)...)
}

func (x Rex) CloseOrphanedForwards(host, session string) error {
	_, err := x.run(on(host, "forward", "close", "--orphaned", "-s", session)...)
	return gone(err)
}

func gone(err error) error {
	if slices.Contains([]int{RexNotFound, RexUnreachable}, ExitCode(err)) {
		return nil
	}
	return err
}

func (x Rex) Where(group string) string {
	return fmt.Sprintf("in Rex session %s on %s", group, x.Machine.Name())
}

type RexStatus struct {
	Version  string `json:"rex_version"`
	API      int    `json:"api_revision"`
	Instance string `json:"instance_id"`
}

func (x Rex) Status() (RexStatus, error) {
	var s RexStatus
	return s, x.json(&s, "--autostart=false", "server", "status", "--json")
}

func (x Rex) StatusOf(host string) (RexStatus, error) {
	var s RexStatus
	return s, x.json(&s, on(host, "server", "status", "--json")...)
}

type rexForward struct {
	Direction string `json:"direction"`
	State     string `json:"state"`
}

func (x Rex) AgentForwarded(host, session string) (bool, error) {
	var listed struct {
		Forwards []rexForward `json:"forwards"`
	}
	if err := x.json(&listed, on(host, "forward", "ls", "-s", session, "--json")...); err != nil {
		return false, err
	}
	return slices.ContainsFunc(listed.Forwards, func(f rexForward) bool { return f.Direction == "remote" && f.State == "active" }), nil
}

type RexHost struct {
	Label     string   `json:"label"`
	Endpoints []string `json:"endpoints"`
}

func (x Rex) Hosts() ([]RexHost, error) {
	var listed struct {
		Hosts []struct {
			Host RexHost `json:"host"`
		} `json:"hosts"`
	}
	if err := x.json(&listed, "--autostart=false", "hosts", "--json"); err != nil {
		return nil, err
	}
	hosts := make([]RexHost, len(listed.Hosts))
	for i, h := range listed.Hosts {
		hosts[i] = h.Host
	}
	return hosts, nil
}

type HostCheck struct {
	Label  string `json:"label"`
	Status string `json:"status"`
}

func (x Rex) CheckHosts() ([]HostCheck, error) {
	var checked struct {
		Hosts []HostCheck `json:"hosts"`
	}
	if err := x.json(&checked, "--autostart=false", "hosts", "check", "--json"); err != nil {
		return nil, err
	}
	return checked.Hosts, nil
}

func (x Rex) Install(dest, label string) error {
	_, err := x.run("server", "install", "ssh://"+dest, "--label", label, "--yes")
	return err
}

// Agents are the agents Rex knows, such as "claude" and "codex": the ones
// it sets up its skill and hook for.
func (x Rex) Agents() ([]string, error) {
	var status struct {
		Harnesses []struct {
			ID string `json:"id"`
		} `json:"harnesses"`
	}
	if err := x.json(&status, "--autostart=false", "skill", "status", "--json"); err != nil {
		return nil, err
	}
	agents := make([]string, len(status.Harnesses))
	for i, h := range status.Harnesses {
		agents[i] = h.ID
	}
	return agents, nil
}

// SetUpSkill installs Rex's skill and hook for agent, such as "claude" or
// "codex".
func (x Rex) SetUpSkill(agent string) error {
	_, err := x.run("skill", "setup", "--agent", agent)
	return err
}
