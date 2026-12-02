package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/felitrejos/magi/remote/internal/sh"
	"github.com/felitrejos/magi/remote/internal/store"
)

const (
	prepareBudget = 80 * time.Second
	stopBudget    = 30 * time.Second
)

var launchBudget = 45 * time.Second

type Move struct {
	Kind        string
	HostName    string
	Host        Host
	Target      string
	TargetHost  Host
	Session     remoteSession
	Note        string
	Digest      string
	Preview     bool
	NoTab       bool
	Out         io.Writer
	Progress    func(step string)
	StillWanted func() error
	Retire      func() (int, error)
}

type Step struct {
	Name string
	Took time.Duration
}

type Result struct {
	Kind      string
	Session   string
	From, To  string
	Steps     []Step
	Where     string
	Tab       sh.Tab
	Link      string
	Notes     []error
	Ports     []int
	NewFolder string
	ToDir     string
}

func tabLabel(name string) string {
	return name + " · claude"
}

func (r *Result) note(err error) {
	if err != nil {
		r.Notes = append(r.Notes, err)
	}
}

func (r Result) Noted() string {
	notes := make([]string, len(r.Notes))
	for i, note := range r.Notes {
		notes[i] = flatten(note.Error())
	}
	return strings.Join(notes, "; ")
}

func (r Result) Summary() string {
	var total time.Duration
	parts := make([]string, len(r.Steps))
	for i, s := range r.Steps {
		total += s.Took
		parts[i] = fmt.Sprintf("%s %.1fs", s.Name, s.Took.Seconds())
	}
	return fmt.Sprintf("%.1fs (%s)", total.Seconds(), strings.Join(parts, ", "))
}

func (r Result) Report() string {
	msg := fmt.Sprintf("Moved session %s to %s in %s", store.ShortID(r.Session), r.To, r.Summary())
	switch r.Kind {
	case "pull":
		msg = fmt.Sprintf("Brought session %s back from %s to %s in %s", store.ShortID(r.Session), r.From, r.ToDir, r.Summary())
	case "relay":
		msg = fmt.Sprintf("Moved session %s from %s to %s in %s", store.ShortID(r.Session), r.From, r.To, r.Summary())
	}
	if r.Where != "" {
		msg += ". It's " + r.Where
	}
	if r.Link != "" {
		msg += ", and in the Claude apps at " + r.Link
	}
	if r.NewFolder != "" {
		msg += fmt.Sprintf(". %s didn't have the project yet, so it now lives at %s", r.To, r.NewFolder)
	}
	if len(r.Ports) > 0 {
		msg += fmt.Sprintf(". %s here now reaches it there", strings.Join(localhosts(r.Ports), ", "))
	}
	if len(r.Notes) > 0 {
		msg += ". Notes: " + r.Noted()
	}
	return msg + "."
}

type stepper struct {
	steps    []Step
	progress func(step string)
}

func (s *stepper) run(name string, fn func() error) error {
	if s.progress != nil {
		s.progress(name)
	}
	start := time.Now()
	err := fn()
	s.steps = append(s.steps, Step{name, time.Since(start)})
	if err != nil {
		return stepError{name, err}
	}
	return nil
}

type stepError struct {
	step string
	err  error
}

func (e stepError) Error() string {
	return e.step + ": " + e.err.Error()
}

func (e stepError) Unwrap() error {
	return e.err
}

func reason(err error) string {
	text := err.Error()
	if failed, ok := errors.AsType[stepError](err); ok {
		text = strings.Replace(text, failed.Error(), failed.err.Error(), 1)
	}
	return text
}

type direction struct {
	back     bool
	budget   time.Duration
	verb     string
	inspect  func(ctx context.Context) error
	stop     func() error
	syncRepo func() error
	land     func(sidecar string) error
}

type moveRun struct {
	Move
	direction
	parent     context.Context
	st         stepper
	res        Result
	local      *sh.Local
	remote     *sh.Remote
	target     *sh.Remote
	from, to   sh.Machine
	fromRoots  []string
	toRoots    []string
	ws         Workspace
	where      Placement
	toDir      string
	project    *Project
	followed   *forwardRecord
	status     string
	tab        sh.Tab
	list       Copy
	launchedAt time.Time
	stopped    bool
	j          *moveJournal
}

