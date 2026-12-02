package sh

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

type Tab struct {
	Session        string
	Window         string
	Block          string
	SessionCreated bool
}

func WithLocalBin(command ...string) []string {
	return append([]string{"sh", "-c", `PATH="$HOME/.local/bin:$PATH" exec "$@"`, "magi"}, command...)
}

type Rex struct {
	Machine Machine
	Server  string
}

const rexScript = `PATH="$HOME/.local/bin:$PATH" exec rex "$@"`

const (
	rexNotFound    = 3
	rexUnreachable = 4
)

func (x Rex) run(args ...string) ([]byte, error) {
	if x.Server != "" {
		args = append([]string{"-S", x.Server}, args...)
	}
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

type created struct {
	Session string   `json:"session_id"`
	Window  string   `json:"window_id"`
	Blocks  []string `json:"block_ids"`
	Windows []struct {
		Window string   `json:"window_id"`
		Blocks []string `json:"block_ids"`
	} `json:"initial_windows"`
}

func (x Rex) Start(group, label, dir string, command []string, focus bool) (Tab, error) {
	session, err := x.session(group)
	if err != nil {
		return Tab{}, err
	}
	shell := append([]string{"--cwd", dir, "--json", "--"}, WithLocalBin(command...)...)
	var c created
	if session == "" {
		if err := x.json(&c, append([]string{"new", group, "--window", label}, shell...)...); err != nil {
			return Tab{}, err
		}
		if len(c.Windows) != 1 || len(c.Windows[0].Blocks) != 1 {
			return Tab{}, fmt.Errorf("rex created session %s without one window and block", c.Session)
		}
		return Tab{Session: c.Session, Window: c.Windows[0].Window, Block: c.Windows[0].Blocks[0], SessionCreated: true}, nil
	}
	if err := x.json(&c, append([]string{"window", "new", "-s", session, label, "--focus=" + strconv.FormatBool(focus)}, shell...)...); err != nil {
		return Tab{}, err
	}
	if len(c.Blocks) != 1 {
		return Tab{}, fmt.Errorf("rex created window %s without one block", c.Window)
	}
	return Tab{Session: session, Window: c.Window, Block: c.Blocks[0]}, nil
}

func (x Rex) session(label string) (string, error) {
	var listed struct {
		Sessions []struct {
			ID    string `json:"session_id"`
			Label string `json:"label"`
		} `json:"sessions"`
	}
	if err := x.json(&listed, "ls", "--json"); err != nil {
		return "", err
	}
	for _, s := range listed.Sessions {
		if strings.EqualFold(s.Label, label) {
			return s.ID, nil
		}
	}
	return "", nil
}

func (x Rex) Split(session, anchor string, below bool, dir string, command []string) (string, error) {
	placement := []string{"--split", "right"}
	if below {
		placement = []string{"--split", "below", "--ratio", "35"}
	}
	var c created
	args := append(append([]string{"split", "-s", session, "-b", anchor}, placement...), "--focus=false", "--cwd", dir, "--json", "--")
	if err := x.json(&c, append(args, WithLocalBin(command...)...)...); err != nil {
		return "", err
	}
	if len(c.Blocks) != 1 {
		return "", fmt.Errorf("rex split %s without one new block", anchor)
	}
	return c.Blocks[0], nil
}

func (x Rex) Show(tab Tab) ([]string, error) {
	var listed struct {
		Clients []struct {
			ID   string `json:"client_id"`
			Info struct {
				Kind string `json:"kind"`
			} `json:"info"`
			State string `json:"connection_state"`
		} `json:"clients"`
	}
	if err := x.json(&listed, "client", "ls", "--json"); err != nil {
		return nil, err
	}
	shown := 0
	var errs []error
	for _, c := range listed.Clients {
		if c.Info.Kind != "app" || c.State == "lost" {
			continue
		}
		if _, err := x.run("--timeout", "5s", "-C", c.ID, "do", "session.select", "session_id="+tab.Session, "window_id="+tab.Window); err != nil {
			errs = append(errs, fmt.Errorf("the Rex app connected to %s didn't show it; it needs Remote Control turned on in its settings: %w", x.Machine.Name(), err))
			continue
		}
		shown++
	}
	if shown == 0 {
		return nil, errors.Join(errs...)
	}
	return []string{fmt.Sprintf("Rex on %s (%d connected)", x.Machine.Name(), shown)}, errors.Join(errs...)
}

func (x Rex) Discard(tab Tab) error {
	if tab.Window == "" {
		return nil
	}
	if tab.SessionCreated {
		out, err := x.run("--autostart=false", "window", "ls", "-s", tab.Session, "-q", "--short=false")
		if err != nil {
			return gone(err)
		}
		if !slices.ContainsFunc(strings.Fields(string(out)), func(w string) bool { return w != tab.Window }) {
			_, err := x.run("--autostart=false", "kill", tab.Session)
			return gone(err)
		}
	}
	_, err := x.run("--autostart=false", "window", "close", "-s", tab.Session, tab.Window)
	return gone(err)
}

func (x Rex) Stop(tab Tab) error {
	if _, err := x.run("--autostart=false", "send-key", "-s", tab.Session, "-b", tab.Block, "ctrl+c"); gone(err) != nil {
		return err
	}
	x.run("--autostart=false", "wait", "-s", tab.Session, tab.Block, "--for", "3s")
	return x.Discard(tab)
}

func (x Rex) Running(tab Tab) (bool, error) {
	out, err := x.run("--autostart=false", "block", "ls", "-s", tab.Session, "-q", "--short=false")
	if err != nil {
		return false, gone(err)
	}
	return slices.Contains(strings.Fields(string(out)), tab.Block), nil
}

func (x Rex) CloseOrphanedForwards(session string) error {
	_, err := x.run("--autostart=false", "forward", "close", "--orphaned", "-s", session)
	return gone(err)
}

func gone(err error) error {
	if slices.Contains([]int{rexNotFound, rexUnreachable}, ExitCode(err)) {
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

func (x Rex) SetUpClaude() error {
	_, err := x.run("skill", "setup", "--agent", "claude")
	return err
}
