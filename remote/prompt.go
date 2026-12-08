package main

import (
	"fmt"
	"strings"

	"github.com/felitrejos/magi/remote/internal/harness"
)

type Prompt struct {
	From, To, OldDir, NewDir string
	Git                      bool
	Memory                   bool
	Note                     string
	Sidecar                  string
	Project                  string
}

func handoffPrompt(p Prompt) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s from %s to %s. The project is now at %s (it was %s on %s). ", harness.HandoffMarker, p.From, p.To, p.NewDir, p.OldDir, p.From)
	switch {
	case p.Git && p.Memory:
		b.WriteString("Branch, commits, staged and unstaged changes, secret files and project memory were synced. ")
	case p.Git:
		b.WriteString("Branch, commits, staged and unstaged changes and secret files were synced. ")
	case p.Memory:
		b.WriteString("The folder's files and project memory were copied. ")
	default:
		b.WriteString("The folder's files were copied. ")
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
