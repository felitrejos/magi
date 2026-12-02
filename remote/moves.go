package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/felitrejos/magi/remote/internal/sh"
	"github.com/felitrejos/magi/remote/internal/store"
)

const (
	recoverBudget = 15 * time.Second
	finishBudget  = 10 * time.Second
	cleanupBudget = 15 * time.Second
)

type moveJournal struct {
	Session        string    `json:"-"`
	Kind           string    `json:"kind"`
	From           string    `json:"from"`
	To             string    `json:"to"`
	Started        time.Time `json:"started"`
	Step           string    `json:"step"`
	Undone         bool      `json:"undone,omitempty"`
	Turns          int       `json:"turns"`
	FromTranscript string    `json:"from_transcript"`
	ToTranscript   string    `json:"to_transcript"`
	Workspace      Workspace `json:"workspace"`
	Where          Placement `json:"where"`
	Tab            *sh.Tab   `json:"tab,omitempty"`
	Retirer        int       `json:"retirer,omitempty"`
	released       *releasedJournal
}

type releasedJournal struct {
	Host             string `json:"host"`
	LocalTranscript  string `json:"local_transcript"`
	RemoteTranscript string `json:"remote_transcript"`
}

func (j *moveJournal) UnmarshalJSON(data []byte) error {
	type journal moveJournal
	if err := json.Unmarshal(data, (*journal)(j)); err != nil || j.From != "" {
		return err
	}
	j.released = &releasedJournal{}
	return json.Unmarshal(data, j.released)
}

func (j *moveJournal) fromRelease(here string) {
	old := j.released
	switch {
	case old == nil:
	case j.Kind == "push":
		j.From, j.To, j.FromTranscript, j.ToTranscript = here, old.Host, old.LocalTranscript, old.RemoteTranscript
	case j.Kind == "pull":
		j.From, j.To, j.FromTranscript, j.ToTranscript = old.Host, here, old.RemoteTranscript, old.LocalTranscript
	}
}

func movePath(id string) (string, error) {
	return store.SessionPath("moves", id, ".json")
}

func (j *moveJournal) at(step string) error {
	j.Step = step
	path, err := movePath(j.Session)
	if err != nil {
		return err
	}
	return store.WriteJSON(path, j)
}

func journaled(id string) bool {
	path, err := movePath(id)
	if err != nil {
		return false
	}
	_, err = os.Stat(path)
	return err == nil
}

func forgetMove(id string) error {
	path, err := movePath(id)
	if err != nil {
		return err
	}
	return os.Remove(path)
}

func (j *moveJournal) reached(steps ...string) bool {
	return slices.Contains(steps, j.Step)
}

func turnsIn(m sh.Machine, transcript string) (int, error) {
	out, err := sh.Run(m, sessionScript, "turns", transcript)
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		return 0, fmt.Errorf("unexpected turn count %q from %s", out, m.Name())
	}
	return n, nil
}

func retireCopy(from, to sh.Machine, toName, id, transcript string, ws Workspace, exclude []string) []error {
	return []error{settle(from, ws, exclude), retireTranscript(from, transcript, toName), markMoved(from, id, toName), clearMoved(to, id)}
}

type sessionCopy struct {
	m          sh.Machine
	here       bool
	name       string
	dir        string
	transcript string
	procs      []string
	used       bool
	unreached  error
}

func (c *sessionCopy) place() string {
	if c.here {
		return "here"
	}
	return "on " + c.name
}

func (c *sessionCopy) label() string {
	if c.here {
		return "Here"
	}
	return "On " + c.name
}

func (c *sessionCopy) running() bool {
	return len(c.procs) > 0
}

func (c *sessionCopy) look(j *moveJournal) error {
	sessions, err := liveSessions(c.m)
	if err != nil {
		return err
	}
	for _, s := range sessions {
		if s.SessionID == j.Session {
			c.procs = append(c.procs, strconv.Itoa(s.PID), s.since())
		}
	}
	turns, err := turnsIn(c.m, c.transcript)
	c.used = turns > j.Turns
	return err
}

func (c *sessionCopy) stop() error {
	if !c.running() {
		return nil
	}
	_, err := sh.Run(c.m, sessionScript, append([]string{"end"}, c.procs...)...)
	return err
}

