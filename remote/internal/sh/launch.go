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

func InDir(dir string, command ...string) []string {
	return append([]string{"sh", "-c", `cd -- "$1" && shift && PATH="$HOME/.local/bin:$PATH" exec "$@"`, "magi", dir}, command...)
}

type Rex struct {
	Machine Machine
}

const rexScript = `PATH="$HOME/.local/bin:$PATH" exec rex "$@"`

const (
	rexNotFound    = 3
	rexUnreachable = 4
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
	shell := append([]string{"--cwd", dir, "--json", "--"}, InDir(dir, command...)...)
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
		if s.Label == label {
			return s.ID, nil
		}
	}
	return "", nil
}

func (x Rex) Split(anchor string, below bool, dir string, command []string) (string, error) {
	placement := []string{"--split", "right"}
	if below {
		placement = []string{"--split", "below", "--ratio", "35"}
	}
	var c created
	args := append(append([]string{"split", "-b", anchor}, placement...), "--focus=false", "--cwd", dir, "--json", "--")
	if err := x.json(&c, append(args, command...)...); err != nil {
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
		if c.Info.Kind != "app" || c.State != "connected" {
			continue
		}
		if _, err := x.run("-C", c.ID, "do", "session.select", "session_id="+tab.Session, "window_id="+tab.Window); err != nil {
			errs = append(errs, fmt.Errorf("the Rex app connected to %s didn't show it, so turn on Remote Control in its settings: %w", x.Machine.Name(), err))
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
	switch {
	case tab.SessionCreated:
		out, err := x.run("--autostart=false", "window", "ls", "-s", tab.Session, "-q", "--short=false")
		if err != nil {
			return gone(err)
		}
		if !slices.ContainsFunc(strings.Fields(string(out)), func(w string) bool { return w != tab.Window }) {
			return x.kill(tab.Session)
		}
		return x.closeWindow(tab.Window)
	case tab.Window != "":
		return x.closeWindow(tab.Window)
	}
	return nil
}

func (x Rex) kill(session string) error {
	_, err := x.run("--autostart=false", "kill", session)
	return gone(err)
}

func (x Rex) closeWindow(window string) error {
	_, err := x.run("--autostart=false", "window", "close", window)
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
	Version string `json:"rex_version"`
	API     int    `json:"api_revision"`
}

func (x Rex) Status() (RexStatus, error) {
	var s RexStatus
	return s, x.json(&s, "--autostart=false", "server", "status", "--json")
}