func (m Move) Run(parent context.Context) (Result, error) {
	r := &moveRun{Move: m, parent: parent, st: stepper{progress: m.Progress}, res: Result{Kind: m.Kind, Session: m.Session.ID}}
	switch m.Kind {
	case "pull":
		r.direction = r.pulling()
	case "relay":
		r.direction = r.relaying()
	default:
		r.direction = r.pushing()
	}
	err := r.run()
	r.res.Steps = r.st.steps
	if err != nil && r.stopped {
		err = r.reopen(err)
	}
	return r.res, err
}

func (r *moveRun) pushing() direction {
	return direction{
		budget:   prepareBudget,
		verb:     "Moving",
		inspect:  r.inspectPush,
		stop:     r.stopHere,
		syncRepo: func() error { return pushGit(r.local, r.remote, r.ws, r.where.Root) },
		land:     r.push,
	}
}

func (r *moveRun) pulling() direction {
	return direction{
		back:     true,
		budget:   pullBudget,
		verb:     "Bringing",
		inspect:  r.inspectPull,
		stop:     r.stopThere,
		syncRepo: func() error { return pullGit(r.remote, r.local, r.ws, r.where.Root) },
		land:     r.pull,
	}
}

func (r *moveRun) relaying() direction {
	return direction{
		back:     true,
		budget:   pullBudget,
		verb:     "Moving",
		inspect:  r.inspectRelay,
		stop:     r.stopThere,
		syncRepo: func() error { return relayGit(r.remote, r.target, r.ws, r.where.Root) },
		land:     r.relay,
	}
}

func ends[T any](back bool, local, remote T) (from, to T) {
	if back {
		return remote, local
	}
	return local, remote
}

func (r *moveRun) use(ctx context.Context) {
	r.local, r.remote = r.local.With(ctx).(*sh.Local), r.remote.With(ctx).(*sh.Remote)
	r.from, r.to = ends(r.back, sh.Machine(r.local), sh.Machine(r.remote))
	if r.target != nil {
		r.target = r.target.With(ctx).(*sh.Remote)
		r.to = r.target
	}
}

func (r *moveRun) toHost() Host {
	if r.Kind == "relay" {
		return r.TargetHost
	}
	return r.Host
}

func (r *moveRun) run() error {
	ctx, cancel := context.WithTimeout(r.parent, r.budget)
	defer cancel()
	if err := r.st.run("inspect", func() error { return r.inspect(ctx) }); err != nil {
		return err
	}
	if err := r.st.run("confirm", r.confirm); err != nil {
		return errors.Unwrap(err)
	}
	r.toDir = filepath.Join(r.where.Root, r.ws.Subdir)
	r.res.NewFolder, r.res.ToDir = r.where.NewFolder, r.toDir
	toTranscript, err := claudeTranscript(r.to.Home(), r.toDir, r.Session.ID)
	if err != nil {
		return err
	}
	r.j = &moveJournal{Session: r.Session.ID, Kind: r.Kind, From: r.res.From, To: r.res.To, Started: time.Now(), FromTranscript: r.Session.Transcript, ToTranscript: toTranscript, Workspace: r.ws, Where: r.where}
	if r.StillWanted != nil {
		if err := r.StillWanted(); err != nil {
			return err
		}
	}
	if r.back || r.Session.Live != nil {
		if err := r.j.at("stop"); err != nil {
			return err
		}
		if err := r.st.run("stop", r.stop); err != nil {
			return r.abandon(err)
		}
		r.stopped = r.Session.Live != nil
		ctx, cancel := context.WithTimeout(r.parent, r.budget)
		defer cancel()
		r.use(ctx)
		if err := r.st.run("recheck", r.recheck); err != nil {
			return r.abandon(err)
		}
		if err := r.confirm(); err != nil {
			return r.abandon(err)
		}
	}
	if r.j.Turns, err = turnsIn(r.from, r.Session.Transcript); err != nil {
		return r.abandon(err)
	}
	if r.Out != nil {
		fmt.Fprintln(r.Out, r.list)
	}
	if err := r.j.at("sync"); err != nil {
		return r.abandon(err)
	}
	if err := r.st.run("sync", func() error {
		return syncProject(r.from, r.to, r.ws, r.where, r.Host.Exclude, r.syncRepo)
	}); err != nil {
		return r.undo(err)
	}
	if err := r.j.at("transcript"); err != nil {
		return r.undo(err)
	}
	var sidecar string
	if err := r.st.run("transcript", func() (err error) {
		sidecar, err = moveTranscript(r.from, r.Session.Transcript, r.ws, r.to, r.where, r.toDir)
		return err
	}); err != nil {
		return r.undo(err)
	}
	switch r.Kind {
	case "push":
		r.project, err = approvedProject(r.local, r.ws.Root)
	case "pull":
		r.project, err = approvedProject(r.local, r.where.Root)
	}
	r.res.note(err)
	return r.land(sidecar)
}