type recovery struct {
	j        *moveJournal
	local    sh.Machine
	exclude  []string
	agent    bool
	from, to *sessionCopy
}

func (j *moveJournal) recovery(local, from, to sh.Machine, exclude []string, agent bool) *recovery {
	return &recovery{j: j, local: local, exclude: exclude, agent: agent,
		from: &sessionCopy{m: from, here: j.Kind == "push", name: j.From, transcript: j.FromTranscript, dir: filepath.Join(j.Workspace.Root, j.Workspace.Subdir)},
		to:   &sessionCopy{m: to, here: j.Kind == "pull", name: j.To, transcript: j.ToTranscript, dir: filepath.Join(j.Where.Root, j.Workspace.Subdir)},
	}
}

func (r *recovery) giveBack(err error) error {
	if errors.Is(err, errFolderAppeared) {
		r.j.Where.NewFolder = ""
	}
	note, undoErr := r.undo()
	if undoErr == nil {
		undoErr = forgetMove(r.j.Session)
	}
	switch {
	case undoErr != nil:
		return fmt.Errorf("%w; undoing it also failed: %v", err, undoErr)
	case note != "":
		return fmt.Errorf("%w (%s)", err, note)
	}
	return err
}

func (r *recovery) live() *sessionCopy {
	from, to := r.from, r.to
	switch {
	case r.j.Step == "stop":
		return from
	case from.used && to.used && from.running() == to.running():
		return nil
	case from.used && to.used && to.running(), !from.used && to.used:
		return to
	case from.used, r.j.Undone || !r.j.reached("retire"):
		return from
	case from.unreached != nil && to.running():
		return to
	case to.unreached != nil && from.running():
		return from
	}
	return to
}

type recovered struct {
	session string
	report  string
	live    string
	here    bool
	settled bool
}

func (j *moveJournal) what() string {
	switch j.Kind {
	case "pull":
		return fmt.Sprintf("Bringing session %s back from %s was interrupted", store.ShortID(j.Session), j.From)
	case "relay":
		return fmt.Sprintf("Moving session %s from %s to %s was interrupted", store.ShortID(j.Session), j.From, j.To)
	}
	return fmt.Sprintf("Moving session %s to %s was interrupted", store.ShortID(j.Session), j.To)
}

