package claude

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/felitrejos/magi/remote/internal/semver"
	"github.com/felitrejos/magi/remote/internal/sh"
)

type plugin struct {
	ID          string `json:"id"`
	Version     string `json:"version"`
	Enabled     bool   `json:"enabled"`
	InstallPath string `json:"installPath"`
}

func findPlugin(m sh.Machine) (plugin, error) {
	var plugins []plugin
	if err := runJSON(m, &plugins, `"$1" plugin list --json`, program(m)); err != nil {
		return plugin{}, err
	}
	for _, p := range plugins {
		if strings.HasPrefix(p.ID, "magi@") {
			return p, nil
		}
	}
	return plugin{}, nil
}

func runJSON(m sh.Machine, into any, script string, args ...string) error {
	out, err := sh.Run(m, script, args...)
	if err != nil {
		return err
	}
	return json.Unmarshal(out, into)
}

// Install installs magi's plugin in Claude Code on m, turns it on, or
// updates it when it's older than version. It returns what it did, or ""
// when there was nothing to do.
func (Harness) Install(m sh.Machine, version string) (string, error) {
	p, err := findPlugin(m)
	if err != nil {
		return "", err
	}
	script, did := `"$1" plugin update "$2"`, "Updated"
	switch {
	case p.ID == "":
		var markets []struct{ Name string }
		if err := runJSON(m, &markets, `"$1" plugin marketplace list --json`, program(m)); err != nil {
			return "", err
		}
		script, did = `"$1" plugin install magi@magi`, "Installed"
		if !slices.ContainsFunc(markets, func(market struct{ Name string }) bool { return market.Name == "magi" }) {
			script = `"$1" plugin marketplace add felitrejos/magi && ` + script
		}
	case !p.Enabled:
		script, did = `"$1" plugin enable "$2"`, "Turned on"
	case semver.Older(p.Version, version):
		script = `"$1" plugin marketplace update "${2#*@}" && ` + script
	default:
		return "", nil
	}
	if _, err := sh.Run(m, script, program(m), p.ID); err != nil {
		return "", err
	}
	return fmt.Sprintf("%s the magi plugin on %s.\n", did, m.Name()), nil
}

const pluginVersionScript = `version=$(sed -n 's/.*"MAGI_VERSION"[[:space:]]*:[[:space:]]*"\([^"]*\)".*/\1/p' "$HOME/.claude/settings.json" 2>/dev/null | head -n 1)
if [ -n "$version" ]; then MAGI_VERSION=$version; export MAGI_VERSION; fi
exec "$1/bin/magi" version`

// Check says which magi Claude Code runs on m, such as "magi 1.4.0
// through its plugin", or returns an error saying what isn't set up.
func (Harness) Check(m sh.Machine) (string, error) {
	p, err := findPlugin(m)
	switch {
	case err != nil:
		return "", err
	case p.ID == "":
		return "", errors.New("the magi plugin isn't installed; call setup_machine again to install it")
	}
	out, err := sh.Run(m, pluginVersionScript, p.InstallPath)
	if err != nil {
		return "", fmt.Errorf("the magi plugin couldn't fetch magi's binary: %w", err)
	}
	return strings.TrimSpace(string(out)) + " through its plugin", nil
}

// Uninstall says how the user finishes removing magi from Claude Code,
// which only they can do.
func (Harness) Uninstall(sh.Machine) (string, error) {
	return "To finish, the user uninstalls the magi plugin in Claude Code with /plugin; until then the plugin downloads magi again the next time it runs.\n", nil
}
