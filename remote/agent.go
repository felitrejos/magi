package main

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/felitrejos/magi/remote/internal/sh"
	"github.com/felitrejos/magi/remote/internal/store"
)

const agentRevision = 31

type agentRecord struct {
	path       string
	Host       string   `json:"host"`
	RexSession string   `json:"rex_session"`
	Group      string   `json:"group"`
	Users      []string `json:"users"`
	Tab        sh.Tab   `json:"tab"`
	Instance   string   `json:"instance"`
}

func agentPath(host, rexSession string) (string, error) {
	return store.Dir(filepath.Join("agents", host+"-"+strings.TrimPrefix(rexSession, "session:")+".json"))
}

func listAgents() ([]agentRecord, error) {
	dir, err := store.Dir("agents")
	if err != nil {
		return nil, err
	}
	paths, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return nil, err
	}
	var records []agentRecord
	for _, path := range paths {
		a := agentRecord{path: path}
		if store.ReadJSON(path, &a) == nil {
			records = append(records, a)
		}
	}
	return records, nil
}

type rexTooOldForAgent struct {
	host, rex string
	api       int
}

func (e rexTooOldForAgent) Error() string {
	return fmt.Sprintf("this machine's SSH agent can't be forwarded to %s: %s has API revision %d, and forwarding needs %d", e.host, e.rex, e.api, agentRevision)
}

func agentSupported(local sh.Machine, host string) error {
	rex := sh.Rex{Machine: local}
	here, err := rex.Status()
	if err != nil {
		return err
	}
	if here.API < agentRevision {
		return rexTooOldForAgent{host, "Rex here", here.API}
	}
	there, err := rex.StatusOf(host)
	if err != nil {
		return err
	}
	if there.API < agentRevision {
		return rexTooOldForAgent{host, "its Rex", there.API}
	}
	return nil
}

func shareAgent(local sh.Machine, host, rexSession, group, user string) error {
	socket := os.Getenv("SSH_AUTH_SOCK")
	if socket == "" {
		return fmt.Errorf("this machine has no SSH agent to forward to %s", host)
	}
	return store.Hold("agents.lock", func() error {
		path, err := agentPath(host, rexSession)
		if err != nil {
			return err
		}
		a := agentRecord{path: path, Host: host, RexSession: rexSession, Group: group}
		if err := store.ReadJSON(path, &a); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if !slices.Contains(a.Users, user) {
			a.Users = append(a.Users, user)
		}
		if up, err := (sh.Rex{Machine: local}).Alive(a.Tab, a.Instance); err != nil || up {
			return errors.Join(err, store.WriteJSON(path, a))
		}
		return openAgent(local, a, socket)
	})
}

func openAgent(local sh.Machine, a agentRecord, socket string) error {
	rex := sh.Rex{Machine: local}
	if err := rex.Discard(a.Tab); err != nil {
		return err
	}
	return rex.StartRecorded("magi", "ssh agent · "+a.Group, local.Home(), []string{"rex", "--autostart=false", "-S", a.Host, "forward", "ssh-agent", "-s", a.RexSession, "--agent", socket}, false, func(tab sh.Tab, instance string) error {
		a.Tab, a.Instance = tab, instance
		return store.WriteJSON(a.path, a)
	})
}

func waitForAgent(local sh.Machine, host, rexSession string) error {
	rex := sh.Rex{Machine: local}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		forwarded, err := rex.AgentForwarded(host, rexSession)
		if err != nil || forwarded {
			return err
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("the SSH agent forward to %s didn't start within 10 seconds", host)
		}
	}
}

func unshareAgent(local sh.Machine, user string) error {
	return store.Hold("agents.lock", func() error {
		records, err := listAgents()
		if err != nil {
			return err
		}
		var errs []error
		for _, a := range records {
			if !slices.Contains(a.Users, user) {
				continue
			}
			a.Users = slices.DeleteFunc(a.Users, func(u string) bool { return u == user })
			if len(a.Users) > 0 {
				errs = append(errs, store.WriteJSON(a.path, a))
				continue
			}
			errs = append(errs, dropAgent(local, a))
		}
		return errors.Join(errs...)
	})
}

func wantAgent(local, remote sh.Machine, host Host, name, dir string) (bool, string, error) {
	if !host.ForwardAgent {
		return false, "", nil
	}
	if err := agentSupported(local, name); err != nil {
		return false, err.Error(), nil
	}
	_, err := sh.Run(remote, `: > "$1/agent-wanted"`, dir)
	return err == nil, "", err
}

func giveAgent(local, remote sh.Machine, name, rexSession, group, user, dir string) (string, error) {
	err := shareAgent(local, name, rexSession, group, user)
	if err == nil {
		err = waitForAgent(local, name, rexSession)
	}
	note := agentFailed(name, err)
	_, err = sh.Run(remote, `: > "$1/agent-ready"`, dir)
	return note, err
}

func offerAgent(local sh.Machine, name, rexSession, group, user string) string {
	if err := agentSupported(local, name); err != nil {
		return err.Error()
	}
	return agentFailed(name, shareAgent(local, name, rexSession, group, user))
}

func agentFailed(name string, err error) string {
	if err == nil {
		return ""
	}
	return fmt.Sprintf("forwarding this machine's SSH agent to %s failed: %v", name, err)
}

func agentKeys(local sh.Machine, host string) string {
	_, err := sh.Run(local, `[ -n "$SSH_AUTH_SOCK" ] || exit 2; ssh-add -l >/dev/null`)
	switch {
	case err == nil:
		return ""
	case sh.ExitCode(err) == 1:
		return fmt.Sprintf("  ! this machine's SSH agent has no keys, so %s gets none from it\n      the user can add one with ssh-add (on a Mac: ssh-add --apple-use-keychain ~/.ssh/<key>)\n", host)
	default:
		return fmt.Sprintf("  ! magi found no SSH agent here to forward to %s\n      it forwards the agent SSH_AUTH_SOCK names in the session that starts the task or move\n", host)
	}
}

func stopAgents(local sh.Machine) error {
	return store.Hold("agents.lock", func() error {
		records, err := listAgents()
		if err != nil {
			return err
		}
		var errs []error
		for _, a := range records {
			errs = append(errs, dropAgent(local, a))
		}
		return errors.Join(errs...)
	})
}

func dropAgent(local sh.Machine, a agentRecord) error {
	rex := sh.Rex{Machine: local}
	if err := rex.Stop(a.Tab); err != nil {
		return err
	}
	return errors.Join(ignoreMissing(os.Remove(a.path)), rex.CloseOrphanedForwards(a.Host, a.RexSession))
}