func (r *moveRun) inspectPush(ctx context.Context) error {
	if err := r.connect(ctx); err != nil {
		return err
	}
	if err := r.plan(); err != nil {
		return err
	}
	return r.refuseRunningThere()
}

func (r *moveRun) refuseRunningThere() error {
	running, err := runningThere(r.to, r.Session.ID)
	if err != nil {
		return err
	}
	if running {
		return fmt.Errorf("session %s is already running on %s; close it there before moving it again", store.ShortID(r.Session.ID), r.res.To)
	}
	return nil
}

func (r *moveRun) inspectPull(ctx context.Context) error {
	if err := r.connect(ctx); err != nil {
		return err
	}
	r.followed = currentForward(r.Session.ID)
	if len(r.toRoots) == 0 {
		return errors.New("local_roots isn't set in magi's config, so magi doesn't know where projects go on this machine; call setup_machine with local_roots")
	}
	var err error
	if r.Session, err = findSession(r.from, r.Session.ID); err != nil {
		return err
	}
	w, err := readWanted(r.from, r.Session.ID)
	if err != nil {
		return err
	}
	r.Note, r.Digest = w.Note, cmp.Or(r.Digest, w.Digest)
	return r.plan()
}

func (r *moveRun) inspectRelay(ctx context.Context) error {
	if err := r.connect(ctx); err != nil {
		return err
	}
	r.followed = currentForward(r.Session.ID)
	var err error
	if r.Session, err = findSession(r.from, r.Session.ID); err != nil {
		return err
	}
	if err := r.plan(); err != nil {
		return err
	}
	return r.refuseRunningThere()
}

func (r *moveRun) connect(ctx context.Context) error {
	var err error
	if r.local, err = sh.NewLocal(ctx); err != nil {
		return err
	}
	if r.remote, err = newRemote(ctx, r.Host); err != nil {
		return err
	}
	r.res.From, r.res.To = ends(r.back, r.local.Name(), r.HostName)
	r.fromRoots, r.toRoots = ends(r.back, r.Host.LocalRoots, r.Host.Roots)
	if r.Kind == "relay" {
		if r.target, err = newRemote(ctx, r.TargetHost); err != nil {
			return err
		}
		r.res.To, r.toRoots = r.Target, r.TargetHost.Roots
	}
	r.use(ctx)
	return nil
}

func (r *moveRun) refuseNonTerminal() error {
	s := liveSession{SessionID: r.Session.ID}
	if r.Session.Live != nil {
		s = *r.Session.Live
	} else {
		out, err := sh.Run(r.from, sessionScript, "entrypoint", r.Session.Transcript)
		if err != nil {
			return err
		}
		s.Entrypoint = strings.TrimSpace(string(out))
	}
	if s.Entrypoint != "cli" {
		return notATerminalSession(sessionLabel(r.res.From, s))
	}
	return nil
}

func (r *moveRun) secretPatterns() []string {
	if r.Kind != "relay" {
		return r.Host.Secrets
	}
	return slices.DeleteFunc(slices.Clone(r.Host.Secrets), func(pattern string) bool { return !slices.Contains(r.TargetHost.Secrets, pattern) })
}

