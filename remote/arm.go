package main

import (
	"cmp"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/felitrejos/magi/remote/internal/harness"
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

func arm(agent harness.Harness, self harness.Session, hostName, note, digest string, out io.Writer) error {
	if self.Refusal != "" {
		return refused("this session", self.Refusal)
	}
	if !agent.Traits().StopHook && self.TurnAt == 0 {
		return errors.New("magi can't see this session's turn yet, so nothing was armed; try again in a moment")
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
	var done string
	if back {
		w := wanted{To: to, PID: self.PID, Harness: self.Harness, Note: note, Digest: digest}
		if !agent.Traits().StopHook {
			w.Since = self.TurnAt
		}
		err = writeWanted(self.ID, w)
		done = fmt.Sprintf("Asked %s to take this session back: it moves there as soon as this turn ends. End the turn now.", to)
	} else {
		err = armHere(agent, self, armed{Host: hostName, PID: self.PID, Note: note, Digest: digest})
		done = fmt.Sprintf("Armed: this session moves to %s as soon as this turn ends. End the turn now.", hostName)
	}
	if err := errors.Join(err, forgetOtherWays(self.ID, back)); err != nil {
		return err
	}
	fmt.Fprintf(out, "%s\n%s\n", done, list)
	return nil
}

func forgetOtherWays(sessionID string, back bool) error {
	other := "wanted"
	if back {
		other = "armed"
	}
	return errors.Join(removeRecord("wanted", sessionID, ".refused"), removeRecord(other, sessionID, ".json"))
}

func removeRecord(dir, sessionID, ext string) error {
	path, err := store.SessionPath(dir, sessionID, ext)
	if err != nil {
		return err
	}
	return ignoreMissing(os.Remove(path))
}

func armHere(agent harness.Harness, self harness.Session, a armed) error {
	if agent.Traits().StopHook {
		path, err := store.SessionPath("armed", self.ID, ".json")
		if err != nil {
			return err
		}
		return store.WriteJSON(path, a)
	}
	a.Since, a.Nonce = self.TurnAt, rand.Text()
	h, err := newArmedHandoff(self.ID, a.Nonce)
	if err != nil {
		return err
	}
	if err := h.edit(func() error { return store.WriteJSON(h.path, a) }); err != nil {
		return err
	}
	if _, err := detach("handoff", self.ID, a.Nonce, turnEndPoll.String()); err != nil {
		return errors.Join(err, h.settle())
	}
	return nil
}

var (
	errNotArmed    = errors.New("the handoff isn't armed any more")
	errInterrupted = errors.New("its turn was interrupted before magi could move it")
	errNewTurn     = errors.New("a new turn started before magi could move it")
)

func turnEnded(f harness.Found, since int64) (bool, error) {
	s := f.Recorded
	switch {
	case s.TurnAt != since:
		return false, errNewTurn
	case s.Interrupted || f.Live == nil && s.Status == "busy":
		return false, errInterrupted
	}
	return s.Status == "idle", nil
}

func droppedTurn(err error) bool {
	return errors.Is(err, errInterrupted) || errors.Is(err, errNewTurn)
}

type armedHandoff struct {
	path, id, nonce string
}

func newArmedHandoff(id, nonce string) (armedHandoff, error) {
	path, err := store.SessionPath("armed", id, ".json")
	return armedHandoff{path: path, id: id, nonce: nonce}, err
}

func handoffCommand(args []string) error {
	every, err := time.ParseDuration(args[2])
	if err != nil {
		return err
	}
	h, err := newArmedHandoff(args[0], args[1])
	if err != nil {
		return err
	}
	deadline := time.Now().Add(turnWait)
	ctx, cancel := context.WithDeadline(context.Background(), deadline.Add(time.Minute))
	defer cancel()
	local, err := sh.NewLocal(ctx)
	if err != nil {
		return h.finish(armed{}, err)
	}
	for {
		a, err := h.awaitTurnEnd(local, every, deadline)
		if err == nil {
			moving, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
			_, err = moveHere(moving, Move{Kind: "push", HostName: a.Host, Session: harness.Found{ID: h.id}, Note: a.Note, Digest: a.Digest, Since: a.Since, StillWanted: h.ours})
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
	if _, busy := errors.AsType[busySession](err); busy {
		err = errors.New(startedTurnInGap)
	}
	if yes, ok := errors.AsType[needsYes](err); ok {
		err = fmt.Errorf("%v; hand it off again from that session to see what goes now", yes)
	}
	var logged error
	if err != nil {
		note := fmt.Sprintf("magi didn't hand session %s off to %s: %v", store.ShortID(h.id), cmp.Or(a.Host, "the machine it was armed for"), err)
		logged = appendLog(logEntry{Time: time.Now(), Kind: "failed", Session: h.id, To: a.Host, Note: flatten(note)})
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

func (h armedHandoff) edit(fn func() error) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return store.Hold(ctx, filepath.Join("armed", h.id+".edit"), fn)
}

func (h armedHandoff) settle() error {
	return h.edit(func() error {
		if err := h.ours(); errors.Is(err, errNotArmed) {
			return nil
		} else if err != nil {
			return err
		}
		return ignoreMissing(os.Remove(h.path))
	})
}

func (h armedHandoff) awaitTurnEnd(local *sh.Local, every time.Duration, deadline time.Time) (armed, error) {
	for {
		time.Sleep(every)
		a, err := h.read()
		if err != nil {
			return a, err
		}
		f, err := findSession(local, h.id)
		late := time.Now().After(deadline)
		if errors.Is(err, harness.ErrNoSession) || err != nil && late {
			return a, err
		}
		if err != nil {
			continue
		}
		if ended, err := turnEnded(f, a.Since); ended || err != nil {
			return a, err
		}
		if late {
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
