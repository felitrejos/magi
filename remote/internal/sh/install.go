package sh

import (
	"fmt"
	"os"
	"strings"

	"github.com/felitrejos/magi/remote/internal/semver"
)

// InstallMagi makes ~/.magi/bin/magi on m a release of magi at version or
// newer, downloading version with the plugin's launcher when it has to.
// It never replaces a newer release, and from a dev build it keeps
// whatever magi is there and refuses only when there's none. It returns
// what it did, or "" when there was nothing to do.
func InstallMagi(m Machine, version string) (string, error) {
	current := MagiVersion(m)
	installed, isRelease := semver.Parse(current)
	want, release := semver.Parse(version)
	switch {
	case !release && current != "", isRelease && semver.Compare(installed, want) >= 0:
		return "", nil
	case !release:
		return "", fmt.Errorf("this magi is a dev build, so it can't install magi on %s; install a release there first", m.Name())
	}
	var url string
	if _, here := m.(*Local); here {
		url = os.Getenv("MAGI_RELEASE_URL")
	}
	if _, err := Run(m, installScript, version, launcherScript, url); err != nil {
		return "", fmt.Errorf("installing magi %s on %s failed: %w", version, m.Name(), err)
	}
	return fmt.Sprintf("Installed magi %s on %s in ~/.magi/bin.\n", version, m.Name()), nil
}

// MagiVersion is the version ~/.magi/bin/magi on m reports, or "" when it
// isn't there or doesn't run.
func MagiVersion(m Machine) string {
	out, _ := Run(m, `"$HOME/.magi/bin/magi" version 2>/dev/null`)
	return strings.TrimPrefix(strings.TrimSpace(string(out)), "magi ")
}
