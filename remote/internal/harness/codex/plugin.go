package codex

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/felitrejos/magi/remote/internal/semver"
	"github.com/felitrejos/magi/remote/internal/sh"
)

const pluginID = "magi@magi"

type plugin struct {
	ID      string `json:"pluginId"`
	Version string `json:"version"`
	Enabled bool   `json:"enabled"`
}

func findPlugin(m sh.Machine) (plugin, error) {
	var listed struct{ Installed []plugin }
	if err := sh.RunJSON(m, &listed, `"$1" plugin list --json`, program(m)); err != nil {
		return plugin{}, err
	}
	for _, p := range listed.Installed {
		if p.ID == pluginID {
			return p, nil
		}
	}
	return plugin{}, nil
}

// Install installs magi's plugin in Codex on m from the felitrejos/magi
// marketplace, or, when it's older than version, upgrades that
// marketplace, which reinstalls the plugin and keeps it on or off as the
// user left it. It returns what it did, or "" when there was nothing to
// do.
func (Harness) Install(m sh.Machine, version string) (string, error) {
	p, err := findPlugin(m)
	switch {
	case err != nil:
		return "", err
	case p.ID != "" && !semver.Older(p.Version, version):
		return "", nil
	case p.ID != "":
		if _, err := sh.Run(m, `"$1" plugin marketplace upgrade magi >/dev/null`, program(m)); err != nil {
			return "", err
		}
		if now, err := findPlugin(m); err != nil || now.Version == p.Version {
			return "", err
		}
		return fmt.Sprintf("Updated the magi plugin in Codex on %s.\n", m.Name()), nil
	}
	var listed struct{ Marketplaces []struct{ Name string } }
	if err := sh.RunJSON(m, &listed, `"$1" plugin marketplace list --json`, program(m)); err != nil {
		return "", err
	}
	script := `"$1" plugin add ` + pluginID + ` >/dev/null`
	if !slices.ContainsFunc(listed.Marketplaces, func(market struct{ Name string }) bool { return market.Name == "magi" }) {
		script = `"$1" plugin marketplace add felitrejos/magi --sparse .claude-plugin --sparse plugin >/dev/null && ` + script
	}
	if _, err := sh.Run(m, script, program(m)); err != nil {
		return "", err
	}
	return fmt.Sprintf("Installed the magi plugin in Codex on %s.\n", m.Name()), nil
}

// Check says which magi Codex runs on m through its plugin, and whether
// the user turned the plugin off there.
func (Harness) Check(m sh.Machine) (string, error) {
	p, err := findPlugin(m)
	switch {
	case err != nil:
		return "", err
	case p.ID == "":
		return "", errors.New("the magi plugin isn't installed in Codex; call setup_machine again to install it")
	}
	out, err := sh.Run(m, `exec "${CODEX_HOME:-$HOME/.codex}/plugins/cache/magi/magi/$1/bin/magi" version`, p.Version)
	if err != nil {
		return "", fmt.Errorf("the magi plugin couldn't run magi: %w", err)
	}
	runs := strings.TrimSpace(string(out)) + " through its plugin"
	if !p.Enabled {
		runs += ", which is turned off there, so Codex sessions don't get its tools until the user turns it on"
	}
	return runs, nil
}

// Uninstall removes magi's plugin and its marketplace from Codex on m.
func (Harness) Uninstall(m sh.Machine) (string, error) {
	p, err := findPlugin(m)
	if err != nil || p.ID == "" {
		return "", err
	}
	if _, err := sh.Run(m, `"$1" plugin remove `+pluginID+` >/dev/null && "$1" plugin marketplace remove magi >/dev/null`, program(m)); err != nil {
		return "", err
	}
	return "Removed the magi plugin and its marketplace from Codex.", nil
}
