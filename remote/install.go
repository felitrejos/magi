package main

import (
	"fmt"
	"os"
	"strings"

	"github.com/felitrejos/magi/remote/internal/semver"
	"github.com/felitrejos/magi/remote/internal/sh"
)

func installMagi(m sh.Machine, version string) (string, error) {
	out, _ := sh.Run(m, `"$HOME/.magi/bin/magi" version 2>/dev/null`)
	installed, found := semver.Parse(strings.TrimPrefix(strings.TrimSpace(string(out)), "magi "))
	want, release := semver.Parse(version)
	switch {
	case found && (!release || semver.Compare(installed, want) >= 0):
		return "", nil
	case !release:
		return "", fmt.Errorf("this magi is a dev build, so it can't install magi on %s; install a release there first", m.Name())
	}
	var url string
	if _, here := m.(*sh.Local); here {
		url = os.Getenv("MAGI_RELEASE_URL")
	}
	if _, err := sh.Run(m, installScript, version, launcherScript, url); err != nil {
		return "", fmt.Errorf("installing magi %s on %s failed: %w", version, m.Name(), err)
	}
	return fmt.Sprintf("Installed magi %s on %s in ~/.magi/bin.\n", version, m.Name()), nil
}
