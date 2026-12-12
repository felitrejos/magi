package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/felitrejos/magi/remote/internal/harness"
	"github.com/felitrejos/magi/remote/internal/harness/claude"
	"github.com/felitrejos/magi/remote/internal/sh"
	"github.com/felitrejos/magi/remote/internal/store"
)

const watcherFresh = 15 * time.Second

type wanted struct {
	To      string `json:"to"`
	PID     int    `json:"pid"`
	Harness string `json:"harness,omitempty"`
	Note    string `json:"note"`
	Digest  string `json:"digest,omitempty"`
	Since   int64  `json:"since,omitempty"`
}

func readWanted(m sh.Machine, sessionID string) (wanted, error) {
	var w wanted
	out, err := sh.Run(m, `f="$HOME/.magi/wanted/$1.json"; [ ! -f "$f" ] || cat "$f"`, sessionID)
	if err != nil || len(out) == 0 {
		return w, err
	}
	if err := json.Unmarshal(out, &w); err != nil {
		return w, fmt.Errorf("the request to take session %s back is unreadable on %s: %w", store.ShortID(sessionID), m.Name(), err)
	}
	return w, nil
}

func writeWanted(sessionID string, w wanted) error {
	path, err := store.SessionPath("wanted", sessionID, ".json")
	if err != nil {
		return err
	}
	return store.WriteJSON(path, w)
}

type copies struct {
	Secrets []string `json:"secrets"`
	Exclude []string `json:"exclude"`
}

func takerCopies(name string) (Host, error) {
	path, err := store.Dir(filepath.Join("watchers", name))
	if err != nil {
		return Host{}, err
	}
	var c copies
	if err := store.ReadJSON(path, &c); err != nil {
		return Host{}, fmt.Errorf("%s doesn't say which files it copies when it takes a session back (%v); update magi there", name, err)
	}
	return Host{Secrets: c.Secrets, Exclude: c.Exclude}, nil
}

func watchers() ([]string, error) {
	dir, err := store.Dir("watchers")
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var fresh []string
	for _, e := range entries {
		info, err := e.Info()
		if err == nil && time.Since(info.ModTime()) < watcherFresh {
			fresh = append(fresh, e.Name())
		}
	}
	return fresh, nil
}

func waitForPull(input hookInput, out io.Writer) error {
	path, err := store.SessionPath("wanted", input.SessionID, ".json")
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
	list, err := handBackList(input.SessionID, w.To)
	if err != nil {
		return err
	}
	if yes, ok := errors.AsType[needsYes](list.agreedTo(w.Digest)); ok {
		if err := os.Remove(path); err != nil {
			return err
		}
		return block(out, askAgain(w.To, yes))
	}
	w.Note = stillRunning(w.Note, input.BackgroundTasks)
	if err := writeWanted(input.SessionID, w); err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(map[string]string{
		"systemMessage": fmt.Sprintf("Waiting for %s to take this session back.", w.To),
	})
}

func handBackList(sessionID, to string) (Copy, error) {
	host, err := takerCopies(to)
	if err != nil {
		return Copy{}, err
	}
	local, err := sh.NewLocal(context.Background())
	if err != nil {
		return Copy{}, err
	}
	return describeSession(local, to, host, sessionID)
}

func reportWanted(w io.Writer) error {
	dir, err := store.Dir("wanted")
	if err != nil {
		return err
	}
	local, err := sh.NewLocal(context.Background())
	if err != nil {
		return err
	}
	for _, kind := range []struct{ ext, heading, then string }{
		{".json", "Waiting to be taken back:", ""},
		{".refused", "Not taken back, since what goes needs the user's yes:", ". In that session, call the handoff tool again with to %s to see what goes, and ask the user"},
	} {
		paths, _ := filepath.Glob(filepath.Join(dir, "*"+kind.ext))
		var lines []string
		for _, path := range paths {
			id := strings.TrimSuffix(filepath.Base(path), kind.ext)
			if kind.ext == ".refused" {
				if f, err := findSession(local, id); errors.Is(err, harness.ErrNoSession) || err == nil && f.Live == nil {
					if err := ignoreMissing(os.Remove(path)); err != nil {
						return err
					}
					continue
				}
			}
			var request wanted
			if err := store.ReadJSON(path, &request); errors.Is(err, os.ErrNotExist) {
				continue
			} else if err != nil {
				return err
			}
			line := fmt.Sprintf("  %s  by %s", store.ShortID(id), request.To)
			if kind.then != "" {
				line += fmt.Sprintf(kind.then, request.To)
			}
			lines = append(lines, line)
		}
		if len(lines) > 0 {
			fmt.Fprintf(w, "%s\n%s\n\n", kind.heading, strings.Join(lines, "\n"))
		}
	}
	return nil
}

func take(name string, remote sh.Machine, id string, logger *log.Logger) {
	if !taking.enter() {
		return
	}
	defer taking.leave()
	progress := func(step string) {
		logger.Printf("%s: taking session %s back: %s", name, store.ShortID(id), step)
	}
	w, err := readWanted(remote, id)
	if err != nil {
		logger.Printf("%s: taking session %s back failed: %s", name, store.ShortID(id), flatten(err.Error()))
		return
	}
	if w.To == "" {
		return
	}
	stillWanted := func() error {
		if taking.pending() {
			return errRestarting
		}
		if now, err := readWanted(remote, id); err != nil || now.To != "" && now.Since == w.Since {
			return err
		}
		return fmt.Errorf("the request to take session %s back was withdrawn on %s", store.ShortID(id), name)
	}
	res, err := pullHere(Move{HostName: name, Session: harness.Found{ID: id}, Since: w.Since, Progress: progress, StillWanted: stillWanted})
	if _, asks := errors.AsType[needsYes](err); err == nil || asks || droppedTurn(err) || errors.Is(err, harness.ErrQuitThere) {
		if err := settleRequest(remote, id, w.Since, asks); err != nil {
			logger.Printf("%s: settling the request for session %s failed: %v", name, store.ShortID(id), err)
		}
	}
	if err != nil {
		logger.Printf("%s: taking session %s back failed: %s", name, store.ShortID(id), flatten(err.Error()))
		return
	}
	logger.Print(flatten(res.Report()))
}

func settleRequest(remote sh.Machine, id string, since int64, refused bool) error {
	settle := `rm -f "$f"`
	if refused {
		settle = `mv -f "$f" "$HOME/.magi/wanted/$1.refused"`
	}
	_, err := sh.Run(remote, `f="$HOME/.magi/wanted/$1.json"; if [ "$2" = 0 ] || grep -qE "\"since\":$2[,}]" "$f" 2>/dev/null; then `+settle+`; fi`, id, strconv.FormatInt(since, 10))
	return err
}

func endArchived(name string, m sh.Machine, s harness.Session, logger *log.Logger) {
	if !taking.enter() {
		return
	}
	defer taking.leave()
	stopped, err := claude.H.StopIfIdle(m, s)
	if errors.Is(err, harness.ErrBusy) || err == nil && !stopped {
		return
	}
	if err == nil {
		err = closeRecordedTab(m, s.ID)
	}
	if err != nil {
		logger.Printf("%s: ending session %s, archived in the Claude app, failed: %s", name, store.ShortID(s.ID), flatten(err.Error()))
		return
	}
	logger.Printf("%s: ended session %s: it was archived in the Claude app and idle", name, store.ShortID(s.ID))
}
