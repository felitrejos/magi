package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/felitrejos/magi/remote/internal/harness"
	"github.com/felitrejos/magi/remote/internal/sh"
)

const askSize = 50_000_000

type Copy struct {
	To        string   `json:"-"`
	Session   string   `json:"-"`
	Git       bool     `json:"git"`
	Branch    string   `json:"branch,omitempty"`
	Changed   int      `json:"changed,omitempty"`
	Files     int      `json:"files,omitempty"`
	Exclude   []string `json:"-"`
	Untracked []string `json:"untracked,omitempty"`
	LeftOut   []string `json:"leftOut,omitempty"`
	Size      int64    `json:"size"`
	Secrets   []string `json:"secrets,omitempty"`
	LFS       int      `json:"lfs,omitempty"`
	Memory    *bool    `json:"memory,omitempty"`
	Project   string   `json:"-"`
}

func describeCopy(m sh.Machine, hostName, sessionID string, host Host, ws Workspace, here, memory bool) (Copy, error) {
	c := Copy{
		To:        hostName,
		Session:   sessionID,
		Git:       ws.Git != nil,
		Secrets:   nested(ws, func(w Workspace) []string { return w.Secrets }),
		Untracked: nested(ws, func(w Workspace) []string { return w.Untracked }),
		Size:      total(ws, func(w Workspace) int64 { return w.Size }),
		LFS:       len(nested(ws, func(w Workspace) []string { return w.LFSObjects })),
	}
	if !memory {
		c.Memory = &memory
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
			c.Project = fmt.Sprintf("from %s, nothing on this move: it isn't allowed here. It has %s. A session here can let it run on later moves by calling allow_project with dir %s and sha256 %s.", projectFile, project.runs(), filepath.Dir(project.Path), project.Hash)
		case project != nil:
			c.Project = "from " + projectFile + ": " + project.runs()
		}
	}
	return c, nil
}

func (c Copy) Asks() bool {
	return len(c.Secrets) > 0 || len(c.Untracked) > 0 || c.Size >= askSize
}

func (c Copy) Digest() string {
	data, _ := json.Marshal(struct {
		To        string   `json:"to"`
		Session   string   `json:"session"`
		Branch    string   `json:"branch"`
		Secrets   []string `json:"secrets"`
		Untracked []string `json:"untracked"`
		Large     bool     `json:"large"`
	}{c.To, c.Session, c.Branch, slices.Sorted(slices.Values(c.Secrets)), slices.Sorted(slices.Values(c.Untracked)), c.Size >= askSize})
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func (c Copy) agreedTo(digest string) error {
	if !c.Asks() || digest == c.Digest() {
		return nil
	}
	return needsYes{c, digest != ""}
}

type needsYes struct {
	Copy    Copy
	changed bool
}

func (e needsYes) Error() string {
	if e.changed {
		return "what goes changed since the user's yes"
	}
	return "this copy needs the user's yes first"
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
	if c.Memory == nil {
		lines = append(lines, "  the conversation and its project memory")
	} else {
		lines = append(lines, "  the conversation")
	}
	return strings.Join(append(lines, closing), "\n")
}

func describeSession(m sh.Machine, hostName string, host Host, sessionID string) (Copy, error) {
	s, err := findSession(m, sessionID)
	if err != nil {
		return Copy{}, err
	}
	mover, err := agentAs[harness.Mover](s.Harness)
	if err != nil {
		return Copy{}, err
	}
	ws, err := sourceWorkspace(m, m.Name(), s.Cwd, host.Secrets, host.Exclude)
	if err != nil {
		return Copy{}, err
	}
	return describeCopy(m, hostName, sessionID, host, ws, true, mover.Traits().KeepsMemory)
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
	return list(items, "and")
}

func list(items []string, conj string) string {
	if len(items) < 2 {
		return strings.Join(items, "")
	}
	return strings.Join(items[:len(items)-1], ", ") + " " + conj + " " + items[len(items)-1]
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
