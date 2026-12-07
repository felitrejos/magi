package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/felitrejos/magi/remote/internal/harness"
	"github.com/felitrejos/magi/remote/internal/harness/claude"
	"github.com/felitrejos/magi/remote/internal/sh"
	"github.com/felitrejos/magi/remote/internal/store"
)

type armed struct {
	Host   string `json:"host"`
	PID    int    `json:"pid"`
	Note   string `json:"note"`
	Digest string `json:"digest,omitempty"`
}

func armCommand(hostName, sessionID string, flags []string, in io.Reader, out io.Writer) error {
	note, digest := "", ""
	for i := 0; i < len(flags); i++ {
		switch flags[i] {
		case "--digest":
			if i++; i == len(flags) {
				return errors.New("magi arm --digest takes the digest a run without it printed")
			}
			digest = flags[i]
		case "-":
			b, err := io.ReadAll(in)
			if err != nil {
				return err
			}
			note = strings.TrimSpace(string(b))
		default:
			return fmt.Errorf("magi arm takes a host, a session id, then --digest <digest> and - for a note on stdin, not %q", flags[i])
		}
	}
	return arm(hostName, sessionID, note, digest, out)
}

func arm(hostName, sessionID, note, digest string, out io.Writer) error {
	pid, err := strconv.Atoi(os.Getenv("CLAUDE_PID"))
	if err != nil {
		return errors.New("CLAUDE_PID is not set; run arm from inside the Claude Code session being handed off")
	}
	to := hostName
	host, err := loadHost(hostName)
	back := err != nil
	if back {
		if to, err = takesBack(hostName, err); err != nil {
			return err
		}
		if host, err = takerCopies(to); err != nil {
			return err
		}
	}
	local, err := sh.NewLocal(context.Background())
	if err != nil {
		return err
	}
	live, err := claude.H.Live(local)
	if err != nil {
		return err
	}
	if i := slices.IndexFunc(live, func(s harness.Session) bool { return s.PID == pid }); i >= 0 && live[i].Refusal != "" {
		return refused("this session", live[i].Refusal)
	}
	list, err := describeSession(local, to, host, sessionID)
	if err != nil {
		return fmt.Errorf("what goes to %s couldn't be read, so nothing was armed: %w", to, err)
	}
	yes, asks := errors.AsType[needsYes](list.agreedTo(digest))
	switch {
	case asks:
		fmt.Fprintf(out, "Not armed: %v. %s\n", yes, armAgain(hostName, sessionID, yes))
	case back:
		if err := writeWanted(sessionID, wanted{To: to, PID: pid, Note: note, Digest: digest}); err != nil {
			return err
		}
		fmt.Fprintf(out, "Asked %s to take this session back: it moves there as soon as this turn ends. End the turn now.\n", to)
	default:
		path, err := store.SessionPath("armed", sessionID, ".json")
		if err != nil {
			return err
		}
		if err := store.WriteJSON(path, armed{Host: hostName, PID: pid, Note: note, Digest: digest}); err != nil {
			return err
		}
		fmt.Fprintf(out, "Armed: this session moves to %s as soon as this turn ends. End the turn now.\n", hostName)
	}
	fmt.Fprintln(out, list)
	return nil
}

func takesBack(hostName string, notHost error) (string, error) {
	watching, err := watchers()
	if err != nil {
		return "", errors.Join(notHost, err)
	}
	watcher := matchMachine(watching, hostName)
	if watcher == "" && len(watching) > 0 {
		return "", fmt.Errorf("%w, and no machine called %q takes sessions back from this one; these do: %s", notHost, hostName, strings.Join(watching, ", "))
	}
	if watcher == "" {
		return "", fmt.Errorf("%w, and no machine called %q takes sessions back from this one. That machine isn't set up to take sessions back; the user can set it up from there by asking Claude to set up magi with this machine", notHost, hostName)
	}
	return watcher, nil
}

func matchMachine(names []string, wanted string) string {
	if slices.Contains(names, wanted) {
		return wanted
	}
	var found []string
	for _, name := range names {
		if strings.Contains(strings.ToLower(name), strings.ToLower(wanted)) {
			found = append(found, name)
		}
	}
	if len(found) != 1 {
		return ""
	}
	return found[0]
}

type hookInput struct {
	SessionID       string           `json:"session_id"`
	TranscriptPath  string           `json:"transcript_path"`
	Cwd             string           `json:"cwd"`
	BackgroundTasks []backgroundTask `json:"background_tasks"`
}

type backgroundTask struct {
	Type        string `json:"type"`
	Description string `json:"description"`
	Command     string `json:"command"`
}