func (r *moveRun) plan() error {
	var err error
	if r.ws, err = sourceWorkspace(r.from, r.res.From, r.Session.Cwd, r.secretPatterns(), r.Host.Exclude); err != nil {
		return err
	}
	if err := refuseUntested(r.from, r.to); err != nil {
		return err
	}
	if err := r.refuseNonTerminal(); err != nil {
		return err
	}
	if r.where, err = place(r.to, r.ws, r.toRoots, groupOf(r.ws.MainRoot, r.fromRoots, r.from.Home()), r.Host.Exclude); err != nil {
		return err
	}
	if r.where.NewFolder == "" && r.ws.Git != nil {
		return checkoutAccepts(r.to, r.where.Root, r.ws)
	}
	return nil
}

func (r *moveRun) confirm() error {
	listed := r.Host
	if r.Kind == "relay" {
		listed.Secrets = slices.Concat(r.Host.Secrets, r.TargetHost.Secrets)
	}
	c, err := describeCopy(r.from, r.res.To, r.Session.ID, listed, r.ws, !r.back)
	if err != nil {
		return err
	}
	r.list = c
	if r.Preview {
		return needsYes{Copy: c}
	}
	return c.agreedTo(r.Digest)
}

func (r *moveRun) stopThere() error {
	wait, cancel := context.WithTimeout(r.parent, turnWait)
	defer cancel()
	return stopAtTurnEnd(r.remote.With(wait).(*sh.Remote), r.Session, r.Out)
}

func (r *moveRun) stopHere() error {
	ctx, cancel := context.WithTimeout(r.parent, stopBudget)
	defer cancel()
	local := r.local.With(ctx).(*sh.Local)
	s, err := findLocalSession(local, r.Session.ID)
	if err != nil {
		return err
	}
	if r.Session.Live = s.Live; s.Live == nil {
		return nil
	}
	_, err = sh.Run(local, sessionScript, "stop", strconv.Itoa(s.Live.PID), s.ID, s.Live.since(), local.Claude())
	if sh.ExitCode(err) == sh.ExitBusy {
		return busySession(s.ID)
	}
	return err
}

func (r *moveRun) recheck() error {
	var err error
	if r.ws, err = readWorkspace(r.from, r.Session.Cwd, r.secretPatterns(), r.Host.Exclude); err != nil {
		return err
	}
	r.j.Workspace = r.ws
	if r.Kind == "pull" {
		w, err := readWanted(r.from, r.Session.ID)
		if err != nil {
			return err
		}
		r.Note = w.Note
	}
	if r.ws.Git != nil || r.where.NewFolder != "" {
		return nil
	}
	return ourFolderUnchanged(r.to, r.where.Root, r.Host.Exclude)
}

func (r *moveRun) arrive(sidecar string) error {
	if err := r.open(sidecar); err != nil {
		return r.undo(err)
	}
	if err := r.j.at("finish"); err != nil {
		return r.undo(err)
	}
	r.finish()
	if err := r.parent.Err(); err != nil {
		return r.undo(fmt.Errorf("the handoff was interrupted: %w", err))
	}
	if err := r.j.at("retire"); err != nil {
		return r.undo(err)
	}
	return nil
}

func (r *moveRun) push(sidecar string) error {
	if err := r.arrive(sidecar); err != nil {
		return err
	}
	r.res.note(appendLog(r.logEntry()))
	retirer, err := r.Retire()
	if err != nil {
		return r.undo(fmt.Errorf("closing the session here failed, so the copy on %s was stopped: %w", r.HostName, err))
	}
	if retirer > 0 {
		r.j.Retirer = retirer
		r.res.note(r.j.at("retire"))
	}
	return nil
}

func (r *moveRun) pull(sidecar string) error {
	if err := r.j.at("retire"); err != nil {
		return r.undo(err)
	}
	r.res.note(closeSessionForwards(r.local, r.Session.ID))
	r.retireThere()
	if !r.NoTab {
		r.res.note(r.open(sidecar))
	}
	return nil
}

