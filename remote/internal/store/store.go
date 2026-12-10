package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"syscall"
	"time"
)

var SessionIDPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)

func Dir(sub string) (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".magi", sub), nil
}

func SessionPath(sub, sessionID, suffix string) (string, error) {
	if !SessionIDPattern.MatchString(sessionID) {
		return "", fmt.Errorf("%q is not a session id", sessionID)
	}
	dir, err := Dir(sub)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, sessionID+suffix), nil
}

// WriteAtomic replaces path with data. Readers see the old file or the new
// one, never part of either, and the new data is on the disk before it
// replaces the old.
func WriteAtomic(path string, data []byte) error {
	return replace(path, data, true)
}

// WriteJSONNoSync replaces path with v as JSON like [WriteJSON], without
// waiting for the disk, so a power cut can leave it empty. It is for files
// the watcher rewrites on a schedule, such as the live status the menu bar
// app reads.
func WriteJSONNoSync(path string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return replace(path, data, false)
}

func replace(path string, data []byte, durable bool) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err == nil && durable {
		err = f.Sync()
	}
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func ReadJSON(path string, v any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}

func WriteJSON(path string, v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return WriteAtomic(path, data)
}

func Lock(path string, busy error) (func(), error) {
	unlock, err := lock(path, syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return nil, busy
	}
	return unlock, err
}

func Hold(ctx context.Context, name string, fn func() error) error {
	path, err := Dir(name)
	if err != nil {
		return err
	}
	for {
		unlock, err := lock(path, syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			defer unlock()
			return fn()
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			return err
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("waiting for %s: %w", name, ctx.Err())
		case <-time.After(50 * time.Millisecond):
		}
	}
}

func lock(path string, how int) (func(), error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), how); err != nil {
		f.Close()
		return nil, err
	}
	return func() { f.Close() }, nil
}
