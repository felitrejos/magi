package main

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/felitrejos/magi/remote/internal/harness"
	"github.com/felitrejos/magi/remote/internal/harness/claude"
	"github.com/felitrejos/magi/remote/internal/sh"
)

func delegatorLabel(pid int, project string) (string, error) {
	if pid == 0 {
		return "", nil
	}
	local, err := sh.NewLocal(context.Background())
	if err != nil {
		return "", err
	}
	sessions, err := claude.H.Live(local)
	if err != nil {
		return "", err
	}
	i := slices.IndexFunc(sessions, func(s harness.Session) bool { return s.PID == pid })
	if i < 0 {
		return "", nil
	}
	return local.Name() + " ← " + cmp.Or(strings.TrimSpace(sessions[i].Name), project), nil
}
