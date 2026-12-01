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
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/felitrejos/magi/remote/internal/store"
)

const (
	requestTTL  = 2 * time.Minute
	requestSize = 4096
	movesKept   = time.Minute
)

var requestEvery = time.Second

var digestPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

var errCancelled = errors.New("the move was cancelled")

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
	Request  string     `json:"request"`
	Session  string     `json:"session"`
	Title    string     `json:"title,omitempty"`
	From     string     `json:"from"`
	To       string     `json:"to"`
	State    string     `json:"state"`
	Step     string     `json:"step,omitempty"`
	Steps    []stepTime `json:"steps,omitempty"`
	List     *Copy      `json:"list,omitempty"`
	Digest   string     `json:"digest,omitempty"`
	Where    string     `json:"where,omitempty"`
	Error    string     `json:"error,omitempty"`
	Finished time.Time  `json:"finished,omitzero"`
}

type stepTime struct {
	Name    string  `json:"name"`
	Seconds float64 `json:"seconds"`
}

type requests struct {
	here     string
	machines []string
	logger   *log.Logger
	mu       sync.Mutex
	active   map[string]bool
	moving   sync.Mutex
}

func followRequests(q *requests) {
	for range time.Tick(requestEvery) {
		q.poll()
	}
}

func (q *requests) poll() {
	dir, err := store.Dir("requests")
	if err != nil {
		q.logger.Print(err)
		return
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err != nil {
		q.logger.Printf("reading the app's requests failed: %v", err)
		return
	}
	var ids []string
	for _, e := range entries {
		if id, ok := strings.CutSuffix(e.Name(), ".json"); ok && store.SessionIDPattern.MatchString(id) {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return
	}
	q.sweep(filepath.Join(dir, "taken"))
	for _, id := range ids {
		q.claim(dir, id)
	}
}

func (q *requests) sweep(taken string) {
	entries, err := os.ReadDir(taken)
	if err != nil {
		return
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, e := range entries {
		id := strings.TrimSuffix(e.Name(), ".json")
		if info, err := e.Info(); err == nil && !q.active[id] && time.Since(info.ModTime()) > requestTTL {
			os.Remove(filepath.Join(taken, e.Name()))
		}
	}
}

func (q *requests) claim(dir, id string) {
	path, taken := filepath.Join(dir, id+".json"), filepath.Join(dir, "taken", id+".json")
	q.mu.Lock()
	running := q.active[id]
	q.mu.Unlock()
	if _, err := os.Lstat(taken); err == nil || running {
		q.logger.Printf("app: request %s was already taken, so it was removed", store.ShortID(id))
		os.Remove(path)
		return
	}
	if err := os.MkdirAll(filepath.Dir(taken), 0o700); err != nil {
		q.logger.Printf("app: taking request %s failed: %v", store.ShortID(id), err)
		return
	}
	if err := os.Rename(path, taken); err != nil {
		q.logger.Printf("app: taking request %s failed: %v", store.ShortID(id), err)
		return
	}
	req, err := readRequest(dir, id, q.here, q.machines, time.Now())
	if err != nil {
		os.Remove(taken)
		q.logger.Printf("app: request %s refused: %s", store.ShortID(id), flatten(err.Error()))
		q.report(moveEntry{Request: id, State: "failed", Error: err.Error(), Finished: time.Now()})
		return
	}
	q.mu.Lock()
	q.active[id] = true
	q.mu.Unlock()
	go q.handle(req)
}

func readRequest(dir, id, here string, machines []string, now time.Time) (request, error) {
	var req request
	info, err := os.Lstat(dir)
	if err := private(info, err, fs.ModeDir); err != nil {
		return req, fmt.Errorf("the requests folder %w", err)
	}
	f, err := os.OpenFile(filepath.Join(dir, "taken", id+".json"), os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return req, err
	}
	defer f.Close()
	info, err = f.Stat()
	if err := private(info, err, 0); err != nil {
		return req, fmt.Errorf("the request %w", err)
	}
	data, err := io.ReadAll(io.LimitReader(f, requestSize+1))
	if err != nil {
		return req, err
	}
	if len(data) > requestSize {
		return req, fmt.Errorf("the request is larger than %d bytes", requestSize)
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return req, fmt.Errorf("the request is unreadable: %w", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return req, errors.New("the request has more after its JSON")
	}
	switch {
	case req.V != 1:
		return req, fmt.Errorf("the request is version %d, and this magi reads version 1", req.V)
	case req.ID != id:
		return req, errors.New("the request's id isn't its file name")
	case req.Kind != "preview" && req.Kind != "move":
		return req, fmt.Errorf("%q isn't a kind of request", req.Kind)
	case !store.SessionIDPattern.MatchString(req.Session):
		return req, fmt.Errorf("%q is not a session id", req.Session)
	case !slices.Contains(machines, req.From) || !slices.Contains(machines, req.To):
		return req, fmt.Errorf("magi doesn't know %q or %q", req.From, req.To)
	case (req.From == here) == (req.To == here):
		return req, fmt.Errorf("a move goes between %s and another machine", here)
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

func (q *requests) handle(req request) {
	e := moveEntry{Request: req.ID, Session: req.Session, From: req.From, To: req.To, State: "checking"}
	q.report(e)
	err := q.run(req, &e)
	yes, asks := errors.AsType[needsYes](err)
	switch {
	case asks:
		e.State, e.List, e.Digest, e.Error = "confirm", &yes.Copy, yes.Copy.Digest(), err.Error()
	case errors.Is(err, errCancelled):
		e.State = "cancelled"
	case err != nil:
		e.State, e.Error = "failed", err.Error()
	}
	e.Step, e.Finished = "", time.Now()
	q.report(e)
	q.mu.Lock()
	delete(q.active, req.ID)
	q.mu.Unlock()
}

func (q *requests) run(req request, e *moveEntry) error {
	s, err := liveIn(req.From, req.Session)
	if err != nil {
		return err
	}
	e.Title = s.Name
	if s.Entrypoint != "cli" {
		return fmt.Errorf("%s wasn't started with the claude command, and magi only moves those", sessionLabel(req.From, s))
	}
	if req.Kind == "move" && s.Status == "busy" {
		e.State = "waiting"
		q.report(*e)
		if s, err = q.waitForTurn(req); err != nil {
			return err
		}
	}
	if s.Status == "waiting" {
		return fmt.Errorf("%s is waiting on you", sessionLabel(req.From, s))
	}
	m := Move{HostName: req.To, Session: remoteSession{ID: req.Session}, Digest: req.Digest, Preview: req.Kind == "preview", Via: "app"}
	move := pushHere
	if req.From != q.here {
		m.HostName, move = req.From, pullHere
	}
	if m.Preview {
		res, err := move(m)
		if err != nil {
			return err
		}
		e.State, e.List, e.Digest = "confirm", &res.Copy, res.Copy.Digest()
		return nil
	}
	m.StillWanted = func() error { return q.stillWanted(req.ID) }
	m.Progress = func(step string) {
		e.State, e.Step = "moving", step
		q.report(*e)
		q.logger.Printf("app: moving session %s from %s to %s: %s", store.ShortID(req.Session), req.From, req.To, step)
	}
	q.moving.Lock()
	defer q.moving.Unlock()
	taking.RLock()
	defer taking.RUnlock()
	res, err := move(m)
	for _, s := range res.Steps {
		e.Steps = append(e.Steps, stepTime{s.Name, s.Took.Seconds()})
	}
	if err != nil {
		q.logger.Printf("app: moving session %s from %s to %s failed: %s", store.ShortID(req.Session), req.From, req.To, flatten(err.Error()))
		return err
	}
	q.logger.Print("app: " + flatten(res.Report()))
	e.State, e.Where = "moved", res.Where
	return nil
}

func liveIn(machine, id string) (liveSession, error) {
	path, err := livePath(machine)
	if err != nil {
		return liveSession{}, err
	}
	var live liveMachine
	if err := store.ReadJSON(path, &live); err != nil {
		return liveSession{}, err
	}
	if !live.Answering {
		return liveSession{}, fmt.Errorf("%s isn't answering", machine)
	}
	for _, s := range live.Sessions {
		if s.ID == id {
			return liveSession{SessionID: s.ID, Name: s.Title, Cwd: s.Folder, Status: s.State, Entrypoint: s.Entrypoint}, nil
		}
	}
	return liveSession{}, fmt.Errorf("session %s isn't running on %s", store.ShortID(id), machine)
}

func (q *requests) waitForTurn(req request) (liveSession, error) {
	deadline := time.Now().Add(turnWait)
	for {
		time.Sleep(requestEvery)
		if err := q.stillWanted(req.ID); err != nil {
			return liveSession{}, err
		}
		s, err := liveIn(req.From, req.Session)
		if err != nil || s.Status != "busy" {
			return s, err
		}
		if time.Now().After(deadline) {
			return s, fmt.Errorf("%s was still in its turn after %s", sessionLabel(req.From, s), turnWait)
		}
	}
}

func (q *requests) stillWanted(id string) error {
	dir, err := store.Dir("requests")
	if err != nil {
		return err
	}
	if _, err := os.Lstat(filepath.Join(dir, "taken", id+".json")); errors.Is(err, os.ErrNotExist) {
		return errCancelled
	}
	return nil
}

func (q *requests) report(e moveEntry) {
	err := editMoves(q.here, func(moves []moveEntry) []moveEntry {
		if i := slices.IndexFunc(moves, func(m moveEntry) bool { return m.Request == e.Request }); i >= 0 {
			moves[i] = e
			return moves
		}
		return append(moves, e)
	})
	if err != nil {
		q.logger.Printf("app: reporting request %s failed: %v", store.ShortID(e.Request), err)
	}
}

func restoreMoves(name string) error {
	path, err := livePath(name)
	if err != nil {
		return err
	}
	var live liveMachine
	err = store.ReadJSON(path, &live)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for i, m := range live.Moves {
		if m.Finished.IsZero() {
			live.Moves[i].State, live.Moves[i].Step, live.Moves[i].Error, live.Moves[i].Finished = "failed", "", "magi's watcher restarted", time.Now()
		}
	}
	liveFiles.Lock()
	defer liveFiles.Unlock()
	liveMoves[name] = live.Moves
	return nil
}

func editMoves(name string, edit func([]moveEntry) []moveEntry) error {
	path, err := livePath(name)
	if err != nil {
		return err
	}
	liveFiles.Lock()
	defer liveFiles.Unlock()
	liveMoves[name] = recentMoves(edit(liveMoves[name]), time.Now())
	var live liveMachine
	if err := store.ReadJSON(path, &live); err != nil {
		return err
	}
	live.Moves = liveMoves[name]
	return store.WriteJSON(path, live)
}

func recentMoves(moves []moveEntry, now time.Time) []moveEntry {
	return slices.DeleteFunc(moves, func(m moveEntry) bool {
		return !m.Finished.IsZero() && now.Sub(m.Finished) > movesKept
	})
}