func (r *moveRun) relay(sidecar string) error {
	if err := r.arrive(sidecar); err != nil {
		return err
	}
	r.retireThere()
	return nil
}

func (r *moveRun) retireThere() {
	id := r.Session.ID
	r.res.note(appendLog(r.logEntry()))
	retired := retireCopy(r.from, r.to, r.res.To, id, r.Session.Transcript, r.ws, r.Host.Exclude)
	if err := closeRecordedTab(r.from, id); err != nil {
		retired = append(retired, fmt.Errorf("closing the session's old tab on %s failed: %w", r.HostName, err))
	}
	for _, err := range retired {
		r.res.note(err)
	}
	if errors.Join(retired...) == nil {
		r.res.note(forgetMove(id))
	}
}

func (r *moveRun) logEntry() logEntry {
	return logEntry{Time: time.Now(), Kind: r.Kind, Session: r.Session.ID, From: r.res.From, To: r.res.To, FromDir: r.Session.Cwd, ToDir: r.toDir}
}

func (r *moveRun) open(sidecar string) error {
	ctx, cancel := context.WithTimeout(r.parent, launchBudget)
	defer cancel()
	launcher := sh.Rex{Machine: r.to.With(ctx)}
	if err := r.st.run("launch", func() error { return r.launch(launcher, sidecar) }); err != nil {
		return err
	}
	if r.Kind != "pull" {
		r.j.Tab = &r.tab
		if err := r.j.at("launched"); err != nil {
			return err
		}
	}
	if r.project != nil {
		if err := r.st.run("panes", func() error { return startProject(launcher, r.tab, r.where.Root, r.status, r.project) }); err != nil {
			r.res.note(errors.Unwrap(err))
		}
	}
	return r.st.run("start", func() error {
		var err error
		if r.res.Link, err = waitForRemoteControl(launcher.Machine, r.Session.ID, r.launchedAt); err == nil {
			return nil
		}
		check, cancel := context.WithTimeout(context.Background(), cleanupBudget)
		defer cancel()
		if trusted, trustErr := isTrusted(r.to.With(check), r.toDir); trustErr == nil && !trusted {
			return fmt.Errorf("%w: the new session was waiting for you to trust %s; accept that there", err, r.toDir)
		}
		return err
	})
}

func (r *moveRun) launch(launcher sh.Rex, sidecar string) error {
	m := launcher.Machine
	var err error
	if r.launchedAt, err = clock(m); err != nil {
		return err
	}
	projectNote := ""
	if r.project != nil {
		if r.status, err = prepareSetupStatus(m, r.Session.ID); err != nil {
			return err
		}
		projectNote = projectPrompt(r.project, r.status)
	}
	name := baseName(r.where.Root)
	prompt := handoffPrompt(Prompt{From: r.res.From, To: r.res.To, OldDir: r.Session.Cwd, NewDir: r.toDir, Git: r.ws.Git != nil, Note: r.Note, Sidecar: sidecar, Project: projectNote})
	r.res.note(carryTrust(r.from, m, r.Session.Cwd, r.toDir))
	r.res.note(clearMoved(m, r.Session.ID))
	if r.tab, err = launcher.Start(r.where.Group, tabLabel(name), r.toDir, resumeCommand(m.Claude(), r.Session.ID, name, prompt), true); err != nil {
		return err
	}
	r.res.Tab = r.tab
	if err := recordTab(m, r.Session.ID, r.tab); err != nil {
		r.res.note(fmt.Errorf("recording the new tab failed: %w", err))
	}
	r.res.Where = "running " + launcher.Where(r.where.Group)
	shown, err := launcher.Show(r.tab)
	if err != nil {
		r.res.note(fmt.Errorf("showing the new tab failed: %w", err))
	}
	if len(shown) > 0 {
		r.res.Where = "open in " + strings.Join(shown, ", ")
	}
	return nil
}

