package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/felitrejos/magi/remote/internal/harness"
	"github.com/felitrejos/magi/remote/internal/store"
)

const (
	requestTTL  = 2 * time.Minute
	requestSize = 4096
	movesKept   = time.Minute
)

var requestEvery = time.Second

var digestPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

var (
	errCancelled  = errors.New("the move was cancelled")
	errRestarting = errors.New("magi's watcher restarted")
)

type request struct {
	V       int       `json:"v"`
	ID      string    `json:"id"`
	Kind    string    `json:"kind"`
	Session string    `json:"session"`
	From    string    `json:"from"`
	To      string    `json:"to"`
	PID     int       `json:"pid"`
	Created time.Time `json:"created"`
	Digest  string    `json:"digest,omitempty"`
}

type moveEntry struct {
	Request  string    `json:"request"`
	Session  string    `json:"session"`
	From     string    `json:"from"`
	To       string    `json:"to"`
	State    string    `json:"state"`
	Step     string    `json:"step,omitempty"`
	List     *Copy     `json:"list,omitempty"`
	Digest   string    `json:"digest,omitempty"`
	Error    string    `json:"error,omitempty"`
	Finished time.Time `json:"finished,omitzero"`
}

type appMoves struct {
	Moves []moveEntry `json:"moves"`
}

type claim struct {
	at      time.Time
	running bool
}

type requests struct {
	here     string
	machines []string
	logger   *log.Logger
	mu       sync.Mutex
	claims   map[string]*claim
	stuck    map[string]bool
	seeded   bool
	moves    []moveEntry
	said     string
	moving   sync.Mutex
}

func followRequests(q *requests) {
	if err := q.restore(); err != nil {
		q.logger.Printf("app: reading the app's moves failed: %v", err)
	}
	for range time.Tick(requestEvery) {
		q.poll()
	}
}

