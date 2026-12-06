package main

import (
	"fmt"
	"strconv"
	"strings"
	"time"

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

func markMoved(m sh.Machine, sessionID, host string) error {
	_, err := sh.Run(m, sessionScript, "moved", "mark", sessionID, host)
	return err
}

func clearMoved(m sh.Machine, sessionID string) error {
	_, err := sh.Run(m, sessionScript, "moved", "clear", sessionID)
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
