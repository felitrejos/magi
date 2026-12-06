package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/felitrejos/magi/remote/internal/harness/claude"
	"github.com/felitrejos/magi/remote/internal/sh"
)

func clock(m sh.Machine) (time.Time, error) {
	out, err := sh.Run(m, "date +%s")
	if err != nil {
		return time.Time{}, err
	}
	seconds, err := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64)
	if err != nil {
		return time.Time{}, fmt.Errorf("unexpected time %q from %s", out, m.Name())
	}
	return time.Unix(seconds, 0), nil
}

func waitForRemoteControl(m sh.Machine, sessionID string, launchedAt time.Time) (string, error) {
	notBefore := launchedAt.Add(-10 * time.Second).UnixMilli()
	for {
		sessions, err := claude.H.Live(m)
		if err != nil && m.Context().Err() == nil {
			return "", err
		}
		for _, s := range sessions {
			if link := s.Link; s.ID == sessionID && s.StartedAt >= notBefore && link != "" {
				return link, nil
			}
		}
		select {
		case <-m.Context().Done():
			return "", fmt.Errorf("the session did not come up with Remote Control on %s in time", m.Name())
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func markMoved(m sh.Machine, sessionID, host string) error {
	_, err := sh.Run(m, sessionScript, "moved", "mark", sessionID, host)
	return err
}

func clearMoved(m sh.Machine, sessionID string) error {
	_, err := sh.Run(m, sessionScript, "moved", "clear", sessionID)
	return err
}

func isTrusted(m sh.Machine, dir string) (bool, error) {
	out, err := sh.Run(m, `cat "$HOME"/.claude.json`)
	if err != nil {
		return false, err
	}
	var state struct {
		Projects map[string]struct {
			Trusted bool `json:"hasTrustDialogAccepted"`
		} `json:"projects"`
	}
	if err := json.Unmarshal(out, &state); err != nil {
		return false, fmt.Errorf("read ~/.claude.json on %s: %w", m.Name(), err)
	}
	for d := dir; ; d = filepath.Dir(d) {
		if state.Projects[d].Trusted {
			return true, nil
		}
		if d == filepath.Dir(d) {
			return false, nil
		}
	}
}

func carryTrust(local, remote sh.Machine, localDir, remoteDir string) error {
	trustedHere, err := isTrusted(local, localDir)
	if err != nil || !trustedHere {
		return nil
	}
	if trustedThere, err := isTrusted(remote, remoteDir); err == nil && trustedThere {
		return nil
	}
	if err := markTrusted(remote, remoteDir); err != nil {
		return fmt.Errorf("marking %s trusted there failed, so Claude may ask you to trust it first: %v", remoteDir, err)
	}
	return nil
}

func markTrusted(m sh.Machine, dir string) error {
	out, err := sh.Run(m, `f="$HOME/.claude.json"; cksum < "$f"; cat "$f"`)
	if err != nil {
		return err
	}
	sum, body, found := bytes.Cut(out, []byte("\n"))
	if !found {
		return fmt.Errorf("read ~/.claude.json on %s: no contents", m.Name())
	}
	var state map[string]json.RawMessage
	if err := json.Unmarshal(body, &state); err != nil {
		return fmt.Errorf("read ~/.claude.json on %s: %w", m.Name(), err)
	}
	projects := map[string]map[string]json.RawMessage{}
	if raw, ok := state["projects"]; ok {
		if err := json.Unmarshal(raw, &projects); err != nil {
			return fmt.Errorf("read the projects in ~/.claude.json on %s: %w", m.Name(), err)
		}
	}
	if projects[dir] == nil {
		projects[dir] = map[string]json.RawMessage{}
	}
	projects[dir]["hasTrustDialogAccepted"] = json.RawMessage("true")
	if state["projects"], err = json.Marshal(projects); err != nil {
		return err
	}
	updated, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return err
	}
	_, err = sh.RunInput(m, trustScript, updated, string(sum))
	return err
}

type Prompt struct {
	From, To, OldDir, NewDir string
	Git                      bool
	Note                     string
	Sidecar                  string
	Project                  string
}

func handoffPrompt(p Prompt) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[magi] This session was just handed off from %s to %s. The project is now at %s (it was %s on %s). ", p.From, p.To, p.NewDir, p.OldDir, p.From)
	if p.Git {
		b.WriteString("Branch, commits, staged and unstaged changes, secret files and project memory were synced. ")
	} else {
		b.WriteString("The folder's files and project memory were copied. ")
	}
	b.WriteString("Earlier messages mention the old paths: use the new ones from now on, and read a file again before editing it here. ")
	fmt.Fprintf(&b, "Nothing that was running on %s moved: background tasks, dev servers and subagents stopped there, and dependencies such as node_modules were not copied. ", p.From)
	if p.Sidecar != "" {
		fmt.Fprintf(&b, "Transcripts of earlier subagents are in %s/subagents. ", p.Sidecar)
	}
	b.WriteString(p.Project)
	if p.Note != "" {
		fmt.Fprintf(&b, "What was still running before the handoff: %q. Restart what still needs to run, then ", p.Note)
	} else {
		b.WriteString("Then ")
	}
	fmt.Fprintf(&b, "reply with one short line confirming you're on %s and wait for the next instruction.", p.To)
	return b.String()
}