func withRequests(fn func(dir, taken *os.Root) error) error {
	home, err := store.Dir("")
	if err != nil {
		return err
	}
	magi, err := os.OpenRoot(home)
	if err != nil {
		return err
	}
	defer magi.Close()
	dir, err := privateDir(magi, "requests")
	if err != nil {
		return err
	}
	defer dir.Close()
	if err := dir.Mkdir("taken", 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	taken, err := privateDir(dir, "taken")
	if err != nil {
		return err
	}
	defer taken.Close()
	return fn(dir, taken)
}

func privateDir(parent *os.Root, name string) (*os.Root, error) {
	before, err := parent.Lstat(name)
	if err := private(before, err, fs.ModeDir); err != nil {
		return nil, fmt.Errorf("the %s folder %w", name, err)
	}
	dir, err := parent.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	if after, err := dir.Stat("."); err != nil || !os.SameFile(before, after) {
		dir.Close()
		return nil, fmt.Errorf("the %s folder changed while it was opened", name)
	}
	return dir, nil
}

func private(info fs.FileInfo, err error, kind fs.FileMode) error {
	switch {
	case err != nil:
		return err
	case info.Mode().Type() != kind:
		return errors.New("is a link or another kind of file")
	case info.Sys().(*syscall.Stat_t).Uid != uint32(os.Getuid()):
		return errors.New("isn't owned by this user")
	case info.Mode().Perm()&0o077 != 0:
		return errors.New("can be read or written by other users")
	}
	return nil
}

func (q *requests) poll() {
	err := withRequests(func(dir, taken *os.Root) error {
		if err := q.seed(taken); err != nil {
			return err
		}
		q.sweep(taken)
		ids, err := requestIDs(dir)
		for _, id := range ids {
			if !taking.enter() {
				break
			}
			if !q.claim(dir, taken, id) {
				taking.leave()
			}
		}
		return err
	})
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	said := ""
	if err != nil {
		said = err.Error()
	}
	if said != q.said && said != "" {
		q.logger.Printf("app: the requests can't be read: %s", flatten(said))
	}
	q.said = said
}

func requestIDs(dir *os.Root) ([]string, error) {
	f, err := dir.Open(".")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	entries, err := f.ReadDir(-1)
	var ids []string
	for _, e := range entries {
		if id, ok := strings.CutSuffix(e.Name(), ".json"); ok && store.SessionIDPattern.MatchString(id) {
			ids = append(ids, id)
		}
	}
	return ids, err
}

func (q *requests) seed(taken *os.Root) error {
	if q.seeded {
		return nil
	}
	ids, err := requestIDs(taken)
	if err != nil {
		return err
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, id := range ids {
		if q.claims[id] == nil {
			q.claims[id] = &claim{at: time.Now()}
		}
	}
	q.seeded = true
	return nil
}

func (q *requests) sweep(taken *os.Root) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for id, c := range q.claims {
		if c.running || time.Since(c.at) <= requestTTL {
			continue
		}
		if info, err := taken.Lstat(id + ".json"); err == nil && info.Mode().IsRegular() {
			taken.Remove(id + ".json")
		}
		delete(q.claims, id)
	}
}

func (q *requests) claim(dir, taken *os.Root, id string) (started bool) {
	q.mu.Lock()
	_, seen := q.claims[id]
	if !seen {
		q.claims[id] = &claim{at: time.Now(), running: true}
	}
	q.mu.Unlock()
	if seen {
		dir.Remove(id + ".json")
		q.logger.Printf("app: request %s was taken before, so it was removed", store.ShortID(id))
		return false
	}
	err := dir.Rename(id+".json", "taken/"+id+".json")
	q.mu.Lock()
	first := !q.stuck[id]
	missing := errors.Is(err, fs.ErrNotExist)
	if err != nil {
		delete(q.claims, id)
	}
	if err != nil && !missing {
		if q.stuck == nil {
			q.stuck = map[string]bool{}
		}
		q.stuck[id] = true
	} else {
		delete(q.stuck, id)
	}
	q.mu.Unlock()
	if err != nil {
		if first && !missing {
			q.logger.Printf("app: taking request %s failed, so it stays for the next try: %v", store.ShortID(id), err)
		}
		return false
	}
	req, err := q.readRequest(taken, id)
	if err != nil {
		taken.Remove(id + ".json")
		q.logger.Printf("app: request %s refused: %v", store.ShortID(id), err)
		q.report(moveEntry{Request: id, State: "failed", Error: err.Error(), Finished: time.Now()})
		q.done(id)
		return false
	}
	go q.handle(req)
	return true
}

func (q *requests) done(id string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.claims[id].running = false
}

func (q *requests) readRequest(taken *os.Root, id string) (request, error) {
	var req request
	now := time.Now()
	before, err := taken.Lstat(id + ".json")
	if err := private(before, err, 0); err != nil {
		return req, fmt.Errorf("the request %w", err)
	}
	f, err := taken.OpenFile(id+".json", os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return req, errors.New("the request can't be opened")
	}
	defer f.Close()
	if after, err := f.Stat(); err != nil || !os.SameFile(before, after) {
		return req, errors.New("the request changed while it was opened")
	}
	data, err := io.ReadAll(io.LimitReader(f, requestSize+1))
	if err != nil {
		return req, errors.New("the request can't be read")
	}
	if len(data) > requestSize {
		return req, fmt.Errorf("the request is larger than %d bytes", requestSize)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return req, errors.New("the request isn't JSON with only the fields magi reads")
	}
	if _, err := dec.Token(); err != io.EOF {
		return req, errors.New("the request has more after its JSON")
	}
	switch {
	case req.V != 1:
		return req, errors.New("the request isn't version 1, the one this magi reads")
	case req.ID != id:
		return req, errors.New("the request's id isn't its file name")
	case req.Kind != "preview" && req.Kind != "move":
		return req, errors.New("the request is neither a preview nor a move")
	case !store.SessionIDPattern.MatchString(req.Session):
		return req, errors.New("the request's session isn't a session id")
	case !slices.Contains(q.machines, req.From) || !slices.Contains(q.machines, req.To):
		return req, errors.New("the request names a machine magi doesn't know")
	case req.From == req.To:
		return req, errors.New("the request moves a session to the machine it's on")
	case now.Sub(req.Created) > requestTTL:
		return req, errors.New("the request is too old")
	case req.Created.After(now):
		return req, errors.New("the request was written in the future")
	case req.PID <= 0 || syscall.Kill(req.PID, 0) != nil:
		return req, errors.New("the app that asked isn't running")
	case req.Kind == "move" && !digestPattern.MatchString(req.Digest):
		return req, errors.New("a move needs the digest of the list the user said yes to")
	case req.Kind == "preview" && req.Digest != "":
		return req, errors.New("a preview takes no digest")
	}
	return req, nil
}

func (q *requests) handle(req request) {
	defer taking.leave()
	defer q.done(req.ID)
	e := moveEntry{Request: req.ID, Session: req.Session, From: req.From, To: req.To, State: "checking"}
	q.report(e)
	err := q.run(req, &e)
	yes, asks := errors.AsType[needsYes](err)
	_, busy := errors.AsType[busySession](err)
	switch {
	case asks:
		e.State, e.List, e.Digest = "confirm", &yes.Copy, yes.Copy.Digest()
		if yes.changed {
			e.Error = err.Error()
		}
	case err == nil:
		e.State = "moved"
	case errors.Is(err, errCancelled):
		e.State = "cancelled"
	case busy:
		e.State, e.Error = "failed", startedTurnInGap
	default:
		e.State, e.Error = "failed", reason(err)
	}
	e.Step, e.Finished = "", time.Now()
	q.report(e)
}

func (q *requests) run(req request, e *moveEntry) error {
	m := Move{Session: harness.Found{ID: req.Session}, Digest: req.Digest}
	if req.Kind == "preview" {
		if _, err := q.check(req); err != nil {
			return err
		}
		m.Preview = true
		_, err := moveBetween(q.here, req.From, req.To, m)
		return err
	}
	if err := q.takeTurn(req, e); err != nil {
		return err
	}
	defer q.moving.Unlock()
	m.StillWanted = func() error { return q.stillWanted(req.ID) }
	m.Progress = func(step string) {
		e.State, e.Step = "moving", step
		q.report(*e)
		q.logger.Printf("app: moving session %s from %s to %s: %s", store.ShortID(req.Session), req.From, req.To, step)
	}
	res, err := moveBetween(q.here, req.From, req.To, m)
	if err != nil {
		q.logger.Printf("app: moving session %s from %s to %s failed: %s", store.ShortID(req.Session), req.From, req.To, flatten(err.Error()))
		return err
	}
	q.logger.Print("app: " + flatten(res.Report()))
	return nil
}

func (q *requests) takeTurn(req request, e *moveEntry) error {
	for {
		if err := q.ready(req, e); err != nil {
			return err
		}
		if q.moving.TryLock() {
			return nil
		}
		e.State = "queued"
		q.report(*e)
		for !q.moving.TryLock() {
			time.Sleep(requestEvery)
			if err := q.stillWanted(req.ID); err != nil {
				return err
			}
		}
		s, err := q.check(req)
		if err == nil && s.Status != "busy" {
			return nil
		}
		q.moving.Unlock()
		if err != nil {
			return err
		}
	}
}

func refused(label, reason string) error {
	return fmt.Errorf("%s can't move: %s", label, reason)
}

func (q *requests) check(req request) (harness.Session, error) {
	s, err := liveIn(req.From, req.Session)
	if err != nil {
		return s, err
	}
	switch reason := s.Refusal; {
	case reason != "":
		return s, refused(sessionLabel(req.From, s), reason)
	case s.Status == "waiting":
		return s, fmt.Errorf("%s is waiting on you", sessionLabel(req.From, s))
	}
	return s, nil
}

func (q *requests) ready(req request, e *moveEntry) error {
	s, err := q.check(req)
	if err != nil || s.Status != "busy" {
		return err
	}
	e.State = "waiting"
	q.report(*e)
	if err := q.waitForTurn(req, s); err != nil {
		return err
	}
	_, err = q.check(req)
	return err
}

func (q *requests) waitForTurn(req request, s harness.Session) error {
	deadline := time.Now().Add(turnWait)
	for {
		time.Sleep(requestEvery)
		if err := q.stillWanted(req.ID); err != nil {
			return err
		}
		now, err := liveIn(req.From, req.Session)
		switch {
		case errors.Is(err, errNotRunning):
			return err
		case err == nil && now.Status != "busy":
			return nil
		case time.Now().After(deadline) && err != nil:
			return err
		case time.Now().After(deadline):
			return fmt.Errorf("%s was still in its turn after %s", sessionLabel(req.From, s), turnWait)
		}
	}
}

func (q *requests) stillWanted(id string) error {
	if taking.pending() {
		return errRestarting
	}
	err := withRequests(func(_, taken *os.Root) error {
		_, err := taken.Lstat(id + ".json")
		return err
	})
	if errors.Is(err, fs.ErrNotExist) {
		return errCancelled
	}
	return err
}

func (q *requests) report(e moveEntry) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if i := slices.IndexFunc(q.moves, func(m moveEntry) bool { return m.Request == e.Request }); i >= 0 {
		q.moves[i] = e
	} else {
		q.moves = append(q.moves, e)
	}
	if err := q.write(); err != nil {
		q.logger.Printf("app: reporting request %s failed: %v", store.ShortID(e.Request), err)
	}
}