func recoverMove(id string) recovered {
	path, err := movePath(id)
	if err != nil {
		return recovered{report: err.Error() + "."}
	}
	j := &moveJournal{Session: id}
	err = store.ReadJSON(path, j)
	if errors.Is(err, os.ErrNotExist) {
		return recovered{settled: true}
	}
	if err != nil {
		return recovered{report: fmt.Sprintf("The record of an interrupted move of session %s can't be read (%v); remove %s.", store.ShortID(id), err, path)}
	}
	local, err := sh.NewLocal(context.Background())
	if err != nil {
		return recovered{report: fmt.Sprintf("Checking the interrupted move of session %s failed: %v. magi tries again on its own.", store.ShortID(id), err)}
	}
	j.fromRelease(local.Name())
	if j.Retirer > 0 {
		if args, _ := exec.Command("ps", "-ww", "-o", "args=", "-p", strconv.Itoa(j.Retirer)).Output(); strings.Contains(string(args), path) {
			return recovered{report: fmt.Sprintf("Session %s is still being closed here after its move to %s; magi finishes that on its own.", store.ShortID(id), j.To)}
		}
	}
	what := j.what()
	failed := func(err error) recovered {
		return recovered{report: fmt.Sprintf("%s, and checking it failed: %v. magi tries again on its own.", what, err)}
	}
	cfg, cfgPath, err := loadMachines()
	if err != nil {
		return failed(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), recoverBudget)
	defer cancel()
	target := cfg.host(j.To)
	r := j.recovery(local, nil, nil, target.Exclude, target.ForwardAgent)
	for _, c := range []*sessionCopy{r.from, r.to} {
		if c.here {
			c.m = local
		} else if host, err := cfg.machine(c.name, cfgPath); err != nil {
			c.unreached = err
		} else {
			c.m, c.unreached = newRemote(ctx, host)
		}
		if c.unreached == nil {
			c.unreached = c.look(j)
		}
		switch err := c.unreached; {
		case err == nil, !c.here && errors.Is(err, errNoHost):
		case c.here, sh.ExitCode(err) != sh.ExitUnreachable && ctx.Err() == nil:
			return failed(err)
		default:
			c.procs = nil
		}
	}
	live := r.live()
	other := r.from
	if live == r.from {
		other = r.to
	}
	switch {
	case live == nil:
		advice := "magi kept both. Continue the one you want"
		if r.from.here && r.from.running() || r.to.here && r.to.running() {
			advice = "magi stopped neither. Quit the one you don't want"
		}
		return recovered{report: fmt.Sprintf("%s, and both copies have new turns since, so %s; magi settles the rest on its own after that. %s: %s. %s: %s.", what, advice, r.from.label(), r.next(r.from), r.to.label(), r.next(r.to))}
	case live.unreached != nil:
		return recovered{report: fmt.Sprintf("%s, and magi can't reach %s (%v). The session is still on %s, and magi finishes the move on its own once it answers; if it's gone for good, remove %s.", what, live.name, live.unreached, live.name, path)}
	case other.unreached != nil:
		if err := clearMoved(live.m, id); err != nil {
			return failed(err)
		}
		return recovered{live: live.name, here: live.here, report: fmt.Sprintf("%s, and magi can't reach %s (%v). The copy %s is the live one; continue it %s: %s. magi cleans up there on its own once %s answers; if it's gone for good, remove %s.", what, other.name, other.unreached, live.place(), live.place(), r.next(live), other.name, path)}
	}
	done := "closed the copy " + other.place()
	var note string
	if live == r.to {
		note, err = r.finish()
	} else {
		done = "set aside the copy " + other.place()
		note, err = r.undo()
	}
	if note != "" {
		done += " (" + note + ")"
	}
	if err == nil {
		err = forgetMove(id)
	}
	if err != nil {
		return recovered{report: fmt.Sprintf("%s. The copy %s is the live one, but cleaning up %s failed: %v. magi tries again on its own.", what, live.place(), other.place(), err)}
	}
	if other.used {
		done += fmt.Sprintf(". The turns taken %s are kept in %s.handed-off-to-%s", other.place(), other.transcript, live.name)
	}
	report := fmt.Sprintf("%s. The copy %s is the live one, so magi %s. Continue it %s: %s.", what, live.place(), done, live.place(), r.next(live))
	if err := appendLog(logEntry{Time: time.Now(), Kind: "settled", Session: id, Note: report}); err != nil {
		report += fmt.Sprintf(" Recording this in magi's log failed: %v.", err)
	}
	return recovered{session: id, live: live.name, here: live.here, settled: true, report: report}
}

func (r *recovery) finish() (string, error) {
	j, from, to := r.j, r.from, r.to
	if err := from.stop(); err != nil {
		return "", err
	}
	errs := retireCopy(from.m, to.m, to.name, j.Session, from.transcript, j.Workspace, r.exclude)
	note := ""
	if !from.here {
		errs = append(errs, closeRecordedTab(from.m, j.Session), closeSessionForwards(r.local, j.Session))
	}
	if !to.here {
		errs = append(errs, closeForwardsOn(to.m, j.Session))
		if j.Tab != nil {
			errs = append(errs, recordTab(to.m, j.Session, *j.Tab))
			note = r.follow()
		}
	}
	entries, err := readLog()
	if err == nil && !slices.ContainsFunc(entries, func(e logEntry) bool { return e.Session == j.Session && e.Kind == j.Kind && !e.Time.Before(j.Started) }) {
		err = appendLog(logEntry{Time: time.Now(), Kind: j.Kind, Session: j.Session, From: from.name, To: to.name, FromDir: from.dir, ToDir: to.dir})
	}
	return note, errors.Join(append(errs, err)...)
}

func (r *recovery) follow() string {
	j := r.j
	ctx, cancel := context.WithTimeout(context.Background(), finishBudget)
	defer cancel()
	var ports []int
	switch j.Kind {
	case "push":
		if project, approved, err := readApproved(j.Workspace.Root); err == nil && approved {
			ports = project.Ports
		}
	case "relay":
		if f := currentForward(j.Session); f != nil {
			ports = f.Ports
		}
	}
	_, notes := followMoved(r.local.With(ctx), forwardRecord{Session: j.Session, Project: baseName(j.Where.Root), Host: j.To, RexSession: j.Tab.Session, Window: j.Tab.Window, Ports: ports}, j.Where.Group, r.agent)
	return strings.Join(notes, "; ")
}

