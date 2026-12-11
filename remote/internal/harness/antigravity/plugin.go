package antigravity

import (
	"errors"
	"fmt"
	"strings"

	"github.com/felitrejos/magi/remote/internal/semver"
	"github.com/felitrejos/magi/remote/internal/sh"
)

type plugin struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	Enabled bool   `json:"enabled"`
	Path    string `json:"path"`
}

func findPlugin(m sh.Machine) (plugin, error) {
	var plugins []plugin
	if err := sh.RunJSON(m, &plugins, `"$1" plugin list --json`, program(m)); err != nil {
		return plugin{}, err
	}
	for _, p := range plugins {
		if p.Name == "magi" {
			return p, nil
		}
	}
	return plugin{}, nil
}

// Install installs magi's plugin in agy on m from magi's repository at
// version's release, which replaces an older one, or at main for a dev
// build when it isn't installed yet. It turns the plugin on when the user
// turned it off. It returns what it did, or "" when there was nothing to
// do.
func (Harness) Install(m sh.Machine, version string) (string, error) {
	p, err := findPlugin(m)
	if err != nil {
		return "", err
	}
	ref := "main"
	if _, ok := semver.Parse(version); ok {
		ref = "v" + version
	}
	script, did := `"$1" plugin install "https://github.com/felitrejos/magi/tree/$2/plugin" >/dev/null`, "Installed"
	switch {
	case p.Name == "":
	case semver.Older(p.Version, version) && !p.Enabled:
		script, did = script+` && "$1" plugin enable magi >/dev/null`, "Updated and turned on"
	case semver.Older(p.Version, version):
		did = "Updated"
	case !p.Enabled:
		script, did = `"$1" plugin enable magi >/dev/null`, "Turned on"
	default:
		return "", nil
	}
	if _, err := sh.Run(m, script, program(m), ref); err != nil {
		return "", err
	}
	return fmt.Sprintf("%s the magi plugin in Antigravity on %s.\n", did, m.Name()), nil
}

// Check says which magi agy runs on m through its plugin, and whether the
// user turned the plugin off there.
func (Harness) Check(m sh.Machine) (string, error) {
	p, err := findPlugin(m)
	switch {
	case err != nil:
		return "", err
	case p.Name == "":
		return "", errors.New("the magi plugin isn't installed in Antigravity; call setup_machine again to install it")
	}
	out, err := sh.Run(m, `exec sh "$1/bin/magi" version`, p.Path)
	if err != nil {
		return "", fmt.Errorf("the magi plugin couldn't run magi: %w", err)
	}
	runs := strings.TrimSpace(string(out)) + " through its plugin"
	if !p.Enabled {
		runs += ", which is turned off there, so Antigravity sessions don't get its tools until the user turns it on"
	}
	return runs, nil
}

// Uninstall removes magi's plugin from agy on m.
func (Harness) Uninstall(m sh.Machine) (string, error) {
	p, err := findPlugin(m)
	if err != nil || p.Name == "" {
		return "", err
	}
	if _, err := sh.Run(m, `"$1" plugin uninstall magi >/dev/null`, program(m)); err != nil {
		return "", err
	}
	return "Removed the magi plugin from Antigravity.", nil
}