func (q *requests) write() error {
	path, err := store.Dir("moves.json")
	if err != nil {
		return err
	}
	q.moves = slices.DeleteFunc(q.moves, func(m moveEntry) bool {
		return !m.Finished.IsZero() && time.Since(m.Finished) > movesKept
	})
	return store.WriteJSON(path, appMoves{q.moves})
}

func (q *requests) restore() error {
	path, err := store.Dir("moves.json")
	if err != nil {
		return err
	}
	var was appMoves
	if err := store.ReadJSON(path, &was); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, m := range was.Moves {
		switch {
		case !m.Finished.IsZero():
		case journaled(m.Session):
			m.State, m.Step, m.Error = "interrupted", "", "magi's watcher restarted during the move; magi settles it on its own"
		default:
			m.State, m.Step, m.Error, m.Finished = "failed", "", errRestarting.Error(), time.Now()
		}
		q.moves = append(q.moves, m)
	}
	return q.write()
}

func (q *requests) settle(results []recovered) {
	q.mu.Lock()
	defer q.mu.Unlock()
	changed := false
	for i, m := range q.moves {
		if m.State != "interrupted" || journaled(m.Session) {
			continue
		}
		m.State, m.Error, m.Finished = "failed", "magi settled the interrupted move; status says where the session carries on", time.Now()
		if j := slices.IndexFunc(results, func(r recovered) bool { return r.session == m.Session }); j >= 0 {
			m.Error = results[j].report
			if r := results[j]; r.here && m.To == q.here || !r.here && r.live == m.To {
				m.State, m.Error = "moved", ""
			}
		} else if _, err := liveIn(m.To, m.Session); err == nil {
			m.State, m.Error = "moved", ""
		}
		q.moves[i], changed = m, true
	}
	if !changed {
		return
	}
	if err := q.write(); err != nil {
		q.logger.Printf("app: reporting settled moves failed: %v", err)
	}
}
