package antigravity

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/felitrejos/magi/remote/internal/harness"
	"github.com/felitrejos/magi/remote/internal/sh"
)

//go:embed scripts/move.sh
var moveFunctions string

var moveScript = sh.ProcScript + functions + moveFunctions + `op=$1
shift
case $op in
running) agy_readable; if agy_open "$1"; then exit 10; fi ;;
stop) agy_stop "$@" ;;
end) while [ $# -gt 1 ]; do if agy_ours "$1" "$2"; then end "$1" || exit; fi; shift 2; done ;;
kill) for pid in $(resumers '^agy$' "$1"); do kill -TERM "$pid" 2>/dev/null; done; wait_while 10 agy_open "$1" ;;
prompted) if [ -n "$(agy_holders "$1")" ]; then agy_state "$1" last_user_input_time; fi ;;
files) cd "$agy_cli" && for f in "conversations/$1.db" "conversations/$1.db-wal" "brain/$1"; do if [ -e "$f" ]; then printf '%s\0' "$f"; fi; done ;;
clear) rm -f "$agy_cli/conversations/$1.db-wal" "$agy_cli/conversations/$1.db-shm" ;;
turns) agy_turns "$@" ;;
esac`

const (
	cliDir   = ".gemini/antigravity-cli"
	settings = cliDir + "/settings.json"
)

// Refusal refuses a conversation that agy doesn't have open, since agy
// doesn't record which folder a conversation last ran in, and one the
// desktop app has open, which magi can't quit.
func (Harness) Refusal(_ sh.Machine, f harness.Found) (string, error) {
	if f.Live == nil {
		return "agy doesn't record which folder it last ran in, so magi moves it only while agy has it open", nil
	}
	return f.Live.Refusal, nil
}

// ServerVersions are none: agy runs each conversation in its own process.
func (Harness) ServerVersions(sh.Machine) ([]string, error) { return nil, nil }

// RunningThere reports whether a process on m has conversation id open, or
// an agy resuming it is still starting there.
func (Harness) RunningThere(m sh.Machine, id string) (bool, error) {
	_, err := sh.Run(m, moveScript, "running", id)
	if sh.ExitCode(err) == sh.ExitBusy {
		return true, nil
	}
	return false, err
}

// StopIfIdle quits the agy that runs s, with TERM, unless agy records the
// conversation as running, which it does both during a turn and while it
// waits on the user. A process that has exited, or that is no longer the
// agy it was listed as, is left alone, unless another process has the
// conversation open. A prompt sent just as agy quit leaves the
// conversation stopped, with an error saying its turn was interrupted.
func (Harness) StopIfIdle(m sh.Machine, s harness.Session) (stopped bool, err error) {
	out, err := sh.Run(m, moveScript, "stop", strconv.Itoa(s.PID), s.ID, s.Started)
	switch sh.ExitCode(err) {
	case sh.ExitBusy:
		return false, harness.ErrBusy
	case exitTurnCut:
		return true, fmt.Errorf("a prompt reached the conversation on %s just as magi quit agy there, so its turn was interrupted; send it again there", m.Name())
	}
	return string(out) == "stopped\n", err
}

const exitTurnCut = 11

// Stop quits each of sessions whose process is still the agy it was
// listed as.
func (Harness) Stop(m sh.Machine, sessions []harness.Session) error {
	args := []string{"end"}
	for _, s := range sessions {
		args = append(args, strconv.Itoa(s.PID), s.Started)
	}
	_, err := sh.Run(m, moveScript, args...)
	return err
}

// StopAll sends TERM to every agy on m that resumes conversation id, and
// waits up to 10 seconds for nothing to have it open.
func (Harness) StopAll(m sh.Machine, id string) error {
	_, err := sh.Run(m, moveScript, "kill", id)
	return err
}

// HistoryPath is conversation f's database in agy's folder under to's
// home. A copy already there never makes it fail.
func (Harness) HistoryPath(_, to sh.Machine, f harness.Found, _ string) (string, error) {
	return to.Home() + "/" + cliDir + "/conversations/" + f.ID + ".db", nil
}

// CopyHistory copies f's database, with its write-ahead log if agy left
// one, and its folder under brain, into agy's folder on to, after removing
// a log a copy there left behind. It carries no project memory.
func (Harness) CopyHistory(from sh.Machine, f *harness.Found, _ string, to sh.Machine, _, _ string) (string, error) {
	out, err := sh.Run(from, moveScript, "files", f.ID)
	if err != nil {
		return "", err
	}
	if _, err := sh.Run(to, moveScript, "clear", f.ID); err != nil {
		return "", err
	}
	return "", sh.Transfer(from, from.Home()+"/"+cliDir, sh.Archive{Paths: sh.SplitNull(out)}, to, to.Home()+"/"+cliDir)
}