func (r *moveRun) finish() {
	finish, cancel := context.WithTimeout(context.Background(), finishBudget)
	defer cancel()
	var ports []int
	switch {
	case r.project != nil:
		ports = r.project.Ports
	case r.followed != nil:
		ports = r.followed.Ports
	}
	if r.Kind == "push" {
		if err := settle(r.local.With(finish), r.ws, r.Host.Exclude); err != nil {
			r.res.note(fmt.Errorf("marking this checkout as handed off failed, so handing the session back here will need a clean checkout: %w", err))
		}
	} else {
		r.res.note(closeSessionForwards(r.local.With(finish), r.Session.ID))
	}
	r.res.note(closeForwardsOn(r.to.With(finish), r.Session.ID))
	var (
		followed bool
		notes    []string
	)
	r.st.run("ports", func() error {
		followed, notes = followMoved(r.local.With(finish), forwardRecord{Session: r.Session.ID, Project: baseName(r.where.Root), Host: r.res.To, RexSession: r.tab.Session, Window: r.tab.Window, Ports: ports}, r.where.Group, r.toHost().ForwardAgent)
		return nil
	})
	for _, note := range notes {
		r.res.note(errors.New(note))
	}
	if followed {
		r.res.Ports = ports
	}
}

func (r *moveRun) abandon(err error) error {
	if journaled(r.Session.ID) {
		return errors.Join(err, forgetMove(r.Session.ID))
	}
	return err
}

func (r *moveRun) undo(err error) error {
	cleanup, cancel := context.WithTimeout(context.Background(), cleanupBudget)
	defer cancel()
	return r.j.recovery(r.local.With(cleanup), r.from.With(cleanup), r.to.With(cleanup), r.Host.Exclude, r.toHost().ForwardAgent).giveBack(err)
}

func (r *moveRun) reopen(err error) error {
	where := "here"
	if r.back {
		where = "on " + r.HostName
	}
	if journaled(r.Session.ID) {
		return fmt.Errorf("%w. The session is stopped %s, and magi settles it on its own; status says where it carries on", err, where)
	}
	ctx, cancel := context.WithTimeout(context.Background(), cleanupBudget)
	defer cancel()
	name := baseName(r.Session.Cwd)
	command := resumeCommand(r.from.Claude(), r.Session.ID, name, fmt.Sprintf("[magi] %s this session to %s failed (%v), so this session carries on here.", r.verb, r.res.To, err))
	group := groupOf(r.Session.Cwd, r.fromRoots, r.from.Home())
	tab, openErr := (sh.Rex{Machine: r.from.With(ctx)}).Start(group, tabLabel(name), r.Session.Cwd, command, false)
	if openErr != nil {
		return fmt.Errorf("%w. The session is stopped %s, and reopening it failed (%v); the user can resume it in %s", err, where, openErr, r.Session.Cwd)
	}
	if f := r.followed; f != nil {
		f.RexSession, f.Window = tab.Session, tab.Window
		if _, notes := followMoved(r.local.With(ctx), *f, group, r.Host.ForwardAgent); len(notes) > 0 {
			return fmt.Errorf("%w. The session was stopped for the move, so magi reopened it %s in a Rex tab, but %s", err, where, strings.Join(notes, "; "))
		}
	}
	return fmt.Errorf("%w. The session was stopped for the move, so magi reopened it %s in a Rex tab", err, where)
}

func recordTab(m sh.Machine, sessionID string, tab sh.Tab) error {
	_, err := sh.Run(m, `mkdir -p "$HOME/.magi/tabs" && printf '%s\n%s\n%s\n' "$2" "$3" "$4" > "$HOME/.magi/tabs/$1"`, sessionID, tab.Session, tab.Window, strconv.FormatBool(tab.SessionCreated))
	return err
}

func closeRecordedTab(r sh.Machine, sessionID string) error {
	out, err := sh.Run(r, `f="$HOME/.magi/tabs/$1"; if [ -f "$f" ]; then cat "$f"; rm -f "$f"; fi`, sessionID)
	if err != nil || len(out) == 0 {
		return err
	}
	ids := strings.Fields(string(out))
	if len(ids) < 2 {
		return fmt.Errorf("unexpected tab record for session %s on %s", sessionID, r.Name())
	}
	return sh.Rex{Machine: r}.Discard(sh.Tab{Session: ids[0], Window: ids[1], SessionCreated: len(ids) > 2 && ids[2] == "true"})
}
