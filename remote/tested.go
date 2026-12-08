package main

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"slices"
	"time"

	"github.com/felitrejos/magi/remote/internal/harness"
	"github.com/felitrejos/magi/remote/internal/harness/claude"
	"github.com/felitrejos/magi/remote/internal/semver"
	"github.com/felitrejos/magi/remote/internal/sh"
	"github.com/felitrejos/magi/remote/internal/store"
)

//go:embed tested.json
var builtinTested []byte

var testedURL = "https://raw.githubusercontent.com/felitrejos/magi/main/remote/tested.json"

const testedFresh = time.Hour

type testedRange struct {
	Min    string   `json:"min"`
	Max    string   `json:"max"`
	Broken []string `json:"broken"`
}

type testedVersions map[string]testedRange

func parseTested(data []byte) (testedVersions, error) {
	var t testedVersions
	if err := json.Unmarshal(data, &t); err != nil {
		return nil, err
	}
	r, ok := t[claude.H.Name()]
	if !ok {
		return nil, errors.New("no tested versions of claude")
	}
	if !r.readable() {
		return nil, fmt.Errorf("unreadable tested versions of claude: %q to %q", r.Min, r.Max)
	}
	maps.DeleteFunc(t, func(_ string, r testedRange) bool { return !r.readable() })
	return t, nil
}

func (r testedRange) readable() bool {
	_, low := semver.Parse(r.Min)
	_, high := semver.Parse(r.Max)
	return low && high
}

func loadTested() (testedVersions, error) {
	path, err := store.Dir("tested.json")
	if err != nil {
		return nil, err
	}
	if info, err := os.Stat(path); err != nil || time.Since(info.ModTime()) > testedFresh {
		if data, err := fetchTested(); err == nil {
			if err := store.WriteAtomic(path, data); err != nil {
				return nil, err
			}
		}
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		data = builtinTested
	} else if err != nil {
		return nil, err
	}
	return parseTested(data)
}

func fetchTested() ([]byte, error) {
	client := http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get(testedURL)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s answered %s", testedURL, resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	if err != nil {
		return nil, err
	}
	_, err = parseTested(data)
	return data, err
}

func (r testedRange) refuse(product, where, version string) error {
	v, ok := semver.Parse(version)
	low, _ := semver.Parse(r.Min)
	high, _ := semver.Parse(r.Max)
	switch {
	case !ok:
		return fmt.Errorf("couldn't read the %s version on %s, so magi can't tell whether it was tested", product, where)
	case semver.Compare(v, low) < 0:
		return fmt.Errorf("%s has %s %s, older than magi supports; update it to %s or newer", where, product, version, r.Min)
	case slices.Contains(r.Broken, version):
		return fmt.Errorf("%s has %s %s, which fails magi's tests, so magi doesn't move sessions with it; update it", where, product, version)
	case semver.Compare(v, high) > 0:
		return fmt.Errorf("%s has %s %s, which hasn't passed magi's nightly tests yet (tested up to %s); a new version usually passes within a day, so try again later", where, product, version, r.Max)
	}
	return nil
}

func refuseUntested(h harness.Harness, machines ...sh.Machine) error {
	tested, err := loadTested()
	if err != nil {
		return fmt.Errorf("reading which versions magi was tested with failed: %w", err)
	}
	for _, m := range machines {
		if m.Program(h.Name()) == "" {
			return fmt.Errorf("%s doesn't have %s, so a %s session can't move there or from there", m.Name(), h.Product(), h.Product())
		}
		version, err := harness.Version(h, m)
		if err != nil {
			return fmt.Errorf("reading the %s version on %s failed: %w", h.Product(), m.Name(), err)
		}
		if err := tested[h.Name()].refuse(h.Product(), m.Name(), version); err != nil {
			return err
		}
		servers, err := h.ServerVersions(m)
		if err != nil {
			return fmt.Errorf("reading the version of %s's background server on %s failed: %w", h.Product(), m.Name(), err)
		}
		for _, server := range servers {
			if err := tested[h.Name()].refuse(h.Product()+"'s background server", m.Name(), server); err != nil {
				return err
			}
		}
	}
	return nil
}
