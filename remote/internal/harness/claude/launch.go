package claude

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"path/filepath"
	"time"

	"github.com/felitrejos/magi/remote/internal/harness"
	"github.com/felitrejos/magi/remote/internal/sh"
)

//go:embed scripts/trust.sh
var trustScript string

// Resume is the command that resumes session id on m, named name and with
// Remote Control on, and sends it prompt. It ignores dir: the tab it runs
// in starts there.
func (Harness) Resume(m sh.Machine, id, name, _, prompt string) []string {
	return []string{program(m), "--resume", id, "--remote-control", name, prompt}
}

// WaitStarted waits until a claude process started at most 10 seconds
// before since lists session id with a Remote Control link, and returns
// that link. It gives up when m's context ends.
func (h Harness) WaitStarted(m sh.Machine, id string, since time.Time) (string, error) {
	notBefore := since.Add(-10 * time.Second).UnixMilli()
	for {
		sessions, err := h.Live(m)
		if err != nil && m.Context().Err() == nil {
			return "", err
		}
		for _, s := range sessions {
			if link := s.Link; s.ID == id && s.StartedAt >= notBefore && link != "" {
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

// Trusted reports whether Claude Code on m trusts dir, or a folder above
// it, so it starts there without asking.
func (Harness) Trusted(m sh.Machine, dir string) (bool, error) {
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

// CarryName does nothing: Claude Code keeps a session's name in its
// transcript, which goes across with the session.
func (Harness) CarryName(sh.Machine, harness.Found) error { return nil }

// CarryTrust trusts toDir on to when fromDir is trusted on from. It
// changes only that folder's entry in to's ~/.claude.json, and refuses to
// write it if it changed while it was being read.
func (h Harness) CarryTrust(from, to sh.Machine, fromDir, toDir string) error {
	trustedHere, err := h.Trusted(from, fromDir)
	if err != nil || !trustedHere {
		return nil
	}
	if trustedThere, err := h.Trusted(to, toDir); err == nil && trustedThere {
		return nil
	}
	if err := markTrusted(to, toDir); err != nil {
		return fmt.Errorf("marking %s trusted there failed, so Claude may ask you to trust it first: %v", toDir, err)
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
