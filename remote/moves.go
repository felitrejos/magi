package main

import (
	"context"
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
	Session          string    `json:"-"`
	Kind             string    `json:"kind"`
	Host             string    `json:"host"`
	Started          time.Time `json:"started"`
	Step             string    `json:"step"`
	Undone           bool      `json:"undone,omitempty"`
	Turns            int       `json:"turns"`
	LocalTranscript  string    `json:"local_transcript"`
	RemoteTranscript string    `json:"remote_transcript"`
	Workspace        Workspace `json:"workspace"`
	Where            Placement `json:"where"`
	Tab              *sh.Tab   `json:"tab,omitempty"`
	Retirer          int       `json:"retirer,omitempty"`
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
}

func (c *sessionCopy) place() string {
	if c.here {
		return "here"
	}
	return "on " + c.name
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
	j           *moveJournal
	host        Host
	remote      sh.Machine
	here, there *sessionCopy
	from, to    *sessionCopy
}

func (j *moveJournal) recovery(local, remote sh.Machine, host Host) *recovery {
	r := &recovery{j: j, host: host, remote: remote,
		here:  &sessionCopy{m: local, here: true, name: local.Name(), transcript: j.LocalTranscript},
		there: &sessionCopy{m: remote, name: j.Host, transcript: j.RemoteTranscript},
	}
	r.from, r.to = ends(j.Kind == "pull", r.here, r.there)
	r.from.dir, r.to.dir = filepath.Join(j.Workspace.Root, j.Workspace.Subdir), filepath.Join(j.Where.Root, j.Workspace.Subdir)
	return r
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

func (r *recovery) live(reached bool) *sessionCopy {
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
	case !reached && r.here.running():
		return r.here
	}
	return to
}

type recovered struct {
	session string
	report  string
	here    bool
	settled bool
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
	if j.Retirer > 0 {
		if args, _ := exec.Command("ps", "-ww", "-o", "args=", "-p", strconv.Itoa(j.Retirer)).Output(); strings.Contains(string(args), path) {
			return recovered{report: fmt.Sprintf("Session %s is still being closed here after its move to %s; magi finishes that on its own.", store.ShortID(id), j.Host)}
		}
	}
	what := fmt.Sprintf("Moving session %s to %s was interrupted", store.ShortID(id), j.Host)
	if j.Kind == "pull" {
		what = fmt.Sprintf("Bringing session %s back from %s was interrupted", store.ShortID(id), j.Host)
	}
	failed := func(err error) recovered {
		return recovered{report: fmt.Sprintf("%s, and checking it failed: %v. magi tries again on its own.", what, err)}
	}
	local, err := sh.NewLocal(context.Background())
	if err != nil {
		return failed(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), recoverBudget)
	defer cancel()
	host, reach := loadHost(j.Host)
	var remote *sh.Remote
	if reach == nil {
		remote, reach = newRemote(ctx, host)
	}
	r := j.recovery(local, remote, host)
	if err := r.here.look(j); err != nil {
		return failed(err)
	}
	if reach == nil {
		reach = r.there.look(j)
	}
	switch {
	case errors.Is(reach, errNoHost):
	case reach != nil && sh.ExitCode(reach) != sh.ExitUnreachable && ctx.Err() == nil:
		return failed(reach)
	case reach != nil:
		r.there.procs = nil
	}
	live := r.live(reach == nil)
	switch {
	case live == nil:
		advice := "magi kept both. Continue the one you want"
		if r.here.running() {
			advice = "magi stopped neither. Quit the one you don't want"
		}
		return recovered{report: fmt.Sprintf("%s, and both copies have new turns since, so %s; magi settles the rest on its own after that. Here: %s. On %s: %s.", what, advice, r.next(r.here), j.Host, r.next(r.there))}
	case reach != nil && !live.here:
		return recovered{report: fmt.Sprintf("%s, and magi can't reach %s (%v). The session is still on %s, and magi finishes the move on its own once it answers; if it's gone for good, remove %s.", what, j.Host, reach, j.Host, path)}
	case reach != nil:
		if err := clearMoved(local, id); err != nil {
			return failed(err)
		}
		return recovered{here: true, report: fmt.Sprintf("%s, and magi can't reach %s (%v). The copy here is the live one; continue it here: %s. magi cleans up there on its own once %s answers; if it's gone for good, remove %s.", what, j.Host, reach, r.next(r.here), j.Host, path)}
	}
	other, done := r.from, "closed the copy "+r.from.place()
	var note string
	if live == r.to {
		note, err = r.finish()
	} else {
		other, done = r.to, "set aside the copy "+r.to.place()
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
	return recovered{session: id, here: live.here, settled: true, report: report}
}

func (r *recovery) finish() (string, error) {
	j, from, to := r.j, r.from, r.to
	if err := from.stop(); err != nil {
		return "", err
	}
	errs := retireCopy(from.m, to.m, to.name, j.Session, from.transcript, j.Workspace, r.host.Exclude)
	note := ""
	if j.Kind == "push" {
		errs = append(errs, closeForwardsOn(r.remote, j.Session))
		if j.Tab != nil {
			errs = append(errs, recordTab(r.remote, j.Session, *j.Tab))
			note = r.follow()
		}
	} else {
		errs = append(errs, closeRecordedTab(r.remote, j.Session), closeSessionForwards(r.here.m, j.Session))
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
	if project, approved, err := readApproved(j.Workspace.Root); err == nil && approved {
		ports = project.Ports
	}
	_, notes := followMoved(r.here.m.With(ctx), forwardRecord{Session: j.Session, Project: baseName(j.Where.Root), Host: j.Host, RexSession: j.Tab.Session, Window: j.Tab.Window, Ports: ports}, j.Where.Group, r.host.ForwardAgent)
	return strings.Join(notes, "; ")
}

func followMoved(here sh.Machine, f forwardRecord, group string, agent bool) (followed bool, notes []string) {
	followed = true
	if path, err := store.SessionPath("forwards", f.Session, ".json"); err != nil {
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
	if to.procs == nil && j.Kind == "push" {
		if err := stopSession(r.remote, j.Session); err != nil {
			return "", err
		}
	}
	if j.Tab != nil {
		if err := (sh.Rex{Machine: r.remote}).Discard(*j.Tab); err != nil {
			return "", err
		}
	}
	errs := []error{retireTranscript(to.m, to.transcript, from.name)}
	if j.Kind == "push" {
		errs = append(errs, closeSessionForwards(r.here.m, j.Session))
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
		return fmt.Sprintf("it isn't running; move_session with session %s brings it here", r.j.Session)
	case c.here || r.j.Tab == nil:
		return "it's still open, in " + c.dir
	}
	return "it's open " + sh.Rex{Machine: r.remote}.Where(r.j.Where.Group) + ", and in the Claude apps through Remote Control"
}

func recoverBefore(id string, here bool) error {
	rec := recoverMove(id)
	if rec.report == "" || rec.settled && rec.here == here {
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
