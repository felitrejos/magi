package claude

import (
	_ "embed"
	"fmt"
	"path/filepath"
	"strings"
	"unicode/utf16"

	"github.com/felitrejos/magi/remote/internal/harness"
	"github.com/felitrejos/magi/remote/internal/sh"
)

//go:embed scripts/memory.sh
var memoryScript string

// projectSlug is the name Claude Code gives the folder under
// ~/.claude/projects that keeps the transcripts of sessions run in dir.
func projectSlug(dir string) (string, error) {
	var slug strings.Builder
	for _, r := range dir {
		if r < 128 && (r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9') {
			slug.WriteRune(r)
			continue
		}
		slug.WriteString(strings.Repeat("-", utf16.RuneLen(r)))
	}
	if slug.Len() > 200 {
		return "", fmt.Errorf("%s is too long for a Claude project folder name; use a shorter path", dir)
	}
	return slug.String(), nil
}

// HistoryPath is the transcript of f under to's home when it runs in
// toDir. A copy already there never makes it fail.
func (Harness) HistoryPath(_, to sh.Machine, f harness.Found, toDir string) (string, error) {
	project, err := projectFolder(to.Home(), toDir)
	return project + "/" + f.ID + ".jsonl", err
}

func projectFolder(home, dir string) (string, error) {
	slug, err := projectSlug(dir)
	return home + "/.claude/projects/" + slug, err
}

// CopyHistory copies f's transcript, with the folder of subagent
// transcripts beside it, into the project folder for toDir on to. It merges
// the project's memory from fromRoot into toRoot's, keeping the newer of
// two files and the lines of both MEMORY.md indexes. It returns the folder
// on to that holds the subagent transcripts, or "" when there are none.
func (Harness) CopyHistory(from sh.Machine, f *harness.Found, fromRoot string, to sh.Machine, toRoot, toDir string) (sidecar string, err error) {
	toProject, err := projectFolder(to.Home(), toDir)
	if err != nil {
		return "", err
	}
	set, err := sessionFiles(from, f.History)
	if err != nil {
		return "", err
	}
	if set.Subagents {
		sidecar = toProject + "/" + set.Files[1]
	}
	if err := sh.Transfer(from, set.Dir, sh.Archive{Paths: set.Files}, to, toProject); err != nil {
		return "", err
	}
	fromMemory, err := projectFolder(from.Home(), fromRoot)
	if err != nil {
		return "", err
	}
	toMemory, err := projectFolder(to.Home(), toRoot)
	if err != nil {
		return "", err
	}
	return sidecar, syncMemory(from, fromMemory+"/memory", to, toMemory+"/memory")
}

// KeepsMemory is true: CopyHistory merges the project's memory.
func (Harness) KeepsMemory() bool { return true }

type sessionFileSet struct {
	Dir       string
	Files     []string
	Subagents bool
}

func sessionFiles(m sh.Machine, transcriptPath string) (sessionFileSet, error) {
	set := sessionFileSet{Dir: filepath.Dir(transcriptPath)}
	name := filepath.Base(transcriptPath)
	sidecar := strings.TrimSuffix(name, ".jsonl")
	out, err := sh.Run(m, script, "transcript", transcriptPath)
	if err != nil {
		return set, err
	}
	set.Files = []string{name}
	for _, line := range strings.Fields(string(out)) {
		switch line {
		case "sidecar":
			set.Files = append(set.Files, sidecar)
		case "subagents":
			set.Subagents = true
		}
	}
	return set, nil
}

func syncMemory(from sh.Machine, fromDir string, to sh.Machine, toDir string) error {
	listing, err := sh.Run(from, memoryScript, "list", fromDir)
	if err != nil {
		return err
	}
	var files []string
	hasIndex := false
	for _, f := range sh.SplitNull(listing) {
		if f == memoryIndex {
			hasIndex = true
			continue
		}
		files = append(files, f)
	}
	if err := sh.Transfer(from, fromDir, sh.Archive{Paths: files, KeepNewer: true}, to, toDir); err != nil {
		return err
	}
	if !hasIndex {
		return nil
	}
	read := func(m sh.Machine, dir string) (string, error) {
		out, err := sh.Run(m, memoryScript, "read", dir)
		return string(out), err
	}
	incoming, err := read(from, fromDir)
	if err != nil {
		return err
	}
	existing, err := read(to, toDir)
	if err != nil {
		return err
	}
	_, err = sh.RunInput(to, memoryScript, []byte(mergeMemoryIndex(incoming, existing)), "write", toDir)
	return err
}

const memoryIndex = "MEMORY.md"

func mergeMemoryIndex(incoming, existing string) string {
	key := func(line string) string {
		if _, target, ok := strings.Cut(line, "]("); ok {
			if file, _, ok := strings.Cut(target, ")"); ok {
				return file
			}
		}
		return strings.TrimSpace(line)
	}
	nonEmpty := func(text string) []string {
		var lines []string
		for _, l := range strings.Split(text, "\n") {
			if strings.TrimSpace(l) != "" {
				lines = append(lines, l)
			}
		}
		return lines
	}
	merged := nonEmpty(incoming)
	seen := map[string]bool{}
	for _, l := range merged {
		seen[key(l)] = true
	}
	for _, l := range nonEmpty(existing) {
		if !seen[key(l)] {
			merged = append(merged, l)
			seen[key(l)] = true
		}
	}
	return strings.Join(merged, "\n") + "\n"
}
