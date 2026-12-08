package main

import (
	"cmp"
	"context"
	"crypto/rand"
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
	Since  int64  `json:"since,omitempty"`
	Nonce  string `json:"nonce,omitempty"`
}

func arm(agent harness.Client, self harness.Session, hostName, note, digest string, out io.Writer) error {
	if self.Refusal != "" {
		return refused("this session", self.Refusal)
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
	list, err := describeSession(local, to, host, self.ID)
	if err != nil {
		return fmt.Errorf("what goes to %s couldn't be read, so nothing was armed: %w", to, err)
	}
	yes, asks := errors.AsType[needsYes](list.agreedTo(digest))
	if asks {
		fmt.Fprintf(out, "Not armed: %v. %s\n%s\n", yes, armAgain(hostName, yes), list)
		return nil
	}
	if back {
		err = writeWanted(self.ID, wanted{To: to, PID: self.PID, Harness: self.Harness, Note: note, Digest: digest})
		fmt.Fprintf(out, "Asked %s to take this session back: it moves there as soon as this turn ends. End the turn now.\n", to)
	} else {
		err = armHere(agent, self, armed{Host: hostName, PID: self.PID, Note: note, Digest: digest, Since: self.StatusAt, Nonce: rand.Text()})
		fmt.Fprintf(out, "Armed: this session moves to %s as soon as this turn ends. End the turn now.\n", hostName)
	}
	if err := errors.Join(err, forgetOtherWays(self.ID, back)); err != nil {
		return err
	}
	fmt.Fprintln(out, list)
	return nil
}

func forgetOtherWays(sessionID string, back bool) error {
	other := [2]string{"wanted", ".json"}
	if back {
		other = [2]string{"armed", ".json"}
	}
	var errs []error
	for _, stale := range [][2]string{{"wanted", ".refused"}, other} {
		path, err := store.SessionPath(stale[0], sessionID, stale[1])
		if err == nil {
			err = ignoreMissing(os.Remove(path))
		}
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

func armHere(agent harness.Client, self harness.Session, a armed) error {
	path, err := store.SessionPath("armed", self.ID, ".json")
	if err != nil {
		return err
	}
	if err := store.WriteJSON(path, a); err != nil || agent.StopHook() {
		return err
	}
	if _, err := detach("handoff", self.ID, a.Nonce, handoffEvery.String()); err != nil {
		return errors.Join(err, os.Remove(path))
	}
	return nil
}

func detach(args ...string) (int, error) {
	exe, err := os.Executable()
	if err != nil {
		return 0, err
	}
	cmd := exec.Command(exe, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		return 0, err
	}
	go cmd.Wait()
	return cmd.Process.Pid, nil
}

var handoffEvery = 2 * time.Second

var (
	errNotArmed    = errors.New("the handoff isn't armed any more")
	errInterrupted = errors.New("the turn that armed it was interrupted")
)

type armedHandoff struct {
	path, id, nonce string
}

func handoffCommand(args []string) error {
	every, err := time.ParseDuration(args[2])
	if err != nil {
		return err
	}
	path, err := store.SessionPath("armed", args[0], ".json")
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), turnWait+time.Minute)
	defer cancel()
	local, err := sh.NewLocal(ctx)
	if err != nil {
		return err
	}
	h := armedHandoff{path: path, id: args[0], nonce: args[1]}
	for {
		a, err := h.awaitTurnEnd(local, every)
		if err == nil {
			moving, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
			_, err = moveHere(moving, Move{Kind: "push", HostName: a.Host, Session: harness.Found{ID: h.id}, Note: a.Note, Digest: a.Digest, StillWanted: h.ours})
			stop()
		}
		if !errors.Is(err, errBeingMoved) {
			return h.finish(a, err)
		}
	}
}

func (h armedHandoff) finish(a armed, err error) error {
	switch {
	case errors.Is(err, errNotArmed):
		return nil
	case errors.Is(err, harness.ErrNoSession):
		return h.settle()
	}
	kind := "failed"
	if _, busy := errors.AsType[busySession](err); busy {
		err = errors.New("a turn started just as it was about to move, so it stays where it is")
	}
	if yes, ok := errors.AsType[needsYes](err); ok {
		err = fmt.Errorf("%v; hand it off again from that session to see what goes now", yes)
	}
	if errors.Is(err, errInterrupted) {
		kind = "cancelled"
	}
	var logged error
	if err != nil {
		note := fmt.Sprintf("magi didn't hand session %s off to %s: %v", store.ShortID(h.id), cmp.Or(a.Host, "the machine it was armed for"), err)
		logged = appendLog(logEntry{Time: time.Now(), Kind: kind, Session: h.id, To: a.Host, Note: flatten(note)})
	}
	return errors.Join(logged, h.settle())
}

func (h armedHandoff) read() (armed, error) {
	var a armed
	err := store.ReadJSON(h.path, &a)
	if errors.Is(err, os.ErrNotExist) || err == nil && a.Nonce != h.nonce {
		return a, errNotArmed
	}
	return a, err
}

func (h armedHandoff) ours() error {
	_, err := h.read()
	return err
}

func (h armedHandoff) settle() error {
	claimed := h.path + "." + h.nonce
	if err := os.Rename(h.path, claimed); err != nil {
		return ignoreMissing(err)
	}
	var a armed
	err := store.ReadJSON(claimed, &a)
	if err == nil && a.Nonce != h.nonce {
		if err = os.Link(claimed, h.path); errors.Is(err, os.ErrExist) {
			err = nil
		}
	}
	return errors.Join(err, os.Remove(claimed))
}

func (h armedHandoff) awaitTurnEnd(local *sh.Local, every time.Duration) (armed, error) {
	deadline := time.Now().Add(turnWait)
	for {
		time.Sleep(every)
		a, err := h.read()
		if err != nil {
			return a, err
		}
		f, err := findSession(local, h.id)
		late := time.Now().After(deadline)
		switch {
		case errors.Is(err, harness.ErrNoSession), err != nil && late:
			return a, err
		case err != nil:
		case f.Live == nil:
			return a, nil
		case f.Live.Interrupted:
			return a, errInterrupted
		case f.Live.Status == "idle":
			return a, nil
		case f.Live.StatusAt != a.Since:
			return a, errors.New("a new turn started before magi could move it")
		case late:
			return a, fmt.Errorf("the turn that armed it was still running after %s", turnWait)
		}
	}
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
		return "", fmt.Errorf("%w, and no machine called %q takes sessions back from this one. That machine isn't set up to take sessions back; the user can set it up from there by asking an agent there to set up magi with this machine", notHost, hostName)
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
		return block(out, askAgain(a.Host, yes))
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
		"additionalContext": askAgain(w.To, needsYes{list, true}),
	}})
}

func askAgain(to string, yes needsYes) string {
	return fmt.Sprintf("magi didn't hand this session off to %s, so it is still running here: %v. What goes now:\n%s\n%s", to, yes, yes.Copy, armAgain(to, yes))
}

func armAgain(to string, yes needsYes) string {
	return fmt.Sprintf("Show the user what goes, naming the untracked and secret files, and end your turn without arming. After their yes, call the handoff tool again with to %s and digest %s, and the note again if you wrote one.", to, yes.Copy.Digest())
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
	return detach("retire", strconv.Itoa(pid), retireDelay.String(), host, f.ID, f.History, os.Getenv("REX_BLOCK"), journal, mover.Name())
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
