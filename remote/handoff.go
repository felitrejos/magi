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

	"github.com/felitrejos/magi/remote/internal/harness"
	"github.com/felitrejos/magi/remote/internal/sh"
	"github.com/felitrejos/magi/remote/internal/store"
)

const (
	prepareBudget = 80 * time.Second
	stopBudget    = 45 * time.Second
	pullBudget    = 3 * time.Minute
)

var (
	launchBudget = 45 * time.Second
	turnWait     = 30 * time.Minute
	turnEndPoll  = 2 * time.Second
)

type Move struct {
	Kind        string
	HostName    string
	Host        Host
	Target      string
	TargetHost  Host
	Session     harness.Found
	Note        string
	Digest      string
	Preview     bool
	Out         io.Writer
	Progress    func(step string)
	Since       int64
	StillWanted func() error
	RetirePID   int
	KeptAgent   string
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

func tabLabel(name string, h harness.Agent) string {
	return name + " · " + h.Name()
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

type end struct {
	name string
	host *Host
}

func (e end) here() bool {
	return e.host == nil
}

type moveRun struct {
	Move
	source      end
	destination end
	parent      context.Context
	st          stepper
	res         Result
	local       *sh.Local
	from, to    sh.Machine
	fromRoots   []string
	toRoots     []string
	ws          Workspace
	where       Placement
	toDir       string
	project     *Project
	followed    *forwardRecord
	status      string
	tab         sh.Tab
	list        Copy
	mover       harness.Mover
	launchedAt  time.Time
	stopped     bool
	j           *moveJournal
}

func (m Move) Run(parent context.Context) (Result, error) {
	r := &moveRun{Move: m, parent: parent, st: stepper{progress: m.Progress}, res: Result{Kind: m.Kind, Session: m.Session.ID}}
	switch m.Kind {
	case "pull":
		r.source = end{m.HostName, &r.Host}
	case "relay":
		r.source, r.destination = end{m.HostName, &r.Host}, end{m.Target, &r.TargetHost}
	default:
		r.destination = end{m.HostName, &r.Host}
	}
	err := r.run()
	r.res.Steps = r.st.steps
	if err != nil && r.stopped {
		err = r.reopen(err)
	}
	return r.res, err
}

func (r *moveRun) budget() time.Duration {
	if r.source.here() {
		return prepareBudget
	}
	return pullBudget
}

func (r *moveRun) stop() error {
	var stopped bool
	var err error
	if r.source.here() {
		stopped, err = r.stopHere()
	} else {
		stopped, err = r.stopThere()
	}
	r.stopped = stopped
	return err
}

func (r *moveRun) syncRepo() error {
	return sendGit(r.from, r.to, r.ws, r.where.Root, "apply")
}

func (r *moveRun) land(sidecar string) error {
	switch {
	case r.source.here():
		return r.push(sidecar)
	case r.destination.here():
		return r.pull(sidecar)
	}
	return r.relay(sidecar)
}

func (r *moveRun) use(ctx context.Context) {
	r.local, r.from, r.to = r.local.With(ctx).(*sh.Local), r.from.With(ctx), r.to.With(ctx)
}

func (r *moveRun) hosts() []Host {
	var hosts []Host
	for _, e := range []end{r.source, r.destination} {
		if !e.here() {
			hosts = append(hosts, *e.host)
		}
	}
	return hosts
}

func (r *moveRun) forwardAgent() bool {
	return !r.destination.here() && r.destination.host.ForwardAgent && r.KeptAgent == ""
}

func (r *moveRun) run() error {
	ctx, cancel := context.WithTimeout(r.parent, r.budget())
	defer cancel()
	if err := r.st.run("inspect", func() error { return r.inspect(ctx) }); err != nil {
		return errors.Unwrap(err)
	}
	if err := r.st.run("confirm", r.confirm); err != nil {
		return errors.Unwrap(err)
	}
	r.toDir = filepath.Join(r.where.Root, r.ws.Subdir)
	r.res.NewFolder, r.res.ToDir = r.where.NewFolder, r.toDir
	toTranscript, err := r.mover.HistoryPath(r.from, r.to, r.Session, r.toDir)
	if err != nil {
		return err
	}
	r.j = &moveJournal{Session: r.Session.ID, Harness: r.mover.Name(), Kind: r.Kind, From: r.res.From, To: r.res.To, Started: time.Now(), FromTranscript: r.Session.History, ToTranscript: toTranscript, Workspace: r.ws, Where: r.where, KeptAgent: r.KeptAgent}
	if r.StillWanted != nil {
		if err := r.StillWanted(); err != nil {
			return err
		}
	}
	if !r.source.here() || r.Session.Live != nil {
		if err := r.j.at("stop"); err != nil {
			return err
		}
		if err := r.st.run("stop", r.stop); err != nil {
			return r.abandon(err)
		}
		ctx, cancel := context.WithTimeout(r.parent, r.budget())
		defer cancel()
		r.use(ctx)
		if err := r.st.run("recheck", r.recheck); err != nil {
			return r.abandon(err)
		}
		if err := r.confirm(); err != nil {
			return r.abandon(err)
		}
	}
	if r.j.Turns, err = r.mover.Turns(r.from, r.Session.History); err != nil {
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
		sidecar, err = r.mover.CopyHistory(r.from, &r.Session, r.ws.MainRoot, r.to, r.where.Root, r.toDir)
		return err
	}); err != nil {
		return r.undo(err)
	}
	switch {
	case r.source.here():
		r.project, err = approvedProject(r.local, r.ws.Root)
	case r.destination.here():
		r.project, err = approvedProject(r.local, r.where.Root)
	}
	r.res.note(err)
	return r.land(sidecar)
}

func (r *moveRun) inspect(ctx context.Context) error {
	var err error
	if r.local, err = sh.NewLocal(ctx); err != nil {
		return err
	}
	if r.destination.here() && len(r.Host.LocalRoots) == 0 {
		return errors.New("local_roots isn't set in magi's config, so magi doesn't know where projects go on this machine; call setup_machine with local_roots")
	}
	if r.from, r.res.From, r.fromRoots, err = r.reach(ctx, r.source); err != nil {
		return err
	}
	switch {
	case !r.source.here():
		r.followed = currentForward(r.Session.ID)
		if r.Session, err = findSession(r.from, r.Session.ID); err != nil {
			return err
		}
	case r.Session.History == "":
		if r.Session, err = findLocalSession(r.local, r.Session.ID); err != nil {
			return err
		}
	}
	if r.mover, err = agentAs[harness.Mover](r.Session.Harness); err != nil {
		return err
	}
	if err := r.refuseUnmovable(); err != nil {
		return err
	}
	if r.to, r.res.To, r.toRoots, err = r.reach(ctx, r.destination); err != nil {
		return err
	}
	if r.KeptAgent == "" && !r.mover.Traits().SessionEnv {
		r.KeptAgent = fmt.Sprintf("magi doesn't forward this machine's SSH agent to %s for this session, since %s runs it in a background server shared with other sessions", r.res.To, r.mover.Product())
	}
	if r.destination.here() {
		w, err := readWanted(r.from, r.Session.ID)
		if err != nil {
			return err
		}
		r.Note, r.Digest = w.Note, cmp.Or(r.Digest, w.Digest)
	}
	if err := r.plan(); err != nil {
		return err
	}
	return r.refuseRunningThere()
}

func (r *moveRun) refuseRunningThere() error {
	running, err := r.mover.RunningThere(r.to, r.Session.ID)
	if err != nil {
		return err
	}
	if running {
		return fmt.Errorf("session %s is already running on %s; close it there before moving it again", store.ShortID(r.Session.ID), r.res.To)
	}
	return nil
}

func (r *moveRun) reach(ctx context.Context, e end) (m sh.Machine, name string, roots []string, err error) {
	if e.here() {
		return r.local, r.local.Name(), r.Host.LocalRoots, nil
	}
	if m, err = newRemote(ctx, *e.host); err != nil {
		return nil, "", nil, err
	}
	return m, e.name, e.host.Roots, nil
}

func (r *moveRun) refuseUnmovable() error {
	reason, err := r.mover.Refusal(r.from, r.Session)
	if err != nil || reason == "" {
		return err
	}
	s := harness.Session{ID: r.Session.ID, Cwd: r.Session.Cwd}
	if r.Session.Live != nil {
		s = *r.Session.Live
	}
	return refused(sessionLabel(r.res.From, s), reason)
}

func (r *moveRun) secretPatterns() []string {
	hosts := r.hosts()
	return slices.DeleteFunc(slices.Clone(hosts[0].Secrets), func(pattern string) bool {
		return slices.ContainsFunc(hosts, func(h Host) bool { return !slices.Contains(h.Secrets, pattern) })
	})
}

func (r *moveRun) plan() error {
	var err error
	if r.ws, err = sourceWorkspace(r.from, r.res.From, r.Session.Cwd, r.secretPatterns(), r.Host.Exclude); err != nil {
		return err
	}
	if err := refuseUntested(r.mover, r.from, r.to); err != nil {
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
	listed.Secrets = nil
	for _, h := range r.hosts() {
		listed.Secrets = append(listed.Secrets, h.Secrets...)
	}
	c, err := describeCopy(r.from, r.res.To, r.Session.ID, listed, r.ws, r.source.here(), r.mover.Traits().KeepsMemory)
	if err != nil {
		return err
	}
	r.list = c
	if r.Preview {
		return needsYes{Copy: c}
	}
	return c.agreedTo(r.Digest)
}

func (r *moveRun) stopThere() (bool, error) {
	wait, cancel := context.WithTimeout(r.parent, turnWait)
	defer cancel()
	return stopAtTurnEnd(r.mover, r.from.With(wait), r.Session, r.Since, r.StillWanted, r.Out)
}

func stopAtTurnEnd(mover harness.Mover, r sh.Machine, s harness.Found, since int64, stillWanted func() error, out io.Writer) (stopped bool, err error) {
	told := false
	for {
		if stillWanted != nil {
			if err := stillWanted(); err != nil {
				return false, err
			}
		}
		if since != 0 {
			f, err := findSession(r, s.ID)
			if err != nil {
				return false, err
			}
			if _, err := turnEnded(f, since); err != nil {
				return false, err
			}
			s.Live = f.Live
		}
		if s.Live == nil {
			return false, nil
		}
		stopped, err := mover.StopIfIdle(r, *s.Live)
		if !errors.Is(err, harness.ErrBusy) {
			return stopped, err
		}
		if !told && out != nil {
			fmt.Fprintf(out, "Waiting for the session on %s to finish its turn...\n", r.Name())
			told = true
		}
		select {
		case <-r.Context().Done():
			return false, fmt.Errorf("the session on %s was still busy", r.Name())
		case <-time.After(turnEndPoll):
		}
	}
}

func (r *moveRun) stopHere() (bool, error) {
	ctx, cancel := context.WithTimeout(r.parent, stopBudget)
	defer cancel()
	local := r.local.With(ctx).(*sh.Local)
	s, err := findLocalSession(local, r.Session.ID)
	if err != nil {
		return false, err
	}
	if r.Since != 0 {
		if _, err := turnEnded(s, r.Since); err != nil {
			return false, err
		}
	}
	if r.Session.Live = s.Live; s.Live == nil {
		return false, nil
	}
	stopped, err := r.mover.StopIfIdle(local, *s.Live)
	if errors.Is(err, harness.ErrBusy) {
		return false, busySession(s.ID)
	}
	return stopped, err
}

func (r *moveRun) recheck() error {
	var err error
	if r.ws, err = readWorkspace(r.from, r.Session.Cwd, r.secretPatterns(), r.Host.Exclude); err != nil {
		return err
	}
	r.j.Workspace = r.ws
	if r.destination.here() {
		w, err := readWanted(r.from, r.Session.ID)
		if err != nil {
			return err
		}
		if w.To != "" {
			r.Note = w.Note
		}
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
	retirer, err := r.retireHere()
	if err != nil {
		return r.undo(fmt.Errorf("closing the session here failed, so the copy on %s was stopped: %w", r.res.To, err))
	}
	r.res.note(appendLog(r.logEntry()))
	if retirer > 0 {
		r.j.Retirer = retirer
		r.res.note(r.j.at("retire"))
	}
	return nil
}

func (r *moveRun) retireHere() (int, error) {
	finish, cancel := context.WithTimeout(context.Background(), finishBudget)
	defer cancel()
	return retire(r.mover, r.local.With(finish), r.res.To, r.Session, r.RetirePID)
}

func (r *moveRun) pull(sidecar string) error {
	if err := r.j.at("retire"); err != nil {
		return r.undo(err)
	}
	if err := r.retireThere(); err != nil {
		return r.undo(err)
	}
	r.res.note(closeSessionForwards(r.local, r.Session.ID))
	r.res.note(r.open(sidecar))
	return nil
}

func (r *moveRun) relay(sidecar string) error {
	if err := r.arrive(sidecar); err != nil {
		return err
	}
	if err := r.retireThere(); err != nil {
		return r.undo(err)
	}
	return nil
}

func (r *moveRun) retireThere() error {
	id := r.Session.ID
	retired := retireCopy(r.mover, r.from, r.to, r.res.To, r.Session, r.ws, r.Host.Exclude)
	if i := slices.IndexFunc(retired, func(err error) bool { return errors.Is(err, harness.ErrResumed) }); i >= 0 {
		return retired[i]
	}
	r.res.note(appendLog(r.logEntry()))
	if err := closeRecordedTab(r.from, id); err != nil {
		retired = append(retired, fmt.Errorf("closing the session's old tab on %s failed: %w", r.res.From, err))
	}
	for _, err := range retired {
		r.res.note(err)
	}
	if errors.Join(retired...) == nil {
		r.res.note(forgetMove(id))
	}
	return nil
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
	if !r.destination.here() {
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
		if r.res.Link, err = r.mover.WaitStarted(launcher.Machine, r.Session.ID, r.launchedAt); err == nil {
			return nil
		}
		check, cancel := context.WithTimeout(context.Background(), cleanupBudget)
		defer cancel()
		if trusted, trustErr := r.mover.Trusted(r.to.With(check), r.toDir); trustErr == nil && !trusted {
			return fmt.Errorf("%w: the new session was waiting for you to trust %s; accept that there", err, r.toDir)
		}
		if r.mover.Traits().AsksToTrustHooks {
			return fmt.Errorf("%w; the new session may be asking in its tab to review Rex's hook, which the user answers there", err)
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
	prompt := handoffPrompt(Prompt{From: r.res.From, To: r.res.To, OldDir: r.Session.Cwd, NewDir: r.toDir, Git: r.ws.Git != nil, Memory: r.mover.Traits().KeepsMemory, Note: r.Note, Sidecar: sidecar, Project: projectNote})
	r.res.note(carryTrust(r.mover, r.from, m, r.Session.Cwd, r.toDir))
	r.res.note(r.mover.CarryName(m, r.Session))
	r.res.note(clearMoved(m, r.Session.ID))
	if r.tab, err = launcher.Start(r.where.Group, tabLabel(name, r.mover), r.toDir, r.mover.Resume(m, r.Session.ID, name, r.toDir, prompt), true); err != nil {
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
	if r.source.here() {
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
		followed, notes = followMoved(r.local.With(finish), forwardRecord{Session: r.Session.ID, Project: baseName(r.where.Root), Host: r.res.To, RexSession: r.tab.Session, Window: r.tab.Window, Ports: ports}, r.where.Group, r.forwardAgent())
		return nil
	})
	if !r.destination.here() && r.destination.host.ForwardAgent && r.KeptAgent != "" {
		notes = append(notes, r.KeptAgent)
	}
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
	return r.j.recovery(r.mover, r.local.With(cleanup), r.from.With(cleanup), r.to.With(cleanup), r.Host.Exclude, r.forwardAgent()).giveBack(err)
}

func (r *moveRun) reopen(err error) error {
	where := "here"
	if !r.source.here() {
		where = "on " + r.res.From
	}
	if journaled(r.Session.ID) {
		return fmt.Errorf("%w. The session is stopped %s, and magi settles it on its own; status says where it carries on", err, where)
	}
	ctx, cancel := context.WithTimeout(context.Background(), cleanupBudget)
	defer cancel()
	from := r.from.With(ctx)
	openErr := r.mover.Unretire(from, r.Session, r.res.To)
	var running bool
	if openErr == nil {
		running, openErr = r.mover.RunningThere(from, r.Session.ID)
	}
	if running {
		return fmt.Errorf("%w. The session runs %s again, so magi left it as it is", err, where)
	}
	group := groupOf(r.Session.Cwd, r.fromRoots, r.from.Home())
	var tab sh.Tab
	if openErr == nil {
		tab, openErr = r.resumeSource(from, group, err)
	}
	if openErr != nil {
		return fmt.Errorf("%w. The session is stopped %s, and reopening it failed (%v); the user can resume it in %s", err, where, openErr, r.Session.Cwd)
	}
	if f := r.followed; f != nil {
		f.RexSession, f.Window = tab.Session, tab.Window
		if _, notes := followMoved(r.local.With(ctx), *f, group, r.Host.ForwardAgent && r.KeptAgent == ""); len(notes) > 0 {
			return fmt.Errorf("%w. The session was stopped for the move, so magi reopened it %s in a Rex tab, but %s", err, where, strings.Join(notes, "; "))
		}
	}
	return fmt.Errorf("%w. The session was stopped for the move, so magi reopened it %s in a Rex tab", err, where)
}

func (r *moveRun) resumeSource(from sh.Machine, group string, cause error) (sh.Tab, error) {
	name := baseName(r.Session.Cwd)
	command := r.mover.Resume(from, r.Session.ID, name, r.Session.Cwd, fmt.Sprintf("[magi] Moving this session to %s failed (%v), so this session carries on here.", r.res.To, cause))
	return sh.Rex{Machine: from}.Start(group, tabLabel(name, r.mover), r.Session.Cwd, command, false)
}

func recordTab(m sh.Machine, sessionID string, tab sh.Tab) error {
	_, err := sh.Run(m, `mkdir -p "$HOME/.magi/tabs" && printf '%s\n%s\n%s\n' "$2" "$3" "$4" > "$HOME/.magi/tabs/$1" && printf '%s %s %s\n' "$2" "$3" "$5" > "$HOME/.magi/tabs/$1.block"`, sessionID, tab.Session, tab.Window, strconv.FormatBool(tab.SessionCreated), tab.Block)
	return err
}

func closeRecordedTab(r sh.Machine, sessionID string) error {
	out, err := sh.Run(r, `f="$HOME/.magi/tabs/$1"; if [ -f "$f" ]; then cat "$f"; rm -f "$f" "$f.block"; fi`, sessionID)
	if err != nil || len(out) == 0 {
		return err
	}
	ids := strings.Fields(string(out))
	if len(ids) != 3 {
		return fmt.Errorf("unexpected tab record for session %s on %s", sessionID, r.Name())
	}
	return sh.Rex{Machine: r}.Discard(sh.Tab{Session: ids[0], Window: ids[1], SessionCreated: ids[2] == "true"})
}

func carryTrust(h harness.Mover, from, to sh.Machine, fromDir, toDir string) error {
	if trusted, err := h.Trusted(from, fromDir); err != nil || !trusted {
		return err
	}
	if trusted, err := h.Trusted(to, toDir); err != nil || trusted {
		return err
	}
	if err := h.Trust(to, toDir); err != nil {
		return fmt.Errorf("marking %s trusted there failed, so %s may ask you to trust it first: %w", toDir, h.Product(), err)
	}
	return nil
}