// Resume is the command that resumes conversation id on m and sends it
// prompt. agy can't name a conversation, and the tab it runs in starts in
// dir.
func (Harness) Resume(m sh.Machine, id, _, _, prompt string) []string {
	return []string{program(m), "--conversation", id, "--prompt-interactive=" + prompt}
}

// WaitStarted waits until a process on m has conversation id open and agy
// records a prompt sent to it at since or later, which it does only once
// the user trusted the folder it runs in. agy has no link to a
// conversation from another device. It gives up when m's context ends.
func (Harness) WaitStarted(m sh.Machine, id string, since time.Time) (string, error) {
	for {
		out, err := sh.Run(m, moveScript, "prompted", id)
		if err != nil && m.Context().Err() == nil {
			return "", err
		}
		if at, ok := timestamp(string(out)); ok && !at.Before(since) {
			return "", nil
		}
		select {
		case <-m.Context().Done():
			return "", fmt.Errorf("the conversation did not start on %s in time", m.Name())
		case <-time.After(500 * time.Millisecond):
		}
	}
}

type agySettings struct {
	TrustedWorkspaces []string `json:"trustedWorkspaces"`
}

// Trusted reports whether agy on m trusts dir itself, the only folder its
// answer covers.
func (Harness) Trusted(m sh.Machine, dir string) (bool, error) {
	out, err := sh.Run(m, `f="$HOME/$1"; [ ! -e "$f" ] || cat "$f"`, settings)
	if err != nil || len(out) == 0 {
		return false, err
	}
	var s agySettings
	if err := json.Unmarshal(out, &s); err != nil {
		return false, fmt.Errorf("read ~/%s on %s: %w", settings, m.Name(), err)
	}
	return slices.Contains(s.TrustedWorkspaces, dir), nil
}

// Trust adds dir to the folders agy's settings on m trust, keeping every
// other setting.
func (Harness) Trust(m sh.Machine, dir string) error {
	return sh.EditFile(m, settings, func(body []byte) ([]byte, error) {
		state := map[string]json.RawMessage{}
		var trusted []string
		if len(body) > 0 {
			if err := json.Unmarshal(body, &state); err != nil {
				return nil, fmt.Errorf("read ~/%s on %s: %w", settings, m.Name(), err)
			}
		}
		if raw, ok := state["trustedWorkspaces"]; ok {
			if err := json.Unmarshal(raw, &trusted); err != nil {
				return nil, fmt.Errorf("read the trusted folders in ~/%s on %s: %w", settings, m.Name(), err)
			}
		}
		var err error
		if state["trustedWorkspaces"], err = json.Marshal(append(trusted, dir)); err != nil {
			return nil, err
		}
		return json.MarshalIndent(state, "", "  ")
	})
}

// CarryName does nothing: agy keeps a conversation's title in its
// database, which goes across with it.
func (Harness) CarryName(sh.Machine, harness.Found) error { return nil }

// Retire sets f's database aside with [harness.SetAside], so agy neither
// lists nor resumes it. It fails with [harness.ErrResumed] when a process
// on m has the conversation open.
func (h Harness) Retire(m sh.Machine, f harness.Found, host string) error {
	running, err := h.RunningThere(m, f.ID)
	if err != nil {
		return err
	}
	if running {
		return fmt.Errorf("the conversation on %s was %w, so magi left it as it is", m.Name(), harness.ErrResumed)
	}
	return harness.SetAside(m, f.History, host)
}

// Unretire brings f's database back with [harness.TakeBack].
func (Harness) Unretire(m sh.Machine, f harness.Found, host string) error {
	return harness.TakeBack(m, f.History, host)
}

// RetiredAs is where Retire keeps f's database: [harness.HandedOffTo].
func (Harness) RetiredAs(f harness.Found, host string) string {
	return harness.HandedOffTo(f.History, host)
}

// Turns counts the prompts the user sent in the conversation database
// history on m, leaving out magi's own handoff prompt. A missing database
// has none.
func (Harness) Turns(m sh.Machine, history string) (int, error) {
	out, err := sh.Run(m, moveScript, "turns", history, harness.HandoffMarker)
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		return 0, fmt.Errorf("unexpected turn count %q from %s", out, m.Name())
	}
	return n, nil
}