func stopHook(in io.Reader, out io.Writer) error {
	var input hookInput
	if err := json.NewDecoder(in).Decode(&input); err != nil {
		return err
	}
	path, err := store.SessionPath("armed", input.SessionID, ".json")
	if err != nil {
		return err
	}
	var a armed
	err = store.ReadJSON(path, &a)
	if errors.Is(err, os.ErrNotExist) {
		return waitForPull(input, out)
	}
	if err := errors.Join(err, os.Remove(path)); err != nil {
		return err
	}
	if os.Getenv("CLAUDE_PID") != strconv.Itoa(a.PID) {
		return nil
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	defer stop()
	res, err := moveHere(ctx, Move{
		Kind:      "push",
		HostName:  a.Host,
		Session:   harness.Found{Harness: claude.H.Name(), ID: input.SessionID, History: input.TranscriptPath, Cwd: input.Cwd},
		Note:      stillRunning(a.Note, input.BackgroundTasks),
		Digest:    a.Digest,
		RetirePID: a.PID,
	})
	if yes, ok := errors.AsType[needsYes](err); ok {
		return block(out, askAgain(a.Host, input.SessionID, yes))
	}
	if err != nil {
		return block(out, fmt.Sprintf("magi could not hand this session off to %s, so it is still running here: %v. Tell the user what failed in plain words.", a.Host, err))
	}
	return json.NewEncoder(out).Encode(map[string]string{
		"systemMessage": res.Report() + " With Remote Control it's in every Claude app on your account. This copy is closing.",
	})
}

func startHook(in io.Reader) error {
	var input hookInput
	if err := json.NewDecoder(in).Decode(&input); err != nil {
		return err
	}
	pid, err := strconv.Atoi(os.Getenv("CLAUDE_PID"))
	if err != nil {
		return errors.New("CLAUDE_PID is not set, so magi can't record which Rex block this session runs in")
	}
	path, err := store.Dir(filepath.Join("rex", strconv.Itoa(pid)))
	if err != nil {
		return err
	}
	block := os.Getenv("REX_BLOCK")
	if block == "" {
		return ignoreMissing(os.Remove(path))
	}
	return store.WriteAtomic(path, []byte(input.SessionID+" "+block+"\n"))
}

func ignoreMissing(err error) error {
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func promptHook(in io.Reader, out io.Writer) error {
	var input hookInput
	if err := json.NewDecoder(in).Decode(&input); err != nil {
		return err
	}
	if !store.SessionIDPattern.MatchString(input.SessionID) {
		return nil
	}
	path, err := store.SessionPath("moved", input.SessionID, "")
	if err != nil {
		return err
	}
	host, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return refusedBack(input.SessionID, out)
	}
	if err != nil {
		return err
	}
	to := strings.TrimSpace(string(host))
	return block(out, fmt.Sprintf("This session moved to %s, so this copy takes no more messages. Continue it there, or start a new Claude session here and ask it to move session %s here.", to, store.ShortID(input.SessionID)))
}

func refusedBack(sessionID string, out io.Writer) error {
	path, err := store.SessionPath("wanted", sessionID, ".refused")
	if err != nil {
		return err
	}
	var w wanted
	err = store.ReadJSON(path, &w)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil {
		return err
	}
	list, err := handBackList(sessionID, w.To)
	if err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(map[string]any{"hookSpecificOutput": map[string]string{
		"hookEventName":     "UserPromptSubmit",
		"additionalContext": askAgain(w.To, sessionID, needsYes{list, true}),
	}})
}

func askAgain(to, sessionID string, yes needsYes) string {
	return fmt.Sprintf("magi didn't hand this session off to %s, so it is still running here: %v. What goes now:\n%s\n%s", to, yes, yes.Copy, armAgain(to, sessionID, yes))
}

func armAgain(to, sessionID string, yes needsYes) string {
	return fmt.Sprintf("Show the user what goes, naming the untracked and secret files, and end your turn without arming. After their yes, run magi arm %s %s --digest %s.", to, sessionID, yes.Copy.Digest())
}

func block(out io.Writer, reason string) error {
	return json.NewEncoder(out).Encode(map[string]string{"decision": "block", "reason": reason})
}

func stillRunning(note string, tasks []backgroundTask) string {
	if len(tasks) == 0 {
		return note
	}
	running := make([]string, len(tasks))
	for i, t := range tasks {
		kind := t.Type
		if t.Command != "" {
			kind += " " + t.Command
		}
		running[i] = strings.TrimSpace(t.Description + " (" + kind + ")")
	}
	list := "still running when the turn ended: " + strings.Join(running, "; ")
	if note == "" {
		return list
	}
	return note + "; " + list
}

var retireDelay = time.Second

func retire(mover harness.Mover, local sh.Machine, host string, f harness.Found, pid int) (int, error) {
	if err := markMoved(local, f.ID, host); err != nil {
		return 0, err
	}
	journal, err := movePath(f.ID)
	if err != nil {
		return 0, err
	}
	if pid == 0 {
		return 0, retireCopyHere(mover, local, host, f, "", journal)
	}
	self, err := os.Executable()
	if err != nil {
		return 0, err
	}
	cmd := exec.Command(self, "retire", strconv.Itoa(pid), retireDelay.String(), host, f.ID, f.History, os.Getenv("REX_BLOCK"), journal, mover.Name())
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	retirer := cmd.Process.Pid
	return retirer, cmd.Process.Release()
}

func retireCommand(args []string) error {
	pid, err := strconv.Atoi(args[0])
	if err != nil || pid <= 0 {
		return fmt.Errorf("retire needs the pid of the session's process, got %q", args[0])
	}
	delay, err := time.ParseDuration(args[1])
	if err != nil {
		return err
	}
	mover, err := moverNamed(args[7])
	if err != nil {
		return err
	}
	local, err := sh.NewLocal(context.Background())
	if err != nil {
		return err
	}
	time.Sleep(delay)
	endProcess(pid)
	return retireCopyHere(mover, local, args[2], harness.Found{ID: args[3], History: args[4]}, args[5], args[6])
}

func endProcess(pid int) {
	syscall.Kill(pid, syscall.SIGTERM)
	for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
		if syscall.Kill(pid, 0) != nil {
			return
		}
	}
	syscall.Kill(pid, syscall.SIGKILL)
}

func retireCopyHere(mover harness.Mover, local sh.Machine, host string, f harness.Found, rexBlock, journal string) error {
	if err := mover.Retire(local, f, host); err != nil {
		return err
	}
	if _, err := os.Stat(mover.RetiredAs(f, host)); err != nil {
		return fmt.Errorf("the session's history here wasn't set aside: %w", err)
	}
	_, err := sh.Run(local, retireScript, f.ID, rexBlock, journal, sh.DiscardScript)
	return err
}
