package main

import (
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/felitrejos/magi/remote/internal/sh"
)

const askSize = 50_000_000

type Copy struct {
	To        string
	Git       bool
	Branch    string
	Changed   int
	Files     int
	Exclude   []string
	Untracked []string
	LeftOut   []string
	Size      int64
	Secrets   []string
	LFS       int
	Project   string
}

func describeCopy(m sh.Machine, hostName string, host Host, ws Workspace, here bool) (Copy, error) {
	c := Copy{
		To:        hostName,
		Git:       ws.Git != nil,
		Secrets:   nested(ws, func(w Workspace) []string { return w.Secrets }),
		Untracked: nested(ws, func(w Workspace) []string { return w.Untracked }),
		Size:      total(ws, func(w Workspace) int64 { return w.Size }),
		LFS:       len(nested(ws, func(w Workspace) []string { return w.LFSObjects })),
	}
	if ws.Git == nil {
		var err error
		if c.Secrets, err = findSecrets(m, ws.Root, host.Secrets, host.Exclude, nil); err != nil {
			return Copy{}, err
		}
		out, err := folder(m, "size", ws.Root, pruneArgs(host.Exclude)...)
		if err != nil {
			return Copy{}, err
		}
		if _, err := fmt.Sscan(string(out), &c.Files, &c.Size); err != nil {
			return Copy{}, fmt.Errorf("unexpected folder size %q from %s", out, m.Name())
		}
		c.Exclude = host.Exclude
	} else {
		c.Branch = ws.Git.Branch
		c.Changed = total(ws, func(w Workspace) int { return w.Changed })
		c.LeftOut = nested(ws, func(w Workspace) []string { return w.LeftOut })
	}
	if here {
		switch project, approved, err := readApproved(ws.Root); {
		case err != nil:
			c.Project = err.Error()
		case project != nil && !approved:
			c.Project = fmt.Sprintf("from %s, nothing on this move: it isn't allowed here. It has %s. A Claude session here can let it run on later moves by calling allow_project with dir %s and sha256 %s.", projectFile, project.runs(), filepath.Dir(project.Path), project.Hash)
		case project != nil:
			c.Project = "from " + projectFile + ": " + project.runs()
		}
	}
	return c, nil
}

func (c Copy) Large() bool {
	return c.Size >= askSize
}

func (c Copy) Asks() bool {
	return len(c.Secrets) > 0 || len(c.Untracked) > 0 || c.Large()
}

func (c Copy) String() string {
	lines := []string{"What goes to " + c.To + ":"}
	closing := "Nothing that's running goes."
	if !c.Git {
		lines = append(lines, fmt.Sprintf("  the folder, %d %s (%s), without %s", c.Files, plural(c.Files, "file"), humanSize(c.Size), names(c.Exclude)))
	} else {
		branch := "branch " + c.Branch
		if c.Branch == "" {
			branch = "the detached HEAD"
		}
		lines = append(lines, fmt.Sprintf("  %s, its commits, and %d %s", branch, c.Changed, plural(c.Changed, "changed file")))
		if len(c.Untracked) > 0 {
			lines = append(lines, "  files git doesn't track yet: "+names(c.Untracked))
		}
		if c.Size > 0 {
			lines = append(lines, "  changed and new files, up to "+humanSize(c.Size))
		}
		if len(c.LeftOut) > 0 {
			lines = append(lines, "  left out by exclude in magi's config: "+names(c.LeftOut))
		}
		closing = "Nothing git ignores goes, and nothing that's running."
		if len(c.Secrets) > 0 {
			closing = "Nothing git ignores goes, apart from those secret files, and nothing that's running."
		}
	}
	if len(c.Secrets) > 0 {
		lines = append(lines, "  secret files, by name only: "+names(c.Secrets))
	}
	if c.LFS > 0 {
		lines = append(lines, fmt.Sprintf("  %d %s through Git LFS", c.LFS, plural(c.LFS, "file")))
	}
	if c.Project != "" {
		lines = append(lines, "  "+c.Project)
	}
	lines = append(lines, "  the conversation and its project memory")
	return strings.Join(append(lines, closing), "\n")
}

func describeSession(m sh.Machine, hostName string, host Host, sessionID string, here bool) (Copy, error) {
	s, err := findSession(m, sessionID)
	if err != nil {
		return Copy{}, err
	}
	ws, err := sourceWorkspace(m, m.Name(), s.Cwd, host.Secrets, host.Exclude)
	if err != nil {
		return Copy{}, err
	}
	return describeCopy(m, hostName, host, ws, here)
}

func nested(ws Workspace, list func(Workspace) []string) []string {
	items := slices.Clone(list(ws))
	for _, sub := range ws.Submodules {
		for _, p := range nested(sub, list) {
			items = append(items, sub.Subpath+"/"+p)
		}
	}
	return items
}

func total[T int | int64](ws Workspace, of func(Workspace) T) T {
	n := of(ws)
	for _, sub := range ws.Submodules {
		n += total(sub, of)
	}
	return n
}

func names(items []string) string {
	if len(items) > 5 {
		items = append(items[:5:5], fmt.Sprintf("%d more", len(items)-5))
	}
	if len(items) < 2 {
		return strings.Join(items, "")
	}
	return strings.Join(items[:len(items)-1], ", ") + " and " + items[len(items)-1]
}

func plural(n int, word string) string {
	if n == 1 {
		return word
	}
	return word + "s"
}

func humanSize(n int64) string {
	size, units := float64(n), []string{"bytes", "KB", "MB", "GB", "TB"}
	i := 0
	for ; size >= 1000 && i < len(units)-1; i++ {
		size /= 1000
	}
	return strconv.FormatFloat(size, 'f', min(i, 1), 64) + " " + units[i]
}