func followMoved(here sh.Machine, f forwardRecord, group string, agent bool) (followed bool, notes []string) {
	followed = true
	if path, err := forwardPath(f.Session); err != nil {
		return false, []string{err.Error()}
	} else if current, err := readForward(path); err != nil || current.RexSession != f.RexSession || current.Window != f.Window {
		if err := startForwards(here, f); err != nil {
			followed = false
			notes = append(notes, fmt.Sprintf("forwarding its ports failed: %v", err))
		}
	}
	if agent {
		if note := agentWhileFollowed(here, f.Host, f.RexSession, group, f.Session); note != "" {
			notes = append(notes, note)
		}
	}
	return followed, notes
}

func (r *recovery) undo() (string, error) {
	j, from, to := r.j, r.from, r.to
	j.Undone = true
	if err := j.at(j.Step); err != nil {
		return "", err
	}
	if err := to.stop(); err != nil {
		return "", err
	}
	if to.procs == nil && !to.here {
		if err := stopSession(to.m, j.Session); err != nil {
			return "", err
		}
	}
	if j.Tab != nil {
		if err := (sh.Rex{Machine: to.m}).Discard(*j.Tab); err != nil {
			return "", err
		}
	}
	errs := []error{retireTranscript(to.m, to.transcript, from.name)}
	if !to.here && (from.here || j.reached("finish", "retire")) {
		errs = append(errs, closeSessionForwards(r.local, j.Session))
	}
	if j.reached("finish", "retire") {
		errs = append(errs, clearMoved(from.m, j.Session))
		if j.Workspace.Git != nil {
			errs = append(errs, unparkRepo(from.m, j.Workspace.Root))
		}
	}
	var note string
	switch synced := !j.reached("stop", "sync"); {
	case synced && j.Workspace.Git != nil:
		note = fmt.Sprintf("%s on %s has this session's work now; trying again updates it", j.Where.Root, to.m.Name())
		if err := park(to.m, j.Where.Root, j.Workspace); err != nil {
			errs = append(errs, fmt.Errorf("%s on %s has this session's work now, and marking it as handed off failed: %v", j.Where.Root, to.m.Name(), err))
		}
	case synced:
		note = fmt.Sprintf("%s on %s has this session's files now; trying again updates it", j.Where.Root, to.m.Name())
	case j.Where.NewFolder != "" && !j.reached("stop"):
		note = fmt.Sprintf("the folder %s it created on %s is still there; remove it if you don't need it", j.Where.NewFolder, to.m.Name())
	}
	return note, errors.Join(errs...)
}

func (r *recovery) next(c *sessionCopy) string {
	switch {
	case !c.running() && c.here:
		return "it isn't running; the user can resume it in " + c.dir
	case !c.running():
		return fmt.Sprintf("it isn't running; move_session with session %s moves it here or to another machine", r.j.Session)
	case c.here || c != r.to || r.j.Tab == nil:
		return "it's still open, in " + c.dir
	}
	return "it's open " + sh.Rex{Machine: c.m}.Where(r.j.Where.Group) + ", and in the Claude apps through Remote Control"
}

func recoverBefore(id, from string) error {
	rec := recoverMove(id)
	if rec.report == "" || rec.settled && (from == "" && rec.here || from != "" && !rec.here && rec.live == from) {
		return nil
	}
	return errors.New(strings.TrimSuffix(rec.report, "."))
}

func sweepMoves() ([]recovered, error) {
	dir, err := store.Dir("moves")
	if err != nil {
		return nil, err
	}
	paths, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return nil, err
	}
	var all []recovered
	for _, path := range paths {
		id := strings.TrimSuffix(filepath.Base(path), ".json")
		unlock, err := lockMove(id)
		if err != nil {
			continue
		}
		all = append(all, recoverMove(id))
		unlock()
	}
	return all, nil
}

func reportMoves(w io.Writer) error {
	all, err := sweepMoves()
	if err != nil {
		return err
	}
	all = slices.DeleteFunc(all, func(r recovered) bool { return r.settled })
	if len(all) == 0 {
		return nil
	}
	fmt.Fprintln(w, "Interrupted moves:")
	for _, r := range all {
		fmt.Fprintf(w, "  %s\n", r.report)
	}
	fmt.Fprintln(w)
	return nil
}
